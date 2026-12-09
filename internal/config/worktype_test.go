package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func textWork(id string) WorkType {
	return WorkType{ID: id, Name: id, Description: "A named text task.", Capability: TextGeneration, Enabled: true, Candidates: []WorkCandidate{{Model: "local"}}}
}

func TestWorkTypesScopeMergesAndLegacyEdits(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	a, b := filepath.Join(home, "A"), filepath.Join(home, "B")
	get := func(scope string) WorkTypeSnapshot {
		t.Helper()
		v, e := s.WorkTypesFor(home, scope)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	save := func(scope string, types []WorkType) {
		t.Helper()
		v := get(scope)
		_, e := s.SaveWorkTypesFor(home, scope, v.Revision, types)
		if e != nil {
			t.Fatal(e)
		}
	}
	initial := get("")
	if len(initial.WorkTypes) != 0 || len(initial.LegacyTiers["coding"]) != 2 {
		t.Fatal("lost legacy chains")
	}
	one, two := textWork("one"), textWork("two")
	save("", []WorkType{one, two})
	v := get(a)
	v.WorkTypes[0].Enabled = false
	save(a, v.WorkTypes)
	two.Description = "New inherited description."
	save("", []WorkType{one, two, textWork("three")})
	scoped := get(a)
	if !scoped.HasOverride || scoped.WorkTypes[0].Enabled || scoped.WorkTypes[1].Description != two.Description || len(scoped.WorkTypes) != 3 || get(b).HasOverride || !get(b).WorkTypes[0].Enabled {
		t.Fatal("scoped edit pinned unrelated work", scoped)
	}
	// Deleting an inherited type hides it only in A.
	save(a, scoped.WorkTypes[:2])
	if len(get(a).WorkTypes) != 2 || len(get(b).WorkTypes) != 3 {
		t.Fatal("workspace deletion escaped scope")
	}
	r, err := s.RoutingFor(home, a)
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}
	r.Rules = []Rule{{Name: "Scoped binding", Enabled: true, Harness: "codex", Target: "two"}}
	if _, err = s.SaveRoutingFor(home, a, r.Revision, r.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	if !get(a).HasOverride || get(a).WorkTypes[0].Enabled {
		t.Fatal("saving routes lost work overrides")
	}
	v = get("")
	if _, err = s.SaveWorkTypesFor(home, "", v.Revision, []WorkType{one, textWork("three")}); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("deleted a referenced global type", err)
	}
	v = get(a)
	if _, err = s.ResetWorkTypesFor(home, a, v.Revision); err != nil {
		t.Fatal(err)
	}
	if v = get(a); v.HasOverride || len(v.WorkTypes) != 3 || !slices.Equal(v.References["two"], []string{"Scoped binding"}) {
		t.Fatal("reset lost rule or did not restore inheritance", v)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(after, []byte("# coding fallback")) || !bytes.Contains(after, []byte("preserve this exact quoting")) {
		t.Fatal("unrelated YAML rewritten", err)
	}
	if err = s.Reload(home); err != nil || s.Load().ForWorkspace(a).WorkType("two") == nil {
		t.Fatal("work types failed reload", err)
	}
	up := get(a)
	up.WorkTypes[0].Description = "Only a draft."
	preview, err := s.PreviewWorkTypesFor(home, a, up.Revision, up.WorkTypes)
	if err != nil || preview.WorkType("one").Description != "Only a draft." || s.Load().ForWorkspace(a).WorkType("one").Description == "Only a draft." {
		t.Fatal("preview mutated active configuration", err)
	}
	if _, err = s.SaveWorkTypesFor(home, a, initial.Revision, up.WorkTypes); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("stale save succeeded")
	}
}

// linkImageFixtures is configtest.RegisterImageFixtures for this package,
// which cannot import configtest (import cycle). Keep the two in step.
func linkImageFixtures(t *testing.T) {
	t.Helper()
	before := SnapshotGeneratorCatalog()
	t.Cleanup(func() { RestoreGeneratorCatalog(before) })
	describe := map[string]ImageDescription{}
	for _, d := range []ImageDescription{
		{Version: 1, ID: MingModelID, Protocol: "ming", WireModel: MingWireModel, Sizes: []int{1024, 2048}},
		{Version: 1, ID: Flux3ModelID, Protocol: "flux3", WireModel: Flux3WireModel, Sizes: []int{1024, 2048}},
	} {
		if err := RegisterGeneratorModel(GeneratorModel{d.ID, d.Protocol, d.WireModel, ImageGeneration}); err != nil {
			t.Fatalf("register image fixture %s: %v", d.ID, err)
		}
		describe[d.ID] = d
	}
	previous := SetImageDescriber(func(id string) (ImageDescription, bool) { d, ok := describe[id]; return d, ok })
	t.Cleanup(func() { SetImageDescriber(previous) })
}

func TestWorkTypeWorkerCapabilitiesAndRegistration(t *testing.T) {
	linkImageFixtures(t)
	s, home, _ := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(c *Config) error { return c.Validate() }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	v, _ := s.WorkTypesFor(home, "")
	img := textWork("poster")
	img.Capability = ImageGeneration
	if _, err := s.SaveWorkTypesFor(home, "", v.Revision, []WorkType{img}); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("text model used for PNG output", err)
	}
	if _, err := s.RegisterMing(home, v.Revision, []WorkType{img}); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("Ming installed with invalid work type", err)
	}
	if _, exists := s.Load().Models[MingModelID]; exists {
		t.Fatal("failed registration partially installed the Ming model")
	}
	img.Candidates = []WorkCandidate{{Model: MingModelID}}
	v, err := s.RegisterMing(home, v.Revision, []WorkType{img})
	if err != nil {
		t.Fatal(err)
	}
	if m := s.Load().Models[MingModelID]; m != MingModel() || m.URL != "" || m.Capability() != ImageGeneration {
		t.Fatal("invalid local worker registration")
	}
	if again, err := s.RegisterMing(home, v.Revision, v.WorkTypes); err != nil || again.Revision != v.Revision {
		t.Fatal("idempotent registration failed", err)
	}
	bad := img
	bad.ID = "private"
	if _, err = s.SaveWorkTypesFor(home, "", v.Revision, []WorkType{bad}); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("private role shadowed")
	}
	baseline, _ := s.Routing(home)
	baseline.Tiers["coding"] = []string{MingModelID}
	if _, err = s.SaveRouting(home, baseline.Revision, baseline.RoutingSettings); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("image worker exposed as text inference")
	}
	d, err := s.DecisionPolicyView(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range d.AvailableModels {
		if m.ID == MingModelID {
			t.Fatal("image worker exposed as decision voter")
		}
	}
}
