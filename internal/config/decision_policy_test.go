package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func initialVerifiedPolicy(t *testing.T) (*Store, string, string, DecisionPolicySnapshot) {
	t.Helper()
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	v, err := s.DecisionPolicyView(home)
	if err != nil || !v.SetupVerified {
		t.Fatal("expected verified setup", err)
	}
	return s, home, path, v
}

func TestDashboardDecisionPolicyCatalogAndOrderedSave(t *testing.T) {
	s, home, path, old := initialVerifiedPolicy(t)
	if len(old.AvailableModels) != 1 || old.AvailableModels[0] != (DecisionModelSummary{ID: "voter", Model: "tev1:4b", Provider: "local"}) {
		t.Fatalf("catalog %+v", old.AvailableModels)
	}
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{"127.0.0.1", "example.invalid", "EXAMPLE_PRIVATE_KEY", "decision_prompt", "workspace"} {
		if strings.Contains(string(b), sensitive) {
			t.Fatal("sensitive field in decision projection")
		}
	}
	newModel := Model{Protocol: "systemone", Model: "test", URL: "https://custom.invalid/v1"}
	p := DecisionPolicy{Models: []string{"new", "voter"}, Definitions: map[string]Model{"new": newModel}, MinConfidence: .88, TimeoutMS: 2550}
	captured := s.Load()
	err = s.SaveDecisionPolicy(home, old.Revision, p, func(c *Config) error {
		if !slices.Equal(c.Decision, p.Models) || c.Models["new"] != newModel || c.DecisionTimeout != 2550 || c.Confidence != .88 {
			t.Fatal("wrong candidate for verification")
		}
		if s.Load() != captured || !captured.SetupVerified() {
			t.Fatal("published before verification")
		}
		visible, err := s.DecisionPolicyView(home)
		if err != nil || visible.Revision != old.Revision || !visible.SetupVerified {
			t.Fatal("previous policy unavailable during probes", err)
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	now, err := s.DecisionPolicyView(home)
	if err != nil || !now.SetupVerified || now.MinConfidence != .88 || now.DecisionTimeout != 2550 || !slices.Equal(now.DecisionModels, p.Models) || now.Revision == old.Revision {
		t.Fatal("updated policy", now, err)
	}
	if len(captured.Decision) != 1 || !captured.SetupVerified() {
		t.Fatal("previous immutable policy was mutated")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# coding fallback", "private: [local]", "decision_prompt: 'preserve this exact quoting' # operator note"} {
		if !strings.Contains(string(raw), want) {
			t.Fatal("unrelated YAML changed")
		}
	}
	if err = s.Reload(home); err != nil || !s.Load().SetupVerified() || !slices.Equal(s.Load().Decision, p.Models) {
		t.Fatal("restart lost policy or proof", err)
	}
	if err = s.SaveDecisionPolicy(home, old.Revision, p, func(*Config) error { t.Fatal("stale draft made network calls"); return nil }, nil); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("stale revision accepted", err)
	}
}

func TestDashboardFailedDecisionVerificationPreservesActivePolicy(t *testing.T) {
	s, home, path, old := initialVerifiedPolicy(t)
	previous := s.Load()
	raw, _ := os.ReadFile(path)
	proof, _ := os.ReadFile(filepath.Join(home, SetupFile))
	base := DecisionPolicy{Models: old.DecisionModels, MinConfidence: old.MinConfidence, TimeoutMS: old.DecisionTimeout}
	persisted := false
	for _, change := range []func(*DecisionPolicy){func(*DecisionPolicy) {}, func(p *DecisionPolicy) { p.MinConfidence = .97; p.TimeoutMS = 12 }, func(p *DecisionPolicy) {
		p.Models = []string{"other"}
		p.Definitions = map[string]Model{"other": {Protocol: "systemone", Model: "typed", URL: "https://other.invalid"}}
	}} {
		p := base
		change(&p)
		err := s.SaveDecisionPolicy(home, old.Revision, p, func(*Config) error { return errors.New("backend response with private data") }, func() error { persisted = true; return nil })
		if !errors.Is(err, ErrDecisionVerification) || strings.Contains(err.Error(), "private data") || persisted || s.Load() != previous {
			t.Fatal("failed probe modified live state or leaked upstream error", err)
		}
		if b, _ := os.ReadFile(path); !bytes.Equal(raw, b) {
			t.Fatal("config changed on failed verification")
		}
		if b, _ := os.ReadFile(filepath.Join(home, SetupFile)); !bytes.Equal(proof, b) {
			t.Fatal("proof changed on failed verification")
		}
	}
	if err := s.SaveDecisionPolicy(home, old.Revision, base, func(*Config) error { return nil }, func() error { return errors.New("fixture credential cannot be published") }); err == nil || s.Load() != previous {
		t.Fatal("credential write failure published policy")
	}
	if b, _ := os.ReadFile(filepath.Join(home, SetupFile)); !bytes.Equal(proof, b) {
		t.Fatal("credential write failure changed proof")
	}
}

func TestRulesAndDecisionSetupShareTheConfigWriteLock(t *testing.T) {
	store, home, _, view := initialVerifiedPolicy(t)
	rules := new(Store)
	if err := rules.Reload(home); err != nil {
		t.Fatal(err)
	}
	draft := routingSettings(rules.Load())
	policy := DecisionPolicy{Models: view.DecisionModels, MinConfidence: .8, TimeoutMS: view.DecisionTimeout}
	verify := func(*Config) error {
		_, err := rules.SaveRouting(home, view.Revision, draft)
		if !errors.Is(err, ErrRoutingConflict) {
			t.Fatal("a concurrent rule save acquired the setup lock", err)
		}
		return nil
	}
	if err := store.SaveDecisionPolicy(home, view.Revision, policy, verify, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.SaveRouting(home, view.Revision, draft); !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("an old rules revision overwrote the new decision settings", err)
	}
}

func TestDecisionPolicyRechecksRevisionBeforeSecretOrPolicyCommit(t *testing.T) {
	s, home, path, v := initialVerifiedPolicy(t)
	p := DecisionPolicy{Models: v.DecisionModels, MinConfidence: .81, TimeoutMS: 123}
	raw, _ := os.ReadFile(path)
	external := append(raw, []byte("# concurrent edit\n")...)
	err := s.SaveDecisionPolicy(home, v.Revision, p, func(*Config) error { return os.WriteFile(path, external, 0600) }, func() error { t.Fatal("persisted secret after conflict"); return nil })
	if !errors.Is(err, ErrRoutingConflict) {
		t.Fatal("missed conflict", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, external) {
		t.Fatal("overwrote concurrent edit")
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() || s.Load().Confidence == p.MinConfidence {
		t.Fatal("last verified selection was lost", err)
	}
}

func TestDecisionPolicyRejectsInvalidInputsBeforeVerification(t *testing.T) {
	s, home, _, v := initialVerifiedPolicy(t)
	newBackend := Model{Model: "typed", Protocol: "systemone", URL: "https://other.invalid"}
	for name, change := range map[string]func(*DecisionPolicy){
		"empty":             func(p *DecisionPolicy) { p.Models = nil },
		"too many":          func(p *DecisionPolicy) { p.Models = make([]string, 17) },
		"unknown":           func(p *DecisionPolicy) { p.Models = []string{"missing"} },
		"repeated":          func(p *DecisionPolicy) { p.Models = []string{"voter", "voter"} },
		"unused definition": func(p *DecisionPolicy) { p.Definitions = map[string]Model{"unused": newBackend} },
		"steal alias":       func(p *DecisionPolicy) { p.Definitions = map[string]Model{"voter": newBackend} },
		"confidence":        func(p *DecisionPolicy) { p.MinConfidence = math.NaN() },
		"timeout":           func(p *DecisionPolicy) { p.TimeoutMS = MaxDecisionTimeoutMS + 1 },
		"unsupported":       func(p *DecisionPolicy) { p.Models = []string{"local"} },
		"arbitrary env": func(p *DecisionPolicy) {
			m := newBackend
			m.KeyEnv = "SUBQ_API_KEY"
			p.Models = []string{"new"}
			p.Definitions = map[string]Model{"new": m}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := DecisionPolicy{Models: v.DecisionModels, MinConfidence: .55, TimeoutMS: 1250}
			change(&p)
			if err := s.SaveDecisionPolicy(home, v.Revision, p, func(*Config) error { t.Fatal("invalid draft contacted a model"); return nil }, nil); !errors.Is(err, ErrInvalidRouting) {
				t.Fatal("accepted invalid policy", err)
			}
		})
	}
}

func TestDashboardLegacySelectionAndThresholds(t *testing.T) {
	s, home, _ := routingFixture(t, editorConfig+"routing_mode: tier_first\n")
	v, err := s.DecisionPolicyView(home)
	if err != nil || v.RoutingMode != "tier_first" || len(v.AvailableModels) != 2 {
		t.Fatal("legacy view", v, err)
	}
	p := DecisionPolicy{Models: []string{"local"}, MinConfidence: .78, TimeoutMS: 3210}
	if err = s.SaveDecisionPolicy(home, v.Revision, p, func(c *Config) error {
		if !c.TierFirst() {
			t.Fatal("mode changed")
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.Reload(home); err != nil || !s.Load().TierFirst() || !s.Load().SetupVerified() {
		t.Fatal("tier_first configuration invalid", err)
	}
	s2, home2, _ := routingFixture(t, editorConfig)
	v, err = s2.DecisionPolicyView(home2)
	if err != nil || len(v.AvailableModels) != 0 || !slices.Equal(v.DecisionModels, []string{"local"}) || v.SetupVerified {
		t.Fatal("legacy migration catalog", v, err)
	}
}

func TestPrepareDashboardRetainsVerifiedConfigAndRequiresAuthentication(t *testing.T) {
	s, home, path, _ := initialVerifiedPolicy(t)
	raw, _ := os.ReadFile(path)
	priorProof, _ := os.ReadFile(filepath.Join(home, SetupFile))
	if err := PrepareDashboard(home, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(raw, after) {
		t.Fatal("dashboard launch changed policy")
	}
	if after, _ := os.ReadFile(filepath.Join(home, SetupFile)); !bytes.Equal(priorProof, after) {
		t.Fatal("dashboard launch rewrote a valid receipt")
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("dashboard launch revoked setup", err)
	}
	if err := os.WriteFile(path, []byte("models: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDashboard(home, func() error { t.Fatal("changed token before validating existing policy"); return nil }); err == nil {
		t.Fatal("accepted invalid YAML")
	}
	fresh := t.TempDir()
	if err := PrepareDashboard(fresh, func() error { return errors.New("failed to create private token") }); err == nil {
		t.Fatal("bootstrap continued without authentication")
	}
	if _, err := os.Stat(filepath.Join(fresh, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("persisted partial bootstrap")
	}
}
