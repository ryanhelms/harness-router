package ingress

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/config/configtest"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// trusted are the grants of a plugin trusted with private turns.
var trusted = []slots.Grant{broker.PromptRead, broker.PromptPrivate, broker.WorkspaceRead}

func ptr[T any](v T) *T { return &v }

// fakeSDKGenerator is a generate.v1 generator. It answers describe with
// describe and run with run, and keeps the run requests it received.
type fakeSDKGenerator struct {
	describe generatev1.DescribeReply
	run      generatev1.RunReply

	mu   sync.Mutex
	runs []generatev1.RunRequest
}

func (g *fakeSDKGenerator) Describe(context.Context, generatev1.DescribeRequest) (generatev1.DescribeReply, error) {
	return g.describe, nil
}

func (g *fakeSDKGenerator) Admit(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	return generatev1.AdmitReply{Candidates: []generatev1.ModelID{}}, nil
}

func (g *fakeSDKGenerator) Run(_ context.Context, req generatev1.RunRequest) (generatev1.RunReply, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.runs = append(g.runs, req)
	return g.run, nil
}

func (g *fakeSDKGenerator) received() []generatev1.RunRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]generatev1.RunRequest(nil), g.runs...)
}

// sdkPlugin is an SDK plugin with one generator.
type sdkPlugin struct {
	id string
	g  generatev1.Generator
}

func (p sdkPlugin) Manifest() sdk.Manifest {
	return sdk.Manifest{ID: wire.PluginID(p.id), Version: "1.0.0", Schema: wire.SchemaVersionValue}
}

func (p sdkPlugin) Register(r sdk.Registrar) error { return generatev1.Slot.Contribute(r, p.g) }

// sdkGenerator returns an SDK generator plugin loaded through the kernel
// host, as cmd loads one.
func sdkGenerator(t *testing.T, id string, tier slots.Tier, grants []slots.Grant, loc slots.Locality, g generatev1.Generator) genPlugin {
	t.Helper()
	e := host.Entry(loader.Entry{ID: id, Tier: tier, Grants: grants, Locality: loc}, sdkPlugin{id: id, g: g}, host.Env{Home: t.TempDir()})
	return genPlugin{entry: e, generator: &countingGenerator{}}
}

func nextEvent(t *testing.T, events <-chan telemetry.Event) telemetry.Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
		return telemetry.Event{}
	}
}

// An SDK generator gets a generate.v1 run envelope with the turn as the
// harness sent it; the kernel maps its reply to the native result and
// records the event with the reply's status and extension.
func TestGenerateSDKRun(t *testing.T) {
	g := &fakeSDKGenerator{
		describe: generatev1.DescribeReply{Capability: "x.pics", Models: []generatev1.Model{}},
		run: generatev1.RunReply{
			Action: generatev1.ActionLocal, Text: ptr("queued"), Status: http.StatusAccepted,
			Job: &generatev1.Job{ID: "job-1", URL: ptr("http://127.0.0.1/job-1")}, Extension: json.RawMessage(`{"job_id":"job-1"}`),
		},
	}
	s, log := generateServer(t, sdkGenerator(t, "images", slots.Private, trusted, slots.LocalVerified, g))
	for _, private := range []bool{false, true} {
		events, stop := log.Subscribe(telemetry.Filter{})
		d := local("x.pics", private)
		d.SelectedCandidate, d.Chain, d.WorkType = "pics/one", []string{"pics/one"}, "art"
		d.Extensions = map[string]json.RawMessage{"images": json.RawMessage(`{"size":512}`)}
		got := dispatch(t, s, d)
		want := NativeResult{Version: 1, Action: router.Local, Text: "queued", JobID: "job-1", JobURL: "http://127.0.0.1/job-1"}
		if got != want {
			t.Fatalf("private=%v: kernel wrote %+v, want %+v", private, got, want)
		}
		runs := g.received()
		run := runs[len(runs)-1]
		if run.Request.Prompt != "hi" || run.Request.Harness != "codex" || run.Request.Cwd == "" || run.Request.RequestID == nil || *run.Request.RequestID != "generate-test" ||
			run.Decision.Capability != "x.pics" || run.Decision.SelectedCandidate != "pics/one" || run.Decision.Private != private {
			t.Fatalf("private=%v: run request %+v", private, run)
		}
		e := nextEvent(t, events)
		stop()
		wantExt := `{"job_id":"job-1","size":512}`
		if private {
			wantExt = `{"job_id":"job-1"}`
		}
		if e.Status != http.StatusAccepted || e.Backend != "pics/one" || e.WorkType != "art" || len(e.Extensions) != 1 || string(e.Extensions["images"]) != wantExt {
			t.Fatalf("private=%v: event status %d backend %q extensions %s", private, e.Status, e.Backend, e.Extensions["images"])
		}
	}
}

