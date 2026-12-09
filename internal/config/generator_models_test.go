package config

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// unlinkGenerators empties the generator catalog for one test, as when the
// images plugin is disabled or not built, and restores it afterwards.
// Callers must not run in parallel: the catalog is process-wide.
func unlinkGenerators(t *testing.T) {
	t.Helper()
	before := SnapshotGeneratorCatalog()
	t.Cleanup(func() { RestoreGeneratorCatalog(before) })
	RestoreGeneratorCatalog(GeneratorCatalog{})
}

const reservedModels = `  mlx/ming:
    url: ""
    model: amarck/Ming-Image-0.2-Design-MLX
    protocol: ming
    local: true
    tools: false
    vision: false
    reasoning: false
    max_context: 0
  mlx/flux3-klein: # second first-party worker
    url: ""
    model: VisualInference/FLUX-3-Image-Klein-MLX-8bit
    protocol: flux3
    local: true
    tools: false
    vision: false
    reasoning: false
    max_context: 0
`

const reservedWorkTypes = `work_types:
  - id: image-generation
    name: Image generation # operator note
    description: Make a picture from a description.
    capability: image.generate
    enabled: true
    positive_examples: [draw a cat]
    candidates:
      - model: mlx/ming
        preference: Detailed design work.
      - model: mlx/flux3-klein
        preference: Fast drafts.
`

func reservedConfig(mode string) string {
	head := ""
	if mode != "" {
		head = "routing_mode: " + mode + "\n"
	}
	return head + `models:
  local:
    url: "http://127.0.0.1:11434" # leave provider details alone
    model: local
    protocol: ollama
    max_context: 4096
    local: true
` + reservedModels + `tiers:
  default: [local]
  coding: [local]
  private: [local]
decision_models: [local]
` + reservedWorkTypes
}

func TestReservedModelUnavailable(t *testing.T) {
	linkImageFixtures(t) // a describer that would list sizes, were the models linked
	unlinkGenerators(t)
	s, home, _ := routingFixture(t, reservedConfig(""))
	c := s.Load()
	for _, id := range []string{MingModelID, Flux3ModelID} {
		m, ok := c.Models[id]
		if !ok || m.Capability() != Unavailable || m.DecisionOnly() {
			t.Fatalf("%s: kept=%v capability=%q", id, ok, m.Capability())
		}
		if _, ok := DescribeImage(id); ok {
			t.Fatalf("%s: an unlinked model has an image worker", id)
		}
	}
	w := c.WorkType("image-generation")
	if w == nil || !w.Enabled || len(w.Candidates) != 2 {
		t.Fatalf("work type not kept: %#v", w)
	}
	snap, err := s.WorkTypesFor(home, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range snap.Models {
		unlinked := m.ID == MingModelID || m.ID == Flux3ModelID
		if unlinked != (m.Available != nil && !*m.Available) || unlinked && (m.Capability != ImageGeneration || m.ImageWorker != nil) {
			t.Fatalf("summary does not report %s as unavailable: %#v", m.ID, m)
		}
	}
	// Another reserved-protocol ID, or a text work type naming it, is invalid.
	bad := *c
	bad.WorkTypes = []WorkType{{ID: "poster", Name: "Poster", Description: "Text.", Capability: TextGeneration, Enabled: true, Candidates: []WorkCandidate{{Model: MingModelID}}}}
	if err := bad.validateWorkTypes(); err == nil {
		t.Fatal("a text work type accepted an unavailable image model")
	}
}

func TestUnknownProtocolStillFatal(t *testing.T) {
	ming := MingModel()
	withURL, withKey, remote, extra := ming, ming, ming, ming
	withURL.URL, withURL.MaxContext = "http://127.0.0.1:9", 4096
	withKey.KeyEnv = "MING_KEY"
	remote.Local = false
	extra.Tools = true
	swapped := Flux3Model()
	cases := map[string]struct {
		id   string
		m    Model
		want string
	}{
		"unknown protocol with a url": {"remote", Model{URL: "https://api.example.invalid/v1", Model: "m", Protocol: "chta", MaxContext: 4096}, "unknown protocol"},
		"unknown local protocol":      {"local2", Model{URL: "http://127.0.0.1:9", Model: "m", Protocol: "olama", Local: true, MaxContext: 4096}, "unknown protocol"},
		"unknown protocol, no url":    {"mlx/other", Model{Model: "m", Protocol: "sdxl", Local: true}, ""},
		"reserved with url":           {MingModelID, withURL, ""},
		"reserved with key_env":       {MingModelID, withKey, ""},
		"reserved not local":          {MingModelID, remote, ""},
		"reserved with extra fields":  {MingModelID, extra, ""},
		"reserved protocol, other ID": {"mlx/ming2", ming, ""},
		"reserved ID, other protocol": {MingModelID, swapped, ""},
	}
	for _, linked := range []bool{true, false} {
		if !linked {
			unlinkGenerators(t)
		}
		for name, tc := range cases {
			c := Defaults()
			c.Models[tc.id] = tc.m
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("linked=%v %s: got %v, want an error containing %q", linked, name, err, tc.want)
			}
		}
	}
}

