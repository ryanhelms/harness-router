package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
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
	Rules DraftRules          `json:"rules"`
}

type RoutingSnapshot struct {
	SetupVerified   bool              `json:"setup_verified"`
	RoutingMode     string            `json:"routing_mode"`
	DecisionModels  []string          `json:"decision_models"`
	MinConfidence   float64           `json:"min_confidence"`
	DecisionTimeout int               `json:"decision_timeout_ms"`
	Revision        string            `json:"revision"`
	Models          []string          `json:"models"`
	RuleSources     map[string]string `json:"rule_sources,omitempty"`
	ResetIDs        []string          `json:"reset_ids,omitempty"`
	Diagnostics     []RuleDiagnostic  `json:"diagnostics,omitempty"`
	HasOverride     bool              `json:"has_override"`
	RoutingSettings
}

func revision(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func routingSettings(c *Config) RoutingSettings {
	rules := append([]Rule{}, c.Rules...)
	for i := range rules {
		rules[i].Keywords = append([]string{}, rules[i].Keywords...)
		rules[i].workspaceRoot = ""
		rules[i].foldedKeywords = nil
	}
	tiers := make(map[string][]string, len(c.Tiers))
	for name, chain := range c.Tiers {
		tiers[name] = append([]string{}, chain...)
	}
	return RoutingSettings{Tiers: tiers, Rules: rules}
}

func routingSnapshot(raw []byte, c *Config, workspace string, viewer ...string) RoutingSnapshot {
	models := make([]string, 0, len(c.Models))
	for name, model := range c.Models {
		if model.Capability() == TextGeneration {
			models = append(models, name)
		}
	}
	sort.Strings(models)
	ov := c.WorkspaceOverrides[workspace]
	has := ov.hasRuleOverride() || len(ov.Tiers) > 0
	mode := "provider_first"
	if c.TierFirst() {
		mode = "tier_first"
	}
	snap := RoutingSnapshot{SetupVerified: c.SetupVerified(), RoutingMode: mode, DecisionModels: append([]string{}, c.Decision...), MinConfidence: c.Confidence, DecisionTimeout: c.DecisionTimeout, Revision: revision(raw), Models: models, HasOverride: has, RoutingSettings: routingSettings(c.ForWorkspace(workspace))}
	if len(viewer) > 0 {
		scope := "global"
		if workspace != "" {
			scope = "workspace"
		}
		view := scopedRulesView(raw, c, scope, workspace, viewer[0])
		snap.Rules, snap.RuleSources, snap.ResetIDs, snap.Diagnostics = view.Rules, view.RuleSources, view.ResetIDs, view.Diagnostics
	}
	return snap
}

// readPolicy reads the stored policy through the store's backend. A missing
// policy gives an error for which os.IsNotExist holds.
func (s *Store) readPolicy(home string) ([]byte, error) {
	doc, err := s.Backend(home).Read(context.Background(), PolicyKey)
	return doc.Raw, err
}

func (s *Store) Routing(home string) (RoutingSnapshot, error) {
	return s.RoutingFor(home, "")
}

func (s *Store) RoutingFor(home, workspace string, viewer ...string) (RoutingSnapshot, error) {
	if err := checkWorkspace(workspace); err != nil {
		return RoutingSnapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.readPolicy(home)
	if err != nil {
		return RoutingSnapshot{}, err
	}
	c, err := s.decodeEditorConfig(b)
	if err != nil {
		return RoutingSnapshot{}, err
	}
	return routingSnapshot(b, c, workspace, viewer...), nil
}

func (draft RoutingSettings) apply(c *Config) (*Config, error) {
	if draft.Rules == nil || draft.Tiers == nil {
		return nil, fmt.Errorf("%w: provide a rules array and a tiers mapping", ErrInvalidRouting)
	}
	if len(draft.Tiers["default"]) == 0 && (c.TierFirst() || len(c.Tiers["default"]) > 0) {
		return nil, fmt.Errorf("%w: the configured default tier must keep a generation model", ErrInvalidRouting)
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
	if err := next.validateAndPrepare(true); err != nil {
		if errors.Is(err, errWorkspaceOverride) {
			return nil, fmt.Errorf("%w: global changes conflict with existing workspace settings", ErrInvalidRouting)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	return &next, nil
}

// PreviewRouting validates a draft against the currently persisted model
// definitions without publishing it to the ingress or touching the file.
func (s *Store) PreviewRouting(home string, draft RoutingSettings) (*Config, error) {
	return s.PreviewRoutingFor(home, "", draft)
}

func (s *Store) PreviewRoutingFor(home, workspace string, draft RoutingSettings, viewer ...string) (*Config, error) {
	if err := checkWorkspace(workspace); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.readPolicy(home)
	if err != nil {
		return nil, err
	}
	c, err := s.decodeEditorConfig(b)
	if err != nil {
		return nil, err
	}
	base := c.scopedBase(workspace)
	if len(viewer) > 0 {
		draft.Rules, err = replaceVisibleRules(base.Rules, draft.Rules, viewer[0])
		if err != nil {
			return nil, err
		}
	}
	next, err := draft.apply(base)
	if err != nil && len(viewer) > 0 {
		err = visiblePolicyError(c, workspace, viewer[0], err)
	}
	return next, err
}

func (s *Store) SaveRouting(home, expected string, draft RoutingSettings) (RoutingSnapshot, error) {
	return s.SaveRoutingFor(home, "", expected, draft)
}

func (s *Store) SaveRoutingFor(home, workspace, expected string, draft RoutingSettings, viewer ...string) (RoutingSnapshot, error) {
	raw, next, err := s.writeRouting(home, workspace, expected, func(base *Config) (*Config, error) {
		if len(viewer) > 0 && (!base.SetupVerified() || CheckSetup(home, base) != nil) {
			return nil, ErrSetupRequired
		}
		if len(viewer) > 0 {
			rules, err := replaceVisibleRules(base.ForWorkspace(workspace).Rules, draft.Rules, viewer[0])
			if err != nil {
				return nil, err
			}
			draft.Rules = rules
		}
		next, err := updatedRouting(base, workspace, &draft)
		if err != nil && len(viewer) > 0 {
			err = visiblePolicyError(base, workspace, viewer[0], err)
		}
		return next, err
	})
	if err != nil {
		return RoutingSnapshot{}, err
	}
	return routingSnapshot(raw, next, workspace, viewer...), nil
}

func (s *Store) ResetRoutingFor(home, workspace, expected string, viewer ...string) (RoutingSnapshot, error) {
	if workspace == "" {
		return RoutingSnapshot{}, fmt.Errorf("%w: a workspace is required for reset", ErrInvalidRouting)
	}
	raw, next, err := s.writeRouting(home, workspace, expected, func(base *Config) (*Config, error) {
		if len(viewer) > 0 && (!base.SetupVerified() || CheckSetup(home, base) != nil) {
			return nil, ErrSetupRequired
		}
		return updatedRouting(base, workspace, nil)
	})
	if err != nil {
		return RoutingSnapshot{}, err
	}
	return routingSnapshot(raw, next, workspace, viewer...), nil
}

func (s *Store) writeRouting(home, workspace, expected string, update func(*Config) (*Config, error)) ([]byte, *Config, error) {
	if err := checkWorkspace(workspace); err != nil {
		return nil, nil, err
	}
	// Setup can also publish from a standalone CLI process. Share its lock
	// so a rule save cannot replace a policy that just passed verification.
	tx, err := s.Backend(home).Begin(context.Background(), PolicyKey)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	raw := tx.Raw()
	if tx.Fresh() || revision(raw) != expected {
		return nil, nil, ErrRoutingConflict
	}
	base, err := s.decodeEditorConfig(raw)
	if err != nil {
		return nil, nil, err
	}
	next, err := update(base)
	if err != nil {
		return nil, nil, err
	}

	original := routingSettings(base)
	updated := routingSettings(next)
	encoded := raw
	if !reflect.DeepEqual(original, updated) || !reflect.DeepEqual(base.WorkspaceOverrides, next.WorkspaceOverrides) {
		encoded, err = editRoutingYAML(raw, base, next, workspace)
		if err != nil {
			return nil, nil, err
		}
		// An anchor in a tier can also supply an unrelated setting such as
		// decision_models. Decline a change that would edit those settings.
		check, err := s.decodeEditorConfig(encoded)
		if err != nil {
			return nil, nil, err
		}
		if !reflect.DeepEqual(routingSettings(check), updated) {
			return nil, nil, fmt.Errorf("%w: routing changes collide with a YAML alias", ErrInvalidRouting)
		}
		check.Rules = next.Rules                       // disk encoding can normalize empty rule slices
		check.workspaceConfigs = next.workspaceConfigs // these views derive entirely from the validated fields
		if !reflect.DeepEqual(check, next) {
			return nil, nil, fmt.Errorf("%w: a YAML alias also changes other configuration fields", ErrInvalidRouting)
		}
	}
	if bytes.Equal(raw, encoded) {
		err = tx.Check()
	} else {
		err = tx.Commit(context.Background(), encoded)
	}
	if err != nil {
		return nil, nil, err
	}
	s.publish(next, encoded)
	return encoded, next, nil
}

func updatedRouting(base *Config, workspace string, draft *RoutingSettings) (*Config, error) {
	if workspace == "" {
		return draft.apply(base)
	}
	delta := base.WorkspaceOverrides[workspace]
	delta.Rules, delta.RuleOverrides, delta.RuleOrder = nil, nil, nil
	delta.Tiers = nil
	if draft != nil {
		current := base.scopedBase(workspace)
		edited, err := draft.apply(current)
		if err != nil {
			return nil, err
		}
		before, after := routingSettings(current), routingSettings(edited)
		if reflect.DeepEqual(before, after) {
			return base, nil
		}
		delta = workspaceDelta(base.WorkspaceOverrides[workspace], routingSettings(base), before, after)
	} else if _, exists := base.WorkspaceOverrides[workspace]; !exists {
		return base, nil
	}
	return withRoutingOverride(base, workspace, delta)
}

func withRoutingOverride(base *Config, workspace string, delta WorkspaceOverride) (*Config, error) {
	next := *base
	next.WorkspaceOverrides = maps.Clone(base.WorkspaceOverrides)
	if !delta.empty() {
		if next.WorkspaceOverrides == nil {
			next.WorkspaceOverrides = make(map[string]WorkspaceOverride)
		}
		next.WorkspaceOverrides[workspace] = delta
	} else if _, exists := next.WorkspaceOverrides[workspace]; exists {
		delete(next.WorkspaceOverrides, workspace)
		if len(next.WorkspaceOverrides) == 0 {
			next.WorkspaceOverrides = nil
		}
	}
	return &next, next.validateAndPrepare(true)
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
func editRoutingYAML(raw []byte, before, after *Config, workspace string) ([]byte, error) {
	return editConfigDocument(raw, func(root *yaml.Node) error {
		if workspace == "" {
			return patchSettingsYAML(root, routingSettings(before), routingSettings(after))
		}
		return patchWorkspaceYAML(root, workspace, before.WorkspaceOverrides, after.WorkspaceOverrides)
	})
}

func editConfigDocument(raw []byte, edit func(*yaml.Node) error) ([]byte, error) {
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
	if err := edit(root); err != nil {
		return nil, err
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

func deleteMapping(parent *yaml.Node, key string) {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			parent.Content = slices.Delete(parent.Content, i, i+2)
			return
		}
	}
}

func setMapping(parent *yaml.Node, key string, value *yaml.Node) {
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

func patchWorkspaceYAML(root *yaml.Node, workspace string, before, after map[string]WorkspaceOverride) error {
	scopes := lookupMapping(root, "workspace_overrides")
	delta, exists := after[workspace]
	if len(after) == 0 {
		deleteMapping(root, "workspace_overrides")
		return nil
	}
	if scopes == nil || scopes.Kind != yaml.MappingNode {
		var mapping yaml.Node
		if err := mapping.Encode(after); err != nil {
			return err
		}
		setMapping(root, "workspace_overrides", &mapping)
		return nil
	}
	if !exists {
		deleteMapping(scopes, workspace)
		return nil
	}
	entry := lookupMapping(scopes, workspace)
	if entry == nil || entry.Kind != yaml.MappingNode {
		var node yaml.Node
		if err := node.Encode(delta); err != nil {
			return err
		}
		setMapping(scopes, workspace, &node)
		return nil
	}
	if err := patchSettingsYAML(entry, before[workspace].settings(), delta.settings()); err != nil {
		return err
	}
	return patchDeltaFields(entry, before[workspace], delta)
}

func patchSettingsYAML(root *yaml.Node, before, after RoutingSettings) error {
	if !reflect.DeepEqual(before.Tiers, after.Tiers) {
		tiers := lookupMapping(root, "tiers")
		if after.Tiers == nil {
			deleteMapping(root, "tiers")
		} else if tiers == nil || tiers.Kind != yaml.MappingNode {
			var fresh yaml.Node
			if err := fresh.Encode(after.Tiers); err != nil {
				return err
			}
			setMapping(root, "tiers", &fresh)
		} else {
			for name := range before.Tiers {
				if _, exists := after.Tiers[name]; !exists {
					deleteMapping(tiers, name)
				}
			}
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
					return err
				}
				setMapping(tiers, name, &node)
			}
		}
	}
	if before.Rules != nil && after.Rules == nil {
		deleteMapping(root, "rules")
	} else if !reflect.DeepEqual(before.Rules, after.Rules) {
		var rules yaml.Node
		if err := rules.Encode(after.Rules); err != nil {
			return err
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
		setMapping(root, "rules", &rules)
	}
	return nil
}

// Patch only fields whose values changed, preserving comments and anchors on
// unrelated entries when rules, work types and order share a workspace.
func patchDeltaFields(node *yaml.Node, before, after WorkspaceOverride) error {
	for _, field := range []struct {
		name     string
		old, new any
		empty    bool
	}{
		{"rule_overrides", before.RuleOverrides, after.RuleOverrides, len(after.RuleOverrides) == 0},
		{"rule_order", before.RuleOrder, after.RuleOrder, len(after.RuleOrder) == 0},
		{"work_types", before.WorkTypes, after.WorkTypes, len(after.WorkTypes) == 0},
		{"work_type_order", before.WorkTypeOrder, after.WorkTypeOrder, len(after.WorkTypeOrder) == 0},
	} {
		if reflect.DeepEqual(field.old, field.new) {
			continue
		}
		if field.empty {
			deleteMapping(node, field.name)
			continue
		}
		var value yaml.Node
		if err := value.Encode(field.new); err != nil {
			return err
		}
		setMapping(node, field.name, &value)
	}
	return nil
}
