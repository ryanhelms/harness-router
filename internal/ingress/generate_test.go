package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/capability"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
)

// countingGenerator wraps a generator handler and counts the run calls
// that reach it.
type countingGenerator struct {
	handler broker.Handler
	runs    atomic.Int32
}

func (g *countingGenerator) handle(ctx context.Context, req any) (any, error) {
	if r, ok := req.(generateRequest); ok && r.Method == generateRun {
		g.runs.Add(1)
	}
	return g.handler(ctx, req)
}

// fakeGenerator serves one capability and answers every run with result.
func fakeGenerator(capability, refusal string, result any) broker.Handler {
	return func(_ context.Context, req any) (any, error) {
		r, ok := req.(generateRequest)
		if !ok {
			return nil, errors.New("unexpected request")
		}
		if r.Method == generateDescribe {
			return generateDescription{Capability: capability, GatewayRefusal: refusal}, nil
		}
		return result, nil
	}
}

type genPlugin struct {
	entry     loader.Entry
	generator *countingGenerator
}

func generatorPlugin(id string, tier slots.Tier, grants []slots.Grant, loc slots.Locality, h broker.Handler) genPlugin {
	g := &countingGenerator{handler: h}
	return genPlugin{
		entry: loader.Entry{ID: id, Tier: tier, Grants: grants, Locality: loc, Register: func(r *loader.Registrar) error {
			return r.Contribute(kernelslots.Generate, broker.Handler(g.handle))
		}},
		generator: g,
	}
}

