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

// On a private turn only allowlisted, non-content identifiers survive. Today
// that is images.job_id, and only as a JSON string.
func TestPrivateImageEventKeepsOnlyJobID(t *testing.T) {
	d := router.Decision{Stage: "A", Tier: "private", Private: true, Destination: router.Local, WorkType: "image"}
	d.Extensions = map[string]json.RawMessage{
		"images": json.RawMessage(`{"size":512,"worker_readiness":"unknown","prompt":"secret"}`),
		"other":  json.RawMessage(`{"job_id":"x","note":"secret"}`),
	}
	if err := d.MergeImagesExtension(map[string]any{"job_id": "j-1"}); err != nil {
		t.Fatal(err)
	}
	ev := decisionEvent(&ir.Request{Cwd: "/tmp/repo"}, d, time.Now())
	if len(ev.Extensions) != 1 || string(ev.Extensions["images"]) != `{"job_id":"j-1"}` || ev.JobID() != "j-1" {
		t.Fatalf("private image event extensions %v", ev.Extensions)
	}
	for name, images := range map[string]string{
		"object job id": `{"job_id":{"prompt":"secret"}}`,
		"number job id": `{"job_id":7}`,
		"empty job id":  `{"job_id":""}`,
		"not an object": `"secret"`,
		"invalid JSON":  `{"job_id":`,
	} {
		d.Extensions = map[string]json.RawMessage{"images": json.RawMessage(images)}
		if ev := decisionEvent(&ir.Request{Cwd: "/tmp/repo"}, d, time.Now()); ev.Extensions != nil {
			t.Fatalf("%s: private event recorded %v", name, ev.Extensions)
		}
	}
}
