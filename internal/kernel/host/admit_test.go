package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/router"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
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

// admitGenerator is a generate.v1 generator whose admit keeps every
// candidate and records the value its ctx carries under ctxKey.
type admitGenerator struct {
	generator
	seen chan any
}

type ctxKey struct{}

func (g *admitGenerator) Admit(ctx context.Context, req generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	g.seen <- ctx.Value(ctxKey{})
	return generatev1.AdmitReply{Candidates: req.Candidates}, nil
}

// CallAdmitter calls a generator's admit through the broker with the
// admit labels: a plugin without LocalVerified never sees a private turn.
func TestCallAdmitterCarriesLabels(t *testing.T) {
	body, _ := json.Marshal(ir.Object{"model": "auto", "messages": []ir.Object{{"role": "user", "content": "Draw a fox."}}})
	req, err := ir.Parse("chat", body, "codex", "/repo", "")
	if err != nil {
		t.Fatal(err)
	}
	w := config.WorkType{ID: "art", Capability: config.ImageGeneration}
	entry := func(id string, loc slots.Locality, g *admitGenerator) loader.Entry {
		p := &plugin{id: id, register: func(r sdk.Registrar) error { return generatev1.Slot.Contribute(r, g) }}
		return host.Entry(loader.Entry{ID: id, Tier: slots.Private, Grants: []slots.Grant{broker.PromptRead, broker.PromptPrivate, broker.WorkspaceRead}, Locality: loc}, p, host.Env{Home: t.TempDir()})
	}
	local := &admitGenerator{generator: generator{capability: "x.local"}, seen: make(chan any, 4)}
	remote := &admitGenerator{generator: generator{capability: "x.remote"}, seen: make(chan any, 4)}
	l := load(t, kernelEntry(), entry("local", slots.LocalVerified, local), entry("remote", slots.Network, remote))
	kernel, _ := l.Client(slots.Kernel)

	a := host.CallAdmitter(kernel, "local", func(ctx context.Context) context.Context { return context.WithValue(ctx, ctxKey{}, "prepared") })
	if a.Namespace() != "local" {
		t.Fatal(a.Namespace())
	}
	adm, err := a.Admit(context.Background(), req, router.Decision{Private: true}, false, w, []string{"m"})
	if err != nil || !slices.Equal(adm.Candidates, []string{"m"}) {
		t.Fatalf("admission %+v, %v", adm, err)
	}
	if v := <-local.seen; v != "prepared" {
		t.Fatalf("admit ctx carried %v", v)
	}

	r := host.CallAdmitter(kernel, "remote", nil)
	if _, err := r.Admit(context.Background(), req, router.Decision{}, false, w, []string{"m"}); err != nil {
		t.Fatalf("ordinary turn: %v", err)
	}
	<-remote.seen
	if _, err := r.Admit(context.Background(), req, router.Decision{Private: true}, false, w, []string{"m"}); !errors.Is(err, broker.ErrLabelDenied) {
		t.Fatalf("private turn to a network plugin: err = %v", err)
	}
	if len(remote.seen) != 0 {
		t.Fatal("the network plugin saw the private turn")
	}
}
