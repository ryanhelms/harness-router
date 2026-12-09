package router

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/config/configtest"
	"github.com/ryanhelms/harness-router/internal/ir"
)

// admitCall records one Admit call.
type admitCall struct {
	preview    bool
	workType   string
	candidates []string
}

// fakeAdmitter admits through fn and records every call.
type fakeAdmitter struct {
	calls *[]admitCall
	fn    func(preview bool, candidates []string) (Admission, error)
}

func (fakeAdmitter) Namespace() string { return "images" }

func (f fakeAdmitter) Admit(_ context.Context, _ *ir.Request, _ Decision, preview bool, w config.WorkType, candidates []string) (Admission, error) {
	if candidates == nil {
		panic("admit candidates must not be nil")
	}
	if f.calls != nil {
		*f.calls = append(*f.calls, admitCall{preview, w.ID, slices.Clone(candidates)})
	}
	return f.fn(preview, candidates)
}

// admitAll keeps every candidate; previews report unknown readiness.
func admitAll(calls *[]admitCall) fakeAdmitter {
	return fakeAdmitter{calls: calls, fn: func(preview bool, candidates []string) (Admission, error) {
		if preview {
			return Admission{Candidates: candidates, Readiness: "unknown", Extension: json.RawMessage(`{"worker_readiness":"unknown"}`)}, nil
		}
		return Admission{Candidates: candidates, Extension: json.RawMessage(`{"size":1024}`)}, nil
	}}
}

// setTestAdmitter sets the package admitter that New and PreviewRules use.
func setTestAdmitter(t *testing.T, a Admitter) {
	t.Helper()
	t.Cleanup(SetAdmitter(config.ImageGeneration, func(func(string) bool) Admitter { return a }))
}

// imageTextFixture registers the ming fixture for the test, so it does not
// depend on the images plugin.
func imageTextFixture(t *testing.T) *config.Config {
	t.Helper()
	configtest.RegisterImageFixtures(t)
	c := workFixture()
	c.Models["art-model"] = config.Model{Model: "art", Protocol: "ollama", URL: "http://127.0.0.1:11434", Local: true}
	art := config.WorkType{ID: "art", Name: "Art", Description: "Draw a picture", Capability: config.ImageGeneration, Enabled: true, Candidates: []config.WorkCandidate{{Model: config.MingModelID}}}
	c.Models[config.MingModelID] = config.MingModel()
	c.WorkTypes = append([]config.WorkType{art}, c.WorkTypes...)
	return c
}

// A non-text work type with no admitter is ineligible: the voter is asked
// only about the text work types, and the decision is the one the same
// config without it gives.
func TestNoAdmitterIneligible(t *testing.T) {
	t.Cleanup(SetAdmitter(config.ImageGeneration, nil))
	var asked [][]string
	vote := workVote(func(_ context.Context, _ config.Model, w []config.WorkType, _ string, _ bool) (config.WorkScores, error) {
		var ids []string
		for _, x := range w {
			ids = append(ids, x.ID)
		}
		asked = append(asked, ids)
		return config.WorkScores{Matches: map[string]float64{"translate": .98, "summarize": .1}}, nil
	})
	with := imageTextFixture(t)
	without := imageTextFixture(t)
	without.WorkTypes = without.WorkTypes[1:]
	for _, prompt := range []string{"Translate hello into German.", "Draw a fox."} {
		e := New(vote)
		if len(e.Admitters) != 0 {
			t.Fatalf("admitters %v", e.Admitters)
		}
		got := e.Route(context.Background(), with, newTurn(t, prompt))
		want := New(vote).Route(context.Background(), without, newTurn(t, prompt))
		got.DecisionMS, want.DecisionMS = 0, 0
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(want)
		if string(gj) != string(wj) {
			t.Fatalf("%q:\n got %s\nwant %s", prompt, gj, wj)
		}
		pgot, pwant := PreviewRules(with, newTurn(t, prompt)), PreviewRules(without, newTurn(t, prompt))
		pgot.DecisionMS, pwant.DecisionMS = 0, 0
		pg, _ := json.Marshal(pgot)
		pw, _ := json.Marshal(pwant)
		if string(pg) != string(pw) {
			t.Fatalf("preview %q:\n got %s\nwant %s", prompt, pg, pw)
		}
	}
	for _, ids := range asked {
		if slices.Contains(ids, "art") {
			t.Fatalf("voter asked about a work type with no admitter: %v", asked)
		}
	}
	// An image-only config never reaches a voter.
	asked = nil
	only := imageTextFixture(t)
	only.WorkTypes = only.WorkTypes[:1]
	if d := New(vote).Route(context.Background(), only, newTurn(t, "Draw a fox.")); d.Destination != Provider || len(asked) != 0 || len(d.EligibleModels) != 0 {
		t.Fatalf("image-only decision %+v, asked %v", d, asked)
	}
}

