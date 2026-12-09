package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// editorSaves runs every editor's save path against one revision. Each entry
// returns the editor's error; verify fails the test if a probe is reached.
func editorSaves(t *testing.T, s *Store, home, expected string) map[string]func() error {
	t.Helper()
	verify := func(*Config) error { t.Error("a refused save reached verification"); return nil }
	decision := DecisionPolicy{Models: []string{"voter"}, MinConfidence: .5, TimeoutMS: 1000}
	return map[string]func() error{
		"SaveRouting": func() error {
			_, err := s.SaveRouting(home, expected, RoutingSettings{Rules: []Rule{}, Tiers: map[string][]string{"default": {"local"}}})
			return err
		},
		"SaveRuleEdits": func() error {
			_, err := s.SaveRuleEdits(home, "global", home, expected, []Rule{}, false)
			return err
		},
		"SaveWorkTypesFor": func() error {
			_, err := s.SaveWorkTypesFor(home, "", expected, []WorkType{})
			return err
		},
		"EditPolicy": func() error {
			_, err := s.EditPolicy(home, "global", home, expected, PolicyDraft{Rules: []Rule{}}, true, verify, nil)
			return err
		},
		"SaveDecisionPolicy": func() error {
			return s.SaveDecisionPolicy(home, expected, decision, verify, nil)
		},
	}
}

// A dashboard or editor save on a fresh install must not create the policy:
// only setup (or the decision settings with the unconfigured revision) may.
func TestEditorSaveOnFreshInstallIsRejected(t *testing.T) {
	for _, expected := range []string{"", UnconfiguredRevision} {
		for name := range editorSaves(t, new(Store), "", expected) {
			if name == "SaveDecisionPolicy" && expected == UnconfiguredRevision {
				continue // the dashboard's first decision setup creates the policy
			}
			t.Run(name+"/"+expected, func(t *testing.T) {
				home := t.TempDir()
				s := new(Store)
				if err := editorSaves(t, s, home, expected)[name](); !errors.Is(err, ErrRoutingConflict) {
					t.Fatalf("fresh-install save = %v, want ErrRoutingConflict", err)
				}
				if _, err := os.Lstat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
					t.Fatalf("a refused save created the policy: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(home, SetupFile)); !os.IsNotExist(err) {
					t.Fatalf("a refused save wrote a setup receipt: %v", err)
				}
				if s.Load() != nil {
					t.Fatal("a refused save published a policy")
				}
			})
		}
	}
}

// A policy that declares a private path the running store has not loaded is
// refused by every editor; only a reload may add privacy declarations.
func TestEditorCannotAddPrivatePath(t *testing.T) {
	for name := range editorSaves(t, new(Store), "", "") {
		t.Run(name, func(t *testing.T) {
			s, home, path := routingFixture(t, systemOneSetupFixture())
			if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
				t.Fatal("setup was not verified", err)
			}
			raw := []byte(systemOneSetupFixture() + "private_paths: [" + t.TempDir() + "]\n")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			proof, err := os.ReadFile(filepath.Join(home, SetupFile))
			if err != nil {
				t.Fatal(err)
			}
			active := s.Load()
			if err := editorSaves(t, s, home, revision(raw))[name](); err == nil {
				t.Fatal("an editor saved a policy with an unloaded private path")
			}
			if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, raw) {
				t.Fatal("a refused save changed the policy", err)
			}
			if b, err := os.ReadFile(filepath.Join(home, SetupFile)); err != nil || !bytes.Equal(b, proof) {
				t.Fatal("a refused save changed the setup receipt", err)
			}
			if s.Load() != active || len(s.Load().PrivatePaths) != 0 {
				t.Fatal("a refused save published a private path")
			}
		})
	}
}
