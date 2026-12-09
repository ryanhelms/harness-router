// Package backendtest is the reusable contract suite for config.Backend.
// Production code must not import it.
package backendtest

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
)

// Harness gives the suite out-of-band access to the storage behind a
// backend, as another process or an operator editing by hand would have.
type Harness interface {
	// Open returns a new backend instance over the same storage, as a
	// second process would build it.
	Open(t *testing.T) config.Backend
	// Put stores raw without going through the backend.
	Put(t *testing.T, k config.Key, raw []byte)
	// Retarget replaces the stored object with a different one holding the
	// same bytes. It calls t.Skip when the storage cannot do that.
	Retarget(t *testing.T, k config.Key, raw []byte)
	// Mark records the stored object's physical identity. The returned
	// function reports whether the object is untouched since Mark.
	Mark(t *testing.T, k config.Key) func(t *testing.T) bool
}

// FileHarness is a Harness over a directory. The suite runs file-specific
// checks (symlinks, modes) when a Harness implements it.
type FileHarness interface {
	Harness
	Home() string
}

// pollWindow covers one full poll of a 1 s stat watcher.
const pollWindow = 1500 * time.Millisecond

// Run runs the contract against fresh storage from newHarness per subtest.
func Run(t *testing.T, newHarness func(t *testing.T) Harness) {
	ctx := context.Background()
	v1, v2, v3 := []byte("version: 1\n"), []byte("version: 2\n"), []byte("version: 3\n")
	k := config.PolicyKey

	t.Run("FreshReadIsNotExist", func(t *testing.T) {
		b := newHarness(t).Open(t)
		_, err := b.Read(ctx, k)
		requireNotFound(t, err)
		tx, err := b.Begin(ctx, k)
		if err != nil {
			t.Fatalf("Begin on fresh storage: %v", err)
		}
		defer tx.Close()
		if !tx.Fresh() || tx.Raw() != nil {
			t.Fatalf("fresh Begin: Fresh=%v Raw=%q", tx.Fresh(), tx.Raw())
		}
		if err := tx.Check(); err != nil {
			t.Fatalf("Check on untouched fresh storage: %v", err)
		}
	})

	t.Run("WriteThenReadAndStaleExpect", func(t *testing.T) {
		b := newHarness(t).Open(t)
		if _, err := b.Write(ctx, k, v1, "stale"); !errors.Is(err, config.ErrRoutingConflict) {
			t.Fatalf("Write with expect on fresh storage = %v, want ErrRoutingConflict", err)
		}
		d1, err := b.Write(ctx, k, v1, "")
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		got := read(t, b, k)
		if !bytes.Equal(got.Raw, v1) || got.Revision != d1.Revision || got.Revision == "" {
			t.Fatalf("Read = %q/%q, want %q/%q", got.Raw, got.Revision, v1, d1.Revision)
		}
		if _, err := b.Write(ctx, k, v2, ""); !errors.Is(err, config.ErrRoutingConflict) {
			t.Fatalf("create over an existing document = %v, want ErrRoutingConflict", err)
		}
		d2, err := b.Write(ctx, k, v2, d1.Revision)
		if err != nil {
			t.Fatalf("Write with current revision: %v", err)
		}
		if d2.Revision == d1.Revision {
			t.Fatal("revision did not change with the bytes")
		}
		if _, err := b.Write(ctx, k, v3, d1.Revision); !errors.Is(err, config.ErrRoutingConflict) {
			t.Fatalf("Write with stale revision = %v, want ErrRoutingConflict", err)
		}
		if got := read(t, b, k); !bytes.Equal(got.Raw, v2) {
			t.Fatalf("stale Write changed the document to %q", got.Raw)
		}
	})

	t.Run("BeginRefusedWhileLockHeld", func(t *testing.T) {
		h := newHarness(t)
		a, b := h.Open(t), h.Open(t)
		tx, err := a.Begin(ctx, k)
		if err != nil {
			t.Fatal(err)
		}
		if other, err := b.Begin(ctx, k); !errors.Is(err, config.ErrRoutingConflict) {
			if other != nil {
				other.Close()
			}
			t.Fatalf("second Begin while the lock is held = %v, want ErrRoutingConflict", err)
		}
		if _, err := b.Write(ctx, k, v1, ""); !errors.Is(err, config.ErrRoutingConflict) {
			t.Fatalf("Write while the lock is held = %v, want ErrRoutingConflict", err)
		}
		if err := tx.Close(); err != nil {
			t.Fatal(err)
		}
		if err := tx.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if err := tx.Commit(ctx, v1); err == nil {
			t.Fatal("Commit after Close succeeded")
		}
		again, err := b.Begin(ctx, k)
		if err != nil {
			t.Fatalf("Begin after Close: %v", err)
		}
		again.Close()
	})

	t.Run("BytesChangedBeforeCommitConflict", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		h.Put(t, k, v1)
		tx := begin(t, b, k)
		if !bytes.Equal(tx.Raw(), v1) || tx.Fresh() {
			t.Fatalf("Begin: Raw=%q Fresh=%v", tx.Raw(), tx.Fresh())
		}
		h.Put(t, k, v2)
		requireConflict(t, tx.Check(), "Check after bytes changed")
		requireConflict(t, tx.Commit(ctx, v3), "Commit after bytes changed")
		requireConflict(t, tx.Commit(ctx, v1), "no-op Commit after bytes changed")
		if got := read(t, b, k); !bytes.Equal(got.Raw, v2) {
			t.Fatalf("conflicting Commit changed the document to %q", got.Raw)
		}
	})

	t.Run("RetargetedIdenticalBytesConflict", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		h.Put(t, k, v1)
		tx := begin(t, b, k)
		h.Retarget(t, k, v1)
		requireConflict(t, tx.Check(), "Check after retarget")
		requireConflict(t, tx.Commit(ctx, v2), "Commit after retarget")
		requireConflict(t, tx.Commit(ctx, v1), "no-op Commit after retarget")
		if got := read(t, b, k); !bytes.Equal(got.Raw, v1) {
			t.Fatalf("conflicting Commit changed the document to %q", got.Raw)
		}
	})

	t.Run("AppearedAfterFreshBeginConflict", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		tx := begin(t, b, k)
		if !tx.Fresh() {
			t.Fatal("Begin on empty storage is not Fresh")
		}
		h.Put(t, k, v1)
		requireConflict(t, tx.Check(), "Check after the document appeared")
		requireConflict(t, tx.Commit(ctx, v2), "Commit after the document appeared")
		if got := read(t, b, k); !bytes.Equal(got.Raw, v1) {
			t.Fatalf("conflicting Commit changed the document to %q", got.Raw)
		}
	})

	t.Run("NoOpCommitDoesNotRewrite", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		h.Put(t, k, v1)
		untouched := h.Mark(t, k)
		tx := begin(t, b, k)
		if err := tx.Commit(ctx, append([]byte(nil), v1...)); err != nil {
			t.Fatalf("no-op Commit: %v", err)
		}
		if !untouched(t) {
			t.Fatal("no-op Commit rewrote the document")
		}
	})

	t.Run("CommitWritesAndTracksCommittedState", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		tx := begin(t, b, k)
		if err := tx.Commit(ctx, v1); err != nil {
			t.Fatalf("Commit on fresh storage: %v", err)
		}
		if tx.Fresh() || !bytes.Equal(tx.Raw(), v1) {
			t.Fatalf("after Commit: Fresh=%v Raw=%q", tx.Fresh(), tx.Raw())
		}
		if err := tx.Check(); err != nil {
			t.Fatalf("Check after own Commit: %v", err)
		}
		untouched := h.Mark(t, k)
		if err := tx.Commit(ctx, v1); err != nil {
			t.Fatalf("repeat Commit: %v", err)
		}
		if !untouched(t) {
			t.Fatal("repeat Commit of committed bytes rewrote the document")
		}
		if err := tx.Commit(ctx, v2); err != nil {
			t.Fatalf("second Commit: %v", err)
		}
		tx.Close()
		if got := read(t, b, k); !bytes.Equal(got.Raw, v2) {
			t.Fatalf("Read after Commit = %q, want %q", got.Raw, v2)
		}
	})

	t.Run("Watch", func(t *testing.T) {
		if !newHarness(t).Open(t).Capabilities().Watch {
			t.Skip("backend does not watch")
		}
		t.Run("ChangeEmitsOnceNoChangeNever", func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			b := h.Open(t)
			h.Put(t, k, v1)
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			ch, err := b.Watch(wctx, k)
			if err != nil {
				t.Fatal(err)
			}
			tx := begin(t, b, k)
			if err := tx.Commit(ctx, v1); err != nil {
				t.Fatal(err)
			}
			tx.Close()
			expectNone(t, ch, "after a no-op Commit")
			if _, err := b.Write(ctx, k, v2, read(t, b, k).Revision); err != nil {
				t.Fatal(err)
			}
			expectOne(t, ch, k)
			expectNone(t, ch, "after the change was reported")
			cancel()
			for range ch {
			}
		})
		t.Run("FreshDocumentAppearing", func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			b := h.Open(t)
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			ch, err := b.Watch(wctx, k)
			if err != nil {
				t.Fatal(err)
			}
			h.Put(t, k, v1)
			expectOne(t, ch, k)
		})
	})

	t.Run("File", func(t *testing.T) {
		if _, ok := newHarness(t).(FileHarness); !ok {
			t.Skip("not a file harness")
		}
		runFile(t, func(t *testing.T) FileHarness { return newHarness(t).(FileHarness) })
	})
}

