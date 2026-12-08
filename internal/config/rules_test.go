package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRuleValidation(t *testing.T) {
	valid := Rule{Name: "Code reviews", Enabled: true, Keywords: []string{"review"}, Target: "coding"}
	for _, tc := range []struct {
		name string
		edit func(*Config)
	}{
		{"too many rules", func(c *Config) { c.Rules = make([]Rule, 129) }},
		{"duplicate name", func(c *Config) { r := valid; r.Name = "CODE REVIEWS"; c.Rules = append(c.Rules, r) }},
		{"blank name", func(c *Config) { c.Rules[0].Name = " " }},
		{"long name", func(c *Config) { c.Rules[0].Name = strings.Repeat("n", 81) }},
		{"control character", func(c *Config) { c.Rules[0].Name = "one\ntwo" }},
		{"no selector", func(c *Config) { c.Rules[0].Keywords = nil }},
		{"disabled has no selector", func(c *Config) { c.Rules[0].Enabled = false; c.Rules[0].Keywords = nil }},
		{"relative workspace", func(c *Config) { c.Rules[0].Workspace = "./relative" }},
		{"untrimmed harness", func(c *Config) { c.Rules[0].Harness = "codex " }},
		{"long harness", func(c *Config) { c.Rules[0].Harness = strings.Repeat("x", 97) }},
		{"blank phrase", func(c *Config) { c.Rules[0].Keywords = []string{""} }},
		{"too many phrases", func(c *Config) { c.Rules[0].Keywords = make([]string, 33) }},
		{"long phrase", func(c *Config) { c.Rules[0].Keywords = []string{strings.Repeat("x", 129)} }},
		{"missing target", func(c *Config) { c.Rules[0].Target = "" }},
		{"unknown target", func(c *Config) { c.Rules[0].Target = "gone" }},
		{"empty target tier", func(c *Config) { c.Tiers["empty"] = []string{}; c.Rules[0].Target = "empty" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Defaults()
			c.Rules = []Rule{valid}
			tc.edit(c)
			if c.Validate() == nil {
				t.Fatal("invalid rules accepted")
			}
		})
	}
	c := Defaults()
	c.Rules = []Rule{valid, {Name: "Harness only", Harness: "direct", Target: c.Decision[0]}, {Name: "Workspace only", Workspace: t.TempDir(), Target: "private"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.PrepareRules()
	b, err := json.Marshal(c.Rules[1])
	if err != nil || string(b) != `{"name":"Harness only","enabled":false,"harness":"direct","workspace":"","keywords":[],"target":"`+c.Decision[0]+`"}` {
		t.Fatalf("rule editor projection %s (%v)", b, err)
	}
	y, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err = os.WriteFile(filepath.Join(home, "config.yaml"), y, 0600); err != nil {
		t.Fatal(err)
	}
	store := new(Store)
	if err = store.Reload(home); err != nil || len(store.Load().Rules) != 3 || store.Load().Rules[0].Name != valid.Name {
		t.Fatalf("rule roundtrip failed: %v", err)
	}
}

func TestRuleWorkspaceSelectorsAreLexical(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "actual")
	alias := filepath.Join(root, "shortcut")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, alias); err != nil {
		t.Skip(err)
	}
	entered := filepath.Join(alias, "future")
	c := Defaults()
	c.Rules = []Rule{{Name: "Work", Enabled: true, Workspace: entered, Target: "coding"}}
	c.PrepareRules()
	canonical, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if c.Rules[0].Workspace != entered || c.MatchRule("", filepath.Join(canonical, "future", "src"), "") != nil {
		t.Fatal("preparation resolved an untrusted selector on disk")
	}
	if c.MatchRule("", filepath.Join(entered, "src"), "") == nil || c.MatchRule("", entered+"-other", "") != nil {
		t.Fatal("selector must match its own lexical descendants only")
	}
}
