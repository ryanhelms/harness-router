package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

func TestStateEncrypted(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "plugins", "p")
	s := newState(dir)
	secret := []byte("very secret value")
	if err := s.Put(ctx, "token", secret); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	files, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(stateDir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("state dir mode = %v, %v; want 0700", fi.Mode().Perm(), err)
		}
	}
	var key []byte
	var data [][]byte
	for _, f := range files {
		p := filepath.Join(stateDir, f.Name())
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() {
			t.Fatalf("%s is not a regular file", f.Name())
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v, want 0600", f.Name(), fi.Mode().Perm())
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name() == stateKeyFile {
			key = b
			continue
		}
		data = append(data, b)
		if bytes.Contains(b, secret) {
			t.Fatalf("%s holds the plaintext", f.Name())
		}
	}
	if len(key) != 32 {
		t.Fatalf("key is %d bytes, want 32", len(key))
	}
	if len(data) != 1 {
		t.Fatalf("got %d value files, want 1", len(data))
	}

	// A fresh store over the same directory reads the value with the same key.
	got, found, err := newState(dir).Get(ctx, "token")
	if err != nil || !found || !bytes.Equal(got, secret) {
		t.Fatalf("Get = %q, %v, %v", got, found, err)
	}

	// Tampered data fails to read; it is not reported as missing.
	p := filepath.Join(stateDir, valueFile(t, s, "token"))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Get(ctx, "token"); err == nil || found {
		t.Fatalf("tampered Get = found %v, err %v; want an error", found, err)
	}

	// A value moved to another key's file fails to read.
	if err := s.Put(ctx, "a", []byte("A")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "b", []byte("B")); err != nil {
		t.Fatal(err)
	}
	pa, pb := filepath.Join(stateDir, valueFile(t, s, "a")), filepath.Join(stateDir, valueFile(t, s, "b"))
	ba, err := os.ReadFile(pa)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pb, ba, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, "b"); err == nil {
		t.Fatal("value swapped between keys read back")
	}
}

func valueFile(t *testing.T, s *state, key string) string {
	t.Helper()
	return s.fileName(key)
}

var hexName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Keys never become file names: "." and ".." are valid keys.
func TestStateKeysAreNotFileNames(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "plugins", "p")
	s := newState(dir)
	long := strings.Repeat("a", sdk.MaxStateKeyLen)
	keys := []string{".", "..", "...", "-", long}
	for i, k := range keys {
		if err := s.Put(ctx, k, []byte{byte(i)}); err != nil {
			t.Fatalf("Put(%q): %v", k, err)
		}
	}
	for i, k := range keys {
		v, found, err := s.Get(ctx, k)
		if err != nil || !found || !bytes.Equal(v, []byte{byte(i)}) {
			t.Fatalf("Get(%q) = %v, %v, %v", k, v, found, err)
		}
	}
	files, err := os.ReadDir(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(keys)+1 {
		t.Fatalf("state dir holds %d files, want %d", len(files), len(keys)+1)
	}
	for _, f := range files {
		if f.Name() != stateKeyFile && !hexName.MatchString(f.Name()) {
			t.Fatalf("unexpected file %q", f.Name())
		}
	}
	// Nothing escaped the plugin's directory.
	top, err := os.ReadDir(root)
	if err != nil || len(top) != 1 || top[0].Name() != "plugins" {
		t.Fatalf("root holds %v, %v", top, err)
	}
	inner, err := os.ReadDir(dir)
	if err != nil || len(inner) != 1 || inner[0].Name() != "state" {
		t.Fatalf("plugin dir holds %v, %v", inner, err)
	}

	for _, k := range []string{"", "a/b", "../x", "A", strings.Repeat("a", sdk.MaxStateKeyLen+1), "a\x00"} {
		if err := s.Put(ctx, k, nil); !errors.Is(err, sdk.ErrStateKey) {
			t.Fatalf("Put(%q) = %v, want ErrStateKey", k, err)
		}
		if _, _, err := s.Get(ctx, k); !errors.Is(err, sdk.ErrStateKey) {
			t.Fatalf("Get(%q) = %v, want ErrStateKey", k, err)
		}
		if err := s.Delete(ctx, k); !errors.Is(err, sdk.ErrStateKey) {
			t.Fatalf("Delete(%q) = %v, want ErrStateKey", k, err)
		}
	}
}

func TestStateGetPutDelete(t *testing.T) {
	ctx := context.Background()
	s := newState(filepath.Join(t.TempDir(), "p"))
	if v, found, err := s.Get(ctx, "missing"); err != nil || found || v != nil {
		t.Fatalf("Get(missing) = %v, %v, %v", v, found, err)
	}
	if err := s.Delete(ctx, "missing"); err != nil {
		t.Fatalf("Delete(missing) = %v", err)
	}
	if err := s.Put(ctx, "k", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "k", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if v, _, err := s.Get(ctx, "k"); err != nil || string(v) != "two" {
		t.Fatalf("Get after overwrite = %q, %v", v, err)
	}
	if err := s.Put(ctx, "empty", nil); err != nil {
		t.Fatal(err)
	}
	if v, found, err := s.Get(ctx, "empty"); err != nil || !found || len(v) != 0 {
		t.Fatalf("Get(empty) = %v, %v, %v", v, found, err)
	}
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Get(ctx, "k"); err != nil || found {
		t.Fatalf("Get after Delete = %v, %v", found, err)
	}
	if err := s.Put(ctx, "big", make([]byte, sdk.MaxStateValueLen+1)); !errors.Is(err, sdk.ErrStateValue) {
		t.Fatalf("Put(too large) = %v, want ErrStateValue", err)
	}
	if err := s.Put(ctx, "max", make([]byte, sdk.MaxStateValueLen)); err != nil {
		t.Fatalf("Put(1 MiB) = %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Put(cctx, "k", []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put with cancelled ctx = %v", err)
	}
}

func TestStateRefusesWrongKeyFile(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state", stateKeyFile), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newState(dir).Put(ctx, "k", []byte("v")); err == nil {
		t.Fatal("store used a 5-byte key")
	}
	if runtime.GOOS != "windows" {
		open := filepath.Join(t.TempDir(), "p")
		if err := os.MkdirAll(filepath.Join(open, "state"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(open, "state"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := newState(open).Put(ctx, "k", []byte("v")); err == nil {
			t.Fatal("store used a group-readable directory")
		}
	}
}

func TestStateConcurrent(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "p")
	a, b := newState(dir), newState(dir)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := a
			if i%2 == 1 {
				s = b
			}
			if err := s.Put(ctx, "shared", []byte{byte(i)}); err != nil {
				t.Error(err)
			}
			if _, _, err := s.Get(ctx, "shared"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}
