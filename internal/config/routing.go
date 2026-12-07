package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"
)

var (
	ErrRoutingConflict = errors.New("configuration changed on disk; reload before saving")
	ErrInvalidRouting  = errors.New("invalid routing settings")
)

// RoutingSettings is the complete editable surface. Model endpoints, key
// references, decision prompts and private roots never enter the response.
type RoutingSettings struct {
	Tiers map[string][]string `json:"tiers"`
	Rules []Rule              `json:"rules"`
}

type RoutingSnapshot struct {
	Revision string   `json:"revision"`
	Models   []string `json:"models"`
	RoutingSettings
}

func revision(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func routingSnapshot(raw []byte, c *Config) RoutingSnapshot {
	models := make([]string, 0, len(c.Models))
	for name := range c.Models {
		models = append(models, name)
	}
	sort.Strings(models)
	rules := append([]Rule{}, c.Rules...)
	for i := range rules {
		rules[i].Keywords = append([]string{}, rules[i].Keywords...)
	}
	tiers := make(map[string][]string, len(c.Tiers))
	for name, chain := range c.Tiers {
		tiers[name] = append([]string{}, chain...)
	}
	return RoutingSnapshot{Revision: revision(raw), Models: models, RoutingSettings: RoutingSettings{Tiers: tiers, Rules: rules}}
}

func (s *Store) Routing(home string) (RoutingSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		return RoutingSnapshot{}, err
	}
	c, err := decodeConfig(b)
	if err != nil {
		return RoutingSnapshot{}, err
	}
	return routingSnapshot(b, c), nil
}

func (draft RoutingSettings) apply(c *Config) (*Config, error) {
	if draft.Rules == nil || len(draft.Tiers["default"]) == 0 {
		return nil, fmt.Errorf("%w: provide a rules array and a nonempty default tier", ErrInvalidRouting)
	}
	if len(c.Tiers["private"]) > 0 && len(draft.Tiers["private"]) == 0 {
		return nil, fmt.Errorf("%w: the configured private tier must keep a local model", ErrInvalidRouting)
	}
	for name := range c.Tiers {
		if _, ok := draft.Tiers[name]; !ok {
			return nil, fmt.Errorf("%w: missing tier %q", ErrInvalidRouting, name)
		}
	}
	next := *c
	next.Tiers = make(map[string][]string, len(draft.Tiers))
	for name, chain := range draft.Tiers {
		// Older YAML configs may omit the private tier. Permit filling it in.
		if chain == nil {
			return nil, fmt.Errorf("%w: tier %q requires a model array", ErrInvalidRouting, name)
		}
		if _, ok := c.Tiers[name]; !ok && name != "private" {
			return nil, fmt.Errorf("%w: unknown tier %q", ErrInvalidRouting, name)
		}
		if c.Tiers[name] == nil && len(chain) == 0 {
			next.Tiers[name] = nil
		} else {
			next.Tiers[name] = slices.Clone(chain)
		}
	}
	next.Rules = append([]Rule{}, draft.Rules...)
	for i := range next.Rules {
		next.Rules[i].Keywords = append([]string{}, draft.Rules[i].Keywords...)
	}
	if err := next.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	next.PrepareRules()
	return &next, nil
}

// PreviewRouting validates a draft against the currently persisted model
// definitions without publishing it to the ingress or touching the file.
func (s *Store) PreviewRouting(home string, draft RoutingSettings) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		return nil, err
	}
	c, err := decodeConfig(b)
	if err != nil {
		return nil, err
	}
	return draft.apply(c)
}

