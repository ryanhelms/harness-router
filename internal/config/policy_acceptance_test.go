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

func readyPolicyStore(t *testing.T, raw string) (*Store, string, string) {
	t.Helper()
	s, home, path := routingFixture(t, raw)
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	return s, home, path
}

func TestExactPolicyViewsAndIncrementalInheritance(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	raw := "routing_mode: tier_first\n" + editorConfig + "rules:\n" +
		" - {name: General, enabled: true, keywords: [hello], target: local}\n" +
		" - {name: OnlyB, enabled: true, workspace: " + b + ", target: local}\n" +
		" - {name: Other, enabled: true, keywords: [bye], target: local}\n"
	s, home, _ := readyPolicyStore(t, raw)
	av, _ := s.RulesView(home, "workspace", a)
	dash, _ := s.RoutingFor(home, a, a)
	if !slices.Equal(ruleIDs(av.Rules), ruleIDs(dash.Rules)) || len(av.Rules) != 2 {
		t.Fatal("scope mismatch", av, dash)
	}
	av.Rules[0].Name = "Greeting"
	av.Rules[0].Enabled = false
	edited, err := s.SaveRuleEdits(home, "workspace", a, av.Revision, av.Rules, false)
	if err != nil {
		t.Fatal(err)
	}
	id := av.Rules[0].ID
	if edited.RuleSources[id] != "workspace" || !slices.Contains(edited.ResetIDs, id) || s.Load().WorkspaceOverrides[a].Rules != nil {
		t.Fatal("per-rule override missing", edited)
	}
	g, _ := s.RulesView(home, "global", a)
	g.Rules[1].Name = "Farewell"
	g.Rules = append(g.Rules, Rule{Name: "New global", Enabled: true, Keywords: []string{"new"}, Target: "local"})
	if _, err = s.SaveRuleEdits(home, "global", a, g.Revision, g.Rules, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Reload(home); err != nil {
		t.Fatal(err)
	}
	aview, _ := s.RulesView(home, "workspace", a)
	bview, _ := s.RulesView(home, "workspace", b)
	if len(aview.Rules) != 3 || aview.Rules[0].Name != "Greeting" || aview.Rules[1].Name != "Farewell" || aview.Rules[2].Name != "New global" || len(bview.Rules) != 4 || bview.Rules[1].Name != "OnlyB" {
		t.Fatal(aview, bview)
	}
	if _, err = s.ResetRuleEdit(home, "workspace", a, aview.Revision, id); err != nil {
		t.Fatal(err)
	}
	reset, _ := s.RulesView(home, "workspace", a)
	if reset.HasOverride || reset.Rules[0].Name != "General" || !reset.Rules[0].Enabled {
		t.Fatal("individual reset failed", reset)
	}
	aview.Rules = append([]Rule{reset.Rules[2]}, reset.Rules[:2]...)
	changed, err := s.SaveRuleEdits(home, "workspace", a, reset.Revision, aview.Rules, false)
	if err != nil || changed.Rules[0].Name != "New global" {
		t.Fatal("workspace reorder", changed, err)
	}
	other, _ := s.RulesView(home, "workspace", b)
	if other.Rules[1].Name != "OnlyB" || other.Rules[3].Name != "New global" {
		t.Fatal("reorder leaked to other scope", other)
	}
	// Previously explicit full-list overrides remain pinned through decode.
	legacy := "routing_mode: tier_first\n" + editorConfig + "rules:\n - {name: Global, enabled: true, harness: x, target: local}\nworkspace_overrides:\n  " + a + ":\n    rules: []\n"
	old, legacyHome, _ := readyPolicyStore(t, legacy)
	view, _ := old.RulesView(legacyHome, "global", a)
	view.Rules = append(view.Rules, Rule{Name: "Fresh", Enabled: true, Harness: "z", Target: "local"})
	if _, err = old.SaveRuleEdits(legacyHome, "global", a, view.Revision, view.Rules, false); err != nil {
		t.Fatal(err)
	}
	local, _ := old.RulesView(legacyHome, "workspace", a)
	if !local.HasOverride || len(local.Rules) != 0 {
		t.Fatal("lost explicit legacy override", local)
	}
}

func TestAtomicPolicyRenameAndStructuralValidation(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	s, home, path := readyPolicyStore(t, systemOneSetupFixture())
	source := textWork("draft")
	source.Candidates = []WorkCandidate{{Model: "local"}}
	rev := s.Load().Revision()
	p := PolicyDraft{WorkTypes: []WorkType{source}, Rules: []Rule{{Name: "Greeting", Enabled: true, Harness: "codex", Target: "draft"}, {Name: "Hidden rule", Enabled: true, Workspace: ".", Target: "draft"}}}
	applied, err := s.EditPolicy(home, "global", b, rev, p, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	refs, _ := s.WorkTypesFor(home, "", a)
	if slices.Contains(refs.References["draft"], "Hidden rule") {
		t.Fatal("foreign work-type reference", refs)
	}
	pub := s.Load().Revision()
	if pub != applied.Revision || s.Load().ForWorkspace(a).Revision() != pub {
		t.Fatal("published revision", pub, applied.Revision)
	}
	rename := source
	rename.ID = "compose"
	var changes PolicyDraft
	changes.Rules = slices.Clone(applied.Routing.Rules)
	for i := range changes.Rules {
		changes.Rules[i].Target = "compose"
	}
	changes.WorkTypes = []WorkType{rename}
	original, _ := os.ReadFile(path)
	for _, input := range []PolicyDraft{{WorkTypes: changes.WorkTypes}, {Rules: changes.Rules}} {
		if _, e := s.EditPolicy(home, "global", b, pub, input, true, nil, nil); !errors.Is(e, ErrInvalidRouting) {
			t.Fatal("dangling reference persisted", e)
		}
	}
	preview, e := s.EditPolicy(home, "global", b, pub, changes, false, nil, nil)
	if e != nil || preview.Revision != pub || preview.Work.WorkTypes[0].ID != "compose" {
		t.Fatal(preview, e)
	}
	check, _ := os.ReadFile(path)
	if !bytes.Equal(original, check) {
		t.Fatal("failed draft changed disk")
	}
	saved, e := s.EditPolicy(home, "global", b, pub, changes, true, nil, nil)
	if e != nil || saved.Revision == pub || s.Load().WorkType("draft") != nil || s.Load().MatchRule("codex", a, "hello").Target != "compose" {
		t.Fatal(saved, e)
	}
	if _, e = s.EditPolicy(home, "global", b, pub, changes, true, nil, nil); !errors.Is(e, ErrRoutingConflict) {
		t.Fatal("stale write", e)
	}
	// A remote-only text candidate cannot execute in provider-first mode.
	unstable := *s.Load()
	m := unstable.Models["local"]
	m.Local = false
	m.URL = "https://invalid.example"
	unstable.Models = map[string]Model{"remote": m}
	bad := rename
	bad.Candidates = []WorkCandidate{{Model: "remote"}}
	unstable.WorkTypes = []WorkType{bad}
	if e = unstable.validateWorkTypes(); e == nil || !strings.Contains(e.Error(), "no executable candidate") {
		t.Fatal("remote-only work type allowed", e)
	}
}

func TestShadowWarningsAreScopedAndNameEarlierRule(t *testing.T) {
	rules := []Rule{
		{Name: "All codex reviews", Enabled: true, Harness: "codex", Keywords: []string{"review"}, Target: "local"},
		{Name: "Code review", Enabled: true, Harness: "codex", Keywords: []string{"code review", "review the patch"}, Target: "local"},
		{Name: "Other harness", Enabled: true, Harness: "pi", Keywords: []string{"review"}, Target: "local"},
	}
	d := RulesShadowed(rules)
	if len(d) != 1 || d[0].Severity != "warning" || d[0].Rule != "Code review" || d[0].EarlierRule != "All codex reviews" {
		t.Fatal(d)
	}
}

func TestWorkspaceAtomicPolicyRenameAndReset(t *testing.T) {
	dir := t.TempDir()
	s, home, _ := readyPolicyStore(t, systemOneSetupFixture())
	a := textWork("alpha")
	a.Candidates = []WorkCandidate{{Model: "local"}}
	g, err := s.EditPolicy(home, "global", dir, s.Load().Revision(), PolicyDraft{WorkTypes: []WorkType{a}, Rules: []Rule{{Name: "Rule", Enabled: true, Harness: "codex", Target: "alpha"}}}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.ID = "beta"
	g.Routing.Rules[0].Target = "beta"
	result, err := s.EditPolicy(home, "workspace", dir, g.Revision, PolicyDraft{WorkTypes: []WorkType{a}, Rules: g.Routing.Rules}, true, nil, nil)
	if err != nil || s.Load().ForWorkspace(dir).WorkType("beta") == nil || s.Load().WorkType("beta") != nil || result.Routing.Rules[0].Target != "beta" {
		t.Fatal(result, err)
	}
	// Foreign snapshots stay scope safe after persistence.
	if err = s.Reload(home); err != nil {
		t.Fatal(err)
	}
	snap, _ := s.RoutingFor(home, "", filepath.Dir(dir))
	body, _ := json.Marshal(snap)
	if bytes.Contains(body, []byte(dir)) {
		t.Fatal(string(body))
	}
}

func TestRuleOrderTracksOnlyMovedRules(t *testing.T) {
	mk := func(ids ...string) []Rule {
		var out []Rule
		for _, id := range ids {
			out = append(out, Rule{ID: id, Name: id, Enabled: true, Harness: "codex", Target: "local"})
		}
		return out
	}
	base := mk("a", "b", "c", "d")
	moved := deltaRules(WorkspaceOverride{}, base, base, mk("d", "a", "b", "c"))
	if len(moved.RuleOrder) != 1 || moved.RuleOrder[0] != (RuleMove{ID: "d", Before: "a"}) {
		t.Fatal(moved.RuleOrder)
	}
	next, e := mergeWorkspaceRules(mk("c", "new", "a", "b", "d"), moved)
	if e != nil || !slices.Equal(ruleIDs(next), []string{"c", "new", "d", "a", "b"}) {
		t.Fatal(next, e)
	}
}

func TestPolicyVerificationAndMarginCommitTogether(t *testing.T) {
	s, home, path := readyPolicyStore(t, systemOneSetupFixture())
	p := .12
	c := s.Load()
	draft := PolicyDraft{Rules: []Rule{{Name: "A", Enabled: true, Harness: "codex", Target: "local"}}, Decision: &DecisionPolicy{Models: c.Decision, MinConfidence: c.Confidence, TimeoutMS: c.DecisionTimeout, WorkTypeMargin: &p}}
	cwd := t.TempDir()
	before, _ := os.ReadFile(path)
	receipt, _ := os.ReadFile(filepath.Join(home, SetupFile))
	check := func(policy *Config) error {
		if policy.WorkTypeMargin != p || policy.MatchRule("codex", cwd, "") == nil {
			t.Fatal("verification did not see the complete draft")
		}
		return nil
	}
	if _, e := s.EditPolicy(home, "global", cwd, c.Revision(), draft, true, func(policy *Config) error { check(policy); return errors.New("unreachable") }, nil); !errors.Is(e, ErrDecisionVerification) {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(path)
	later, _ := os.ReadFile(filepath.Join(home, SetupFile))
	if !bytes.Equal(before, after) || !bytes.Equal(receipt, later) || s.Load() != c {
		t.Fatal("unsuccessful verification published an edit")
	}
	out, e := s.EditPolicy(home, "global", cwd, c.Revision(), draft, true, check, nil)
	if e != nil || s.Load().Revision() != out.Revision || !s.Load().SetupVerified() {
		t.Fatal(out, e)
	}
	if e = s.Reload(home); e != nil || s.Load().WorkTypeMargin != .12 || !s.Load().SetupVerified() {
		t.Fatal(s.Load(), e)
	}
}