func runFile(t *testing.T, newHarness func(t *testing.T) FileHarness) {
	ctx := context.Background()
	k := config.PolicyKey
	v1, v2 := []byte("version: 1\n"), []byte("version: 2\n")

	t.Run("FilesAreMode0600", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX modes")
		}
		h := newHarness(t)
		b := h.Open(t)
		d, err := b.Write(ctx, k, v1, "")
		if err != nil {
			t.Fatal(err)
		}
		requirePrivate(t, filepath.Join(h.Home(), "config.yaml"))
		if _, err := b.Write(ctx, k, v2, d.Revision); err != nil {
			t.Fatal(err)
		}
		requirePrivate(t, filepath.Join(h.Home(), "config.yaml"))
	})

	t.Run("SymlinkWritesThroughToTarget", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		link, target := symlinkConfig(t, h, v1)
		d, err := b.Write(ctx, k, v2, read(t, b, k).Revision)
		if err != nil {
			t.Fatal(err)
		}
		if dest, err := os.Readlink(link); err != nil || dest != target {
			t.Fatalf("config.yaml is no longer the symlink to %s: %q, %v", target, dest, err)
		}
		if raw, err := os.ReadFile(target); err != nil || !bytes.Equal(raw, v2) {
			t.Fatalf("target = %q, %v; want %q", raw, err, v2)
		}
		if runtime.GOOS != "windows" {
			requirePrivate(t, target)
		}
		tx := begin(t, b, k)
		if err := tx.Commit(ctx, v1); err != nil {
			t.Fatal(err)
		}
		tx.Close()
		if dest, _ := os.Readlink(link); dest != target {
			t.Fatalf("Commit replaced the symlink: %q", dest)
		}
		if got := read(t, b, k); !bytes.Equal(got.Raw, v1) || got.Revision == d.Revision {
			t.Fatalf("Read after Commit = %q", got.Raw)
		}
	})

	t.Run("SymlinkRetargetedToIdenticalBytesConflict", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		symlinkConfig(t, h, v1)
		tx := begin(t, b, k)
		h.Retarget(t, k, v1)
		requireConflict(t, tx.Check(), "Check after symlink retarget")
		requireConflict(t, tx.Commit(ctx, v1), "no-op Commit after symlink retarget")
	})

	t.Run("DanglingSymlinkIsNotExistAndRefusesCommit", func(t *testing.T) {
		h := newHarness(t)
		b := h.Open(t)
		link, target := symlinkConfig(t, h, v1)
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		_, err := b.Read(ctx, k)
		requireNotFound(t, err)
		tx := begin(t, b, k)
		if !tx.Fresh() {
			t.Fatal("dangling symlink is not Fresh")
		}
		requireConflict(t, tx.Commit(ctx, v2), "Commit through a dangling symlink")
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("Commit created the dangling target: %v", err)
		}
		if _, err := os.Readlink(link); err != nil {
			t.Fatalf("Commit replaced the dangling symlink: %v", err)
		}
	})

	t.Run("UnknownKeyRefused", func(t *testing.T) {
		b := newHarness(t).Open(t)
		if _, err := b.Read(ctx, "other"); err == nil || os.IsNotExist(err) {
			t.Fatalf("Read of an unknown key = %v, want a non-not-found error", err)
		}
		if _, err := b.Begin(ctx, "other"); err == nil {
			t.Fatal("Begin accepted an unknown key")
		}
	})
}