func (s *Store) SaveRouting(home, expected string, draft RoutingSettings) (RoutingSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(home, "config.yaml")
	target, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return RoutingSnapshot{}, ErrRoutingConflict
	}
	if err != nil {
		return RoutingSnapshot{}, err
	}
	raw, err := os.ReadFile(target)
	if os.IsNotExist(err) {
		return RoutingSnapshot{}, ErrRoutingConflict
	}
	if err != nil {
		return RoutingSnapshot{}, err
	}
	if revision(raw) != expected {
		return RoutingSnapshot{}, ErrRoutingConflict
	}
	base, err := decodeConfig(raw)
	if err != nil {
		return RoutingSnapshot{}, err
	}
	next, err := draft.apply(base)
	if err != nil {
		return RoutingSnapshot{}, err
	}

	original := routingSnapshot(raw, base).RoutingSettings
	updated := routingSnapshot(raw, next).RoutingSettings
	encoded := raw
	if !reflect.DeepEqual(original, updated) {
		encoded, err = editRoutingYAML(raw, original, updated)
		if err != nil {
			return RoutingSnapshot{}, err
		}
		// An anchor in a tier can also supply an unrelated setting such as
		// decision_models. Decline a change that would edit those settings.
		check, err := decodeConfig(encoded)
		if err != nil {
			return RoutingSnapshot{}, err
		}
		if !reflect.DeepEqual(routingSnapshot(encoded, check).RoutingSettings, updated) {
			return RoutingSnapshot{}, fmt.Errorf("%w: routing changes collide with a YAML alias", ErrInvalidRouting)
		}
		check.Rules = next.Rules // disk encoding can normalize empty rule slices
		if !reflect.DeepEqual(check, next) {
			return RoutingSnapshot{}, fmt.Errorf("%w: a YAML alias also changes other configuration fields", ErrInvalidRouting)
		}
	}
	checkRevision := func() error {
		currentTarget, err := filepath.EvalSymlinks(path)
		if os.IsNotExist(err) || (err == nil && currentTarget != target) {
			return ErrRoutingConflict
		}
		if err != nil {
			return err
		}
		current, err := os.ReadFile(currentTarget)
		if os.IsNotExist(err) {
			return ErrRoutingConflict
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(current, raw) {
			return ErrRoutingConflict
		}
		return nil
	}
	if bytes.Equal(raw, encoded) {
		err = checkRevision()
	} else {
		err = atomicChecked(target, encoded, 0600, checkRevision)
	}
	if err != nil {
		return RoutingSnapshot{}, err
	}
	s.Store(next)
	return routingSnapshot(encoded, next), nil
}

func lookupMapping(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// Keep YAML nodes for every untouched setting, including their comments,
// quoting and anchors. Retain unchanged chains and rules when their neighbors
// are edited or reordered.
func editRoutingYAML(raw []byte, before, after RoutingSettings) ([]byte, error) {
	d := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	// Reload, like other callers of the YAML config, consumes one document.
	// Keep any subsequent documents available to their original consumers.
	var extra yaml.Node
	nextErr := d.Decode(&extra)
	if nextErr != nil && nextErr != io.EOF {
		return nil, errors.New("invalid trailing YAML document")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("configuration must be a YAML mapping")
	}
	root := doc.Content[0]
	set := func(parent *yaml.Node, key string, value *yaml.Node) {
		if old := lookupMapping(parent, key); old != nil {
			value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
			value.Anchor = old.Anchor
			if old.Kind == value.Kind {
				value.Style = old.Style
			}
			*old = *value
			return
		}
		parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, value)
	}
	if !reflect.DeepEqual(before.Tiers, after.Tiers) {
		tiers := lookupMapping(root, "tiers")
		if tiers == nil || tiers.Kind != yaml.MappingNode {
			var fresh yaml.Node
			if err := fresh.Encode(after.Tiers); err != nil {
				return nil, err
			}
			set(root, "tiers", &fresh)
		} else {
			names := make([]string, 0, len(after.Tiers))
			for name := range after.Tiers {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				chain := after.Tiers[name]
				if prior, ok := before.Tiers[name]; ok && slices.Equal(prior, chain) {
					continue
				}
				var node yaml.Node
				if err := node.Encode(chain); err != nil {
					return nil, err
				}
				set(tiers, name, &node)
			}
		}
	}
	if !reflect.DeepEqual(before.Rules, after.Rules) {
		var rules yaml.Node
		if err := rules.Encode(after.Rules); err != nil {
			return nil, err
		}
		existing := lookupMapping(root, "rules")
		if existing != nil && existing.Kind == yaml.SequenceNode && len(existing.Content) == len(before.Rules) {
			byName := make(map[string]int, len(before.Rules))
			for i, rule := range before.Rules {
				byName[rule.Name] = i
			}
			for i, rule := range after.Rules {
				if old, ok := byName[rule.Name]; ok && reflect.DeepEqual(before.Rules[old], rule) {
					rules.Content[i] = existing.Content[old]
				}
			}
		}
		set(root, "rules", &rules)
	}
	var output bytes.Buffer
	enc := yaml.NewEncoder(&output)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if nextErr == nil {
		lines := bytes.SplitAfterN(raw, []byte{'\n'}, extra.Line)
		if len(lines) != extra.Line {
			return nil, errors.New("could not preserve trailing YAML document")
		}
		output.Write(lines[len(lines)-1])
	}
	return output.Bytes(), nil
}
