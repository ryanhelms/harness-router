package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// Legacy rules acquire a stable ID from their original, unique name. Editors
// return it on renames. Old YAML can retain its comments and original spelling.
func ruleID(r Rule) string {
	if r.ID != "" {
		return r.ID
	}
	sum := sha256.Sum256([]byte(foldLiteral(r.Name)))
	return "rule-" + hex.EncodeToString(sum[:12])
}
func ruleIDs(rules []Rule) []string {
	ids := make([]string, len(rules))
	for i, r := range rules {
		ids[i] = ruleID(r)
	}
	return ids
}
func ruleIndex(rules []Rule) map[string]Rule {
	out := make(map[string]Rule, len(rules))
	for _, r := range rules {
		out[ruleID(r)] = r
	}
	return out
}
func sameRule(a, b Rule) bool {
	a.ID = ruleID(a)
	b.ID = ruleID(b)
	return a.ID == b.ID && a.Name == b.Name && a.Enabled == b.Enabled && a.Workspace == b.Workspace && a.Harness == b.Harness && a.Target == b.Target && slices.Equal(a.Keywords, b.Keywords)
}
func (o WorkspaceOverride) hasRuleOverride() bool {
	return o.Rules != nil || len(o.RuleOverrides) > 0 || len(o.RuleOrder) > 0
}

type RuleMove struct {
	ID     string `yaml:"id"`
	Before string `yaml:"before,omitempty"`
}

func (o WorkspaceOverride) moved(id string) bool {
	return slices.ContainsFunc(o.RuleOrder, func(m RuleMove) bool { return m.ID == id })
}

// Keep a longest common subsequence inherited. Only rules actually moved
// need an anchor; later global insertions and reorders continue to propagate.
func ruleMoves(base, goal []string) []RuleMove {
	n := len(base)
	if n != len(goal) || slices.Equal(base, goal) {
		return nil
	}
	weights := make([][]int, n+1)
	for i := range weights {
		weights[i] = make([]int, n+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if base[i] == goal[j] {
				weights[i][j] = 1 + weights[i+1][j+1]
			} else {
				weights[i][j] = max(weights[i+1][j], weights[i][j+1])
			}
		}
	}
	keep := map[string]bool{}
	for i, j := 0, 0; i < n && j < n; {
		if base[i] == goal[j] {
			keep[base[i]] = true
			i++
			j++
		} else if weights[i][j+1] >= weights[i+1][j] {
			j++
		} else {
			i++
		}
	}
	var moves []RuleMove
	for i := n - 1; i >= 0; i-- {
		if !keep[goal[i]] {
			move := RuleMove{ID: goal[i]}
			if i+1 < n {
				move.Before = goal[i+1]
			}
			moves = append(moves, move)
		}
	}
	return moves
}

