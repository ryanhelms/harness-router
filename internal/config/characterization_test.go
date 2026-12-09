package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These tests pin today's config.yaml behaviour before Store and the setup
// transaction move onto the Backend seam. They use only public behaviour and
// the file system, so they run unchanged on both sides of that refactor.

// agePolicy moves the file's mtime into the past, so a same-second rewrite
// cannot hide behind an identical timestamp.
func agePolicy(t *testing.T, path string) os.FileInfo {
	t.Helper()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func requireSameFile(t *testing.T, path string, before os.FileInfo, raw []byte) {
	t.Helper()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("unchanged save replaced config.yaml")
	}
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, raw) {
		t.Fatal("unchanged save altered config.yaml", err)
	}
}

func TestCharacterizeUnchangedRoutingSaveKeepsPolicyFile(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	before := agePolicy(t, path)
	r, err := s.RoutingFor(home, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveRouting(home, r.Revision, r.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	requireSameFile(t, path, before, []byte(editorConfig))
}

func TestCharacterizeUnchangedPolicyEditKeepsPolicyFile(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("setup was not verified", err)
	}
	before := agePolicy(t, path)
	draft := PolicyDraft{Rules: []Rule{}}
	if _, err := s.EditPolicy(home, "global", home, s.Load().Revision(), draft, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	requireSameFile(t, path, before, []byte(systemOneSetupFixture()))
}

// The lock refuses at once rather than waiting: a held decision-setup.lock
// turns a routing save into a conflict that leaves config.yaml untouched.
func TestCharacterizeHeldSetupLockRefusesRoutingSave(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	before := agePolicy(t, path)
	r, err := s.RoutingFor(home, "")
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}

	lock, err := os.OpenFile(filepath.Join(home, "decision-setup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = lockDecisionSetup(lock); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveRouting(home, r.Revision, r.RoutingSettings); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("save while setup lock was held:", err)
	}
	requireSameFile(t, path, before, []byte(editorConfig))

	if err = lock.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveRouting(home, r.Revision, r.RoutingSettings)
	if err != nil {
		t.Fatal("save after the lock was released:", err)
	}
	if got := saved.Tiers["coding"]; len(got) != 1 || got[0] != "local" {
		t.Fatal("save after release did not apply", got)
	}
}

// A zero-value Store, as the CLI and adapters build it, reads and writes
// home/config.yaml.
func TestCharacterizeZeroValueStoreUsesHomeConfig(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte(editorConfig), 0600); err != nil {
		t.Fatal(err)
	}
	var s Store
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	r, err := s.RoutingFor(home, "")
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}
	saved, err := s.SaveRouting(home, r.Revision, r.RoutingSettings)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || revision(raw) != saved.Revision || bytes.Equal(raw, []byte(editorConfig)) {
		t.Fatal("zero-value store did not write home/config.yaml", err)
	}
	if s.Load().Revision() != saved.Revision {
		t.Fatal("zero-value store did not publish the saved policy")
	}
}

// Added with Store.Backend, so it cannot run on the code before it: the
// zero-value Store falls back to FileBackend(home) without storing it.
func TestZeroValueStoreBackendIsFileBackend(t *testing.T) {
	home := t.TempDir()
	for _, s := range []*Store{nil, new(Store)} {
		b, ok := s.Backend(home).(*fileBackend)
		if !ok || b.home != home {
			t.Fatalf("zero-value store backend = %#v", s.Backend(home))
		}
	}
	var s Store
	if b := s.Backend(home); b.(*fileBackend).home != home || s.backend != nil {
		t.Fatal("Backend stored its fallback")
	}
	custom := FileBackend(t.TempDir())
	s.backend = custom
	if s.Backend(home) != custom {
		t.Fatal("store ignored its configured backend")
	}
}
