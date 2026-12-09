package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func systemOneSetupFixture() string {
	raw := strings.Replace(editorConfig, "models:\n", "models:\n  voter: {url: http://127.0.0.1:11434, model: 'tev1:4b', local: true, protocol: systemone}\n", 1)
	return strings.Replace(raw, "decision_models: [local]", "decision_models: [voter]", 1)
}

func TestDecisionSetupAttestsOnlyVerifiedSelection(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if s.Load().SetupVerified() || !errors.Is(CheckSetup(home, s.Load()), ErrSetupRequired) {
		t.Fatal("unconfigured project was considered ready")
	}
	n := 0
	if err := CompleteSetup(home, "", Model{}, func(c *Config) error { n++; return nil }); err != nil || n != 1 {
		t.Fatal(err, n)
	}
	b, _ := os.ReadFile(path)
	if string(b) != systemOneSetupFixture() {
		t.Fatal("--current modified YAML")
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("verified setup was not published", err)
	}
	workspace := filepath.Join(home, "example")
	r, err := s.RoutingFor(home, workspace)
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}
	if _, err = s.SaveRoutingFor(home, workspace, r.Revision, r.RoutingSettings); err != nil || !s.Load().ForWorkspace(workspace).SetupVerified() {
		t.Fatal("editing workspace invalidated setup", err)
	}
	record, _ := os.ReadFile(filepath.Join(home, SetupFile))
	for _, secret := range [][]byte{[]byte("example.invalid"), []byte("EXAMPLE_PRIVATE_KEY"), []byte("preserve this exact quoting")} {
		if bytes.Contains(record, secret) {
			t.Fatal("attestation contains private configuration")
		}
	}
	c := *s.Load()
	c.DecisionTimeout++
	if CheckSetup(home, &c) == nil {
		t.Fatal("accepted stale deadline")
	}
	c = *s.Load()
	c.RoutingMode = "tier_first"
	if CheckSetup(home, &c) == nil {
		t.Fatal("accepted changed mode")
	}
	c = *s.Load()
	c.Decision = []string{"remote"}
	if CheckSetup(home, &c) == nil {
		t.Fatal("accepted another decision model")
	}
	if err = CompleteSetup(home, "", Model{}, func(*Config) error { return errors.New("bad verdict") }); err == nil || CheckSetup(home, s.Load()) == nil {
		t.Fatal("failed re-verification left attestation valid")
	}
}

