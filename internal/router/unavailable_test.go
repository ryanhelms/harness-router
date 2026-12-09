package router

import (
	"context"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
)

// An unlinked first-party image model loads as Unavailable. The router never
// offers it as a candidate and routing still answers: text and image turns go
// to the provider, and no voter is asked about an image work type it cannot run.
func TestUnavailableImageModelNeverEligible(t *testing.T) {
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	config.RestoreGeneratorCatalog(config.GeneratorCatalog{})

	c := nativeConfig()
	c.Models[config.MingModelID] = config.MingModel()
	c.Models[config.Flux3ModelID] = config.Flux3Model()
	c.WorkTypes = []config.WorkType{{ID: "art", Name: "Art", Description: "Generate images", Enabled: true, Capability: config.ImageGeneration,
		Candidates: []config.WorkCandidate{{Model: config.MingModelID}, {Model: config.Flux3ModelID}}}}
	c.Rules = []config.Rule{{Name: "Design", Enabled: true, Harness: "codex", Keywords: []string{"logo"}, Target: "art"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Models[config.MingModelID].Capability() != config.Unavailable {
		t.Fatal("ming is not unavailable")
	}
	voter := workVote(func(context.Context, config.Model, []config.WorkType, string, bool) (config.WorkScores, error) {
		t.Fatal("a voter was asked about a work type with no eligible candidate")
		return config.WorkScores{}, nil
	})
	// The admitter keeps whatever reaches it; the capability filter runs
	// first, so an unavailable model never does.
	var calls []admitCall
	setTestAdmitter(t, admitAll(&calls))
	for _, prompt := range []string{"Design a 1024 px logo", "Draw a logo", "Fix the failing test"} {
		turn := newTurn(t, prompt)
		p := PreviewRules(c, turn)
		e := New(voter)
		d := e.Route(context.Background(), c, turn)
		for _, got := range []Decision{p, d} {
			if got.Destination != Provider || got.SelectedCandidate != "" || slices.Contains(got.EligibleModels, config.MingModelID) || slices.Contains(got.EligibleModels, config.Flux3ModelID) {
				t.Errorf("%q: %+v", prompt, got)
			}
		}
	}
	for _, call := range calls {
		if len(call.candidates) != 0 {
			t.Fatalf("an unavailable model reached the admitter: %+v", calls)
		}
	}
}
