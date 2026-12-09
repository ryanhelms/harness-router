package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
)

// watchBackend reports policy changes only when the test sends them.
type watchBackend struct{ changes chan config.Key }

func (b *watchBackend) Begin(context.Context, config.Key) (config.Tx, error) {
	return nil, errors.New("not used")
}
func (b *watchBackend) Read(context.Context, config.Key) (config.Document, error) {
	return config.Document{}, errors.New("not used")
}
func (b *watchBackend) Write(context.Context, config.Key, []byte, string) (config.Document, error) {
	return config.Document{}, errors.New("not used")
}
func (b *watchBackend) Watch(context.Context, ...config.Key) (<-chan config.Key, error) {
	return b.changes, nil
}
func (b *watchBackend) Capabilities() config.Caps { return config.Caps{Watch: true} }

// startWatch runs watchChanges with a receipt tick the test drives. Sending a
// tick returns only once the watcher has finished its previous event, so
// tick() both triggers a receipt check and waits for earlier work.
func startWatch(t *testing.T, b config.Backend, receipt string) (tick func(), reloads func() int32) {
	t.Helper()
	ticks := make(chan time.Time)
	var n atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchChanges(ctx, b, receipt, ticks, func() { n.Add(1) })
	}()
	t.Cleanup(func() { cancel(); <-done })
	tick = func() { ticks <- time.Time{} }
	tick() // The watcher has taken its baseline.
	return tick, n.Load
}

// The watcher reloads once per policy change and once per receipt-only change.
func TestWatchReloadsOncePerChange(t *testing.T) {
	receipt := filepath.Join(t.TempDir(), config.SetupFile)
	b := &watchBackend{changes: make(chan config.Key)}
	tick, reloads := startWatch(t, b, receipt)
	expect := func(step string, want int32) {
		t.Helper()
		tick()
		tick()
		if got := reloads(); got != want {
			t.Fatalf("%s: %d reloads, want %d", step, got, want)
		}
	}
	expect("no change", 0)
	b.changes <- config.PolicyKey
	expect("policy change", 1)
	writeReceipt(t, receipt, "a")
	expect("receipt created", 2)
	writeReceipt(t, receipt, "bb")
	expect("receipt rewritten", 3)
	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	expect("receipt removed", 4)
}

// writeReceipt replaces the receipt atomically, as the router does. The
// watcher may still be checking the receipt for the previous tick, and a
// plain WriteFile could let it see a created but still empty file.
func writeReceipt(t *testing.T, path, data string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// A receipt change already on disk when a policy change arrives shares its
// reload: the next receipt check does not reload again.
func TestWatchFoldsReceiptIntoPolicyReload(t *testing.T) {
	receipt := filepath.Join(t.TempDir(), config.SetupFile)
	b := &watchBackend{changes: make(chan config.Key)}
	tick, reloads := startWatch(t, b, receipt)
	if err := os.WriteFile(receipt, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	b.changes <- config.PolicyKey
	tick()
	if got := reloads(); got != 1 {
		t.Fatalf("receipt and policy change: %d reloads, want 1", got)
	}
}

// The daemon's store watches config.yaml through the file backend: a policy
// edit reloads it once.
func TestWatchFileBackendReloadsOnPolicyChange(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("# first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, reloads := startWatch(t, config.FileBackend(home), filepath.Join(home, config.SetupFile))
	if err := os.WriteFile(path, []byte("# second, longer\n"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for reloads() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := reloads(); got != 1 {
		t.Fatalf("policy edit: %d reloads, want 1", got)
	}
}

// A fresh install answers config get with the unconfigured policy.
func TestFreshInstallConfigGet(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HARNESS_ROUTER_HOME", home)
	var out bytes.Buffer
	if err := configCommand(context.Background(), home, []string{"get"}, strings.NewReader("{}"), &out); err != nil {
		t.Fatalf("fresh config get = %v", err)
	}
	if !strings.Contains(out.String(), config.UnconfiguredRevision) {
		t.Fatalf("fresh config get = %s", out.String())
	}
}
