package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const editorConfig = `# router operator notes
models:
  local:
    url: "http://127.0.0.1:11434" # leave provider details alone
    model: local
    protocol: ollama
    max_context: 4096
    local: true
  remote:
    url: "https://example.invalid"
    model: remote
    protocol: chat
    max_context: 4096
    key_env: EXAMPLE_PRIVATE_KEY_NAME
tiers:
  default: [local, remote]
  coding: [remote, local] # coding fallback
  private: [local]
decision_models: [local]
decision_prompt: 'preserve this exact quoting' # operator note
`

func routingFixture(t *testing.T, raw string) (*Store, string, string) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	s := new(Store)
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	return s, home, path
}

func TestSaveRoutingPreservesConfigAndPublishesWithoutMutatingReaders(t *testing.T) {
	const tail = "---\n# retained metadata from another consumer\nversion: 2\n"
	s, home, path := routingFixture(t, editorConfig+tail)
	original := s.Load()
	snap, err := s.Routing(home)
	if err != nil || !reflect.DeepEqual(snap.Models, []string{"local", "remote"}) || snap.Rules == nil {
		t.Fatalf("bad snapshot %#v %v", snap, err)
	}
	noChange, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings)
	if err != nil || noChange.Revision != snap.Revision {
		t.Fatalf("no-op save %#v %v", noChange, err)
	}
	snap.Tiers["default"] = []string{"remote", "local"}
	snap.Rules = []Rule{{Name: "Work", Harness: "codex", Target: "coding", Enabled: true}}
	saved, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision == snap.Revision || s.Load() == original || len(original.Rules) != 0 || original.Tiers["default"][0] != "local" {
		t.Fatal("save mutated an in-flight config")
	}
	if s.Load().MatchRule("codex", "", "new task") == nil {
		t.Fatal("rules not published to live store")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"# router operator notes", `url: "http://127.0.0.1:11434" # leave provider details alone`, "# coding fallback", "decision_prompt: 'preserve this exact quoting' # operator note", tail} {
		if !bytes.Contains(contents, []byte(text)) {
			t.Fatalf("lost YAML content %q", text)
		}
	}
	if err := s.Reload(home); err != nil || s.Load().MatchRule("codex", "", "new task") == nil || !reflect.DeepEqual(s.Load().Tiers["default"], snap.Tiers["default"]) {
		t.Fatalf("reload %v", err)
	}
	snap.Rules[0].Name = "mutated"
	saved.Tiers["default"][0] = "mutated"
	if s.Load().Rules[0].Name != "Work" || s.Load().Tiers["default"][0] != "remote" {
		t.Fatal("snapshot shared mutable configuration")
	}
}

func TestRoutingConflictsIncludeConcurrentAndExternalEdits(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	snap, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	settings := snap.RoutingSettings
	settings.Rules = []Rule{{Name: "A", Enabled: true, Target: "local", Harness: "codex"}}
	begin := make(chan struct{})
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { <-begin; _, err := s.SaveRouting(home, snap.Revision, settings); done <- err }()
	}
	close(begin)
	first, second := <-done, <-done
	if !(first == nil && errors.Is(second, ErrRoutingConflict) || second == nil && errors.Is(first, ErrRoutingConflict)) {
		t.Fatalf("writers returned %v, %v", first, second)
	}
	active := s.Load()
	latest, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	external := []byte("# edited externally: even invalid settings must survive\nmodels: [")
	if err := os.WriteFile(path, external, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRouting(home, latest.Revision, settings); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal(err)
	}
	current, _ := os.ReadFile(path)
	if !bytes.Equal(current, external) || s.Load() != active {
		t.Fatal("overwrote external edit or changed live config")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRouting(home, latest.Revision, settings); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal(err)
	}
}

