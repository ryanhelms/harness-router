package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// RulesView contains only selectors visible to the invoking workspace. The
// current directory is represented by ".". No endpoints or other paths are exposed.
type RulesView struct {
	Scope       string            `json:"scope"`
	Revision    string            `json:"revision"`
	HasOverride bool              `json:"has_override"`
	RuleSources map[string]string `json:"rule_sources,omitempty"`
	ResetIDs    []string          `json:"reset_ids,omitempty"`
	Diagnostics []RuleDiagnostic  `json:"diagnostics,omitempty"`
	Rules       []Rule            `json:"rules"`
	Targets     []string          `json:"targets"`
}

func ruleScope(scope, cwd string) (string, error) {
	if cwd == "" || checkWorkspace(cwd) != nil {
		return "", fmt.Errorf("%w: a canonical current directory is required", ErrInvalidRouting)
	}
	switch scope {
	case "global":
		return "", nil
	case "workspace":
		return cwd, nil
	default:
		return "", fmt.Errorf("%w: scope must be global or workspace", ErrInvalidRouting)
	}
}

func visibleRule(rule Rule, cwd string) bool {
	return rule.Workspace == "" || CanonicalRuleWorkspace(rule.Workspace) == cwd
}

func scopedRulesView(raw []byte, c *Config, scope, key, cwd string) RulesView {
	view := RulesView{Scope: scope, Revision: revision(raw), HasOverride: c.WorkspaceOverrides[key].hasRuleOverride(), Rules: []Rule{}, Targets: []string{}}
	effective := c.ForWorkspace(key)
	ov := c.WorkspaceOverrides[key]
	view.RuleSources = map[string]string{}
	resetIDs := map[string]bool{}
	if key != "" && ov.Rules == nil {
		for _, r := range c.Rules {
			id := ruleID(r)
			if _, edited := ov.RuleOverrides[id]; visibleRule(r, cwd) && (edited || ov.moved(id)) {
				resetIDs[id] = true
			}
		}
	}
	for _, rule := range effective.Rules {
		if !visibleRule(rule, cwd) {
			continue
		}
		rule.ID = ruleID(rule)
		view.RuleSources[rule.ID] = "global"
		if key != "" {
			_, changed := ov.RuleOverrides[rule.ID]
			if ov.Rules != nil || changed || ov.moved(rule.ID) {
				view.RuleSources[rule.ID] = "workspace"
			}
			if ov.Rules == nil && changed {
				resetIDs[rule.ID] = true
			}
		}
		if rule.Workspace != "" {
			rule.Workspace = "."
		}
		rule.Keywords = append([]string{}, rule.Keywords...)
		rule.foldedKeywords = nil
		rule.workspaceRoot = ""
		view.Rules = append(view.Rules, rule)
	}
	for id := range resetIDs {
		view.ResetIDs = append(view.ResetIDs, id)
	}
	sort.Strings(view.ResetIDs)
	view.Diagnostics = RulesShadowed(view.Rules)
	for id, model := range effective.Models {
		if model.Capability() == TextGeneration {
			view.Targets = append(view.Targets, id)
		}
	}
	for id, chain := range effective.Tiers {
		if len(chain) != 0 {
			view.Targets = append(view.Targets, id)
		}
	}
	for _, work := range effective.WorkTypes {
		if !effective.TierFirst() || work.Capability == TextGeneration {
			view.Targets = append(view.Targets, work.ID)
		}
	}
	sort.Strings(view.Targets)
	view.Targets = slices.Compact(view.Targets)
	return view
}

