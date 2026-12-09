package config

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"
)

// New dashboard drafts have a bounded maximum verification time per probe.
// The legacy CLI can still verify a previously configured timeout.
const MaxDecisionTimeoutMS = 120000
const MaxDecisionModels = 16
const UnconfiguredRevision = "unconfigured"

var ErrDecisionVerification = errors.New("decision model verification failed")

type DecisionPolicy struct {
	Models         []string
	Definitions    map[string]Model
	MinConfidence  float64
	WorkTypeMargin *float64
	TimeoutMS      int
}

type DecisionModelSummary struct {
	ID       string `json:"id"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
}

type DecisionPolicySnapshot struct {
	WorkTypeMargin  float64                `json:"work_type_margin"`
	Revision        string                 `json:"revision"`
	RoutingMode     string                 `json:"routing_mode"`
	DecisionModels  []string               `json:"decision_models"`
	AvailableModels []DecisionModelSummary `json:"available_models"`
	MinConfidence   float64                `json:"min_confidence"`
	DecisionTimeout int                    `json:"decision_timeout_ms"`
	SetupVerified   bool                   `json:"setup_verified"`
}

// DecisionPolicyView is global. Its projection excludes addresses, credential
// names, secret references, private roots, workspace settings and prompts.
func (s *Store) DecisionPolicyView(home string) (DecisionPolicySnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if os.IsNotExist(err) {
		c := Unconfigured()
		return DecisionPolicySnapshot{Revision: UnconfiguredRevision, RoutingMode: "provider_first", DecisionModels: []string{}, AvailableModels: []DecisionModelSummary{}, MinConfidence: c.Confidence, WorkTypeMargin: c.WorkTypeMargin, DecisionTimeout: c.DecisionTimeout}, nil
	}
	if err != nil {
		return DecisionPolicySnapshot{}, err
	}
	c, err := s.decodeEditorConfig(raw)
	if err != nil {
		return DecisionPolicySnapshot{}, err
	}
	return decisionSnapshot(raw, c), nil
}
func decisionSnapshot(raw []byte, c *Config) DecisionPolicySnapshot {
	mode := "provider_first"
	if c.TierFirst() {
		mode = "tier_first"
	}
	out := DecisionPolicySnapshot{Revision: revision(raw), RoutingMode: mode, DecisionModels: append([]string{}, c.Decision...), AvailableModels: []DecisionModelSummary{}, MinConfidence: c.Confidence, WorkTypeMargin: c.WorkTypeMargin, DecisionTimeout: c.DecisionTimeout, SetupVerified: c.SetupVerified()}
	for id, m := range c.Models {
		if m.Capability() == ImageGeneration || m.DecisionOnly() == c.TierFirst() {
			continue
		}
		provider := "systemone"
		switch {
		case !m.DecisionOnly():
			provider = "legacy"
		case m.Local:
			provider = "local"
		case m.Model == SubQDecisionModel && (m.URL == "https://api.subq.ai/v1" || m.URL == "https://api.subq.ai"):
			provider = "subq"
		}
		out.AvailableModels = append(out.AvailableModels, DecisionModelSummary{ID: id, Model: m.Model, Provider: provider})
	}
	sort.Slice(out.AvailableModels, func(i, j int) bool { return out.AvailableModels[i].ID < out.AvailableModels[j].ID })
	return out
}

// SaveDecisionPolicy leaves the active configuration available throughout
// testing. The caller supplies a live verifier and optional credential commit;
// only the selected, successfully probed definitions can be persisted.
func (s *Store) SaveDecisionPolicy(home, expectedRevision string, p DecisionPolicy, verify func(*Config) error, persistCredentials func() error) error {
	if verify == nil {
		return ErrDecisionVerification
	}
	tx, err := beginSetup(FileBackend(home), home)
	if err != nil {
		return err
	}
	defer tx.lock.Close()
	base, c, encoded, err := s.decisionDraft(tx.raw, tx.fresh, expectedRevision, p)
	if err != nil {
		return err
	}
	if err = tx.unchanged(); err != nil {
		return err
	}
	if verify(c) != nil {
		// Provider errors can contain request bodies, addresses or credentials.
		// Keep the UI-facing error independent of the backend response.
		return ErrDecisionVerification
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = tx.unchanged(); err != nil {
		return err
	}
	if persistCredentials != nil {
		if err = persistCredentials(); err != nil {
			return errors.New("could not save the verified decision model credential")
		}
	}
	if checkDecisionCredentials(home, c) != nil {
		return ErrDecisionVerification
	}
	if err = tx.publish(base, c, encoded); err != nil {
		return err
	}
	c.setSetupVerified(true)
	s.publish(c, encoded)
	return nil
}

// PreviewDecisionPolicy validates the same revision and policy as save.
func (s *Store) PreviewDecisionPolicy(home, expected string, p DecisionPolicy) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	fresh := os.IsNotExist(err)
	if err != nil && !fresh {
		return nil, err
	}
	_, next, _, err := s.decisionDraft(raw, fresh, expected, p)
	return next, err
}

func (s *Store) decisionDraft(raw []byte, fresh bool, expected string, p DecisionPolicy) (*Config, *Config, []byte, error) {
	if len(p.Models) < 1 || len(p.Models) > MaxDecisionModels || p.TimeoutMS < 1 || p.TimeoutMS > MaxDecisionTimeoutMS || math.IsNaN(p.MinConfidence) || p.MinConfidence < 0 || p.MinConfidence > 1 {
		return nil, nil, nil, fmt.Errorf("%w: select 1–%d models, confidence from 0 to 1, and a timeout from 1 to %d ms", ErrInvalidRouting, MaxDecisionModels, MaxDecisionTimeoutMS)
	}
	var base *Config
	var err error
	if fresh {
		if expected != UnconfiguredRevision {
			return nil, nil, nil, ErrRoutingConflict
		}
		raw, err = yaml.Marshal(Unconfigured())
		if err == nil {
			base, err = s.decodeEditorConfig(raw)
		}
	} else {
		if expected != revision(raw) {
			return nil, nil, nil, ErrRoutingConflict
		}
		base, err = s.decodeEditorConfig(raw)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	next, encoded, err := buildDecisionPolicy(raw, base, p, s.decodeEditorConfig, true)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	return base, next, encoded, nil
}

func buildDecisionPolicy(raw []byte, base *Config, p DecisionPolicy, decode func([]byte) (*Config, error), dashboard bool) (*Config, []byte, error) {
	next := *base
	next.Models = maps.Clone(base.Models)
	next.Decision = slices.Clone(p.Models)
	if p.WorkTypeMargin != nil {
		next.WorkTypeMargin = *p.WorkTypeMargin
	}
	next.Confidence, next.DecisionTimeout = p.MinConfidence, p.TimeoutMS
	seen := make(map[string]bool, len(p.Models))
	// Fill in saved selections from the guarded on-disk snapshot. An alias
	// cannot be rebound to a different endpoint or provider.
	changed := make(map[string]Model)
	for _, id := range p.Models {
		if id == "" || seen[id] {
			return nil, nil, errors.New("select each configured model once")
		}
		seen[id] = true
		old, exists := base.Models[id]
		m, defined := p.Definitions[id]
		if !defined {
			if !exists {
				return nil, nil, errors.New("no existing model with the selected configuration ID")
			}
			continue
		}
		if !decisionModelID.MatchString(id) {
			return nil, nil, errors.New("invalid configuration model ID")
		}
		if exists {
			if !sameDecisionEndpoint(old, m) {
				return nil, nil, fmt.Errorf("backend %q already has a different definition; choose a distinct ID", id)
			}
			if old.KeyEnv == m.KeyEnv {
				continue
			}
			if !dashboard || !IsDecisionSecret(m.KeyEnv) {
				return nil, nil, fmt.Errorf("backend %q already has a different credential binding", id)
			}
			old.KeyEnv = m.KeyEnv
			m = old
		}
		// The browser cannot invent an environment variable, including when
		// giving an existing provider identity a new alias.
		if dashboard && m.KeyEnv != "" && !IsDecisionSecret(m.KeyEnv) && !(m.Protocol == "systemone" && !m.Local && m.Model == SubQDecisionModel && m.URL == "https://api.subq.ai/v1" && m.KeyEnv == "SUBQ_API_KEY") {
			return nil, nil, errors.New("custom endpoints require their own credential")
		}
		if dashboard && !m.DecisionOnly() {
			return nil, nil, errors.New("select an existing classifier in tier_first")
		}
		next.Models[id], changed[id] = m, m
	}
	for id := range p.Definitions {
		if !seen[id] {
			return nil, nil, errors.New("model definitions must be in the selected decision chain")
		}
	}
	if err := next.ValidateDecisionSelection(); err != nil {
		return nil, nil, err
	}
	if err := next.validateAndPrepare(true); err != nil {
		if errors.Is(err, errWorkspaceOverride) {
			return nil, nil, errors.New("policy conflicts with existing workspace settings")
		}
		return nil, nil, err
	}
	if len(changed) == 0 && slices.Equal(next.Decision, base.Decision) && p.MinConfidence == base.Confidence && p.TimeoutMS == base.DecisionTimeout && next.WorkTypeMargin == base.WorkTypeMargin {
		return &next, raw, nil
	}

	encoded, err := editConfigDocument(raw, func(root *yaml.Node) error {
		if next.WorkTypeMargin != base.WorkTypeMargin {
			var n yaml.Node
			if err := n.Encode(next.WorkTypeMargin); err != nil {
				return err
			}
			setMapping(root, "work_type_margin", &n)
		}
		if len(changed) > 0 {
			models := lookupMapping(root, "models")
			if models == nil || models.Kind != yaml.MappingNode {
				return errors.New("cannot edit aliased model definitions")
			}
			for _, id := range p.Models {
				m, ok := changed[id]
				if !ok {
					continue
				}
				if _, exists := base.Models[id]; exists {
					entry := lookupMapping(models, id)
					if entry == nil || entry.Kind != yaml.MappingNode {
						return errors.New("cannot rotate a credential in an aliased model")
					}
					var key yaml.Node
					if err := key.Encode(m.KeyEnv); err != nil {
						return err
					}
					setMapping(entry, "key_env", &key)
				} else {
					var node yaml.Node
					if err := node.Encode(m); err != nil {
						return err
					}
					setMapping(models, id, &node)
				}
			}
		}
		set := func(name string, v any) error {
			var n yaml.Node
			if err := n.Encode(v); err != nil {
				return err
			}
			setMapping(root, name, &n)
			return nil
		}
		if !slices.Equal(next.Decision, base.Decision) {
			if err := set("decision_models", next.Decision); err != nil {
				return err
			}
		}
		if next.DecisionTimeout != base.DecisionTimeout {
			if err := set("decision_timeout_ms", next.DecisionTimeout); err != nil {
				return err
			}
		}
		if next.Confidence != base.Confidence {
			return set("min_confidence", next.Confidence)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	checked, err := decode(encoded)
	if err != nil {
		return nil, nil, err
	}
	next.setSetupVerified(false)
	checked.setSetupVerified(false)
	if !reflect.DeepEqual(&next, checked) {
		return nil, nil, errors.New("updating decision policy would change another YAML setting")
	}
	return checked, encoded, nil
}