// The run call carries the prompt, private and workspace-path labels: an
// SDK generator without workspace.read never sees a turn with a working
// directory, and the kernel records the refusal.
func TestGenerateSDKLabels(t *testing.T) {
	result := generatev1.RunReply{Action: generatev1.ActionLocal, Text: ptr("ran"), Status: 200}
	blind := &fakeSDKGenerator{describe: generatev1.DescribeReply{Capability: "x.blind", Models: []generatev1.Model{}}, run: result}
	s, log := generateServer(t, sdkGenerator(t, "blind", slots.Private, []slots.Grant{broker.PromptRead, broker.PromptPrivate}, slots.LocalVerified, blind))
	events, stop := log.Subscribe(telemetry.Filter{})
	defer stop()
	if got := dispatch(t, s, local("x.blind", false)); got.Action != router.Block || got.Text != generatorRefused {
		t.Fatalf("kernel wrote %+v", got)
	}
	if n := len(blind.received()); n != 0 {
		t.Fatalf("the generator received %d runs", n)
	}
	if e := nextEvent(t, events); e.Status != http.StatusForbidden {
		t.Fatalf("refusal event status %d", e.Status)
	}
}

// Startup fails when an SDK generator describes a model the catalog does
// not hold exactly as described.
func TestGenerateSDKCatalogCheck(t *testing.T) {
	configtest.RegisterImageFixtures(t)
	ming := generatev1.Model{ID: config.MingModelID, Protocol: "ming", WireModel: config.MingWireModel}
	describe := func(models ...generatev1.Model) *fakeSDKGenerator {
		return &fakeSDKGenerator{describe: generatev1.DescribeReply{Capability: config.ImageGeneration, Models: models}}
	}
	if _, err := loadGenerators(t, sdkGenerator(t, "images", slots.Private, trusted, slots.LocalVerified, describe(ming))); err != nil {
		t.Fatalf("a generator matching the catalog: %v", err)
	}
	wrong := ming
	wrong.WireModel = "other/wire"
	for name, m := range map[string]generatev1.Model{
		"unknown model":      {ID: "test/not-in-catalog", Protocol: "nothing", WireModel: "nothing"},
		"another wire model": wrong,
	} {
		if _, err := loadGenerators(t, sdkGenerator(t, "images", slots.Private, trusted, slots.LocalVerified, describe(m))); err == nil || !strings.Contains(err.Error(), "catalog") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	// A model of another capability does not match either.
	other := describe(ming)
	other.describe.Capability = "x.other"
	if _, err := loadGenerators(t, sdkGenerator(t, "images", slots.Private, trusted, slots.LocalVerified, other)); err == nil {
		t.Fatal("a model described under another capability was accepted")
	}
}

// An SDK generator's invalid reply fails the turn; the gateway answers
// with its gateway_refusal.
func TestGenerateSDKInvalidReplyAndRefusal(t *testing.T) {
	bad := &fakeSDKGenerator{
		describe: generatev1.DescribeReply{Capability: "x.bad", Models: []generatev1.Model{}, GatewayRefusal: ptr("Refused by x.bad")},
		run:      generatev1.RunReply{Action: "maybe", Status: 200},
	}
	s, _ := generateServer(t, sdkGenerator(t, "bad", slots.Private, trusted, slots.LocalVerified, bad))
	if got := dispatch(t, s, local("x.bad", false)); got.Action != router.Block || got.Text != generatorFailed {
		t.Fatalf("an invalid reply gave %+v", got)
	}
	w := httptest.NewRecorder()
	s.execute(w, context.Background(), generateRequestFor(t), config.Unconfigured(), local("x.bad", false), nil, time.Now())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Refused by x.bad") {
		t.Fatalf("gateway answered %d %s", w.Code, w.Body)
	}
}