// Candidates of another capability or not local never reach the admitter,
// a work type left with none is still admitted once (with an empty, non-nil
// list), and a decline keeps the decision the router had.
func TestAdmitterSeesOnlyFilteredCandidatesAndDecline(t *testing.T) {
	c := imageTextFixture(t)
	remote := config.MingModel()
	remote.Local = false
	c.Models["remote-ming"] = remote
	c.WorkTypes[0].Candidates = []config.WorkCandidate{{Model: "art-model"}, {Model: "remote-ming"}, {Model: config.MingModelID}}
	voted := 0
	vote := workVote(func(_ context.Context, _ config.Model, w []config.WorkType, _ string, _ bool) (config.WorkScores, error) {
		voted++
		return config.WorkScores{Matches: map[string]float64{"art": .98, "translate": .1, "summarize": .1}}, nil
	})
	var calls []admitCall
	e := New(vote)
	e.Admitters = map[string]Admitter{config.ImageGeneration: admitAll(&calls)}
	d := e.Route(context.Background(), c, newTurn(t, "Draw a fox."))
	if d.Destination != Local || d.SelectedCandidate != config.MingModelID || d.ImageSize() != 1024 {
		t.Fatalf("decision %+v", d)
	}
	want := []admitCall{{false, "art", []string{config.MingModelID}}, {false, "art", []string{config.MingModelID}}}
	if len(calls) != 2 || !slices.EqualFunc(calls, want, func(a, b admitCall) bool {
		return a.preview == b.preview && a.workType == b.workType && slices.Equal(a.candidates, b.candidates)
	}) {
		t.Fatalf("admit calls %+v", calls)
	}

	// No candidate left: still admitted once, and its decline wins over
	// the eligible text work types.
	c.WorkTypes[0].Candidates = []config.WorkCandidate{{Model: "art-model"}}
	calls = nil
	declined := fakeAdmitter{calls: &calls, fn: func(bool, []string) (Admission, error) { return Admission{DeclineTurn: true}, nil }}
	e.Admitters = map[string]Admitter{config.ImageGeneration: declined}
	voted = 0
	d = e.Route(context.Background(), c, newTurn(t, "Translate hello into German."))
	if len(calls) != 1 || len(calls[0].candidates) != 0 || voted != 0 || d.Destination != Provider || d.Stage != "A" || len(d.EligibleModels) != 0 {
		t.Fatalf("declined: calls %+v, voted %d, decision %+v", calls, voted, d)
	}

	// A failing admitter makes only its work type ineligible.
	failing := fakeAdmitter{fn: func(bool, []string) (Admission, error) { return Admission{}, errors.New("broken") }}
	e.Admitters = map[string]Admitter{config.ImageGeneration: failing}
	c.WorkTypes[0].Candidates = []config.WorkCandidate{{Model: config.MingModelID}}
	vote2 := workVote(func(_ context.Context, _ config.Model, w []config.WorkType, _ string, _ bool) (config.WorkScores, error) {
		for _, x := range w {
			if x.ID == "art" {
				t.Fatal("voter asked about a work type whose admission failed")
			}
		}
		return config.WorkScores{Matches: map[string]float64{"translate": .98, "summarize": .1}}, nil
	})
	e.Client = vote2
	if d = e.Route(context.Background(), c, newTurn(t, "Translate hello into German.")); d.WorkType != "translate" {
		t.Fatalf("text work type lost to a failing admitter: %+v", d)
	}
}

