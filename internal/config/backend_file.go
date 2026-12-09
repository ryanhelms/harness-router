package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// fileBackend stores the policy as home/config.yaml. It reproduces
// setupTransaction: decision-setup.lock, the resolved symlink target, the
// fresh-state recheck and atomicChecked writes at mode 0600.
//
// TODO(plan-b phase 4): setup.go's beginSetup and unchanged() duplicate this
// logic until setupTransaction is rebuilt on Tx.
type fileBackend struct {
	home string
}

// FileBackend returns the backend for today's config.yaml under home.
func FileBackend(home string) Backend { return &fileBackend{home: home} }

// watchInterval matches the daemon's 1 s stat poll.
const watchInterval = time.Second

var errClosedTx = errors.New("configuration transaction is closed")

func (b *fileBackend) Capabilities() Caps { return Caps{Writable: true, Watch: true} }

func fileName(k Key) (string, error) {
	if k != PolicyKey {
		return "", fmt.Errorf("file configuration backend has no key %q", k)
	}
	return "config.yaml", nil
}

func (b *fileBackend) Read(ctx context.Context, k Key) (Document, error) {
	if err := ctx.Err(); err != nil {
		return Document{}, err
	}
	name, err := fileName(k)
	if err != nil {
		return Document{}, err
	}
	path := filepath.Join(b.home, name)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Document{}, &fs.PathError{Op: "read", Path: path, Err: ErrNotFound}
	}
	if err != nil {
		return Document{}, err
	}
	return Document{Raw: raw, Revision: revision(raw)}, nil
}

func (b *fileBackend) Write(ctx context.Context, k Key, raw []byte, expect string) (Document, error) {
	tx, err := b.Begin(ctx, k)
	if err != nil {
		return Document{}, err
	}
	defer tx.Close()
	if tx.Fresh() != (expect == "") || !tx.Fresh() && revision(tx.Raw()) != expect {
		return Document{}, ErrRoutingConflict
	}
	if err := tx.Commit(ctx, raw); err != nil {
		return Document{}, err
	}
	return Document{Raw: bytes.Clone(raw), Revision: revision(raw)}, nil
}

// Begin is setup.go's beginSetup.
func (b *fileBackend) Begin(ctx context.Context, k Key) (_ Tx, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := fileName(k)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(b.home, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(b.home, "decision-setup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if err = lockDecisionSetup(lock); err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(b.home)
	if err != nil {
		return nil, err
	}
	tx := &fileTx{path: filepath.Join(root, name), lock: lock}
	tx.target, err = filepath.EvalSymlinks(tx.path)
	if os.IsNotExist(err) {
		tx.target = tx.path
	} else if err != nil {
		return nil, err
	}
	tx.raw, err = os.ReadFile(tx.target)
	tx.fresh = os.IsNotExist(err)
	if err != nil && !tx.fresh {
		return nil, err
	}
	return tx, nil
}

type fileTx struct {
	path, target string
	raw          []byte
	fresh        bool

	mu   sync.Mutex
	lock *os.File
}

func (t *fileTx) Raw() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.raw
}

func (t *fileTx) Fresh() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fresh
}

func (t *fileTx) Check() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.unchanged()
}

// unchanged is setup.go's setupTransaction.unchanged.
func (t *fileTx) unchanged() error {
	actual, err := filepath.EvalSymlinks(t.path)
	if t.fresh {
		if os.IsNotExist(err) {
			if _, err = os.Lstat(t.path); os.IsNotExist(err) {
				return nil
			}
		}
		return ErrRoutingConflict
	}
	if err != nil || actual != t.target {
		return ErrRoutingConflict
	}
	b, err := os.ReadFile(t.target)
	if err != nil || !bytes.Equal(b, t.raw) {
		return ErrRoutingConflict
	}
	return nil
}

func (t *fileTx) Commit(ctx context.Context, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lock == nil {
		return errClosedTx
	}
	// An unchanged save must not replace the file: a new inode or mtime
	// would make the daemon's watcher reload for nothing.
	if !t.fresh && bytes.Equal(raw, t.raw) {
		return t.unchanged()
	}
	if err := atomicChecked(t.target, raw, 0600, t.unchanged); err != nil {
		return err
	}
	t.raw, t.fresh = bytes.Clone(raw), false
	return nil
}

func (t *fileTx) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lock == nil {
		return nil
	}
	err := t.lock.Close()
	t.lock = nil
	return err
}

// Watch is main.go's watch: a 1 s os.Stat poll comparing presence, file
// identity, modification time and size. The baseline is taken before Watch
// returns, so a change made right after the call is reported.
func (b *fileBackend) Watch(ctx context.Context, keys ...Key) (<-chan Key, error) {
	paths := make([]string, len(keys))
	last := make([]os.FileInfo, len(keys))
	for i, k := range keys {
		name, err := fileName(k)
		if err != nil {
			return nil, err
		}
		paths[i] = filepath.Join(b.home, name)
		last[i], _ = os.Stat(paths[i])
	}
	ch := make(chan Key)
	go func() {
		defer close(ch)
		ticker := time.NewTicker(watchInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			for i, path := range paths {
				now, _ := os.Stat(path)
				before := last[i]
				last[i] = now
				if !statChanged(before, now) {
					continue
				}
				select {
				case ch <- keys[i]:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return ch, nil
}

func statChanged(before, now os.FileInfo) bool {
	return (now == nil) != (before == nil) || (now != nil && before != nil && (!os.SameFile(before, now) || before.ModTime() != now.ModTime() || before.Size() != now.Size()))
}
