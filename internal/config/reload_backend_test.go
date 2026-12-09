package config

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"testing"
)

// Reload publishes the bytes the store's backend serves, not config.yaml.
func TestReloadReadsThroughBackend(t *testing.T) {
	s, home, raw := verifiedStore(t)
	served := append(bytes.Clone(raw), []byte("# served by the backend\n")...)
	b := &fakeBackend{raw: served}
	s.backend = b
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	if _, reads, _, _ := b.counts(); reads != 1 {
		t.Fatalf("Reload read the backend %d times, want 1", reads)
	}
	if got, want := s.Load().Revision(), revision(served); got != want {
		t.Fatalf("Revision = %q, want the backend's %q (local file %q)", got, want, revision(raw))
	}
}

// An invalid policy from the backend revokes setup and keeps the last
// snapshot for diagnostics.
func TestReloadInvalidBackendPolicyRevokesSetup(t *testing.T) {
	s, home, raw := verifiedStore(t)
	before := s.Load()
	s.backend = &fakeBackend{raw: append(bytes.Clone(raw), []byte("not_a_policy_field: true\n")...)}
	if err := s.Reload(home); err == nil {
		t.Fatal("Reload accepted an invalid policy from the backend")
	}
	after := s.Load()
	if after.SetupVerified() {
		t.Fatal("an invalid policy from the backend left setup verified")
	}
	if after.Revision() != before.Revision() || !reflect.DeepEqual(after.Models, before.Models) || !reflect.DeepEqual(after.Decision, before.Decision) {
		t.Fatal("an invalid policy from the backend replaced the last snapshot")
	}
}

// On a fresh install the backend's not-found error still satisfies
// os.IsNotExist, which the CLI's fresh-install paths depend on.
func TestReloadFreshInstallIsNotExist(t *testing.T) {
	s := new(Store)
	err := s.Reload(t.TempDir())
	if !os.IsNotExist(err) || !errors.Is(err, ErrNotFound) {
		t.Fatalf("fresh Reload = %v, want a not-exist error", err)
	}
	if s.Load() != nil {
		t.Fatal("a fresh Reload published a snapshot")
	}
}