// After the vote the router admits the ordered chain, selected candidate
// first. A preference can select a later candidate, and the second
// admission narrows the chain and eligible models and sets the extension.
func TestAdmitterReadmitsSelectedChain(t *testing.T) {
	c := imageTextFixture(t)
	c.WorkTypes = c.WorkTypes[:1]
	c.Models[config.Flux3ModelID] = config.Flux3Model()
	c.WorkTypes[0].Candidates = []config.WorkCandidate{{Model: config.MingModelID}, {Model: config.Flux3ModelID, Preference: "Typography."}}
	vote := workVote(func(_ context.Context, _ config.Model, w []config.WorkType, _ string, _ bool) (config.WorkScores, error) {
		return config.WorkScores{Matches: map[string]float64{"art": .98}, Preferences: map[string]map[string]float64{"art": {config.Flux3ModelID: .97}}}, nil
	})
	var calls []admitCall
	// The selected candidate decides: flux3 first keeps only flux3, at 512.
	narrow := fakeAdmitter{calls: &calls, fn: func(preview bool, candidates []string) (Admission, error) {
		if len(candidates) > 1 && candidates[0] == config.Flux3ModelID {
			return Admission{Candidates: candidates[:1], Extension: json.RawMessage(`{"size":512}`)}, nil
		}
		return Admission{Candidates: candidates, Extension: json.RawMessage(`{"size":1024}`)}, nil
	}}
	e := New(vote)
	e.Admitters = map[string]Admitter{config.ImageGeneration: narrow}
	d := e.Route(context.Background(), c, newTurn(t, "Draw a poster."))
	if d.SelectedCandidate != config.Flux3ModelID || !slices.Equal(d.Chain, []string{config.Flux3ModelID}) || !slices.Equal(d.EligibleModels, []string{config.Flux3ModelID}) || d.ImageSize() != 512 {
		t.Fatalf("decision %+v", d)
	}
	last := calls[len(calls)-1]
	if len(calls) != 3 || !slices.Equal(last.candidates, []string{config.Flux3ModelID, config.MingModelID}) || last.preview {
		t.Fatalf("admit calls %+v", calls)
	}
	// A second admission that drops the selected candidate leaves the
	// turn undecided.
	gone := fakeAdmitter{fn: func(preview bool, candidates []string) (Admission, error) {
		if len(candidates) > 1 {
			return Admission{Candidates: []string{}}, nil
		}
		return Admission{Candidates: candidates}, nil
	}}
	e.Admitters = map[string]Admitter{config.ImageGeneration: gone}
	if d = e.Route(context.Background(), c, newTurn(t, "Draw a poster.")); d.Destination == Local || d.SelectedCandidate != "" || !d.Fallback {
		t.Fatalf("undecided decision %+v", d)
	}
}

// A preview keeps the admission's extension and readiness: unknown
// readiness gives the pending-readiness reason. A routed turn keeps no
// extension from the first admissions when the vote does not decide.
func TestAdmitterPreviewReadiness(t *testing.T) {
	c := imageTextFixture(t)
	c.WorkTypes = c.WorkTypes[:1]
	setTestAdmitter(t, admitAll(nil))
	p := PreviewRules(c, newTurn(t, "Draw a fox."))
	if p.Destination != Pending || p.WorkerReadiness() != "unknown" || p.Reason != "Eligible image candidate; worker readiness and decision pending" || !slices.Contains(p.EligibleModels, config.MingModelID) {
		t.Fatalf("preview %+v", p)
	}
	e := New(workVote(func(context.Context, config.Model, []config.WorkType, string, bool) (config.WorkScores, error) {
		return config.WorkScores{}, errors.New("voter down")
	}))
	if d := e.Route(context.Background(), c, newTurn(t, "Draw a fox.")); d.Destination == Local || d.Extensions != nil {
		t.Fatalf("undecided decision carries an extension: %+v", d)
	}
}