func mergeWorkspaceRules(global []Rule, ov WorkspaceOverride) ([]Rule, error) {
	if ov.Rules != nil {
		if len(ov.RuleOverrides) != 0 || len(ov.RuleOrder) != 0 {
			return nil, errors.New("full rules cannot be combined with per-rule overrides")
		}
		return *ov.Rules, nil
	}
	if len(ov.RuleOverrides) > maxRules*2 || len(ov.RuleOrder) > maxRules {
		return nil, errors.New("too many rule overrides")
	}
	idx := ruleIndex(global)
	extras := []string{}
	for id, r := range ov.RuleOverrides {
		if !workTypeID.MatchString(id) || r != nil && ruleID(*r) != id {
			return nil, errors.New("invalid workspace rule ID")
		}
		if r == nil {
			delete(idx, id)
			continue
		}
		if _, exists := idx[id]; !exists {
			extras = append(extras, id)
		}
		idx[id] = *r
	}
	sort.Strings(extras)
	order := append(ruleIDs(global), extras...)
	out := make([]Rule, 0, len(idx))
	for _, id := range order {
		if r, ok := idx[id]; ok {
			out = append(out, r)
			delete(idx, id)
		}
	}
	seen := map[string]bool{}
	for _, m := range ov.RuleOrder {
		if !workTypeID.MatchString(m.ID) || seen[m.ID] || m.ID == m.Before || m.Before != "" && !workTypeID.MatchString(m.Before) {
			return nil, errors.New("invalid workspace rule order")
		}
		seen[m.ID] = true
		from := slices.IndexFunc(out, func(r Rule) bool { return ruleID(r) == m.ID })
		if from < 0 {
			continue
		}
		to := len(out)
		if m.Before != "" {
			to = slices.IndexFunc(out, func(r Rule) bool { return ruleID(r) == m.Before })
			if to < 0 {
				continue
			}
		}
		r := out[from]
		out = slices.Delete(out, from, from+1)
		if from < to {
			to--
		}
		out = slices.Insert(out, to, r)
	}
	return out, nil
}
func deltaRules(ov WorkspaceOverride, base, before, after []Rule) WorkspaceOverride {
	if ov.Rules != nil {
		// Explicit pre-upgrade full-list overrides stay pinned until reset.
		ov.Rules = &after
		if reflect.DeepEqual(base, after) {
			ov.Rules = nil
		}
		return ov
	}
	global, previous, goal := ruleIndex(base), ruleIndex(before), ruleIndex(after)
	overrides := maps.Clone(ov.RuleOverrides)
	if overrides == nil {
		overrides = map[string]*Rule{}
	}
	for id := range previous {
		if _, keep := goal[id]; keep {
			continue
		}
		if _, inherited := global[id]; inherited {
			overrides[id] = nil
		} else {
			delete(overrides, id)
		}
	}
	for id, r := range goal {
		if prior, ok := previous[id]; ok && sameRule(prior, r) {
			continue
		}
		if g, exists := global[id]; exists && sameRule(g, r) {
			delete(overrides, id)
			continue
		}
		r.ID = id
		overrides[id] = &r
	}
	ov.RuleOverrides = overrides
	if len(overrides) == 0 {
		ov.RuleOverrides = nil
	}
	prior, _ := mergeWorkspaceRules(base, ov)
	if !slices.Equal(ruleIDs(prior), ruleIDs(after)) {
		ov.RuleOrder = nil
		natural, _ := mergeWorkspaceRules(base, ov)
		ov.RuleOrder = ruleMoves(ruleIDs(natural), ruleIDs(after))
	}

	return ov
}

type RuleDiagnostic struct {
	Severity    string `json:"severity"`
	Code        string `json:"code"`
	Rule        string `json:"rule"`
	EarlierRule string `json:"earlier_rule"`
}

// RulesShadowed reports only provable first-match overlaps. Hidden workspace
// selectors are excluded before diagnostics, so neither name is disclosed.
func RulesShadowed(rules []Rule) []RuleDiagnostic {
	var ds []RuleDiagnostic
	folded := make([][]string, len(rules))
	for i, r := range rules {
		for _, p := range r.Keywords {
			folded[i] = append(folded[i], foldLiteral(p))
		}
	}
	for j, r := range rules {
		if !r.Enabled {
			continue
		}
		for i, a := range rules[:j] {
			if !a.Enabled || a.Harness != "" && a.Harness != r.Harness || a.Workspace != "" && (r.Workspace == "" || !Within(a.Workspace, r.Workspace)) {
				continue
			}
			covers := len(a.Keywords) == 0
			if !covers && len(r.Keywords) > 0 {
				covers = true
				for _, phrase := range folded[j] {
					if !slices.ContainsFunc(folded[i], func(p string) bool { return strings.Contains(phrase, p) }) {
						covers = false
						break
					}
				}
			}
			if covers {
				ds = append(ds, RuleDiagnostic{Severity: "warning", Code: "shadowed_rule", Rule: r.Name, EarlierRule: a.Name})
				break
			}
		}
	}
	return ds
}
func resetRule(ov WorkspaceOverride, global []Rule, cwd, id string) (WorkspaceOverride, error) {
	if !workTypeID.MatchString(id) {
		return ov, fmt.Errorf("%w: invalid rule ID", ErrInvalidRouting)
	}
	if ov.Rules != nil {
		return ov, fmt.Errorf("%w: reset this legacy full-list override before resetting individual rules", ErrInvalidRouting)
	}
	known := false
	if g, ok := ruleIndex(global)[id]; ok {
		known = visibleRule(g, cwd)
	}
	if v, ok := ov.RuleOverrides[id]; ok && v != nil {
		known = visibleRule(*v, cwd)
	}
	if !known {
		return ov, fmt.Errorf("%w: unknown visible rule ID", ErrInvalidRouting)
	}
	ov.RuleOverrides = maps.Clone(ov.RuleOverrides)
	delete(ov.RuleOverrides, id)
	if len(ov.RuleOverrides) == 0 {
		ov.RuleOverrides = nil
	}
	ov.RuleOrder = slices.DeleteFunc(slices.Clone(ov.RuleOrder), func(m RuleMove) bool { return m.ID == id })
	if len(ov.RuleOrder) == 0 {
		ov.RuleOrder = nil
	}

	return ov, nil
}
