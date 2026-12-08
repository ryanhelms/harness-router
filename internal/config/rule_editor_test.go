package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScopedRuleTransactionsValidatePreserveAndReset(t *testing.T) {
	cwd, neighbor := t.TempDir(), t.TempDir()
	raw := "routing_mode: tier_first\n" + editorConfig + "rules:\n" +
		"  - {name: Here, enabled: true, workspace: " + cwd + "/., target: local}\n" +
		"  - {name: Hidden, enabled: true, workspace: " + neighbor + ", target: local} # retained\n" +
		"  - {name: Fallback, enabled: true, harness: codex, target: default}\n" +
		"workspace_overrides:\n  " + cwd + ":\n    tiers: {coding: [local]}\n"
	s, home, path := routingFixture(t, raw)
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	v, err := s.RulesView(home, "global", cwd)
	if err != nil || len(v.Rules) != 2 || v.Rules[0].Workspace != "." {
		t.Fatalf("view %#v, %v", v, err)
	}
	b, _ := json.Marshal(v)
	if bytes.Contains(b, []byte(neighbor)) || bytes.Contains(b, []byte("Hidden")) || bytes.Contains(b, []byte(cwd)) || bytes.Contains(b, []byte("example.invalid")) {
		t.Fatalf("unsafe projection %s", b)
	}
	again, err := s.SaveRuleEdits(home, "global", cwd, v.Revision, v.Rules, false)
	if err != nil || again.Revision != v.Revision {
		t.Fatalf("no-op changed alias spelling or revision: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []Rule{
		{Name: "bad target", Enabled: true, Harness: "codex", Target: "unknown"},
		{Name: "no selectors", Enabled: true, Target: "local"},
		{Name: "foreign", Enabled: true, Workspace: neighbor, Target: "local"},
	} {
		_, _, previewErr := s.PreviewRuleEdits(home, "global", cwd, v.Revision, []Rule{rule})
		_, applyErr := s.SaveRuleEdits(home, "global", cwd, v.Revision, []Rule{rule}, false)
		if !errors.Is(previewErr, ErrInvalidRouting) || !errors.Is(applyErr, ErrInvalidRouting) || previewErr.Error() != applyErr.Error() {
			t.Fatalf("validation diverged %v %v", previewErr, applyErr)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("invalid save changed config bytes")
		}
	}
	draft := v.Rules[1:]
	preview, _, err := s.PreviewRuleEdits(home, "global", cwd, v.Revision, draft)
	if err != nil || preview.Revision != v.Revision || len(preview.Rules) != 1 {
		t.Fatalf("preview %+v: %v", preview, err)
	}
	saved, err := s.SaveRuleEdits(home, "global", cwd, v.Revision, draft, false)
	if err != nil || saved.Revision == v.Revision {
		t.Fatalf("apply: %v", err)
	}
	if match := s.Load().MatchRule("codex", neighbor, "hello"); match == nil || match.Name != "Hidden" {
		t.Fatal("deleting an earlier rule changed a hidden rule's precedence")
	}
	if _, _, err := s.PreviewRuleEdits(home, "global", cwd, v.Revision, nil); !errors.Is(err, ErrRoutingConflict) {
		t.Fatalf("stale preview: %v", err)
	}
	if _, err := s.SaveRuleEdits(home, "global", cwd, v.Revision, nil, true); !errors.Is(err, ErrRoutingConflict) {
		t.Fatalf("stale reset: %v", err)
	}
	workspace := []Rule{{Name: "Mine", Enabled: true, Workspace: "$cwd", Target: "local"}}
	private, err := s.SaveRuleEdits(home, "workspace", cwd, saved.Revision, workspace, false)
	if err != nil || !private.HasOverride || private.Rules[0].Workspace != "." {
		t.Fatalf("workspace save %+v: %v", private, err)
	}
	reset, err := s.SaveRuleEdits(home, "workspace", cwd, private.Revision, nil, true)
	if err != nil || reset.HasOverride || !reflect.DeepEqual(reset.Rules, saved.Rules) || !reflect.DeepEqual(s.Load().ForWorkspace(cwd).Tiers["coding"], []string{"local"}) {
		t.Fatalf("reset unrelated scoped settings: %#v, %v", reset, err)
	}
	if _, err := s.SaveRuleEdits(home, "global", cwd, reset.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	if len(s.Load().Rules) != 1 || s.Load().Rules[0].Name != "Hidden" {
		t.Fatal("global reset erased another workspace selector")
	}
	final, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(final, []byte("# retained")) || !bytes.Contains(final, []byte("# router operator notes")) {
		t.Fatal("lost unchanged YAML rules or comments")
	}
	current, err := s.RulesView(home, "workspace", cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, SetupFile)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveRuleEdits(home, "workspace", cwd, current.Revision, workspace, false); !errors.Is(err, ErrSetupRequired) {
		t.Fatalf("revoked receipt accepted: %v", err)
	}
}

func TestRuleCommandWireShape(t *testing.T) {
	rev := strings.Repeat("a", 64)
	good := "{\"revision\":\"" + rev + "\",\"rules\":[{\"name\":\"Drafts\",\"enabled\":true,\"keywords\":[\"draft\"],\"target\":\"local\"}]}"
	out, err := ReadRuleCommand("apply", strings.NewReader(good))
	if err != nil || len(out.Rules) != 1 || out.Scope != "global" {
		t.Fatalf("%+v %v", out, err)
	}
	for _, bad := range []string{
		strings.Replace(good, `"enabled":true,`, "", 1),
		strings.Replace(good, `"name":`, `"name":"old","name":`, 1),
		strings.Replace(good, `"rules":`, `"rUleS":`, 1),
		strings.Replace(good, `"enabled":true`, `"enabled":null`, 1),
		strings.Replace(good, `"target":"local"`, `"target":"local","exec":"whoami"`, 1),
		strings.Replace(good, `"rules":`, `"cwd":"unknown","rules":`, 1),
		good + "{}",
		strings.Repeat(" ", MaxRuleCommandBytes+1),
	} {
		if _, err := ReadRuleCommand("apply", strings.NewReader(bad)); !errors.Is(err, ErrInvalidRouting) {
			t.Errorf("invalid JSON accepted: %.80s", bad)
		}
	}
	for _, verb := range []string{"get", "preview", "apply", "reset", "schema"} {
		s := RuleCommandSchema(verb)
		if s["type"] != "object" || s["additionalProperties"] != false {
			t.Errorf("invalid %s schema", verb)
		}
	}
	if _, err := ReadRuleCommand("get", strings.NewReader(`{"scope":"../other"}`)); err == nil {
		t.Fatal("arbitrary scope accepted")
	}
}
