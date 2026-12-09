package telemetry

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBatchedWriterWALMirrorAndShutdown(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home, true)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if !s.Record(Event{Cwd: "/tmp/org/repo-a", RepoRoot: "/tmp/org/repo-a", Tier: "coding", Status: 200}) {
					t.Error("unexpected dropped event")
				}
			}
		}()
	}
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.LastError() != "" || s.Dropped() != 0 {
		t.Fatalf("writer error %q, dropped %d", s.LastError(), s.Dropped())
	}
	if s.Record(Event{}) {
		t.Fatal("accepted after Close")
	}
	mirror, err := os.Open(filepath.Join(home, "telemetry.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	sc := bufio.NewScanner(mirror)
	ids := map[string]bool{}
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		if e.ID == "" || ids[e.ID] {
			t.Fatal("missing or duplicated ID")
		}
		ids[e.ID] = true
	}
	if err = sc.Err(); err != nil || len(ids) != 160 {
		t.Fatalf("mirror has %d rows, err %v", len(ids), err)
	}
	reopened, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, err := reopened.Events(context.Background(), Filter{})
	if err != nil || len(events) != len(ids) {
		t.Fatalf("rows %d, err %v", len(events), err)
	}
	for _, e := range events {
		if !ids[e.ID] {
			t.Fatal("database differs from JSONL")
		}
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "1", "busy_timeout": "5000"} {
		var actual string
		if err := reopened.db.QueryRow("PRAGMA " + pragma).Scan(&actual); err != nil || actual != want {
			t.Fatalf("%s=%s want %s err=%v", pragma, actual, want, err)
		}
	}
}