func (s *Store) RulesView(home, scope, cwd string) (RulesView, error) {
	key, err := ruleScope(scope, cwd)
	if err != nil {
		return RulesView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if os.IsNotExist(err) {
		return RulesView{Scope: scope, Revision: UnconfiguredRevision, Rules: []Rule{}, Targets: []string{}}, nil
	}
	if err != nil {
		return RulesView{}, errors.New("could not read the router configuration")
	}
	c, err := s.decodeEditorConfig(raw)
	if err != nil {
		return RulesView{}, err
	}
	return scopedRulesView(raw, c, scope, key, cwd), nil
}

// Keep foreign rules in order and anchored to surviving visible neighbors.
// Removing a visible rule must not move a general fallback ahead of a hidden
// workspace rule. Renames and explicit reorders may change visible priorities.
func replaceVisibleRules(current, proposed []Rule, cwd string) ([]Rule, error) {
	if proposed == nil || len(proposed) > maxRules {
		return nil, fmt.Errorf("%w: provide a rules array of at most %d entries", ErrInvalidRouting, maxRules)
	}
	visible := slices.Clone(proposed)
	oldIDs := ruleIndex(current)
	names := map[string]Rule{}
	for _, r := range current {
		if visibleRule(r, cwd) {
			names[foldLiteral(r.Name)] = r
		}
	}
	for i, r := range visible {
		if old, ok := names[foldLiteral(r.Name)]; ok && r.ID == "" {
			r.ID = old.ID
			visible[i].ID = old.ID
		}
		if old, exists := oldIDs[ruleID(r)]; exists {
			if !visibleRule(old, cwd) {
				return nil, fmt.Errorf("%w: rule identity is unavailable", ErrInvalidRouting)
			}
			// Preserve the original YAML when an older rule was assigned its
			// deterministic ID only for display.
			if old.ID == "" && ruleID(Rule{Name: r.Name}) == ruleID(old) {
				visible[i].ID = ""
			}
		}
	}
	for i, rule := range visible {
		switch rule.Workspace {
		case "":
		case ".", "$cwd", cwd:
			visible[i].Workspace = cwd
		default:
			return nil, fmt.Errorf("%w: workspace selector must refer to the current directory", ErrInvalidRouting)
		}
	}
	positions := make(map[string]int, len(visible))
	for i, r := range visible {
		positions[ruleID(r)] = i
	}
	// For each hidden rule, prefer the closest surviving visible successor.
	boundaries := make([]int, len(current))
	next := -1
	for i := len(current) - 1; i >= 0; i-- {
		r := current[i]
		boundaries[i] = next
		if pos, ok := positions[ruleID(r)]; ok && visibleRule(r, cwd) {
			next = pos
			if visible[pos].Workspace == cwd && r.Workspace != "" {
				visible[pos].Workspace = r.Workspace // preserve legacy selector spelling on round trip
			}
		}
	}
	groups := make([][]Rule, len(visible)+1)
	prev, lastBoundary := -1, 0
	for i, old := range current {
		if visibleRule(old, cwd) {
			if pos, ok := positions[ruleID(old)]; ok {
				prev = pos
			}
			continue
		}
		at := boundaries[i]
		if at < 0 {
			at = prev + 1
		}
		lastBoundary = max(at, lastBoundary)
		groups[lastBoundary] = append(groups[lastBoundary], old)
	}
	full := make([]Rule, 0, len(current)+len(visible))
	for i, r := range visible {
		full = append(full, groups[i]...)
		full = append(full, r)
	}
	return append(full, groups[len(visible)]...), nil
}

// Validate through updatedRouting for both dry runs and commits. A reset on a
// workspace restores rule inheritance but preserves its other override fields.
func editScopedRules(c *Config, home, key, cwd string, rules []Rule, reset bool) (*Config, error) {
	if !c.SetupVerified() || CheckSetup(home, c) != nil {
		return nil, ErrSetupRequired
	}
	if reset && key != "" {
		delta := c.WorkspaceOverrides[key]
		delta.Rules, delta.RuleOverrides, delta.RuleOrder = nil, nil, nil
		return withRoutingOverride(c, key, delta)
	}
	if reset {
		rules = []Rule{}
	}
	draft := routingSettings(c.ForWorkspace(key))
	merged, err := replaceVisibleRules(draft.Rules, rules, cwd)
	if err != nil {
		return nil, err
	}
	draft.Rules = merged
	next, err := updatedRouting(c, key, &draft)
	return next, visiblePolicyError(c, key, cwd, err)
}

func (s *Store) PreviewRuleEdits(home, scope, cwd, expected string, rules []Rule) (RulesView, *Config, error) {
	key, err := ruleScope(scope, cwd)
	if err != nil {
		return RulesView{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if os.IsNotExist(err) {
		return RulesView{}, nil, ErrSetupRequired
	}
	if err != nil {
		return RulesView{}, nil, errors.New("could not read the router configuration")
	}
	if revision(raw) != expected {
		return RulesView{}, nil, ErrRoutingConflict
	}
	c, err := s.decodeEditorConfig(raw)
	if err != nil {
		return RulesView{}, nil, err
	}
	next, err := editScopedRules(c, home, key, cwd, rules, false)
	if err != nil {
		return RulesView{}, nil, err
	}
	return scopedRulesView(raw, next, scope, key, cwd), next.ForWorkspace(key), nil
}

func (s *Store) SaveRuleEdits(home, scope, cwd, expected string, rules []Rule, reset bool) (RulesView, error) {
	key, err := ruleScope(scope, cwd)
	if err != nil {
		return RulesView{}, err
	}
	raw, next, err := s.writeRouting(home, key, expected, func(base *Config) (*Config, error) {
		return editScopedRules(base, home, key, cwd, rules, reset)
	})
	if err != nil {
		return RulesView{}, err
	}
	return scopedRulesView(raw, next, scope, key, cwd), nil
}

func (s *Store) ResetRuleEdit(home, scope, cwd, expected, id string) (RulesView, error) {
	raw, c, key, err := s.resetRule(home, scope, cwd, expected, id)
	if err != nil {
		return RulesView{}, err
	}
	return scopedRulesView(raw, c, scope, key, cwd), nil
}
func (s *Store) ResetRoutingRule(home, scope, cwd, expected, id string) (RoutingSnapshot, error) {
	raw, c, key, err := s.resetRule(home, scope, cwd, expected, id)
	if err != nil {
		return RoutingSnapshot{}, err
	}
	return routingSnapshot(raw, c, key, cwd), nil
}
func (s *Store) resetRule(home, scope, cwd, expected, id string) ([]byte, *Config, string, error) {
	key, err := ruleScope(scope, cwd)
	if err != nil || key == "" {
		return nil, nil, "", fmt.Errorf("%w: per-rule reset requires workspace scope", ErrInvalidRouting)
	}
	raw, c, err := s.writeRouting(home, key, expected, func(base *Config) (*Config, error) {
		if !base.SetupVerified() || CheckSetup(home, base) != nil {
			return nil, ErrSetupRequired
		}
		delta, err := resetRule(base.WorkspaceOverrides[key], base.Rules, cwd, id)
		if err != nil {
			return nil, err
		}
		return withRoutingOverride(base, key, delta)
	})
	return raw, c, key, err
}

func visiblePolicyError(c *Config, key, cwd string, err error) error {
	if err == nil || !errors.Is(err, ErrInvalidRouting) {
		return err
	}
	message := err.Error()
	for _, r := range c.ForWorkspace(key).Rules {
		if !visibleRule(r, cwd) && (strings.Contains(message, fmt.Sprintf("%q", r.Name)) || strings.Contains(message, r.Workspace)) {
			return fmt.Errorf("%w: a change conflicts with a rule outside this view", ErrInvalidRouting)
		}
	}
	return err
}