// Files builds file harnesses over a new temporary home per subtest.
func Files(newBackend func(home string) config.Backend) func(t *testing.T) Harness {
	return func(t *testing.T) Harness {
		return &fileHarness{home: filepath.Join(t.TempDir(), "home"), newBackend: newBackend}
	}
}

type fileHarness struct {
	home       string
	newBackend func(string) config.Backend
	targets    int
}

func (h *fileHarness) Home() string { return h.home }

func (h *fileHarness) Open(t *testing.T) config.Backend { return h.newBackend(h.home) }

func (h *fileHarness) path(t *testing.T, k config.Key) string {
	t.Helper()
	if k != config.PolicyKey {
		t.Fatalf("file harness has no key %q", k)
	}
	return filepath.Join(h.home, "config.yaml")
}

func (h *fileHarness) Put(t *testing.T, k config.Key, raw []byte) {
	t.Helper()
	path := h.path(t, k)
	if err := os.MkdirAll(h.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *fileHarness) newTarget(t *testing.T, raw []byte) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(h.home), "targets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	h.targets++
	target := filepath.Join(dir, "config-"+string(rune('a'+h.targets))+".yaml")
	if err := os.WriteFile(target, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return target
}

func (h *fileHarness) Retarget(t *testing.T, k config.Key, raw []byte) {
	t.Helper()
	path := h.path(t, k)
	target := h.newTarget(t, raw)
	tmp := path + ".retarget"
	if err := os.Symlink(target, tmp); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func (h *fileHarness) Mark(t *testing.T, k config.Key) func(t *testing.T) bool {
	t.Helper()
	path := h.path(t, k)
	// Age the file so that an in-place rewrite within the same clock tick
	// still shows up as a new modification time.
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return func(t *testing.T) bool {
		t.Helper()
		now, err := os.Stat(path)
		return err == nil && os.SameFile(before, now) && now.ModTime().Equal(before.ModTime()) && now.Size() == before.Size()
	}
}

// symlinkConfig makes config.yaml a symlink to a target outside home.
func symlinkConfig(t *testing.T, h FileHarness, raw []byte) (link, target string) {
	t.Helper()
	fh, ok := h.(*fileHarness)
	if !ok {
		t.Skip("symlink layout needs the built-in file harness")
	}
	if err := os.MkdirAll(fh.home, 0o700); err != nil {
		t.Fatal(err)
	}
	link = fh.path(t, config.PolicyKey)
	target = fh.newTarget(t, raw)
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return link, target
}

func begin(t *testing.T, b config.Backend, k config.Key) config.Tx {
	t.Helper()
	tx, err := b.Begin(context.Background(), k)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	t.Cleanup(func() { tx.Close() })
	return tx
}

func read(t *testing.T, b config.Backend, k config.Key) config.Document {
	t.Helper()
	d, err := b.Read(context.Background(), k)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return d
}

func requireNotFound(t *testing.T, err error) {
	t.Helper()
	var pathErr *fs.PathError
	if err == nil || !os.IsNotExist(err) || !errors.Is(err, config.ErrNotFound) || !errors.As(err, &pathErr) {
		t.Fatalf("not-found error = %#v; want an *fs.PathError for which os.IsNotExist and errors.Is(err, ErrNotFound) hold", err)
	}
}

func requireConflict(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, config.ErrRoutingConflict) {
		t.Fatalf("%s = %v, want ErrRoutingConflict", what, err)
	}
}

func requirePrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("%s mode = %v, want a regular 0600 file", path, info.Mode())
	}
}

func expectOne(t *testing.T, ch <-chan config.Key, want config.Key) {
	t.Helper()
	select {
	case got, ok := <-ch:
		if !ok {
			t.Fatal("Watch closed before reporting the change")
		}
		if got != want {
			t.Fatalf("Watch sent %q, want %q", got, want)
		}
	case <-time.After(2*pollWindow + time.Second):
		t.Fatal("Watch did not report the change")
	}
}

func expectNone(t *testing.T, ch <-chan config.Key, when string) {
	t.Helper()
	select {
	case got, ok := <-ch:
		if ok {
			t.Fatalf("Watch sent %q %s", got, when)
		}
		t.Fatalf("Watch closed %s", when)
	case <-time.After(pollWindow):
	}
}