// loadGenerators loads the kernel slot table and plugins, and selects one
// generator per capability.
func loadGenerators(t *testing.T, plugins ...genPlugin) (*Generators, error) {
	t.Helper()
	entries := []loader.Entry{{ID: slots.Kernel, Tier: slots.Internal, Register: kernelslots.Declare}}
	for _, p := range plugins {
		entries = append(entries, p.entry)
	}
	l, err := loader.Load(entries, config.Plugins{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return SelectGenerators(l)
}

func generateServer(t *testing.T, plugins ...genPlugin) (*Server, *telemetry.Store) {
	t.Helper()
	log, err := telemetry.Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	s := New(&config.Store{}, t.TempDir(), "token", log)
	t.Cleanup(s.Close)
	g, err := loadGenerators(t, plugins...)
	if err != nil {
		t.Fatal(err)
	}
	s.UseGenerators(g)
	return s, log
}

func generateRequestFor(t *testing.T) *ir.Request {
	t.Helper()
	cwd, err := canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	req, err := ir.Parse("chat", []byte(`{"model":"auto","messages":[{"role":"user","content":"hi"}]}`), "codex", cwd.Cwd, "")
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func dispatch(t *testing.T, s *Server, d router.Decision) NativeResult {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/_router/native-turn", nil)
	turn := NativeTurn{Version: 1, Harness: "codex", Prompt: "hi", RequestID: "generate-test"}
	s.dispatchNative(w, r, turn, generateRequestFor(t), config.Unconfigured(), d, time.Now())
	if w.Code != http.StatusOK {
		t.Fatalf("native dispatch answered %d %s", w.Code, w.Body)
	}
	var result NativeResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func local(capability string, private bool) router.Decision {
	d := router.Decision{Destination: router.Local, Tier: "worker", Capability: capability, Private: private}
	if private {
		d.Tier = "private"
	}
	return d
}

func TestGenerateDeliversOnlyToSelected(t *testing.T) {
	text := generatorPlugin(TextGenerator, slots.Internal, nil, slots.LocalVerified, generateText)
	image := generatorPlugin("image", slots.Internal, nil, slots.LocalVerified,
		fakeGenerator(config.ImageGeneration, "", NativeResult{Version: 1, Action: router.Block, Text: "no worker"}))
	fake := generatorPlugin("fake", slots.ThirdParty, []slots.Grant{broker.PromptRead}, slots.Network,
		fakeGenerator("audio.transcribe", "", NativeResult{Version: 1, Action: router.Local, Text: "fake"}))
	s, _ := generateServer(t, text, image, fake)

	runs := func() [3]int32 {
		return [3]int32{text.generator.runs.Load(), image.generator.runs.Load(), fake.generator.runs.Load()}
	}
	for _, capability := range []string{"", config.TextGeneration} {
		before := runs()
		got := dispatch(t, s, local(capability, false))
		if got.Action != router.Block || !strings.HasPrefix(got.Text, "Local generation failed.") {
			t.Fatalf("text turn %q returned %+v", capability, got)
		}
		if after := runs(); after != [3]int32{before[0] + 1, before[1], before[2]} {
			t.Fatalf("text turn %q runs = %v, before %v", capability, after, before)
		}
	}

	before := runs()
	got := dispatch(t, s, local(config.ImageGeneration, false))
	if got.Action != router.Block {
		t.Fatalf("image turn without a worker returned %+v", got)
	}
	if after := runs(); after != [3]int32{before[0], before[1] + 1, before[2]} {
		t.Fatalf("image turn runs = %v, before %v", after, before)
	}
	if n := fake.generator.runs.Load(); n != 0 {
		t.Fatalf("the unselected generator received %d runs", n)
	}
}

func TestGenerateCarriesPrivateLabel(t *testing.T) {
	result := NativeResult{Version: 1, Action: router.Local, Text: "generated"}
	// localOnly holds prompt.read and runs in process, but has no
	// prompt.private grant. network holds both grants but may reach the
	// network. trusted holds both and is LocalVerified. blind holds none.
	localOnly := generatorPlugin("localonly", slots.Private, []slots.Grant{broker.PromptRead}, slots.LocalVerified, fakeGenerator("x.local", "", result))
	network := generatorPlugin("network", slots.Private, []slots.Grant{broker.PromptRead, broker.PromptPrivate}, slots.Network, fakeGenerator("x.network", "", result))
	trusted := generatorPlugin("trusted", slots.Private, []slots.Grant{broker.PromptRead, broker.PromptPrivate}, slots.LocalVerified, fakeGenerator("x.trusted", "", result))
	blind := generatorPlugin("blind", slots.ThirdParty, nil, slots.Network, fakeGenerator("x.blind", "", result))
	s, log := generateServer(t, localOnly, network, trusted, blind)

	cases := []struct {
		name       string
		plugin     genPlugin
		capability string
		private    bool
		runs       bool
	}{
		{"prompt without private grant, ordinary turn", localOnly, "x.local", false, true},
		{"prompt without private grant, private turn", localOnly, "x.local", true, false},
		{"network generator, ordinary turn", network, "x.network", false, true},
		{"network generator, private turn", network, "x.network", true, false},
		{"trusted generator, private turn", trusted, "x.trusted", true, true},
		{"no prompt grant, ordinary turn", blind, "x.blind", false, false},
		{"no prompt grant, private turn", blind, "x.blind", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events, stop := log.Subscribe(telemetry.Filter{})
			defer stop()
			before := tc.plugin.generator.runs.Load()
			got := dispatch(t, s, local(tc.capability, tc.private))
			ran := tc.plugin.generator.runs.Load() != before
			if ran != tc.runs {
				t.Fatalf("generator ran = %v, want %v", ran, tc.runs)
			}
			if tc.runs {
				if got != result {
					t.Fatalf("kernel wrote %+v, want the generator's %+v", got, result)
				}
				return
			}
			if got.Action != router.Block || got.Text != generatorRefused {
				t.Fatalf("refused generator: kernel wrote %+v", got)
			}
			select {
			case e := <-events:
				if e.Status != http.StatusForbidden || e.PrivacyBlocked != tc.private {
					t.Fatalf("refused generator event = status %d, privacy blocked %v", e.Status, e.PrivacyBlocked)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no event for the refused generator")
			}
		})
	}
	if n := blind.generator.runs.Load(); n != 0 {
		t.Fatalf("generator without prompt.read received %d runs", n)
	}
}

func TestGenerateKernelWritesReply(t *testing.T) {
	result := NativeResult{Version: 1, Action: router.Local, Text: "from the generator", JobID: "job-1", JobURL: "http://127.0.0.1/job-1"}
	good := generatorPlugin("good", slots.Internal, nil, slots.LocalVerified, fakeGenerator("x.good", "Refused by x.good", result))
	wrong := generatorPlugin("wrong", slots.Internal, nil, slots.LocalVerified, fakeGenerator("x.wrong", "", "not a native result"))
	image := sdkGenerator(t, "images", slots.Private, trusted, slots.LocalVerified, &fakeSDKGenerator{
		describe: generatev1.DescribeReply{Capability: config.ImageGeneration, Models: []generatev1.Model{}, GatewayRefusal: ptr("Image jobs require a native harness submission with a working directory")},
	})
	s, _ := generateServer(t, good, wrong, image)

	if got := dispatch(t, s, local("x.good", false)); got != result {
		t.Fatalf("kernel wrote %+v, want %+v", got, result)
	}
	if got := dispatch(t, s, local("x.wrong", false)); got.Action != router.Block || got.Text != generatorFailed {
		t.Fatalf("a reply that is not a native result gave %+v", got)
	}

	// The gateway answers 409 with the generator's gateway_refusal.
	w := httptest.NewRecorder()
	s.execute(w, context.Background(), generateRequestFor(t), config.Unconfigured(), local("x.good", false), nil, time.Now())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Refused by x.good") {
		t.Fatalf("gateway answered %d %s", w.Code, w.Body)
	}
	// An SDK generator's gateway_refusal reaches the gateway too.
	w = httptest.NewRecorder()
	s.execute(w, context.Background(), generateRequestFor(t), config.Unconfigured(), local(config.ImageGeneration, false), nil, time.Now())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Image jobs require a native harness submission with a working directory") {
		t.Fatalf("gateway image answered %d %s", w.Code, w.Body)
	}
}

func TestGenerateSelectionFailsAtLoad(t *testing.T) {
	text := generatorPlugin(TextGenerator, slots.Internal, nil, slots.LocalVerified, generateText)
	second := generatorPlugin("second", slots.Internal, nil, slots.LocalVerified, fakeGenerator(config.TextGeneration, "", nil))
	if _, err := loadGenerators(t, text, second); !errors.Is(err, capability.ErrDuplicate) {
		t.Fatalf("two text generators: err = %v, want ErrDuplicate", err)
	}

	broken := generatorPlugin("broken", slots.Internal, nil, slots.LocalVerified, func(context.Context, any) (any, error) {
		return nil, errors.New("describe failed")
	})
	if _, err := loadGenerators(t, broken); err == nil {
		t.Fatal("a generator whose describe fails was selected")
	}
	bad := generatorPlugin("bad", slots.Internal, nil, slots.LocalVerified, fakeGenerator("", "", nil))
	if _, err := loadGenerators(t, bad); !errors.Is(err, capability.ErrName) {
		t.Fatalf("a generator without a capability: err = %v, want ErrName", err)
	}

	twice := loader.Entry{ID: "twice", Tier: slots.Internal, Register: func(r *loader.Registrar) error {
		if err := r.Contribute(kernelslots.Generate, broker.Handler(fakeGenerator("x.one", "", nil))); err != nil {
			return err
		}
		return r.Contribute(kernelslots.Generate, broker.Handler(fakeGenerator("x.two", "", nil)))
	}}
	if _, err := loadGenerators(t, genPlugin{entry: twice}); err == nil {
		t.Fatal("a plugin with two generators was selected; only the first could ever be called")
	}
}

// A generator that ignores its deadline cannot hold the turn: the kernel
// passes a deadline into the call and answers when it passes.
func TestGenerateDeadline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	slow := generatorPlugin("slow", slots.Internal, nil, slots.LocalVerified, func(_ context.Context, req any) (any, error) {
		if req.(generateRequest).Method == generateDescribe {
			return generateDescription{Capability: "x.slow"}, nil
		}
		<-release
		return NativeResult{Version: 1, Action: router.Local, Text: "late"}, nil
	})
	s, _ := generateServer(t, slow)
	s.FirstOutputBudget = time.Millisecond
	s.StreamIdleTimeout = time.Millisecond
	margin := generateMargin
	generateMargin = 20 * time.Millisecond
	defer func() { generateMargin = margin }()
	if got := dispatch(t, s, local("x.slow", false)); got.Action != router.Block || got.Text != generatorFailed {
		t.Fatalf("slow generator gave %+v", got)
	}
}
