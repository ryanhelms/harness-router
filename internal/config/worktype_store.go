package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"maps"
	"reflect"
	"slices"
	"sort"
)

type WorkModelSummary struct {
	// ImageWorker is the image model's describe data, from the plugin
	// that registered it.
	ImageWorker *ImageDescription `json:"image_worker,omitempty"`
	ID          string            `json:"id"`
	Model       string            `json:"model"`
	Local       bool              `json:"local"`
	Capability  string            `json:"capability"`
	// Available is false only for a reserved generator model whose plugin is
	// not linked; Capability then names the capability it would have.
	Available *bool `json:"available,omitempty"`
}
type WorkTypeSnapshot struct {
	Revision    string              `json:"revision"`
	WorkTypes   []WorkType          `json:"work_types"`
	Models      []WorkModelSummary  `json:"models"`
	HasOverride bool                `json:"has_override"`
	LegacyTiers map[string][]string `json:"legacy_tiers"`
	References  map[string][]string `json:"references"`
}

func workIndex(types []WorkType) map[string]WorkType {
	out := make(map[string]WorkType, len(types))
	for _, w := range types {
		out[w.ID] = w
	}
	return out
}
func workIDs(types []WorkType) []string {
	ids := make([]string, 0, len(types))
	for _, w := range types {
		ids = append(ids, w.ID)
	}
	return ids
}

func mergeWorkTypes(global []WorkType, ov WorkspaceOverride) ([]WorkType, error) {
	if len(ov.WorkTypes) > 64 || len(ov.WorkTypeOrder) > 64 {
		return nil, errors.New("too many scoped work types")
	}
	idx := workIndex(global)
	var extras []string
	for id, w := range ov.WorkTypes {
		if !workTypeID.MatchString(id) || w != nil && w.ID != id {
			return nil, errors.New("invalid scoped work type ID")
		}
		if w == nil {
			delete(idx, id)
			continue
		}
		if _, ok := idx[id]; !ok {
			extras = append(extras, id)
		}
		idx[id] = *w
	}
	sort.Strings(extras)
	order := append(slices.Clone(ov.WorkTypeOrder), workIDs(global)...)
	order = append(order, extras...)
	out := make([]WorkType, 0, len(idx))
	for _, id := range order {
		if w, ok := idx[id]; ok {
			out = append(out, w)
			delete(idx, id)
		}
	}
	return out, nil
}

func workSnapshot(raw []byte, c *Config, workspace string, viewer ...string) WorkTypeSnapshot {
	view := c.ForWorkspace(workspace)
	ov := c.WorkspaceOverrides[workspace]
	snap := WorkTypeSnapshot{Revision: revision(raw), WorkTypes: []WorkType{}, Models: []WorkModelSummary{}, HasOverride: len(ov.WorkTypes) > 0 || len(ov.WorkTypeOrder) > 0, LegacyTiers: map[string][]string{}, References: map[string][]string{}}
	for _, w := range view.WorkTypes {
		w.PositiveExamples = append([]string{}, w.PositiveExamples...)
		w.NegativeExamples = append([]string{}, w.NegativeExamples...)
		w.Candidates = append([]WorkCandidate{}, w.Candidates...)
		snap.WorkTypes = append(snap.WorkTypes, w)
	}
	for id, m := range view.Models {
		if !m.DecisionOnly() {
			summary := WorkModelSummary{ID: id, Model: m.Model, Local: m.Local, Capability: m.Capability()}
			if reservedUnavailable(id, m) {
				unavailable := false
				summary.Capability, summary.Available = reservedGenerators[id].Capability, &unavailable
			}
			if worker, ok := DescribeImage(id); ok && m.Capability() == ImageGeneration {
				summary.ImageWorker = worker
			}
			snap.Models = append(snap.Models, summary)
		}
	}
	sort.Slice(snap.Models, func(i, j int) bool { return snap.Models[i].ID < snap.Models[j].ID })
	for id, chain := range view.Tiers {
		snap.LegacyTiers[id] = append([]string{}, chain...)
	}
	for _, r := range view.Rules {
		if view.WorkType(r.Target) != nil && (len(viewer) == 0 || visibleRule(r, viewer[0])) {
			snap.References[r.Target] = append(snap.References[r.Target], r.Name)
		}
	}
	return snap
}

