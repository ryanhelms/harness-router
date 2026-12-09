package telemetry

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

const (
	queueCapacity = 2048
	batchSize     = 64
	batchDelay    = 25 * time.Millisecond
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
	id TEXT PRIMARY KEY,
	timestamp INTEGER NOT NULL,
	cwd TEXT NOT NULL,
	cwd_key TEXT NOT NULL,
	repo_root TEXT NOT NULL,
	harness TEXT NOT NULL,
	tier TEXT NOT NULL,
	stage TEXT NOT NULL,
	backend TEXT NOT NULL,
	status INTEGER NOT NULL,
	metadata BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS events_timestamp ON events(timestamp);
CREATE INDEX IF NOT EXISTS events_cwd ON events(cwd);
CREATE INDEX IF NOT EXISTS events_cwd_key ON events(cwd_key);
CREATE INDEX IF NOT EXISTS events_workspace_time ON events(cwd_key,timestamp);
CREATE INDEX IF NOT EXISTS events_repo_root ON events(repo_root);
CREATE INDEX IF NOT EXISTS events_harness ON events(harness);
CREATE INDEX IF NOT EXISTS events_tier ON events(tier);
CREATE INDEX IF NOT EXISTS events_backend ON events(backend);
CREATE TABLE IF NOT EXISTS native_receipts (
 id TEXT NOT NULL, cwd TEXT NOT NULL, metadata TEXT NOT NULL, observed_at INTEGER NOT NULL,
 PRIMARY KEY(id,cwd)
);`

type subscriber struct {
	filter Filter
	ch     chan Event
}

type Store struct {
	db          *sql.DB
	writerDB    *sql.DB
	file        string
	wantMirror  bool
	dbClosed    bool
	queueOnce   sync.Once
	mirror      *os.File
	initMu      sync.Mutex
	initialized atomic.Bool
	queue       chan Event
	queueMu     sync.RWMutex
	closed      bool
	closeOnce   sync.Once
	closeErr    error
	done        chan struct{}
	subsMu      sync.Mutex
	subs        map[*subscriber]struct{}
	dropped     atomic.Uint64
	lastError   atomic.Pointer[string]
}

// Open defers opening SQLite connections until the first actual read or batch.
// An idle daemon has no writer polling the disk or continually waking a timer.
func Open(home string, mirror bool) (*Store, error) {
	file, err := filepath.Abs(filepath.Join(home, "telemetry.db"))
	if err != nil {
		return nil, err
	}
	return &Store{file: file, wantMirror: mirror, subs: make(map[*subscriber]struct{})}, nil
}

func (s *Store) ready() error {
	if s.initialized.Load() {
		return nil
	}
	s.initMu.Lock()
	defer s.initMu.Unlock()
	if s.initialized.Load() {
		return nil
	}
	if s.dbClosed {
		return errors.New("telemetry store is closed")
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// URL-escape filenames so punctuation in a workspace cannot change pragmas.
	p := filepath.ToSlash(s.file)
	if len(p) > 1 && p[1] == ':' {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := url.Values{"_pragma": []string{"busy_timeout(5000)", "synchronous(NORMAL)", "cache_size(-1024)"}}
	u.RawQuery = q.Encode()
	// Give the writer a dedicated connection pool. Several slow history
	// downloads can hold read cursors without starving the batched inserts.
	writeDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	writeDB.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			writeDB.Close()
		}
	}()
	var mode string
	if err = writeDB.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return err
	}
	if mode != "wal" {
		return fmt.Errorf("SQLite journal mode %q, expected wal", mode)
	}
	if _, err = writeDB.Exec(schema); err != nil {
		return err
	}
	reader, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(2)
	if s.wantMirror {
		s.mirror, err = os.OpenFile(filepath.Join(filepath.Dir(s.file), "telemetry.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			reader.Close()
			return err
		}
	}
	s.db = reader
	s.writerDB = writeDB
	ok = true
	s.initialized.Store(true)
	return nil
}

// Record returns immediately even when SQLite or a dashboard subscriber stalls.
func (s *Store) Record(e Event) bool {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	// Sanitize before batching: one invalid value would otherwise fail
	// json.Marshal in persist and lose every event in its batch.
	if len(e.Extensions) > 0 {
		var dropped []string
		e.Extensions, dropped = SanitizeExtensions(e.Extensions)
		e.DroppedExtensions = append(slices.Clip(e.DroppedExtensions), dropped...)
	}
	s.queueMu.RLock()
	defer s.queueMu.RUnlock()
	if !s.closed {
		s.queueOnce.Do(func() { s.queue = make(chan Event, queueCapacity); s.done = make(chan struct{}); go s.writer() })
		select {
		case s.queue <- e:
			return true
		default:
		}
	}
	s.dropped.Add(1)
	return false
}
func (s *Store) Dropped() uint64 { return s.dropped.Load() }
func (s *Store) LastError() string {
	if p := s.lastError.Load(); p != nil {
		return *p
	}
	return ""
}
func (s *Store) remember(err error) { msg := err.Error(); s.lastError.Store(&msg) }

func (s *Store) writer() {
	defer close(s.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	batch := make([]Event, 0, batchSize)
	for first := range s.queue {
		batch = append(batch[:0], first)
		timer.Reset(batchDelay)
	collect:
		for len(batch) < cap(batch) {
			select {
			case e, ok := <-s.queue:
				if !ok {
					break collect
				}
				batch = append(batch, e)
			case <-timer.C:
				break collect
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		persisted, err := s.persist(batch)
		if err != nil {
			s.remember(err)
			s.dropped.Add(uint64(len(batch)))
			continue
		}
		s.publish(persisted)
	}
}

func (s *Store) persist(batch []Event) ([]Event, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	tx, err := s.writerDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT INTO events(id,timestamp,cwd,cwd_key,repo_root,harness,tier,stage,backend,status,metadata) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING")
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	inserted := batch[:0]
	for i := range batch {
		e := &batch[i]
		if e.ID == "" {
			var id [16]byte
			if _, err = rand.Read(id[:]); err != nil {
				return nil, err
			}
			e.ID = hex.EncodeToString(id[:])
		}
		meta, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		result, err := stmt.Exec(e.ID, e.Timestamp.UnixNano(), e.Cwd, pathKey(e.Cwd), e.RepoRoot, e.Harness, e.Tier, e.Stage, e.Backend, e.Status, meta)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			inserted = append(inserted, *e)
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if s.mirror != nil {
		w := bufio.NewWriter(s.mirror)
		enc := json.NewEncoder(w)
		for _, e := range inserted {
			if err = enc.Encode(e); err != nil {
				break
			}
		}
		if err == nil {
			err = w.Flush()
		}
		if err != nil {
			s.remember(err)
		}
	}
	return inserted, nil
}

func (s *Store) publish(batch []Event) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for sub := range s.subs {
	deliver:
		for _, e := range batch {
			if sub.filter.Match(e) {
				select {
				case sub.ch <- e:
				default:
					delete(s.subs, sub)
					close(sub.ch)
					break deliver
				}
			}
		}
	}
}

// Subscribe publishes only committed events. Slow readers reconnect and read the
// latest snapshot, so neither a browser nor disk I/O can stall a proxy request.
func (s *Store) Subscribe(f Filter) (<-chan Event, func()) {
	sub := &subscriber{filter: f, ch: make(chan Event, 128)}
	s.queueMu.RLock()
	s.subsMu.Lock()
	if s.closed {
		close(sub.ch)
	} else {
		s.subs[sub] = struct{}{}
	}
	s.subsMu.Unlock()
	s.queueMu.RUnlock()
	return sub.ch, func() {
		s.subsMu.Lock()
		defer s.subsMu.Unlock()
		if _, ok := s.subs[sub]; ok {
			delete(s.subs, sub)
			close(sub.ch)
		}
	}
}

// Walk visits each already sanitized JSON event using one SQLite read cursor.
// The callback must consume raw before returning. A large time window never
// requires the HTTP handler to collect the entire result in the daemon heap.
func (s *Store) Walk(ctx context.Context, f Filter, fn func(json.RawMessage) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	where, args := f.where()
	rows, err := s.db.QueryContext(ctx, "SELECT metadata FROM events"+where+" ORDER BY timestamp DESC, rowid DESC", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw sql.RawBytes
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := fn(json.RawMessage(raw)); err != nil {
			return err
		}
	}
	return rows.Err()
}
func (s *Store) Events(ctx context.Context, f Filter) ([]Event, error) {
	out := []Event{}
	err := s.Walk(ctx, f, func(raw json.RawMessage) error {
		var e Event
		if err := json.Unmarshal(raw, &e); err != nil {
			return err
		}
		out = append(out, e)
		return nil
	})
	return out, err
}
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.queueMu.Lock()
		s.closed = true
		if s.queue != nil {
			close(s.queue)
		}
		s.queueMu.Unlock()
		if s.done != nil {
			<-s.done
		}
		s.subsMu.Lock()
		for sub := range s.subs {
			delete(s.subs, sub)
			close(sub.ch)
		}
		s.subsMu.Unlock()
		s.initMu.Lock()
		defer s.initMu.Unlock()
		s.dbClosed = true
		if s.db != nil {
			s.closeErr = errors.Join(s.db.Close(), s.writerDB.Close())
		}
		if s.mirror != nil {
			s.closeErr = errors.Join(s.closeErr, s.mirror.Close())
		}
	})
	return s.closeErr
}
