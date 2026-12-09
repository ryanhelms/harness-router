package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"
)

func TestLegacyJobIDLoads(t *testing.T) {
	cases := map[string]struct{ row, images string }{
		// Written before extensions existed.
		"top-level only": {`{"id":"old","job_id":"j-1"}`, `{"job_id":"j-1"}`},
		// Written after Plan B moved image size into extensions.
		"beside images": {`{"id":"mid","job_id":"j-2","extensions":{"images":{"size":512}}}`, `{"job_id":"j-2","size":512}`},
		// Written by this version: both copies agree; the extension wins.
		"both": {`{"id":"new","job_id":"stale","extensions":{"images":{"job_id":"j-3"}}}`, `{"job_id":"j-3"}`},
	}
	for name, c := range cases {
		var e Event
		if err := json.Unmarshal([]byte(c.row), &e); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := string(e.Extensions["images"]); got != c.images {
			t.Fatalf("%s: images extension %s, want %s", name, got, c.images)
		}
	}
	var plain Event
	if err := json.Unmarshal([]byte(`{"id":"plain"}`), &plain); err != nil || plain.Extensions != nil {
		t.Fatalf("row without job_id gained extensions %v (err %v)", plain.Extensions, err)
	}

	// The same through the store, as an old SQLite row.
	s, err := Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.ready(); err != nil {
		t.Fatal(err)
	}
	meta := `{"id":"old","timestamp":"2026-01-02T03:04:05Z","cwd":"/tmp/repo","repo_root":"/tmp/repo","harness":"pi","stage":"A","tier":"private","work_type":"image","job_id":"0123456789abcdef0123456789abcdef","backend":"m","status":202,"protocol":"native"}`
	if _, err := s.writerDB.Exec("INSERT INTO events(id,timestamp,cwd,cwd_key,repo_root,harness,tier,stage,backend,status,metadata) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
		"old", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixNano(), "/tmp/repo", "/tmp/repo", "/tmp/repo", "pi", "private", "A", "m", 202, []byte(meta)); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(context.Background(), Filter{})
	if err != nil || len(events) != 1 {
		t.Fatalf("events %d, err %v", len(events), err)
	}
	if got := events[0].JobID(); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("old row job id %q, extensions %v", got, events[0].Extensions)
	}
}

func TestTraceKeepsTopLevelJobID(t *testing.T) {
	e := Event{ID: "e1", Extensions: map[string]json.RawMessage{"images": json.RawMessage(`{"job_id":"j-1","size":512}`)}}
	single, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(single, &m); err != nil {
		t.Fatal(err)
	}
	if m["job_id"] != "j-1" || m["id"] != "e1" {
		t.Fatalf("trace JSON %s", single)
	}
	// A page of traces marshals a slice of events.
	raw, err := json.Marshal(struct {
		Events []Event `json:"events"`
	}{[]Event{e}})
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Events) != 1 || page.Events[0]["job_id"] != "j-1" {
		t.Fatalf("trace page %s (err %v)", raw, err)
	}
	// Round trip keeps one job id in the extension.
	var back Event
	if err := json.Unmarshal(single, &back); err != nil || back.JobID() != "j-1" || string(back.Extensions["images"]) != `{"job_id":"j-1","size":512}` {
		t.Fatalf("round trip %v (err %v)", back.Extensions, err)
	}
	// No job id, or one that is not a string: no top-level key, no error.
	for _, ext := range []map[string]json.RawMessage{nil, {"images": json.RawMessage(`{"size":1}`)}, {"images": json.RawMessage(`{"job_id":{"x":1}}`)}, {"images": json.RawMessage(`[1]`)}} {
		raw, err := json.Marshal(Event{ID: "e2", Extensions: ext})
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if _, ok := m["job_id"]; ok {
			t.Fatalf("unexpected job_id in %s", raw)
		}
	}
}

func TestExtensionCap(t *testing.T) {
	in := map[string]json.RawMessage{}
	for i := 0; i < MaxExtensions+4; i++ {
		in[fmt.Sprintf("ns-%02d", i)] = json.RawMessage(strconv.Itoa(i))
	}
	// An invalid entry does not take one of the 16 places.
	in["Bad Key"] = json.RawMessage(`1`)
	out, reasons := SanitizeExtensions(in)
	if len(out) != MaxExtensions {
		t.Fatalf("kept %d namespaces, want %d", len(out), MaxExtensions)
	}
	for i := 0; i < MaxExtensions; i++ {
		if _, ok := out[fmt.Sprintf("ns-%02d", i)]; !ok {
			t.Fatalf("ns-%02d not kept: %v", i, out)
		}
	}
	if len(reasons) != 5 {
		t.Fatalf("reasons %v", reasons)
	}
	for i, r := range reasons[1:] {
		if want := fmt.Sprintf("ns-%02d: exceeds %d extensions", MaxExtensions+i, MaxExtensions); r != want {
			t.Fatalf("reason %q, want %q", r, want)
		}
	}

	// Record applies the cap before the event is stored.
	home := t.TempDir()
	s, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Record(Event{ID: "capped", Cwd: "/tmp/repo", Extensions: in}) {
		t.Fatal("event dropped from queue")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, err := reopened.Events(context.Background(), Filter{})
	if err != nil || len(events) != 1 {
		t.Fatalf("events %d, err %v", len(events), err)
	}
	if len(events[0].Extensions) != MaxExtensions || len(events[0].DroppedExtensions) != 5 {
		t.Fatalf("stored %d extensions, dropped %v", len(events[0].Extensions), events[0].DroppedExtensions)
	}
}
