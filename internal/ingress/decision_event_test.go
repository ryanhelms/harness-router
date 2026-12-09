package ingress

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/router"
)

func TestDecisionEventCopiesExtensions(t *testing.T) {
	ext := map[string]json.RawMessage{"images": json.RawMessage(`{"job_id":"j-1"}`)}
	d := router.Decision{Stage: "A", Tier: "coding", Destination: router.Local, Extensions: ext}
	ev := decisionEvent(&ir.Request{Cwd: "/tmp/repo"}, d, time.Now())
	if len(ev.Extensions) != 1 || string(ev.Extensions["images"]) != `{"job_id":"j-1"}` {
		t.Fatalf("extensions not copied: %v", ev.Extensions)
	}
}

func TestPrivateDecisionEventRecordsNoExtensions(t *testing.T) {
	ext := map[string]json.RawMessage{"images": json.RawMessage(`{"prompt":"secret"}`)}
	for name, d := range map[string]router.Decision{
		"private flag":  {Stage: "A", Tier: "coding", Private: true, Destination: router.Local, Extensions: ext},
		"private block": {Stage: "A", Tier: "private", Private: true, Destination: router.Block, Extensions: ext},
		"private tier":  {Stage: "A", Tier: "private", Destination: router.Local, Extensions: ext},
	} {
		if ev := decisionEvent(&ir.Request{Cwd: "/tmp/repo"}, d, time.Now()); ev.Extensions != nil {
			t.Fatalf("%s: private decision recorded extensions %v", name, ev.Extensions)
		}
	}
}
