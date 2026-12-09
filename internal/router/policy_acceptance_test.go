package router

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
)

func TestWorkerPreviewRegistryAndOutputIntent(t *testing.T) {
	third := config.GeneratorModel{ID: "trusted/third-test", Protocol: "testworker", WireModel: "test/model", Capability: config.ImageGeneration}
	if err := config.RegisterGeneratorModel(third); err != nil {
		t.Fatal(err)
	}
	if err := config.RegisterGeneratorModel(third); err != nil {
		t.Fatal("same registration should be idempotent", err)
	}
	invalid := third
	invalid.ID, invalid.Protocol = "trusted/third-invalid", "chat"
	if config.RegisterGeneratorModel(invalid) == nil {
		t.Fatal("unsupported worker protocol")
	}
	// The preview and size cases moved with the image logic to
	// TestImagesAdmit in internal/plugins/private/images (C2 Phase 7). The
	// router half: a registered worker's model is a local image candidate
	// that reaches the admitter in a preview.
	var calls []admitCall
	setTestAdmitter(t, admitAll(&calls))
	c := nestedImageFixture(third.ID)
	p := PreviewRules(c, newTurn(t, "Design a 512 px logo"))
	if p.Destination != Pending || p.WorkerReadiness() != "unknown" || p.DecisionBackend != "" || !slices.Contains(p.EligibleModels, third.ID) {
		t.Errorf("preview: %+v", p)
	}
	if len(calls) != 1 || !calls[0].preview || !slices.Equal(calls[0].candidates, []string{third.ID}) {
		t.Errorf("admit calls %+v", calls)
	}
}
func nestedImageFixture(id string) *config.Config {
	c := nativeConfig()
	c.Models[id], _ = config.ImageModel(id)
	c.WorkTypes = []config.WorkType{{ID: "art", Name: "Art", Description: "Generate images", Enabled: true, Capability: config.ImageGeneration, Candidates: []config.WorkCandidate{{Model: id}}}}
	c.Rules = []config.Rule{{Name: "Design", Enabled: true, Harness: "codex", Keywords: []string{"logo"}, Target: "art"}}
	return c
}

func TestPrivateRuleVotersShareOnlyEligibleBudget(t *testing.T) {
	c := nativeConfig()
	local := c.Decision[0]
	m := c.Models[local]
	m.Local = false
	m.URL = "https://example.invalid"
	c.Models["remote"] = m
	c.Decision = []string{local, "remote", "remote"}
	c.DecisionTimeout = 900
	c.Rules = []config.Rule{{Name: "Rewrite", Enabled: true, Harness: "codex", Target: c.Tiers["default"][0]}}
	calls := 0
	e := New(confirmFunc(func(ctx context.Context, m config.Model, _ config.Rule, _ string, priv bool) (bool, float64, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || !m.Local || !priv || time.Until(deadline) < 600*time.Millisecond {
			t.Fatalf("private voter got %v, local=%v", time.Until(deadline), m.Local)
		}
		return true, .95, nil
	}))
	d := e.Route(context.Background(), c, newTurn(t, "@private rewrite"))
	if calls != 1 || d.Destination != Local || e.RemoteDecisions.Load() != 0 {
		t.Fatal(d, calls)
	}
}
func TestAmbiguityMarginAndScoreExplanation(t *testing.T) {
	c := workFixture()
	other := c.WorkTypes[0]
	other.ID = "summarize"
	other.Name = "Summarize"
	c.WorkTypes = append(c.WorkTypes, other)
	c.WorkTypeMargin = .1
	e := New(workVote(func(context.Context, config.Model, []config.WorkType, string, bool) (config.WorkScores, error) {
		return config.WorkScores{Matches: map[string]float64{"translate": .92, "summarize": .88}}, nil
	}))
	for _, tc := range []struct{ prompt, outcome string }{{"Translate the poem", Provider}, {"@private Translate the poem", Block}} {
		d := e.Route(context.Background(), c, newTurn(t, tc.prompt))
		if d.Destination != tc.outcome || len(d.LeadingScores) != 2 || d.LeadingScores[0] != (WorkScore{"translate", .92}) || d.LeadingScores[1] != (WorkScore{"summarize", .88}) {
			t.Fatal(d)
		}
	}
	c.WorkTypeMargin = .02
	if d := e.Route(context.Background(), c, newTurn(t, "Translate the poem")); d.Destination != Local || d.WorkType != "translate" {
		t.Fatal(d)
	}
}
func TestProviderFixtureChangesScorecardAndHonorsLabels(t *testing.T) {
	c := nativeConfig()
	generation := c.Tiers["default"][0]
	c.Rules = []config.Rule{{Name: "Draft", Enabled: true, Harness: "codex", Keywords: []string{"draft"}, Target: generation}}
	calls := 0
	v := confirmFunc(func(ctx context.Context, m config.Model, rule config.Rule, p string, priv bool) (bool, float64, error) {
		calls++
		if !m.Local {
			t.Fatal("private fixture sent to remote voter")
		}
		return true, .99, nil
	})
	raw := []byte(fmt.Sprintf(`{"name":"positive","prompt":"draft","harness":"codex","expected_destination":"local","expected_model":%q}
{"name":"handoff","prompt":"ordinary","expected_destination":"provider"}
{"name":"private","prompt":"ordinary","private":true,"expected_destination":"block"}`, generation))
	scored, err := Evaluate(context.Background(), c, v, raw)
	if err != nil || !scored.Passed || len(scored.Cases) != 3 || scored.DecisionCalls != 1 || scored.PrivateBlocks != 1 || scored.FalseLocalOffloads != 0 || scored.MissedMatches != 0 || calls != 1 {
		t.Fatal(scored, err)
	}
	changed := []byte(`{"name":"false offload","prompt":"draft","harness":"codex","expected_destination":"provider"}
{"name":"missed match","prompt":"ordinary","expected_destination":"local"}`)
	failures, err := Evaluate(context.Background(), c, v, changed)
	if err != nil || failures.Passed || failures.FalseLocalOffloads != 1 || failures.MissedMatches != 1 || len(failures.Cases) != 2 || calls != 2 {
		t.Fatal(failures, err)
	}
	if _, err = Evaluate(context.Background(), c, v, []byte(strings.Replace(string(changed), "expected_destination", "expectation", 1))); err == nil {
		t.Fatal("misspelled label accepted")
	}
}