func TestReservedModelsSurviveEditorSaves(t *testing.T) {
	unlinkGenerators(t)
	s, home, path := routingFixture(t, reservedConfig("tier_first"))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	keep := func(step string) {
		t.Helper()
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(after, before) {
			t.Fatalf("%s: the save did not change the file", step)
		}
		for _, block := range []string{reservedModels, reservedWorkTypes} {
			if !bytes.Contains(after, []byte(block)) {
				t.Fatalf("%s: lost bytes %q in\n%s", step, block, after)
			}
		}
		if err := s.Reload(home); err != nil || s.Load().Models[MingModelID].Capability() != Unavailable {
			t.Fatalf("%s: reload %v", step, err)
		}
	}
	snap, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(snap.Models, MingModelID) || slices.Contains(snap.Models, Flux3ModelID) {
		t.Fatalf("routing editor offers an unavailable model: %q", snap.Models)
	}
	snap.Tiers["coding"] = []string{"local", "local"}
	if _, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	keep("tier editor")
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	before, _ = os.ReadFile(path)
	cwd := t.TempDir()
	view, err := s.RulesView(home, "global", cwd)
	if err != nil {
		t.Fatal(err)
	}
	rules := append(view.Rules, Rule{Name: "Codex", Enabled: true, Harness: "codex", Target: "coding"})
	if _, err := s.SaveRuleEdits(home, "global", cwd, view.Revision, rules, false); err != nil {
		t.Fatal(err)
	}
	keep("rule editor")
	// A rule may not target the unavailable model directly.
	view, _ = s.RulesView(home, "global", cwd)
	bad := append(view.Rules, Rule{Name: "Ming", Enabled: true, Harness: "codex", Target: MingModelID})
	if _, err := s.SaveRuleEdits(home, "global", cwd, view.Revision, bad, false); err == nil {
		t.Fatal("a rule targets an unavailable image model")
	}
	snap, _ = s.Routing(home)
	snap.Tiers["coding"] = []string{MingModelID}
	if _, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings); err == nil {
		t.Fatal("a tier holds an unavailable image model")
	}
}

func TestDecisionSnapshotSkipsUnavailable(t *testing.T) {
	unlinkGenerators(t)
	raw := []byte(reservedConfig("tier_first"))
	c, err := decodeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	snap := decisionSnapshot(raw, c)
	if len(snap.AvailableModels) != 1 || snap.AvailableModels[0].ID != "local" {
		t.Fatalf("decision candidates %#v", snap.AvailableModels)
	}
	c.Decision = []string{MingModelID}
	if c.ValidateDecisionSelection() == nil {
		t.Fatal("an unavailable image model was accepted as a decision model")
	}
}

