package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rule matches all configured selectors. Keywords are alternative literal
// phrases in the latest human turn. The first enabled matching rule wins.
type Rule struct {
	Name      string   `json:"name" yaml:"name"`
	Enabled   bool     `json:"enabled" yaml:"enabled"`
	Harness   string   `json:"harness" yaml:"harness"`
	Workspace string   `json:"workspace" yaml:"workspace"`
	Keywords  []string `json:"keywords" yaml:"keywords"`
	Target    string   `json:"target" yaml:"target"`

	workspaceRoot  string
	foldedKeywords []string
}

// PrepareRules resolves workspace aliases and folds keyword phrases before a
// freshly validated config is published. Keep the configured spelling for the
// editor. The copied slice never modifies an existing reader's rule metadata.
func (c *Config) PrepareRules() {
	c.Rules = slices.Clone(c.Rules)
	for i := range c.Rules {
		r := &c.Rules[i]
		r.workspaceRoot = CanonicalRuleWorkspace(r.Workspace)
		if r.Keywords == nil {
			r.Keywords = []string{}
		}
		r.foldedKeywords = make([]string, len(r.Keywords))
		for j, text := range r.Keywords {
			r.foldedKeywords[j] = foldLiteral(text)
		}
	}
}

// CanonicalRuleWorkspace resolves workspace aliases through existing ancestors
// and preserves any descendant directories that do not exist yet.
func CanonicalRuleWorkspace(workspace string) string {
	if workspace == "" {
		return ""
	}
	clean := filepath.Clean(workspace)
	// The named workspace may be created later under an existing symlink.
	// Canonicalize its longest existing ancestor once on save or reload.
	for dir := clean; ; dir = filepath.Dir(dir) {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			suffix, _ := filepath.Rel(dir, clean)
			return filepath.Join(resolved, suffix)
		}
		if !os.IsNotExist(err) || dir == filepath.Dir(dir) {
			return clean
		}
	}
}

// foldLiteral uses Unicode simple case folding, including equivalences such
// as Greek final sigma. ASCII requests take the cheap path through the mapper.
func foldLiteral(text string) string {
	return strings.Map(func(r rune) rune {
		smallest := r
		if r >= utf8.RuneSelf {
			for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
				smallest = min(smallest, next)
			}
		}
		if smallest >= 'A' && smallest <= 'Z' {
			smallest += 'a' - 'A'
		}
		return smallest
	}, text)
}

// MatchRule returns the first enabled rule whose selectors match this turn.
// The supplied prompt is the latest human message, never the full transcript.
func (c *Config) MatchRule(harness, cwd, prompt string) *Rule {
	var folded string
	haveFolded := false
	for i := range c.Rules {
		r := &c.Rules[i]
		if !r.Enabled || (r.Harness != "" && r.Harness != harness) {
			continue
		}
		root := r.workspaceRoot
		if root == "" {
			root = r.Workspace
		}
		if root != "" && !Within(root, cwd) {
			continue
		}
		if len(r.Keywords) == 0 {
			return r
		}
		if !haveFolded {
			folded = foldLiteral(prompt)
			haveFolded = true
		}
		for j, phrase := range r.Keywords {
			if r.foldedKeywords == nil {
				phrase = foldLiteral(phrase)
			} else {
				phrase = r.foldedKeywords[j]
			}
			if strings.Contains(folded, phrase) {
				return r
			}
		}
	}
	return nil
}

func ruleText(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) == -1
}

func (c *Config) validateRules() error {
	if len(c.Rules) > 128 {
		return errors.New("rules must contain at most 128 entries")
	}
	for i, rule := range c.Rules {
		if !ruleText(rule.Name, 80) {
			return fmt.Errorf("rule %d requires a trimmed name of 1–80 bytes without control characters", i+1)
		}
		for _, earlier := range c.Rules[:i] {
			if strings.EqualFold(earlier.Name, rule.Name) {
				return fmt.Errorf("duplicate rule name %q", rule.Name)
			}
		}
		if rule.Harness != "" && !ruleText(rule.Harness, 96) {
			return fmt.Errorf("rule %q has an invalid harness selector", rule.Name)
		}
		if rule.Workspace != "" && (!ruleText(rule.Workspace, 4096) || !filepath.IsAbs(rule.Workspace)) {
			return fmt.Errorf("rule %q workspace must be an absolute path of at most 4096 bytes", rule.Name)
		}
		if len(rule.Keywords) > 32 {
			return fmt.Errorf("rule %q allows at most 32 keyword phrases", rule.Name)
		}
		for _, phrase := range rule.Keywords {
			if !ruleText(phrase, 128) {
				return fmt.Errorf("rule %q requires trimmed keyword phrases of 1–128 bytes without control characters", rule.Name)
			}
		}
		if rule.Workspace == "" && rule.Harness == "" && len(rule.Keywords) == 0 {
			return fmt.Errorf("rule %q requires a harness, workspace or keyword selector", rule.Name)
		}
		if !ruleText(rule.Target, 256) || (len(c.Tiers[rule.Target]) == 0 && c.Models[rule.Target].Model == "") {
			return fmt.Errorf("rule %q target must name a configured model or nonempty tier", rule.Name)
		}
	}
	return nil
}