func (s *Store) WorkTypesFor(home, workspace string, viewer ...string) (WorkTypeSnapshot, error) {
	if err := checkWorkspace(workspace); err != nil {
		return WorkTypeSnapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readPolicy(home)
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	c, err := s.decodeEditorConfig(raw)
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	return workSnapshot(raw, c, workspace, viewer...), nil
}

func normalizedTypes(types []WorkType) []WorkType {
	out := slices.Clone(types)
	for i := range out {
		if len(out[i].PositiveExamples) == 0 {
			out[i].PositiveExamples = nil
		}
		if len(out[i].NegativeExamples) == 0 {
			out[i].NegativeExamples = nil
		}
		if len(out[i].Candidates) == 0 {
			out[i].Candidates = []WorkCandidate{}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func candidateWorkTypes(base *Config, workspace string, types []WorkType, reset bool) (*Config, error) {
	next, err := stageWorkTypes(base, workspace, types, reset)
	if err != nil {
		return nil, err
	}
	if err = validatePolicy(next); err != nil {
		return nil, err
	}
	return next, nil
}

func validatePolicy(c *Config) error {
	if err := c.validateAndPrepare(true); err != nil {
		if errors.Is(err, errWorkspaceOverride) {
			return fmt.Errorf("%w: a workspace still references a changed item or conflicts with the change", ErrInvalidRouting)
		}
		return fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	return nil
}

// Staging validates the input catalog before indexing it. Cross-references
// are validated after every related edit has been staged.
func stageWorkTypes(base *Config, workspace string, types []WorkType, reset bool) (*Config, error) {
	if types == nil && !reset {
		return nil, fmt.Errorf("%w: provide a work_types array", ErrInvalidRouting)
	}
	next := *base
	types = normalizedTypes(types)
	if workspace == "" {
		if reset {
			return nil, fmt.Errorf("%w: choose a workspace to reset", ErrInvalidRouting)
		}
		next.WorkTypes = types
	} else {
		current := base.scopedBase(workspace)
		if !reset {
			trial := *current
			trial.WorkTypes = types
			if err := trial.validateWorkTypes(); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidRouting, err)
			}
		}
		ov := base.WorkspaceOverrides[workspace]
		if reset {
			ov.WorkTypes = nil
			ov.WorkTypeOrder = nil
		} else {
			existing, goal, global := workIndex(normalizedTypes(current.WorkTypes)), workIndex(types), workIndex(normalizedTypes(base.WorkTypes))
			edits := maps.Clone(ov.WorkTypes)
			if edits == nil {
				edits = map[string]*WorkType{}
			}
			for id, prior := range existing {
				if _, keep := goal[id]; keep {
					continue
				}
				if _, inherited := global[prior.ID]; inherited {
					edits[id] = nil
				} else {
					delete(edits, id)
				}
			}
			for _, w := range types {
				if prior, ok := existing[w.ID]; ok && reflect.DeepEqual(prior, w) {
					continue
				}
				if before, ok := global[w.ID]; ok && reflect.DeepEqual(before, w) {
					delete(edits, w.ID)
				} else {
					copy := w
					edits[w.ID] = &copy
				}
			}
			if len(edits) == 0 {
				edits = nil
			}
			ov.WorkTypes, ov.WorkTypeOrder = edits, nil
			natural, _ := mergeWorkTypes(base.WorkTypes, ov)
			if !slices.Equal(workIDs(natural), workIDs(types)) {
				ov.WorkTypeOrder = workIDs(types)
			}
		}
		next.WorkspaceOverrides = maps.Clone(base.WorkspaceOverrides)
		if !ov.empty() {
			if next.WorkspaceOverrides == nil {
				next.WorkspaceOverrides = map[string]WorkspaceOverride{}
			}
			next.WorkspaceOverrides[workspace] = ov
		} else {
			delete(next.WorkspaceOverrides, workspace)
			if len(next.WorkspaceOverrides) == 0 {
				next.WorkspaceOverrides = nil
			}
		}
	}

	return &next, nil
}

func (s *Store) PreviewWorkTypesFor(home, workspace, expected string, types []WorkType, viewer ...string) (*Config, error) {
	return s.previewWorkTypes(home, workspace, expected, types, false, viewer...)
}

func (s *Store) PreviewWorkTypeReset(home, workspace, expected string, viewer ...string) (*Config, error) {
	return s.previewWorkTypes(home, workspace, expected, nil, true, viewer...)
}

// WorkTypePolicy reads the saved policy for a decision-only CLI request.
func (s *Store) WorkTypePolicy(home, workspace, expected string) (*Config, error) {
	return s.previewWorkTypes(home, workspace, expected, nil, false)
}

func (s *Store) previewWorkTypes(home, workspace, expected string, types []WorkType, reset bool, viewer ...string) (*Config, error) {
	if err := checkWorkspace(workspace); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readPolicy(home)
	if err != nil {
		return nil, err
	}
	if revision(raw) != expected {
		return nil, ErrRoutingConflict
	}
	base, err := s.decodeEditorConfig(raw)
	if err != nil {
		return nil, err
	}
	if types == nil && !reset {
		return base.ForWorkspace(workspace), nil
	}
	next, err := candidateWorkTypes(base, workspace, types, reset)
	if err != nil {
		if len(viewer) > 0 {
			err = visiblePolicyError(base, workspace, viewer[0], err)
		}
		return nil, err
	}
	return next.ForWorkspace(workspace), nil
}
func (s *Store) SaveWorkTypesFor(home, workspace, expected string, types []WorkType, viewer ...string) (WorkTypeSnapshot, error) {
	return s.writeWorkTypes(home, workspace, expected, types, false, "", viewer...)
}
func (s *Store) ResetWorkTypesFor(home, workspace, expected string, viewer ...string) (WorkTypeSnapshot, error) {
	return s.writeWorkTypes(home, workspace, expected, nil, true, "", viewer...)
}

// RegisterMing commits the model and its work types in one revision.
func (s *Store) RegisterMing(home, expected string, types []WorkType) (WorkTypeSnapshot, error) {
	return s.RegisterImageModel(home, expected, MingModelID, types)
}

// RegisterImageModel validates and publishes the fixed worker definition and
// the global work-type edit together. Each workspace keeps its own overrides.
func (s *Store) RegisterImageModel(home, expected, id string, types []WorkType) (WorkTypeSnapshot, error) {
	if _, ok := ImageModel(id); !ok {
		return WorkTypeSnapshot{}, fmt.Errorf("%w: unknown local image model", ErrInvalidRouting)
	}
	return s.writeWorkTypes(home, "", expected, types, false, id)
}

func (s *Store) writeWorkTypes(home, ws, expected string, types []WorkType, reset bool, imageID string, viewer ...string) (WorkTypeSnapshot, error) {
	if err := checkWorkspace(ws); err != nil {
		return WorkTypeSnapshot{}, err
	}
	tx, err := s.Backend(home).Begin(context.Background(), PolicyKey)
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	defer tx.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	raw := tx.Raw()
	if tx.Fresh() || revision(raw) != expected {
		return WorkTypeSnapshot{}, ErrRoutingConflict
	}
	base, err := s.decodeEditorConfig(raw)
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	if len(viewer) > 0 && (!base.SetupVerified() || CheckSetup(home, base) != nil) {
		return WorkTypeSnapshot{}, ErrSetupRequired
	}
	staged := base
	addModel := false
	imageModel, register := ImageModel(imageID)
	if register {
		if !base.SetupVerified() || CheckSetup(home, base) != nil {
			return WorkTypeSnapshot{}, ErrSetupRequired
		}
		m, exists := base.Models[imageID]
		if exists && m != imageModel {
			return WorkTypeSnapshot{}, fmt.Errorf("%w: image worker alias is already in use", ErrInvalidRouting)
		}
		if !exists {
			copy := *base
			copy.Models = maps.Clone(base.Models)
			copy.Models[imageID] = imageModel
			staged, addModel = &copy, true
		}
	}
	next, err := candidateWorkTypes(staged, ws, types, reset)
	if err != nil {
		if len(viewer) > 0 {
			err = visiblePolicyError(staged, ws, viewer[0], err)
		}
		return WorkTypeSnapshot{}, err
	}
	sameWork := reflect.DeepEqual(base.WorkTypes, next.WorkTypes) && reflect.DeepEqual(base.WorkspaceOverrides, next.WorkspaceOverrides)
	if sameWork && !addModel {
		return workSnapshot(raw, base, ws, viewer...), tx.Check()
	}
	encoded, err := editConfigDocument(raw, func(root *yaml.Node) error {
		set := func(dst *yaml.Node, key string, value any) error {
			var n yaml.Node
			if err := n.Encode(value); err != nil {
				return err
			}
			setMapping(dst, key, &n)
			return nil
		}
		if addModel {
			target := lookupMapping(root, "models")
			if target == nil || target.Kind != yaml.MappingNode {
				return errors.New("model definitions must be a mapping")
			}
			if err := set(target, imageID, imageModel); err != nil || sameWork {
				return err
			}
		}
		if ws == "" {
			if len(next.WorkTypes) == 0 {
				deleteMapping(root, "work_types")
				return nil
			}
			return set(root, "work_types", next.WorkTypes)
		}
		scopes := lookupMapping(root, "workspace_overrides")
		if len(next.WorkspaceOverrides) == 0 {
			deleteMapping(root, "workspace_overrides")
			return nil
		}
		if scopes == nil {
			return set(root, "workspace_overrides", next.WorkspaceOverrides)
		}
		if scopes.Kind != yaml.MappingNode {
			return errors.New("workspace definitions must be a mapping")
		}
		ov, exists := next.WorkspaceOverrides[ws]
		if !exists {
			deleteMapping(scopes, ws)
			return nil
		}
		entry := lookupMapping(scopes, ws)
		if entry == nil {
			return set(scopes, ws, ov)
		}
		if entry.Kind != yaml.MappingNode {
			return errors.New("workspace definition must be a mapping")
		}
		if len(ov.WorkTypes) == 0 {
			deleteMapping(entry, "work_types")
		} else if err := set(entry, "work_types", ov.WorkTypes); err != nil {
			return err
		}
		if len(ov.WorkTypeOrder) == 0 {
			deleteMapping(entry, "work_type_order")
		} else {
			return set(entry, "work_type_order", ov.WorkTypeOrder)
		}
		return nil
	})
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	check, err := s.decodeEditorConfig(encoded)
	if err != nil {
		return WorkTypeSnapshot{}, err
	}
	if !reflect.DeepEqual(check, next) {
		return WorkTypeSnapshot{}, fmt.Errorf("%w: work type edit would alter an unrelated YAML setting", ErrInvalidRouting)
	}
	// Equal bytes publish without a recheck, as before the backend existed.
	if !bytes.Equal(raw, encoded) {
		if err = tx.Commit(context.Background(), encoded); err != nil {
			return WorkTypeSnapshot{}, err
		}
	}
	s.publish(check, encoded)
	return workSnapshot(encoded, check, ws, viewer...), nil
}
