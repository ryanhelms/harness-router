package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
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
			_, err := s.SaveRouting(home, expected, RoutingSettings{Rules: []Rule{}, Tiers: map[string][]string{"default": {"local", "remote"}, "coding": {"remote", "local"}, "private": {"local"}}})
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

// fakeBackend serves one fixed policy. With conflict set, every Check and
// Commit fails with ErrRoutingConflict, as if another writer always won.
type fakeBackend struct {
	raw      []byte
	conflict bool

	mu                     sync.Mutex
	begins, reads, commits int
	writes                 int
}

func (b *fakeBackend) Begin(context.Context, Key) (Tx, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.begins++
	return &fakeTx{b: b}, nil
}

func (b *fakeBackend) Read(context.Context, Key) (Document, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	return Document{Raw: bytes.Clone(b.raw), Revision: revision(b.raw)}, nil
}

func (b *fakeBackend) Write(context.Context, Key, []byte, string) (Document, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writes++
	return Document{}, ErrRoutingConflict
}

func (b *fakeBackend) Watch(context.Context, ...Key) (<-chan Key, error) {
	return nil, errors.New("fake backend does not watch")
}

func (b *fakeBackend) Capabilities() Caps { return Caps{Writable: true} }

func (b *fakeBackend) Raw() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.raw)
}

func (b *fakeBackend) counts() (begins, reads, commits, writes int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.begins, b.reads, b.commits, b.writes
}

type fakeTx struct{ b *fakeBackend }

func (t *fakeTx) Raw() []byte {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return bytes.Clone(t.b.raw)
}

func (t *fakeTx) Fresh() bool  { return false }
func (t *fakeTx) Close() error { return nil }

func (t *fakeTx) Check() error {
	if t.b.conflict {
		return ErrRoutingConflict
	}
	return nil
}

func (t *fakeTx) Commit(_ context.Context, raw []byte) error {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	t.b.commits++
	if t.b.conflict {
		return ErrRoutingConflict
	}
	t.b.raw = bytes.Clone(raw)
	return nil
}

