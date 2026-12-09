package ingress

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
)

func capabilityLog(t *testing.T) *telemetry.Store {
	t.Helper()
	log, err := telemetry.Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	return log
}

func capabilityRequest(t *testing.T) *ir.Request {
	t.Helper()
	req, err := ir.Parse("chat", []byte(`{"model":"auto","messages":[{"role":"user","content":"hi"}]}`), "codex", receiptWorkspace(t), "")
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// Every Server a test can build: one from New, and literals with and without a registry.
func capabilityServers(t *testing.T) map[string]*Server {
	t.Helper()
	log := capabilityLog(t)
	built := New(&config.Store{}, t.TempDir(), "token", log)
	t.Cleanup(built.Close)
	return map[string]*Server{"New": built, "literal": {Log: log}}
}

// New registers only the built-in text generator and no image queue: the
// images plugin's generator and queue come from cmd (C2 Phase 10), and
// the server has no queue field at all (TestIngressNoMedia).
func TestNewRegistersText(t *testing.T) {
	s := New(&config.Store{}, t.TempDir(), "token", capabilityLog(t))
	defer s.Close()
	for _, name := range []string{"", config.TextGeneration} {
		if _, ok := s.capabilities.Lookup(name); !ok {
			t.Fatalf("New did not register %q", name)
		}
	}
	if _, ok := s.capabilities.Lookup(config.ImageGeneration); ok {
		t.Fatal("New registered an image generator")
	}
}

// With no image generator, a local image decision on the gateway keeps the
// text path; the 409 comes with the images plugin's gateway_refusal (see
// TestGenerateKernelWritesReply and cmd's TestCharacterizationGatewayRefusal).
func TestGatewayImageWithoutGenerator(t *testing.T) {
	for name, s := range capabilityServers(t) {
		w := httptest.NewRecorder()
		d := router.Decision{Destination: router.Local, Tier: "draw", Capability: config.ImageGeneration, Chain: []string{"image"}}
		s.execute(w, context.Background(), capabilityRequest(t), config.Unconfigured(), d, nil, time.Now())
		if w.Code == http.StatusConflict {
			t.Fatalf("%s: gateway image answered %d %s", name, w.Code, w.Body)
		}
	}
}

func TestEmptyCapabilityReachesTextOnGateway(t *testing.T) {
	for name, s := range capabilityServers(t) {
		for _, capability := range []string{"", config.TextGeneration} {
			// An empty chain stops the text path before any upstream call.
			w := httptest.NewRecorder()
			d := router.Decision{Destination: router.Local, Tier: "worker", Capability: capability}
			s.execute(w, context.Background(), capabilityRequest(t), config.Unconfigured(), d, nil, time.Now())
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "no compatible backend for worker") {
				t.Fatalf("%s %q: gateway answered %d %s", name, capability, w.Code, w.Body)
			}
		}
	}
}

func nativeDispatch(t *testing.T, s *Server, capability string) NativeResult {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/_router/native-turn", nil)
	turn := NativeTurn{Version: 1, Harness: "codex", Prompt: "hi"}
	d := router.Decision{Destination: router.Local, Tier: "worker", Capability: capability}
	s.dispatchNative(w, r, turn, capabilityRequest(t), config.Unconfigured(), d, time.Now())
	var result NativeResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestEmptyCapabilityReachesTextOnNative(t *testing.T) {
	for name, s := range capabilityServers(t) {
		for _, capability := range []string{"", config.TextGeneration} {
			// The text executor ran: the gateway path answered 503 for the empty chain.
			got := nativeDispatch(t, s, capability)
			if got.Action != router.Block || !strings.HasPrefix(got.Text, "Local generation failed.") {
				t.Fatalf("%s %q: native returned %+v", name, capability, got)
			}
		}
	}
}

func TestUnregisteredCapabilityBlocksNativeTurn(t *testing.T) {
	for name, s := range capabilityServers(t) {
		got := nativeDispatch(t, s, "audio.transcribe")
		if got.Action != router.Block || got.Text != "No executor for capability audio.transcribe" {
			t.Fatalf("%s: native returned %+v", name, got)
		}
	}
}
