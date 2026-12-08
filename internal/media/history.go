package media

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type Page struct {
	Jobs []Job  `json:"jobs"`
	Next string `json:"next,omitempty"`
}
type historyIndex struct {
	db        *sql.DB
	migration sync.Mutex
}

func (m *Manager) index(workspace string, fresh bool) (*historyIndex, error) {
	dir := m.recordDir(workspace)
	m.indexMu.Lock()
	defer m.indexMu.Unlock()
	if m.indexesClosed {
		return nil, ErrUnavailable
	}
	if i := m.indexes[dir]; i != nil {
		return i, nil
	}
	file := filepath.Join(dir, "history.sqlite")
	// Reject redirects and unsafe existing files before giving SQLite a path.
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(file + suffix)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0) {
			return nil, ErrUnavailable
		}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(file)}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(4000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(30 * time.Second)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS records(id TEXT PRIMARY KEY, created INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS records_created ON records(created DESC,id DESC);
 CREATE TABLE IF NOT EXISTS migration(complete INTEGER PRIMARY KEY)`)
	if err == nil && fresh {
		_, err = db.Exec("INSERT OR IGNORE INTO migration VALUES (1)")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	idx := &historyIndex{db: db}
	if m.indexes == nil {
		m.indexes = map[string]*historyIndex{}
	}
	m.indexes[dir] = idx
	return idx, nil
}
func (idx *historyIndex) add(r record) error {
	_, err := idx.db.Exec("INSERT INTO records(id,created) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET created=excluded.created WHERE records.created!=excluded.created", r.ID, r.CreatedAt.UnixNano())
	return err
}

// Older versions stored one JSON per job. Backfill once outside the execution
// lock, in small transactions that share the DB with new submissions.
func (m *Manager) migrateHistory(w string, idx *historyIndex) error {
	idx.migration.Lock()
	defer idx.migration.Unlock()
	var done int
	if err := idx.db.QueryRow("SELECT complete FROM migration LIMIT 1").Scan(&done); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	dir, err := os.Open(m.recordDir(w))
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(100)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		var batch []record
		for _, f := range names {
			if !strings.HasSuffix(f, ".json") {
				continue
			}
			rec, e := m.readRaw(w, strings.TrimSuffix(f, ".json"))
			if e != nil {
				return e
			}
			batch = append(batch, rec)
		}
		if len(batch) > 0 {
			tx, e := idx.db.Begin()
			if e != nil {
				return e
			}
			for _, r := range batch {
				if _, e = tx.Exec("INSERT OR IGNORE INTO records(id,created) VALUES(?,?)", r.ID, r.CreatedAt.UnixNano()); e != nil {
					tx.Rollback()
					return e
				}
			}
			if e = tx.Commit(); e != nil {
				return e
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	_, err = idx.db.Exec("INSERT OR IGNORE INTO migration VALUES(1)")
	return err
}
func cursor(workspace string, created int64, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s.%d.%s", digest([]byte(workspace))[:16], created, id)))
}
func parseCursor(workspace, after string) (int64, string, error) {
	if len(after) > 160 {
		return 0, "", ErrInvalid
	}
	b, err := base64.RawURLEncoding.DecodeString(after)
	if err != nil {
		return 0, "", ErrInvalid
	}
	parts := strings.Split(string(b), ".")
	if len(parts) != 3 || parts[0] != digest([]byte(workspace))[:16] || !validID(parts[2]) {
		return 0, "", ErrInvalid
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, "", ErrInvalid
	}
	return n, parts[2], nil
}
func (m *Manager) Page(workspace, after string, limit int) (Page, error) {
	page := Page{Jobs: []Job{}}
	if limit < 1 || limit > 250 {
		return page, ErrInvalid
	}
	var created int64
	var id, lastID string
	var lastCreated int64
	var err error
	if after != "" {
		created, id, err = parseCursor(workspace, after)
		if err != nil {
			return page, err
		}
	}
	dir, err := openWorkspace(workspace)
	if err != nil {
		return page, ErrNotFound
	}
	dir.Close()
	if err = m.checkRecordDir(workspace, false); os.IsNotExist(err) {
		return page, nil
	} else if err != nil {
		return page, err
	}
	idx, err := m.index(workspace, false)
	if err != nil {
		return page, err
	}
	if err = m.migrateHistory(workspace, idx); err != nil {
		return page, err
	}
	// A process may exit between index reservation and atomic JSON creation.
	// Skip reserved IDs without records and continue from the same index.
	for {
		q := "SELECT created,id FROM records"
		args := []any{}
		if id != "" {
			q += " WHERE (created,id)<(?,?)"
			args = append(args, created, id)
		}
		q += " ORDER BY created DESC,id DESC LIMIT ?"
		args = append(args, limit+1)
		rows, err := idx.db.Query(q, args...)
		if err != nil {
			return page, err
		}
		examined := 0
		for rows.Next() {
			if err = rows.Scan(&created, &id); err != nil {
				rows.Close()
				return page, err
			}
			examined++
			rec, e := m.readRaw(workspace, id)
			if errors.Is(e, ErrNotFound) {
				continue
			}
			if e != nil {
				rows.Close()
				return page, e
			}
			if len(page.Jobs) == limit {
				rows.Close()
				page.Next = cursor(workspace, lastCreated, lastID)
				return page, nil
			}
			if rec.Status == "queued" || rec.Status == "running" || rec.Status == "cancelling" {
				m.mu.Lock()
				live, owned := m.live[rec.ID], m.lock != nil
				m.mu.Unlock()
				rec = m.reconcile(workspace, rec, live, owned)
			}
			lastCreated, lastID = created, id
			page.Jobs = append(page.Jobs, rec.Job)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return page, err
		}
		if examined < limit+1 {
			return page, nil
		}
	}
}