func TestRegisterGeneratorModel(t *testing.T) {
	before := SnapshotGeneratorCatalog()
	t.Cleanup(func() { RestoreGeneratorCatalog(before) })
	for _, p := range kernelProtocols {
		if RegisterGeneratorModel(GeneratorModel{"test/gen-" + p, p, "test/wire", ImageGeneration}) == nil {
			t.Fatalf("kernel protocol %q registered as a generator", p)
		}
	}
	g := GeneratorModel{"test/gen", "testgen", "test/wire", ImageGeneration}
	if err := RegisterGeneratorModel(g); err != nil {
		t.Fatal(err)
	}
	if err := RegisterGeneratorModel(g); err != nil {
		t.Fatal("an identical registration is not idempotent:", err)
	}
	other := g
	other.WireModel = "test/other"
	if RegisterGeneratorModel(other) == nil {
		t.Fatal("a second descriptor replaced a registered ID")
	}
	text := GeneratorModel{"test/gen-text", "testgen", "test/wire", TextGeneration}
	if RegisterGeneratorModel(text) == nil {
		t.Fatal("a generator registered a text capability")
	}
	if got, ok := RegisteredGeneratorModel(g.ID); !ok || got != g || (Model{Protocol: "testgen"}).Capability() != ImageGeneration {
		t.Fatal("registered generator not visible")
	}
	// A reserved ID accepts only its reserved descriptor, and its own
	// descriptor registers it again once unlinked.
	RestoreGeneratorCatalog(GeneratorCatalog{})
	if RegisterGeneratorModel(GeneratorModel{MingModelID, "ming", "other/wire", ImageGeneration}) == nil {
		t.Fatal("a reserved ID registered with a different descriptor")
	}
	if MingModel().Capability() != Unavailable {
		t.Fatal("unlinked ming is not unavailable")
	}
	if err := RegisterGeneratorModel(reservedGenerators[MingModelID]); err != nil || MingModel().Capability() != ImageGeneration {
		t.Fatal("reserved descriptor did not register", err)
	}
	RestoreGeneratorCatalog(before)
	if !reflect.DeepEqual(SnapshotGeneratorCatalog(), before) {
		t.Fatal("restore did not return the catalog to its snapshot")
	}
}

func TestDecisionOnlyUnchangedByUnavailable(t *testing.T) {
	unlinkGenerators(t)
	s1 := Model{Protocol: "systemone"}
	if !s1.DecisionOnly() || s1.Capability() != "" || Unavailable == "" || MingModel().DecisionOnly() {
		t.Fatal("decision-only and unavailable models are confused")
	}
	if (Model{Protocol: "chta"}).Capability() != TextGeneration {
		t.Fatal("an unknown protocol must stay a text model so validation rejects it")
	}
}

// The work-type summary still lists image_worker with square_sizes for
// ming and flux3, filled from the describer cmd sets (C2 Phase 8), and
// /api/work-types and config get keep their output.
func TestWorkTypeSummaryKeepsImageWorker(t *testing.T) {
	linkImageFixtures(t)
	s, home, _ := routingFixture(t, reservedConfig(""))
	snap, err := s.WorkTypesFor(home, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Models []struct {
			ID          string          `json:"id"`
			ImageWorker json.RawMessage `json:"image_worker"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		MingModelID:  `{"version":1,"id":"mlx/ming","protocol":"ming","wire_model":"amarck/Ming-Image-0.2-Design-MLX","square_sizes":[1024,2048]}`,
		Flux3ModelID: `{"version":1,"id":"mlx/flux3-klein","protocol":"flux3","wire_model":"VisualInference/FLUX-3-Image-Klein-MLX-8bit","square_sizes":[1024,2048]}`,
	}
	for _, m := range out.Models {
		if w, image := want[m.ID]; image != (m.ImageWorker != nil) || image && string(m.ImageWorker) != w {
			t.Errorf("%s: image_worker %s, want %s", m.ID, m.ImageWorker, w)
		}
		delete(want, m.ID)
	}
	if len(want) != 0 {
		t.Fatalf("summary is missing %v", want)
	}
}
