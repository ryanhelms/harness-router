package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

var errWorkspaceOverride = errors.New("invalid workspace override")

// A missing rules field inherits the baseline. An explicit empty sequence
// disables all baseline rules for this workspace.
type WorkspaceOverride struct {
	WorkTypes     map[string]*WorkType `yaml:"work_types,omitempty"`
	WorkTypeOrder []string             `yaml:"work_type_order,omitempty"`
	Tiers         map[string][]string  `yaml:"tiers,omitempty"`
	RuleOverrides map[string]*Rule     `yaml:"rule_overrides,omitempty"`
	RuleOrder     []RuleMove           `yaml:"rule_order,omitempty"`
	Rules         *[]Rule              `yaml:"rules,omitempty"`
}

func (w WorkspaceOverride) empty() bool {
	return !w.hasRuleOverride() && len(w.Tiers) == 0 && len(w.WorkTypes) == 0 && len(w.WorkTypeOrder) == 0
}

func (w WorkspaceOverride) settings() RoutingSettings {
	s := RoutingSettings{Tiers: w.Tiers}
	if w.Rules != nil {
		s.Rules = *w.Rules
	}
	return s
}

func checkWorkspace(workspace string) error {
	if workspace != "" && (!filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || strings.IndexByte(workspace, 0) >= 0) {
		return fmt.Errorf("%w: workspace must be a canonical absolute directory", ErrInvalidRouting)
	}
	return nil
}

// ForWorkspace accepts the already trusted, canonical cwd. It never looks in
// the workspace or its ancestors. Configs are immutable after publication.
func (c *Config) ForWorkspace(canonicalCwd string) *Config {
	if v := c.workspaceConfigs[canonicalCwd]; v != nil {
		return v
	}
	return c
}

// scopedBase removes other workspaces before applying a workspace-only draft.
// Validation then considers exactly the configuration this workspace will use.
func (c *Config) scopedBase(workspace string) *Config {
	if workspace == "" {
		return c
	}
	view := *c.ForWorkspace(workspace)
	view.WorkspaceOverrides = nil
	view.workspaceConfigs = nil
	return &view
}

func (c *Config) validateAndPrepare(prepare bool) error {
	if err := c.validateBaseline(); err != nil {
		return err
	}
	if prepare {
		c.PrepareRules()
		c.workspaceConfigs = nil
		if len(c.WorkspaceOverrides) > 0 {
			c.workspaceConfigs = make(map[string]*Config, len(c.WorkspaceOverrides))
		}
	}
	for workspace, override := range c.WorkspaceOverrides {
		if workspace == "" || checkWorkspace(workspace) != nil {
			return fmt.Errorf("%w: keys must be canonical absolute directories", errWorkspaceOverride)
		}
		view := *c
		view.WorkspaceOverrides = nil
		view.workspaceConfigs = nil
		if len(override.Tiers) > 0 {
			view.Tiers = maps.Clone(c.Tiers)
		}
		for name, chain := range override.Tiers {
			if _, exists := c.Tiers[name]; !exists && name != "private" {
				return fmt.Errorf("%w: unknown tier %q", errWorkspaceOverride, name)
			}
			if chain == nil || (name == "private" && len(c.Tiers[name]) > 0 && len(chain) == 0) {
				return fmt.Errorf("%w: invalid tier %q", errWorkspaceOverride, name)
			}
			view.Tiers[name] = chain
		}
		if len(override.WorkTypes) != 0 || len(override.WorkTypeOrder) != 0 {
			var err error
			view.WorkTypes, err = mergeWorkTypes(c.WorkTypes, override)
			if err != nil {
				return fmt.Errorf("%w: %v", errWorkspaceOverride, err)
			}
		}
		if override.hasRuleOverride() {
			var err error
			view.Rules, err = mergeWorkspaceRules(c.Rules, override)
			if err != nil {
				return fmt.Errorf("%w: %v", errWorkspaceOverride, err)
			}
		}
		if err := view.validateBaseline(); err != nil {
			return fmt.Errorf("%w: %v", errWorkspaceOverride, err)
		}
		if prepare {
			if override.hasRuleOverride() {
				view.PrepareRules()
			}
			c.workspaceConfigs[workspace] = &view
		}
	}
	return nil
}

// Keep existing pins for untouched fields, even if a later global edit has
// happened to make the inherited and pinned values equal. Explicitly changing
// a field to its baseline restores inheritance for that field.
func workspaceDelta(prior WorkspaceOverride, base, before, after RoutingSettings) WorkspaceOverride {
	delta := prior
	delta.Tiers = maps.Clone(prior.Tiers)
	for name, chain := range after.Tiers {
		if old, ok := before.Tiers[name]; ok && slices.Equal(chain, old) {
			continue
		}
		if inherited, ok := base.Tiers[name]; ok && slices.Equal(chain, inherited) {
			delete(delta.Tiers, name)
		} else {
			if delta.Tiers == nil {
				delta.Tiers = make(map[string][]string)
			}
			delta.Tiers[name] = chain
		}
	}
	if !reflect.DeepEqual(before.Rules, after.Rules) {
		delta = deltaRules(delta, base.Rules, before.Rules, after.Rules)
	}
	if len(delta.Tiers) == 0 {
		delta.Tiers = nil
	}
	return delta
}
