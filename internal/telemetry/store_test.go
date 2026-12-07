package telemetry

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