func TestChangingDecisionProviderPreservesOperatorYAML(t *testing.T) {
	tail := "---\n# kept document\nnumber: 2\n"
	_, home, path := routingFixture(t, editorConfig+tail)
	m := Model{URL: "https://subq.invalid/v1", Model: "fixture", Protocol: "systemone", KeyEnv: "TEST_KEY", MaxContext: 32768}
	if err := CompleteSetup(home, "subq/fixture", m, func(*Config) error { return errors.New("bad key") }); err == nil {
		t.Fatal("failed selection was stored")
	}
	b, _ := os.ReadFile(path)
	if string(b) != editorConfig+tail {
		t.Fatal("failed probe rewrote YAML")
	}
	if err := CompleteSetup(home, "subq/fixture", m, func(c *Config) error {
		if c.Decision[0] != "subq/fixture" || c.Models[c.Decision[0]] != m {
			t.Fatal("wrong model probed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	for _, keep := range []string{"# coding fallback", tail, "decision_prompt: 'preserve this exact quoting' # operator note", "default: [local, remote]"} {
		if !bytes.Contains(b, []byte(keep)) {
			t.Fatal("lost operator-owned setting", keep)
		}
	}
}

func TestFreshRemoteSetupWorksWithoutLocalModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TEST_KEY", "test-value")
	model := Model{URL: "https://subq.invalid/v1", Model: "snap", Protocol: "systemone", KeyEnv: "TEST_KEY", MaxContext: 32768}
	if err := CompleteSetup(home, "subq/snap", model, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	s := new(Store)
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() || len(s.Load().Models) != 1 || len(s.Load().Tiers["private"]) != 0 {
		t.Fatal("remote-only setup", err)
	}
}

func TestDecisionSetupNeedsCredentialsInTheRunningDaemon(t *testing.T) {
	const key = "HARNESS_ROUTER_TEST_DECISION_MODEL_KEY"
	model := Model{URL: "https://subq.invalid/v1", Model: "fixture", Protocol: "systemone", MaxContext: 4096, KeyEnv: key}
	home := t.TempDir()
	t.Setenv(key, "setup-shell-test-value")
	if err := CompleteSetup(home, "remote", model, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}

	s := new(Store)
	check := func(wantReady bool) {
		t.Helper()
		if err := s.Reload(home); err != nil {
			t.Fatal(err)
		}
		c := s.Load()
		if err := CheckSetupReceipt(home, c); err != nil {
			t.Fatal("the setup receipt should still be valid", err)
		}
		if got := c.SetupVerified(); got != wantReady {
			t.Fatalf("daemon readiness = %t, want %t", got, wantReady)
		}
		snap, err := s.RoutingFor(home, "")
		if err != nil || snap.SetupVerified != wantReady {
			t.Fatal("dashboard readiness differs from runtime", err)
		}
	}
	t.Setenv(key, "") // A previously started daemon did not inherit the setup shell's key.
	check(false)
	t.Setenv(key, "service-test-value")
	check(true)
	t.Setenv(key, " ")
	check(false)
}

func TestConfigChangedDuringDecisionSetupRequiresNewVerification(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	updated := systemOneSetupFixture() + "\n# external edit during verification\n"
	err := CompleteSetup(home, "", Model{}, func(*Config) error {
		return os.WriteFile(path, []byte(updated), 0600)
	})
	if !errors.Is(err, ErrRoutingConflict) || CheckSetup(home, s.Load()) == nil {
		t.Fatal("concurrent change left a verified configuration", err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != updated {
		t.Fatal("concurrent edit lost", err)
	}
}

func TestMalformedReloadRevokesVerifiedRuntimeAndWorkspace(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	workspace := filepath.Join(home, "project")
	snap, err := s.RoutingFor(home, workspace)
	if err != nil {
		t.Fatal(err)
	}
	snap.Tiers["coding"] = []string{"local"}
	if _, err = s.SaveRoutingFor(home, workspace, snap.Revision, snap.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	if err = CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = s.Reload(home); err != nil {
		t.Fatal(err)
	}
	inflight := s.Load()
	if !inflight.SetupVerified() || !inflight.ForWorkspace(workspace).SetupVerified() {
		t.Fatal("fixture not ready")
	}
	if err = os.Remove(filepath.Join(home, SetupFile)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("incomplete: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if s.Reload(home) == nil || s.Load().SetupVerified() || s.Load().ForWorkspace(workspace).SetupVerified() {
		t.Fatal("bad reload still accepted new requests")
	}
	if !inflight.SetupVerified() || !inflight.ForWorkspace(workspace).SetupVerified() {
		t.Fatal("revocation mutated immutable in-flight view")
	}
}

func TestOldChatReceiptCannotEnableProviderFirst(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	// Receipts from the previous implementation hashed the same public
	// selection fields and have version 1. This intentionally reproduces one.
	previous, err := json.Marshal(setupRecord{Version: 1, Fingerprint: setupFingerprint(s.Load()), VerifiedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, SetupFile), previous, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil || s.Load().SetupVerified() || CheckSetupReceipt(home, s.Load()) == nil {
		t.Fatal("legacy provider-first receipt was accepted or the operator could not load the old config", err)
	}
	err = CompleteSetup(home, "", Model{}, func(*Config) error { t.Fatal("unsupported classifier probed"); return nil })
	if err == nil || !strings.Contains(err.Error(), "System One") {
		t.Fatal("expected migration guidance", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != editorConfig {
		t.Fatal("existing configuration changed", err)
	}
	if err = os.WriteFile(path, append(raw, []byte("routing_mode: tier_first\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if err = CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal("legacy tier_first re-verification failed", err)
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("legacy tier classifier unreachable", err)
	}
}

func TestFailedModelSwapPreservesExistingVerification(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := os.ReadFile(filepath.Join(home, SetupFile))
	if err != nil {
		t.Fatal(err)
	}
	candidate := Model{URL: "https://new.invalid/v1", Model: "candidate", Protocol: "systemone"}
	refuse := func(*Config) error { return errors.New("verification declined") }
	if err := CompleteSetup(home, "candidate", candidate, refuse); err == nil {
		t.Fatal("accepted unsuccessful replacement")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("failed replacement modified YAML", err)
	}
	after, err = os.ReadFile(filepath.Join(home, SetupFile))
	if err != nil || !bytes.Equal(proof, after) {
		t.Fatal("failed replacement modified existing verification", err)
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("failed replacement disabled original voter", err)
	}
	if err := CompleteSetup(home, "voter", Model{}, refuse); err == nil {
		t.Fatal("reselected voter passed failed verification")
	}
	if err := s.Reload(home); err != nil || s.Load().SetupVerified() {
		t.Fatal("failed same-model verification did not revoke readiness", err)
	}
	if err := CompleteSetup(home, "candidate", candidate, refuse); err == nil {
		t.Fatal("failed probe passed on an unverified installation")
	}
	if err := s.Reload(home); err != nil || s.Load().SetupVerified() {
		t.Fatal("failed replacement revived old voter", err)
	}
}

func TestSystemOneModelsCannotGenerateInAnyScope(t *testing.T) {
	s, home, _ := routingFixture(t, systemOneSetupFixture())
	for _, scope := range []string{"", filepath.Join(home, "project")} {
		snap, err := s.RoutingFor(home, scope)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(snap.Models, "voter") || !slices.Equal(snap.DecisionModels, []string{"voter"}) {
			t.Fatal("dashboard did not separate decision and generation models")
		}
		draft := snap.RoutingSettings
		draft.Rules = []Rule{{Name: "Wrong role", Target: "voter", Harness: "codex"}}
		if _, err := s.SaveRoutingFor(home, scope, snap.Revision, draft); !errors.Is(err, ErrInvalidRouting) {
			t.Fatal("accepted decision model as rule target", err)
		}
		draft.Rules = []Rule{}
		draft.Tiers["coding"] = []string{"voter"}
		if _, err := s.SaveRoutingFor(home, scope, snap.Revision, draft); !errors.Is(err, ErrInvalidRouting) {
			t.Fatal("accepted decision model as tier backend", err)
		}
	}
}

func TestFreshSetupHasNoImplicitGenerationBackend(t *testing.T) {
	home := t.TempDir()
	m := Model{URL: "http://127.0.0.1:11434", Model: "tev1:4b", Protocol: "systemone", Local: true}
	if err := CompleteSetup(home, "ollama/tev1:4b", m, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	s := new(Store)
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Routing(home)
	if err != nil || len(snap.Models) != 0 || !snap.SetupVerified {
		t.Fatal("unexpected fresh dashboard", err)
	}
	for _, chain := range snap.Tiers {
		if len(chain) != 0 {
			t.Fatal("generation backend implicitly selected")
		}
	}
	if _, err := s.SaveRoutingFor(home, "", snap.Revision, snap.RoutingSettings); err != nil {
		t.Fatal("empty generation tier round-trip failed", err)
	}
}

func readSetupRecord(t *testing.T, home string) setupRecord {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, SetupFile))
	if err != nil {
		t.Fatal(err)
	}
	var r setupRecord
	if err = json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// readOnlyPolicyDir moves config.yaml behind a symlink into a directory that
// refuses new files, so the policy rename fails while the receipt beside the
// symlink can still be written.
func readOnlyPolicyDir(t *testing.T, home string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	dir := filepath.Join(home, "linked")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(home, "config.yaml"), filepath.Join(dir, "config.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "config.yaml"), filepath.Join(home, "config.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
}

func TestSetupPublishUnchangedPolicyWritesOnlyReceipt(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	before := agePolicy(t, path)
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	requireSameFile(t, path, before, []byte(systemOneSetupFixture()))
	r := readSetupRecord(t, home)
	if r.Fingerprint != setupFingerprint(s.Load()) || r.PriorFingerprint != "" || r.VerifiedAt.IsZero() {
		t.Fatalf("unexpected receipt %+v", r)
	}
}

func TestSetupPublishChangedPolicyCompactsReceipt(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	previous := setupFingerprint(s.Load())
	candidate := Model{URL: "https://new.invalid/v1", Model: "candidate", Protocol: "systemone"}
	if err := CompleteSetup(home, "candidate", candidate, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Equal(raw, []byte(systemOneSetupFixture())) {
		t.Fatal("changed selection did not write the policy")
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("new selection is not verified", err)
	}
	r := readSetupRecord(t, home)
	if r.Fingerprint != setupFingerprint(s.Load()) || r.Fingerprint == previous || r.PriorFingerprint != "" {
		t.Fatalf("receipt was not compacted to the new policy: %+v", r)
	}
}

func TestSetupPublishPolicyFailureRestoresPriorReceipt(t *testing.T) {
	s, home, _ := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(home, SetupFile)
	prior, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal(err)
	}
	// Age the receipt so any rewrite shows as a new mtime. Inode numbers can be
	// reused at once on Linux, so file identity cannot prove a rewrite.
	aged := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err = os.Chtimes(receipt, aged, aged); err != nil {
		t.Fatal(err)
	}
	readOnlyPolicyDir(t, home)
	candidate := Model{URL: "https://new.invalid/v1", Model: "candidate", Protocol: "systemone"}
	if err = CompleteSetup(home, "candidate", candidate, func(*Config) error { return nil }); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("policy write into a read-only directory:", err)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "config.yaml"))
	if string(raw) != systemOneSetupFixture() {
		t.Fatal("failed publish changed the policy")
	}
	after, err := os.ReadFile(receipt)
	if err != nil || !bytes.Equal(after, prior) {
		t.Fatal("failed publish did not restore the prior receipt", err)
	}
	// The bridge receipt was written before the policy, then rolled back.
	if afterInfo, err := os.Stat(receipt); err != nil || afterInfo.ModTime().Equal(aged) {
		t.Fatal("receipt was not rewritten before the policy write", err)
	}
	if err = s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("failed publish disabled the verified policy", err)
	}
}

func TestSetupPublishPolicyFailureRemovesNewReceipt(t *testing.T) {
	_, home, _ := routingFixture(t, systemOneSetupFixture())
	readOnlyPolicyDir(t, home)
	candidate := Model{URL: "https://new.invalid/v1", Model: "candidate", Protocol: "systemone"}
	// Only the policy write, after the bridge receipt, can be refused this way.
	if err := CompleteSetup(home, "candidate", candidate, func(*Config) error { return nil }); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("policy write into a read-only directory:", err)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "config.yaml"))
	if string(raw) != systemOneSetupFixture() {
		t.Fatal("failed publish changed the policy")
	}
	if _, err := os.Lstat(filepath.Join(home, SetupFile)); !os.IsNotExist(err) {
		t.Fatal("failed publish left a receipt with no prior one", err)
	}
}