func TestSQLAndLiveFiltersAgree(t *testing.T) {
	s, err := Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now().UTC()
	input := []Event{
		{ID: "one", Timestamp: start, Cwd: "/tmp/org_", Harness: "pi", Tier: "coding", Stage: "A", Status: 200},
		{ID: "two", Timestamp: start.Add(time.Second), Cwd: "/tmp/org_/sub", Harness: "pi", Tier: "coding", Stage: "A", Status: 200},
		{ID: "three", Timestamp: start, Cwd: "/tmp/orgx", Harness: "pi", Tier: "coding", Stage: "A", Status: 429},
		{ID: "four", Timestamp: start, Cwd: "/tmp/org_sibling", Harness: "other", Tier: "reasoning", Stage: "B", Status: 200},
		{ID: "five", Timestamp: start, Cwd: `C:\Users\Folder\Repo`},
		{ID: "six", Timestamp: start, Cwd: `\\NAS\Share\Repo`},
		{ID: "seven", Timestamp: start, Cwd: "/tmp/a%b/repo"},
	}
	if _, err := s.persist(input); err != nil {
		t.Fatal(err)
	}
	for _, f := range []Filter{{}, {Root: "/"}, {Root: "/tmp/org_/"}, {Root: "/tmp/org_", Exact: true}, {Root: "/tmp/a%b"}, {Root: `c:\users\folder`}, {Root: `C:\`}, {Root: `\\nas\share`}, {Root: "/tmp/org_", Harness: "pi", Status: 200, Tier: "coding", Stage: "A", Since: start, Until: start.Add(time.Millisecond)}, {Since: start.Add(time.Nanosecond)}, {Until: start.Add(-time.Nanosecond)}} {
		seen, err := s.Events(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		var want, got []string
		for _, e := range input {
			if f.Match(e) {
				want = append(want, e.ID)
			}
		}
		for _, e := range seen {
			got = append(got, e.ID)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(want, got) {
			t.Errorf("%+v expected %v got %v", f, want, got)
		}
	}
}

func TestRecordDropsWithoutWaitingForDisk(t *testing.T) {
	// A blocked disk writer leaves a bounded channel. No goroutine will drain
	// this isolated queue; enqueuers must finish and count drops immediately.
	s := &Store{queue: make(chan Event, 2)}
	s.queueOnce.Do(func() {})
	if !s.Record(Event{}) || !s.Record(Event{}) || s.Record(Event{}) || s.Dropped() != 1 {
		t.Fatal("bounded queue/drop mismatch")
	}
}

func BenchmarkRecord(b *testing.B) {
	s := &Store{queue: make(chan Event, queueCapacity)}
	s.queueOnce.Do(func() {})
	go func() {
		for range s.queue {
		}
	}()
	e := Event{Timestamp: time.Now(), Harness: "codex", Tier: "coding", Stage: "A", Cwd: "/work/repo"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Record(e)
	}
	b.StopTimer()
	close(s.queue)
}

func TestIdleStoreDefersResourcesAndRetriesInitialization(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.queue != nil || s.db != nil {
		t.Fatal("idle store allocated active writer resources")
	}
	dbfile := filepath.Join(home, "telemetry.db")
	if _, err = os.Stat(dbfile); !os.IsNotExist(err) {
		t.Fatalf("idle DB file state: %v", err)
	}
	// A transient filesystem failure must not disable the store for the
	// lifetime of the daemon.
	if err = os.Mkdir(dbfile, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Events(context.Background(), Filter{}); err == nil {
		t.Fatal("expected invalid DB path error")
	}
	if err = os.Remove(dbfile); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Events(context.Background(), Filter{}); err != nil {
		t.Fatal(err)
	}
}
func TestRetriedIDPreservesOtherEvents(t *testing.T) {
	s, err := Open(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events := []Event{{ID: "first", Timestamp: time.Now()}, {ID: "first", Timestamp: time.Now()}, {ID: "next", Timestamp: time.Now()}}
	written, err := s.persist(events)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 2 || written[0].ID != "first" || written[1].ID != "next" {
		t.Fatal("successful inserts lost among duplicate ids")
	}
}
func TestBusySQLiteNeverBlocksEnqueue(t *testing.T) {
	s, err := Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = s.ready(); err != nil {
		t.Fatal(err)
	}
	// Hold the writer's single real connection, reproducing a stalled SQLite
	// batch. Close drains accepted rows after the connection becomes available.
	conn, err := s.writerDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			conn.Close()
		}
	}()
	recorded := make(chan int, 1)
	go func() {
		accepted := 0
		for range queueCapacity * 2 {
			if s.Record(Event{}) {
				accepted++
			}
		}
		recorded <- accepted
	}()
	select {
	case accepted := <-recorded:
		if accepted < queueCapacity || accepted > queueCapacity+batchSize || accepted+int(s.Dropped()) != queueCapacity*2 {
			t.Fatalf("unexpected accepted=%d dropped=%d", accepted, s.Dropped())
		}
	case <-ctx.Done():
		t.Fatal("enqueuers blocked on SQLite")
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
	released = true
}

func TestExtensionsRoundTripThroughStore(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]json.RawMessage{
		"images":   json.RawMessage(`{ "job_id": "j-1", "size": 1024 }`),
		"shadow-2": json.RawMessage(`[1, 2, 3]`),
	}
	if !s.Record(Event{ID: "ext", Cwd: "/tmp/repo", Extensions: want}) {
		t.Fatal("event dropped")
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
	got := events[0].Extensions
	if len(got) != len(want) || len(events[0].DroppedExtensions) != 0 {
		t.Fatalf("extensions %v, dropped %v", got, events[0].DroppedExtensions)
	}
	for k, raw := range want {
		var a, b any
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got[k], &b); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: got %s want %s", k, got[k], raw)
		}
	}
}

func TestRowWithoutExtensionsLoadsNil(t *testing.T) {
	s, err := Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.ready(); err != nil {
		t.Fatal(err)
	}
	// Metadata exactly as written before extensions existed.
	meta := `{"id":"old","timestamp":"2026-01-02T03:04:05Z","cwd":"/tmp/repo","repo_root":"/tmp/repo","harness":"pi","stage":"A","tier":"coding","confidence":1,"reason":"r","decision_backend":"","decision_ms":0,"backend":"m","status":200,"input_tokens":0,"cache_read_tokens":0,"output_tokens":0,"ttft_ms":0,"duration_ms":0,"failovers":0,"decision_fallback":false,"privacy_blocked":false,"protocol":"chat"}`
	if _, err := s.writerDB.Exec("INSERT INTO events(id,timestamp,cwd,cwd_key,repo_root,harness,tier,stage,backend,status,metadata) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
		"old", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixNano(), "/tmp/repo", "/tmp/repo", "/tmp/repo", "pi", "coding", "A", "m", 200, []byte(meta)); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(context.Background(), Filter{})
	if err != nil || len(events) != 1 {
		t.Fatalf("events %d, err %v", len(events), err)
	}
	if events[0].ID != "old" || events[0].Extensions != nil || events[0].DroppedExtensions != nil {
		t.Fatalf("old row loaded as %+v", events[0])
	}
}

func TestInvalidExtensionDropsOnlyThatEntry(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home, true)
	if err != nil {
		t.Fatal(err)
	}
	good := json.RawMessage(`{"ok":true}`)
	big := json.RawMessage(`"` + strings.Repeat("x", 4096) + `"`)
	cases := map[string]map[string]json.RawMessage{
		"invalid-json":  {"plugin": json.RawMessage(`{"open":`), "keep": good},
		"bad-key":       {"Bad Key!": good, "keep": good},
		"leading-digit": {"9lives": good, "keep": good},
		"long-key":      {"a" + strings.Repeat("b", 63): good, "keep": good},
		"too-big":       {"plugin": big, "keep": good},
		"nil-value":     {"plugin": nil, "keep": good},
		"bad-utf8":      {"plugin": json.RawMessage("\"\xff\""), "keep": good},
	}
	// encoding/json accepts duplicate names when reading and writing, so the
	// entry is kept; what matters is that the batch still persists.
	dup := map[string]json.RawMessage{"plugin": json.RawMessage(`{"a":1,"a":2}`), "keep": good}
	if !s.Record(Event{ID: "dup-names", Cwd: "/tmp/repo", Extensions: dup}) {
		t.Fatal("event dropped from queue")
	}
	ids := []string{"plain-1", "plain-2"}
	for id, ext := range cases {
		ids = append(ids, id)
		if !s.Record(Event{ID: id, Cwd: "/tmp/repo", Extensions: ext}) {
			t.Fatal("event dropped from queue")
		}
	}
	for _, id := range []string{"plain-1", "plain-2"} {
		if !s.Record(Event{ID: id, Cwd: "/tmp/repo"}) {
			t.Fatal("event dropped from queue")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.LastError() != "" || s.Dropped() != 0 {
		t.Fatalf("writer error %q, dropped %d", s.LastError(), s.Dropped())
	}
	reopened, err := Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, err := reopened.Events(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Event{}
	for _, e := range events {
		byID[e.ID] = e
	}
	for _, id := range ids {
		e, ok := byID[id]
		if !ok {
			t.Fatalf("event %s was not persisted", id)
		}
		if cases[id] == nil {
			if e.Extensions != nil || e.DroppedExtensions != nil {
				t.Fatalf("%s: unexpected extensions %v %v", id, e.Extensions, e.DroppedExtensions)
			}
			continue
		}
		if len(e.Extensions) != 1 || string(e.Extensions["keep"]) != string(good) {
			t.Fatalf("%s: kept %v", id, e.Extensions)
		}
		if len(e.DroppedExtensions) != 1 || e.DroppedExtensions[0] == "" {
			t.Fatalf("%s: dropped reasons %v", id, e.DroppedExtensions)
		}
	}
	if e := byID["dup-names"]; len(e.Extensions) != 2 || e.DroppedExtensions != nil {
		t.Fatalf("dup-names: kept %v dropped %v", e.Extensions, e.DroppedExtensions)
	}
	// A rejected key may hold arbitrary text; it never reaches telemetry.
	if strings.Contains(byID["bad-key"].DroppedExtensions[0], "Bad Key!") {
		t.Fatalf("invalid key echoed: %v", byID["bad-key"].DroppedExtensions)
	}
}

func TestSanitizeExtensionsLeavesInputUntouched(t *testing.T) {
	in := map[string]json.RawMessage{"plugin": json.RawMessage(`{ "a" : 1 }`), "BAD": json.RawMessage(`1`)}
	out, reasons := SanitizeExtensions(in)
	if len(in) != 2 || string(in["plugin"]) != `{ "a" : 1 }` {
		t.Fatalf("input mutated: %v", in)
	}
	if len(out) != 1 || string(out["plugin"]) != `{"a":1}` || len(reasons) != 1 {
		t.Fatalf("out %v reasons %v", out, reasons)
	}
	if out, reasons := SanitizeExtensions(map[string]json.RawMessage{"BAD": json.RawMessage(`1`)}); out != nil || len(reasons) != 1 {
		t.Fatalf("all dropped: out %v reasons %v", out, reasons)
	}
	if out, reasons := SanitizeExtensions(nil); out != nil || reasons != nil {
		t.Fatalf("nil input: out %v reasons %v", out, reasons)
	}
}
