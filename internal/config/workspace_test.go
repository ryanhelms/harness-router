package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceRoutingInheritanceIsolationAndReset(t *testing.T) {
	const otherDoc = "---\n# metadata for a different consumer\nversion: 2\n"
	s, home, path := routingFixture(t, editorConfig+otherDoc)
	a, b := filepath.Join(home, "project-a"), filepath.Join(home, "project-b")
	initial := s.Load()
	project, err := s.RoutingFor(home, a)
	if err != nil || project.HasOverride || initial.ForWorkspace(a) != initial {
		t.Fatalf("fresh workspace: %+v, %v", project, err)
	}
	project.Tiers["coding"] = []string{"local"}
	preview, err := s.PreviewRoutingFor(home, a, project.RoutingSettings)
	if err != nil || !slices.Equal(preview.Tiers["coding"], []string{"local"}) || s.Load() != initial {
		t.Fatalf("workspace preview published or rejected: %v", err)
	}
	project, err = s.SaveRoutingFor(home, a, project.Revision, project.RoutingSettings)
	if err != nil || !project.HasOverride {
		t.Fatal(err, project)
	}
	root := s.Load()
	view := root.ForWorkspace(a)
	if view == root || root.ForWorkspace(b) != root || root.ForWorkspace(filepath.Join(a, "child")) != root || root.ForWorkspace(a+"-other") != root {
		t.Fatal("workspace override was not exact")
	}
	if testing.AllocsPerRun(100, func() {
		if root.ForWorkspace(a) != view || root.ForWorkspace(b) != root {
			t.Fatal("configuration view changed during lookups")
		}
	}) != 0 {
		t.Fatal("workspace lookup allocated")
	}
	if initial.Tiers["coding"][0] != "remote" || len(root.WorkspaceOverrides[a].Tiers) != 1 || root.WorkspaceOverrides[a].Rules != nil {
		t.Fatal("workspace save copied inherited settings or mutated a reader")
	}
	global, err := s.Routing(home)
	if err != nil || global.HasOverride {
		t.Fatal(global, err)
	}
	global.Tiers["default"] = []string{"remote"}
	global.Rules = []Rule{{Name: "Baseline", Enabled: true, Harness: "codex", Target: "default"}}
	global, err = s.SaveRouting(home, global.Revision, global.RoutingSettings)
	if err != nil {
		t.Fatal(err)
	}
	project, err = s.RoutingFor(home, a)
	if err != nil || !project.HasOverride || !slices.Equal(project.Tiers["default"], []string{"remote"}) || len(project.Rules) != 1 || !slices.Equal(project.Tiers["coding"], []string{"local"}) {
		t.Fatalf("inheritance after global save: %+v, %v", project, err)
	}
	visible, _ := json.Marshal(global)
	if bytes.Contains(visible, []byte(a)) || bytes.Contains(visible, []byte("workspace_overrides")) {
		t.Fatal("workspace inventory appeared in global editor snapshot")
	}
	project.Rules = []Rule{}
	project, err = s.SaveRoutingFor(home, a, project.Revision, project.RoutingSettings)
	if err != nil || !s.Load().WorkspaceOverrides[a].hasRuleOverride() {
		t.Fatal(project, err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	if len(s.Load().ForWorkspace(a).Rules) != 0 || len(s.Load().ForWorkspace(b).Rules) != 1 {
		t.Fatal("explicit empty rule list lost on reload")
	}
	project.Tiers["coding"] = global.Tiers["coding"]
	project, err = s.SaveRoutingFor(home, a, project.Revision, project.RoutingSettings)
	if err != nil || len(s.Load().WorkspaceOverrides[a].Tiers) != 0 || !project.HasOverride {
		t.Fatal(project, err)
	}
	if _, err := s.ResetRoutingFor(home, a, global.Revision); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("stale reset succeeded", err)
	}
	project, err = s.ResetRoutingFor(home, a, project.Revision)
	if err != nil || project.HasOverride || len(project.Rules) != 1 || s.Load().ForWorkspace(a) != s.Load() {
		t.Fatal(project, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("workspace_overrides")) || !bytes.Contains(raw, []byte(otherDoc)) || !bytes.Contains(raw, []byte("# coding fallback")) {
		t.Fatal("reset damaged global YAML", err)
	}
}

func TestWorkspaceValidationProtectsOtherScopes(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	a, b := filepath.Join(home, "one-private-name"), filepath.Join(home, "two")
	project, err := s.RoutingFor(home, a)
	if err != nil {
		t.Fatal(err)
	}
	project.Rules = []Rule{{Name: "Private unreleased name", Enabled: true, Harness: "private-client", Target: "coding"}}
	if _, err = s.SaveRoutingFor(home, a, project.Revision, project.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	global, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	global.Tiers["coding"] = []string{}
	_, err = s.SaveRouting(home, global.Revision, global.RoutingSettings)
	if !errors.Is(err, ErrInvalidRouting) || strings.Contains(err.Error(), "unreleased") || strings.Contains(err.Error(), a) {
		t.Fatal("invalid global draft exposed a workspace detail", err)
	}
	if _, err = s.SaveRoutingFor(home, b, global.Revision, global.RoutingSettings); err != nil {
		t.Fatal("unrelated workspace affected validation", err)
	}
	sb, err := s.RoutingFor(home, b)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(sb)
	if strings.Contains(string(js), "unreleased") || strings.Contains(string(js), a) {
		t.Fatal("workspace editor returned another workspace's data")
	}
	sb.Tiers["private"] = []string{"remote"}
	old := s.Load()
	if _, err = s.SaveRoutingFor(home, b, sb.Revision, sb.RoutingSettings); !errors.Is(err, ErrInvalidRouting) || s.Load() != old {
		t.Fatal("weakened private tier", err)
	}
	if _, err = s.ResetRoutingFor(home, "", sb.Revision); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("global reset accepted")
	}
	if _, err = s.RoutingFor(home, "../escape"); !errors.Is(err, ErrInvalidRouting) {
		t.Fatal("relative workspace accepted")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("invalid_unrelated_secret: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RoutingFor(home, b); err == nil || strings.Contains(err.Error(), "unrelated_secret") || errors.Is(err, ErrInvalidRouting) {
		t.Fatal("bad legacy YAML exposed to editor", err)
	}
	if s.Reload(home) == nil || s.Load() != old {
		t.Fatal("invalid YAML changed live routing")
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestEditorUsesOnlyPreviouslyResolvedPrivateRoots(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private-operator-root")
	alias := filepath.Join(root, "alias")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, alias); err != nil {
		t.Skip(err)
	}
	s, home, path := routingFixture(t, editorConfig+"private_paths: ["+alias+"]\n")
	expected := s.Load().PrivatePaths[0]
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "missing-workspace")
	snap, err := s.RoutingFor(home, workspace)
	if err != nil {
		t.Fatalf("dashboard reread the deleted private path: %v", err)
	}
	snap.Tiers["coding"] = []string{"local"}
	p, err := s.PreviewRoutingFor(home, workspace, snap.RoutingSettings)
	if err != nil || !slices.Equal(p.PrivatePaths, []string{expected}) {
		t.Fatal("private roots changed in preview", err)
	}
	if _, err = s.SaveRoutingFor(home, workspace, snap.Revision, snap.RoutingSettings); err != nil || s.Load().ForWorkspace(workspace).PrivatePaths[0] != expected {
		t.Fatal("dashboard save failed to reuse private roots", err)
	}
	old := s.Load()
	if s.Reload(home) == nil || s.Load() != old {
		t.Fatal("runtime reload accepted broken privacy root")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(raw, []byte(alias), []byte(private), 1)
	if bytes.Equal(raw, changed) {
		t.Fatal("fixture has no privacy declaration")
	}
	if err = os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RoutingFor(home, workspace); err == nil || strings.Contains(err.Error(), private) {
		t.Fatal("dashboard accepted or exposed unvalidated privacy change", err)
	}
	if _, err = s.SaveRoutingFor(home, workspace, revision(changed), snap.RoutingSettings); err == nil || s.Load() != old {
		t.Fatal("save published unvalidated privacy declarations", err)
	}
	if err = s.Reload(home); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RoutingFor(home, workspace); err != nil {
		t.Fatal("editor did not recover after valid reload", err)
	}
}

func TestWorkspaceConcurrentSaveSharesFileRevision(t *testing.T) {
	s, home, _ := routingFixture(t, editorConfig)
	initial, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	initial.Tiers["coding"] = []string{"local"}
	workspaces := []string{filepath.Join(home, "a"), filepath.Join(home, "b")}
	start := make(chan struct{})
	errorsCh := make(chan error, len(workspaces))
	for _, workspace := range workspaces {
		go func() {
			<-start
			_, err := s.SaveRoutingFor(home, workspace, initial.Revision, initial.RoutingSettings)
			errorsCh <- err
		}()
	}
	close(start)
	first, second := <-errorsCh, <-errorsCh
	if !((first == nil && errors.Is(second, ErrRoutingConflict)) || (second == nil && errors.Is(first, ErrRoutingConflict))) {
		t.Fatalf("concurrent workspace saves returned %v and %v", first, second)
	}
	if err := s.Reload(home); err != nil || len(s.Load().WorkspaceOverrides) != 1 {
		t.Fatal("workspace conflict did not preserve the winning write", err)
	}
}

func TestWorkspaceAliasCannotModifyAnotherWorkspace(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	raw := editorConfig + "workspace_overrides:\n  " + a + ":\n    tiers:\n      coding: &shared_chain [local] # keep marker\n  " + b + ":\n    tiers:\n      coding: *shared_chain\n"
	s, home, path := routingFixture(t, raw)
	snap, err := s.RoutingFor(home, a)
	if err != nil {
		t.Fatal(err)
	}
	snap.Tiers["coding"] = []string{"remote"}
	if _, err = s.SaveRoutingFor(home, a, snap.Revision, snap.RoutingSettings); !errors.Is(err, ErrInvalidRouting) {
		t.Fatalf("save allowed YAML anchor to alter a sibling's chain: %v", err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != raw || !slices.Equal(s.Load().ForWorkspace(b).Tiers["coding"], []string{"local"}) {
		t.Fatal("failed edit changed config", err)
	}
}
