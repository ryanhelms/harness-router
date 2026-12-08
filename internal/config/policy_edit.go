package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"

	"gopkg.in/yaml.v3"
)

// PolicyDraft groups dependent edits into one optimistic transaction.
// nil slices preserve the setting; explicit empty slices clear it.
type PolicyDraft struct {
	Rules          []Rule
	WorkTypes      []WorkType
	ResetWorkTypes bool
	Decision       *DecisionPolicy
}
type PolicyEditResult struct {
	Decision *DecisionPolicySnapshot `json:"decision,omitempty"`
	Revision string                  `json:"revision"`
	Valid    bool                    `json:"valid"`
	Scope    string                  `json:"scope"`
	Routing  RulesView               `json:"routing"`
	Work     WorkTypeSnapshot        `json:"work"`
}

// EditPolicy stages against one immutable revision, validates all effective
// policies, and checks the resulting YAML before a single config rename.
func (s *Store) EditPolicy(home, scope, cwd, expected string, draft PolicyDraft, save bool, verify func(*Config) error, credentials func() error) (PolicyEditResult, error) {
	var result PolicyEditResult
	ws, err := ruleScope(scope, cwd)
	if err != nil {
		return result, err
	}
	if draft.WorkTypes != nil && draft.ResetWorkTypes || draft.Decision != nil && ws != "" || draft.WorkTypes == nil && !draft.ResetWorkTypes && draft.Rules == nil && draft.Decision == nil {
		return result, fmt.Errorf("%w: invalid policy edit", ErrInvalidRouting)
	}
	var tx *setupTransaction
	var raw []byte
	if save {
		tx, err = beginSetup(home)
		if err != nil {
			return result, err
		}
		defer tx.lock.Close()
		raw = tx.raw
	} else {
		raw, err = os.ReadFile(filepath.Join(home, "config.yaml"))
		if err != nil {
			return result, err
		}
	}
	if len(raw) == 0 || expected != revision(raw) {
		return result, ErrRoutingConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	base, err := s.decodeEditorConfig(raw)
	if err != nil {
		return result, err
	}
	if !base.SetupVerified() || CheckSetup(home, base) != nil {
		return result, ErrSetupRequired
	}
	staged, original := base, raw
	if draft.Decision != nil {
		_, staged, raw, err = s.decisionDraft(raw, false, expected, *draft.Decision)
		if err != nil {
			return result, err
		}
	}
	next := staged
	if draft.WorkTypes != nil || draft.ResetWorkTypes {
		next, err = stageWorkTypes(staged, ws, draft.WorkTypes, draft.ResetWorkTypes)
		if err != nil {
			return result, err
		}
	}
	if draft.Rules != nil {
		view := routingSettings(staged.ForWorkspace(ws))
		merged, err := replaceVisibleRules(view.Rules, draft.Rules, cwd)
		if err != nil {
			return result, err
		}
		n := *next
		next = &n
		if ws == "" {
			next.Rules = merged
		} else {
			ov := deltaRules(next.WorkspaceOverrides[ws], routingSettings(staged).Rules, view.Rules, merged)
			next.WorkspaceOverrides = maps.Clone(next.WorkspaceOverrides)
			if ov.empty() {
				delete(next.WorkspaceOverrides, ws)
				if len(next.WorkspaceOverrides) == 0 {
					next.WorkspaceOverrides = nil
				}
			} else {
				if next.WorkspaceOverrides == nil {
					next.WorkspaceOverrides = map[string]WorkspaceOverride{}
				}
				next.WorkspaceOverrides[ws] = ov
			}
		}
	}
	if err := validatePolicy(next); err != nil {
		return result, visiblePolicyError(base, ws, cwd, err)
	}
	routingChanged := !reflect.DeepEqual(routingSettings(staged), routingSettings(next))
	globalWorkChanged := !reflect.DeepEqual(staged.WorkTypes, next.WorkTypes)
	if routingChanged || globalWorkChanged || !reflect.DeepEqual(staged.WorkspaceOverrides, next.WorkspaceOverrides) {
		raw, err = editConfigDocument(raw, func(root *yaml.Node) error {
			if ws != "" {
				return patchWorkspaceYAML(root, ws, staged.WorkspaceOverrides, next.WorkspaceOverrides)
			}
			if routingChanged {
				if err := patchSettingsYAML(root, routingSettings(staged), routingSettings(next)); err != nil {
					return err
				}
			}
			if globalWorkChanged {
				if len(next.WorkTypes) == 0 {
					deleteMapping(root, "work_types")
				} else {
					var node yaml.Node
					if err := node.Encode(next.WorkTypes); err != nil {
						return err
					}
					setMapping(root, "work_types", &node)
				}
			}
			return nil
		})
		if err != nil {
			return result, err
		}
	}
	checked, err := s.decodeEditorConfig(raw)
	if err != nil {
		return result, err
	}
	if !reflect.DeepEqual(routingSettings(next), routingSettings(checked)) {
		return result, fmt.Errorf("%w: policy edit conflicts with a YAML alias", ErrInvalidRouting)
	}
	next.Rules = checked.Rules
	// Derived prepared views are checked again during decode. Keep their
	// normalized representations out of a structurally-equivalent YAML diff.
	next.workspaceConfigs = checked.workspaceConfigs
	next.setSetupVerified(checked.SetupVerified())
	if !reflect.DeepEqual(next, checked) {
		return result, fmt.Errorf("%w: a policy edit would change an unrelated setting", ErrInvalidRouting)
	}
	if save {
		if draft.Decision != nil {
			if verify == nil {
				return result, ErrDecisionVerification
			}
			probe := func() error { s.mu.Unlock(); defer s.mu.Lock(); return verify(checked) }
			if probe() != nil {
				return result, ErrDecisionVerification
			}
			if err = tx.unchanged(); err != nil {
				return result, err
			}
			if credentials != nil {
				if err = credentials(); err != nil {
					return result, errors.New("could not save verified credentials")
				}
			}
			if checkDecisionCredentials(home, checked) != nil {
				return result, ErrDecisionVerification
			}
			if err = tx.publish(base, checked, raw); err != nil {
				return result, err
			}
			checked.setSetupVerified(true)
		} else if bytes.Equal(raw, original) {
			if err = tx.unchanged(); err != nil {
				return result, err
			}
		} else if err = atomicChecked(tx.target, raw, 0600, tx.unchanged); err != nil {
			return result, err
		}
		s.publish(checked, raw)
	} else {
		raw = original // a preview can only refer to the revision used for its draft
	}
	result = PolicyEditResult{Revision: revision(raw), Valid: true, Scope: scope, Routing: scopedRulesView(raw, checked, scope, ws, cwd), Work: workSnapshot(raw, checked, ws, cwd)}
	if draft.Decision != nil {
		view := decisionSnapshot(raw, checked)
		result.Decision = &view
	}
	return result, nil
}