func TestRoutingDraftValidation(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	state := s.Load()
	for name, mutate := range map[string]func(*RoutingSettings){
		"missing rules":   func(s *RoutingSettings) { s.Rules = nil },
		"missing tier":    func(s *RoutingSettings) { delete(s.Tiers, "coding") },
		"unknown tier":    func(s *RoutingSettings) { s.Tiers["typo"] = []string{"local"} },
		"empty default":   func(s *RoutingSettings) { s.Tiers["default"] = []string{} },
		"missing private": func(s *RoutingSettings) { delete(s.Tiers, "private") },
		"remote private":  func(s *RoutingSettings) { s.Tiers["private"] = []string{"remote"} },
		"undefined model": func(s *RoutingSettings) { s.Tiers["coding"] = []string{"missing"} },
		"null chain":      func(s *RoutingSettings) { s.Tiers["coding"] = nil },
		"undefined target": func(s *RoutingSettings) {
			s.Rules = []Rule{{Name: "Rule", Harness: "pi", Target: "missing", Enabled: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot, err := s.Routing(home)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&snapshot.RoutingSettings)
			if _, err := s.SaveRouting(home, snapshot.Revision, snapshot.RoutingSettings); !errors.Is(err, ErrInvalidRouting) {
				t.Fatal(err)
			}
			if _, err := s.PreviewRouting(home, snapshot.RoutingSettings); !errors.Is(err, ErrInvalidRouting) {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(path)
			if string(raw) != editorConfig || s.Load() != state {
				t.Fatal("invalid editing changed configuration")
			}
		})
	}
}

func TestRoutingAliasCannotRewriteDecisionModels(t *testing.T) {
	raw := strings.Replace(editorConfig, "default: [local, remote]", "default: &common [local, remote]", 1)
	raw = strings.Replace(raw, "decision_models: [local]", "decision_models: *common", 1)
	s, home, path := routingFixture(t, raw)
	snap, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	snap.Tiers["default"] = []string{"remote"}
	if _, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != raw {
		t.Fatal("updated unrelated YAML alias")
	}
}

func TestRoutingSavePreservesLinkedConfig(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	real := filepath.Join(t.TempDir(), "router-private.yaml")
	if err := os.Rename(path, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Skip(err)
	}
	snap, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	snap.Rules = []Rule{{Name: "Work", Harness: "claude", Target: "local", Enabled: true}}
	if _, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.Readlink(path); err != nil || actual != real {
		t.Fatal("lost operator's linked config", actual, err)
	}
	raw, err := os.ReadFile(real)
	if err != nil || !bytes.Contains(raw, []byte("name: Work")) {
		t.Fatal("target file unchanged", err)
	}
}

func TestRoutingEditorPreservesRemoteOnlyConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, private string }{
		{"absent", ""}, {"empty", "  private: []\n"}, {"null", "  private: null\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `models:
  remote: {url: https://example.invalid, model: remote, protocol: chat, max_context: 4096}
tiers:
  default: [remote]
` + tc.private + "decision_models: [remote]\n"
			s, home, path := routingFixture(t, raw)
			snap, err := s.Routing(home)
			if err != nil {
				t.Fatal(err)
			}
			if _, present := snap.Tiers["private"]; present != (tc.private != "") {
				t.Fatal("snapshot changed configured tiers")
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != raw {
				t.Fatal("reading the editor changed configuration", err)
			}
			snap.Rules = []Rule{{Name: "Remote tasks", Enabled: true, Harness: "codex", Target: "default"}}
			preview, err := s.PreviewRouting(home, snap.RoutingSettings)
			if err != nil || preview.MatchRule("codex", "", "work") == nil || len(preview.Tiers["private"]) != 0 {
				t.Fatal("remote-only preview", err)
			}
			saved, err := s.SaveRouting(home, snap.Revision, snap.RoutingSettings)
			if err != nil {
				t.Fatal(err)
			}
			if _, present := saved.Tiers["private"]; present != (tc.private != "") {
				t.Fatal("save invented a tier")
			}
			if err := s.Reload(home); err != nil || len(s.Load().Tiers["private"]) != 0 {
				t.Fatal("remote-only config changed privacy", err)
			}
		})
	}
}