// verifiedStore is a store whose file policy has passed setup. The test then
// points the store at backend b, which serves the same policy.
func verifiedStore(t *testing.T) (*Store, string, []byte) {
	t.Helper()
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("setup was not verified", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, home, raw
}

// txEditors are the editors that read and commit through Store.Backend.
var txEditors = []string{"SaveRouting", "SaveRuleEdits", "SaveWorkTypesFor", "EditPolicy", "SaveDecisionPolicy"}

// A backend that always loses the race turns every save into a conflict that
// publishes nothing and leaves the receipt, the local file and the policy alone.
func TestEditorsReportBackendConflict(t *testing.T) {
	for _, name := range txEditors {
		t.Run(name, func(t *testing.T) {
			s, home, raw := verifiedStore(t)
			b := &fakeBackend{raw: raw, conflict: true}
			s.backend = b
			proof, err := os.ReadFile(filepath.Join(home, SetupFile))
			if err != nil {
				t.Fatal(err)
			}
			active := s.Load()
			if err := editorSaves(t, s, home, revision(raw))[name](); !errors.Is(err, ErrRoutingConflict) {
				t.Fatalf("save through a conflicting backend = %v, want ErrRoutingConflict", err)
			}
			if begins, _, _, writes := b.counts(); begins != 1 || writes != 0 {
				t.Fatalf("save used the backend %d Begin, %d Write; want 1, 0", begins, writes)
			}
			requireUntouched(t, s, home, active, raw, proof)
		})
	}
}

// The private-path check runs on the bytes the backend serves, not only on
// config.yaml: no editor commits a policy that adds a private path.
func TestEditorsCannotAddPrivatePathThroughBackend(t *testing.T) {
	for _, name := range txEditors {
		t.Run(name, func(t *testing.T) {
			s, home, raw := verifiedStore(t)
			served := append(bytes.Clone(raw), []byte("private_paths: ["+t.TempDir()+"]\n")...)
			b := &fakeBackend{raw: served}
			s.backend = b
			proof, err := os.ReadFile(filepath.Join(home, SetupFile))
			if err != nil {
				t.Fatal(err)
			}
			active := s.Load()
			if err := editorSaves(t, s, home, revision(served))[name](); err == nil {
				t.Fatal("an editor saved a policy with an unloaded private path")
			}
			if begins, _, commits, writes := b.counts(); begins != 1 || commits != 0 || writes != 0 {
				t.Fatalf("refused save: %d Begin, %d Commit, %d Write; want 1, 0, 0", begins, commits, writes)
			}
			requireUntouched(t, s, home, active, raw, proof)
		})
	}
}

func requireUntouched(t *testing.T, s *Store, home string, active *Config, raw, proof []byte) {
	t.Helper()
	if s.Load() != active {
		t.Fatal("a refused save published a policy")
	}
	if b, err := os.ReadFile(filepath.Join(home, SetupFile)); err != nil || !bytes.Equal(b, proof) {
		t.Fatal("a refused save changed the setup receipt", err)
	}
	if b, err := os.ReadFile(filepath.Join(home, "config.yaml")); err != nil || !bytes.Equal(b, raw) {
		t.Fatal("a save through the backend wrote config.yaml", err)
	}
}

// editorReads runs every editor's read or preview path. Each returns the
// revision it reports, or expected when it reports none.
func editorReads(s *Store, home, expected string) map[string]func() (string, error) {
	routing := RoutingSettings{Rules: []Rule{}, Tiers: map[string][]string{"default": {"local", "remote"}, "coding": {"remote", "local"}, "private": {"local"}}}
	return map[string]func() (string, error){
		"RoutingFor": func() (string, error) {
			r, err := s.RoutingFor(home, "")
			return r.Revision, err
		},
		"PreviewRoutingFor": func() (string, error) {
			_, err := s.PreviewRoutingFor(home, "", routing)
			return expected, err
		},
		"WorkTypesFor": func() (string, error) {
			v, err := s.WorkTypesFor(home, "")
			return v.Revision, err
		},
		"WorkTypePolicy": func() (string, error) {
			_, err := s.WorkTypePolicy(home, "", expected)
			return expected, err
		},
		"EditPolicyPreview": func() (string, error) {
			r, err := s.EditPolicy(home, "global", home, expected, PolicyDraft{Rules: []Rule{}}, false, nil, nil)
			return r.Revision, err
		},
		"DecisionPolicyView": func() (string, error) {
			v, err := s.DecisionPolicyView(home)
			return v.Revision, err
		},
		"PreviewDecisionPolicy": func() (string, error) {
			_, err := s.PreviewDecisionPolicy(home, expected, DecisionPolicy{Models: []string{"voter"}, MinConfidence: .5, TimeoutMS: 1000})
			return expected, err
		},
		"RulesView": func() (string, error) {
			v, err := s.RulesView(home, "global", home)
			return v.Revision, err
		},
		"PreviewRuleEdits": func() (string, error) {
			v, _, err := s.PreviewRuleEdits(home, "global", home, expected, []Rule{})
			return v.Revision, err
		},
	}
}

// Reads and previews see the backend's policy, not a local config.yaml.
func TestEditorReadsUseBackend(t *testing.T) {
	s, home, raw := verifiedStore(t)
	served := append(bytes.Clone(raw), []byte("# served by the backend\n")...)
	for name, read := range editorReads(s, home, revision(served)) {
		t.Run(name, func(t *testing.T) {
			b := &fakeBackend{raw: served}
			s.backend = b
			got, err := read()
			if err != nil || got != revision(served) {
				t.Fatalf("read revision %q, %v; want the backend's %q", got, err, revision(served))
			}
			if begins, reads, commits, writes := b.counts(); reads+begins == 0 || commits+writes != 0 {
				t.Fatalf("read used the backend %d Read, %d Begin, %d Commit, %d Write", reads, begins, commits, writes)
			}
		})
	}
}

// The backend's not-found error keeps today's fresh-install answers.
func TestEditorReadsOnFreshInstall(t *testing.T) {
	home := t.TempDir()
	s := new(Store)
	if _, err := s.RoutingFor(home, ""); !os.IsNotExist(err) {
		t.Fatalf("RoutingFor on a fresh install = %v, want not-exist", err)
	}
	if _, err := s.WorkTypesFor(home, ""); !os.IsNotExist(err) {
		t.Fatalf("WorkTypesFor on a fresh install = %v, want not-exist", err)
	}
	if v, err := s.RulesView(home, "global", home); err != nil || v.Revision != UnconfiguredRevision {
		t.Fatalf("RulesView on a fresh install = %+v, %v", v, err)
	}
	if _, _, err := s.PreviewRuleEdits(home, "global", home, UnconfiguredRevision, []Rule{}); !errors.Is(err, ErrSetupRequired) {
		t.Fatalf("PreviewRuleEdits on a fresh install = %v, want ErrSetupRequired", err)
	}
	if v, err := s.DecisionPolicyView(home); err != nil || v.Revision != UnconfiguredRevision {
		t.Fatalf("DecisionPolicyView on a fresh install = %+v, %v", v, err)
	}
	p := DecisionPolicy{Models: []string{"voter"}, Definitions: map[string]Model{"voter": {URL: "http://127.0.0.1:11434", Model: "tev1:4b", Local: true, Protocol: "systemone"}}, MinConfidence: .5, TimeoutMS: 1000}
	if c, err := s.PreviewDecisionPolicy(home, UnconfiguredRevision, p); err != nil || len(c.Decision) != 1 {
		t.Fatalf("PreviewDecisionPolicy on a fresh install = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("a read created the policy: %v", err)
	}
}

// editorChanges runs each converted editor with a draft that changes the
// policy, and returns the revision the editor reports.
func editorChanges(t *testing.T, s *Store, home, expected string) map[string]func() (string, error) {
	t.Helper()
	tiers := map[string][]string{"default": {"local", "remote"}, "coding": {"local"}, "private": {"local"}}
	return map[string]func() (string, error){
		"SaveRouting": func() (string, error) {
			r, err := s.SaveRouting(home, expected, RoutingSettings{Rules: []Rule{}, Tiers: tiers})
			return r.Revision, err
		},
		"SaveRuleEdits": func() (string, error) {
			rule := Rule{Name: "Backend rule", Enabled: true, Keywords: []string{"backend"}, Target: "default"}
			v, err := s.SaveRuleEdits(home, "global", home, expected, []Rule{rule}, false)
			return v.Revision, err
		},
		"SaveWorkTypesFor": func() (string, error) {
			v, err := s.SaveWorkTypesFor(home, "", expected, []WorkType{textWork("backend")})
			return v.Revision, err
		},
		"EditPolicy": func() (string, error) {
			r, err := s.EditPolicy(home, "global", home, expected, PolicyDraft{WorkTypes: []WorkType{textWork("backend")}}, true, nil, nil)
			return r.Revision, err
		},
	}
}

// A changed draft commits once through the backend's Tx and publishes what
// it committed; the local config.yaml is not written.
func TestEditorsCommitThroughBackend(t *testing.T) {
	for name := range editorChanges(t, nil, "", "") {
		t.Run(name, func(t *testing.T) {
			s, home, raw := verifiedStore(t)
			b := &fakeBackend{raw: raw}
			s.backend = b
			proof, err := os.ReadFile(filepath.Join(home, SetupFile))
			if err != nil {
				t.Fatal(err)
			}
			got, err := editorChanges(t, s, home, revision(raw))[name]()
			if err != nil {
				t.Fatal(err)
			}
			begins, _, commits, writes := b.counts()
			if begins != 1 || commits != 1 || writes != 0 {
				t.Fatalf("save: %d Begin, %d Commit, %d Write; want 1, 1, 0", begins, commits, writes)
			}
			committed := b.Raw()
			if bytes.Equal(committed, raw) || got != revision(committed) || s.Load().Revision() != revision(committed) {
				t.Fatal("the editor did not publish the policy it committed")
			}
			if c, err := os.ReadFile(filepath.Join(home, "config.yaml")); err != nil || !bytes.Equal(c, raw) {
				t.Fatal("a save through the backend wrote config.yaml", err)
			}
			if p, err := os.ReadFile(filepath.Join(home, SetupFile)); err != nil || !bytes.Equal(p, proof) {
				t.Fatal("a policy edit changed the setup receipt", err)
			}
		})
	}
}

// decisionSaves runs each decision editor with a draft that changes the
// decision policy and passes verification.
func decisionSaves(s *Store, home, expected string, verified *int) map[string]func() error {
	p := DecisionPolicy{Models: []string{"voter"}, MinConfidence: .61, TimeoutMS: 1500}
	verify := func(*Config) error { *verified++; return nil }
	return map[string]func() error{
		"EditPolicy": func() error {
			_, err := s.EditPolicy(home, "global", home, expected, PolicyDraft{Decision: &p}, true, verify, nil)
			return err
		},
		"SaveDecisionPolicy": func() error {
			return s.SaveDecisionPolicy(home, expected, p, verify, nil)
		},
	}
}

// A backend that always conflicts makes a verified decision save return
// ErrRoutingConflict and leaves the receipt and the active policy untouched.
func TestDecisionSavesReportBackendConflict(t *testing.T) {
	for name := range decisionSaves(nil, "", "", nil) {
		t.Run(name, func(t *testing.T) {
			s, home, raw := verifiedStore(t)
			b := &fakeBackend{raw: raw, conflict: true}
			s.backend = b
			proof, err := os.ReadFile(filepath.Join(home, SetupFile))
			if err != nil {
				t.Fatal(err)
			}
			active := s.Load()
			verified := 0
			if err := decisionSaves(s, home, revision(raw), &verified)[name](); !errors.Is(err, ErrRoutingConflict) {
				t.Fatalf("decision save through a conflicting backend = %v, want ErrRoutingConflict", err)
			}
			if begins, _, commits, writes := b.counts(); begins != 1 || commits != 0 || writes != 0 {
				t.Fatalf("decision save: %d Begin, %d Commit, %d Write; want 1, 0, 0", begins, commits, writes)
			}
			requireUntouched(t, s, home, active, raw, proof)
			if !s.Load().SetupVerified() {
				t.Fatal("a refused decision save revoked setup")
			}
		})
	}
}

// A verified decision save commits the policy through the backend and keeps
// the receipt local, matching the committed policy.
func TestDecisionSavesCommitThroughBackend(t *testing.T) {
	for name := range decisionSaves(nil, "", "", nil) {
		t.Run(name, func(t *testing.T) {
			s, home, raw := verifiedStore(t)
			b := &fakeBackend{raw: raw}
			s.backend = b
			verified := 0
			if err := decisionSaves(s, home, revision(raw), &verified)[name](); err != nil || verified != 1 {
				t.Fatalf("decision save = %v after %d verifications", err, verified)
			}
			if begins, _, commits, writes := b.counts(); begins != 1 || commits != 1 || writes != 0 {
				t.Fatalf("decision save: %d Begin, %d Commit, %d Write; want 1, 1, 0", begins, commits, writes)
			}
			committed := b.Raw()
			active := s.Load()
			if bytes.Equal(committed, raw) || active.Revision() != revision(committed) || !active.SetupVerified() || active.Confidence != .61 {
				t.Fatal("the decision save did not publish the verified policy it committed")
			}
			if err := CheckSetupReceipt(home, active); err != nil {
				t.Fatal("the local receipt does not cover the committed policy", err)
			}
			if c, err := os.ReadFile(filepath.Join(home, "config.yaml")); err != nil || !bytes.Equal(c, raw) {
				t.Fatal("a save through the backend wrote config.yaml", err)
			}
		})
	}
}
