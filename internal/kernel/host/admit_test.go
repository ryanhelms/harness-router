package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
)

func TestAdmitterAdaptsGenerateAdmit(t *testing.T) {
	body, _ := json.Marshal(ir.Object{"model": "auto", "messages": []ir.Object{{"role": "user", "content": "Draw a fox."}}})
	req, err := ir.Parse("chat", body, "codex", "/repo", "")
	if err != nil {
		t.Fatal(err)
	}
	w := config.WorkType{ID: "art", Capability: config.ImageGeneration, PositiveExamples: []string{"Draw a cat."}}
	var got generatev1.AdmitRequest
	unknown := generatev1.ReadinessUnknown
	yes := true
	a := host.Admitter("images", func(_ context.Context, r generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
		got = r
		return generatev1.AdmitReply{Candidates: []generatev1.ModelID{"mlx/ming"}, Readiness: &unknown, DeclineTurn: &yes, Extension: json.RawMessage(`{"size":1024}`)}, nil
	})
	if a.Namespace() != "images" {
		t.Fatal(a.Namespace())
	}
	adm, err := a.Admit(context.Background(), req, router.Decision{Private: true, MatchedRule: "Design"}, true, w, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Facts != (generatev1.PromptFacts{Prompt: "Draw a fox.", Private: true, MatchedRule: true, Preview: true}) || got.WorkType.ID != "art" || got.Candidates == nil || len(got.Candidates) != 0 || !slices.Equal(got.WorkType.PositiveExamples, w.PositiveExamples) {
		t.Fatalf("request %+v", got)
	}
	if !slices.Equal(adm.Candidates, []string{"mlx/ming"}) || adm.Readiness != "unknown" || !adm.DeclineTurn || string(adm.Extension) != `{"size":1024}` {
		t.Fatalf("admission %+v", adm)
	}
	// A failing admit and an invalid reply fail the admission.
	failing := host.Admitter("images", func(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
		return generatev1.AdmitReply{}, errors.New("broken")
	})
	invalid := host.Admitter("images", func(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
		return generatev1.AdmitReply{}, nil // candidates must not be null
	})
	for _, b := range []router.Admitter{failing, invalid} {
		if _, err := b.Admit(context.Background(), req, router.Decision{}, false, w, []string{"mlx/ming"}); err == nil {
			t.Fatal("bad admission accepted")
		}
	}
}
