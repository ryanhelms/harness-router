package config

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDecisionCredentialsAreScopedAndWriteOnly(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	target := Model{Model: "voter", URL: "https://decisions.example/tenant/a/v1", Protocol: "systemone"}
	const key = "typed-secret-for-this-fixture"
	secret, err := NewDecisionSecret(home, target, key)
	if err != nil {
		t.Fatal(err)
	}
	model := secret.Model()
	if !IsDecisionSecret(model.KeyEnv) {
		t.Fatal("expected opaque credential reference")
	}
	if _, err := os.Stat(filepath.Join(home, "decision-credentials")); !os.IsNotExist(err) {
		t.Fatal("created state before verification")
	}
	for _, render := range []string{fmt.Sprintf("%+v", secret), fmt.Sprintf("%#v", secret)} {
		if strings.Contains(render, key) {
			t.Fatal("secret appeared in diagnostic output")
		}
	}
	body, err := yaml.Marshal(model)
	if err != nil || strings.Contains(string(body), key) {
		t.Fatal("secret appeared in config")
	}
	body, err = json.Marshal(secret)
	if err != nil || string(body) != "{}" {
		t.Fatal("secret appeared in JSON")
	}
	ctx := context.Background()
	staged := secret.WithContext(ctx)
	if v, e := ModelCredential(staged, home, model); e != nil || v != key {
		t.Fatal("test key unavailable during probe")
	}
	t.Setenv(model.KeyEnv, "unrelated environment credential")
	if _, e := ModelCredential(ctx, home, model); e == nil {
		t.Fatal("used an environmental value for an inactive secret")
	}
	checkBinding := func(c context.Context) {
		t.Helper()
		for _, change := range []func(*Model){
			func(m *Model) { m.URL = "https://other.example/tenant/a/v1" },
			func(m *Model) { m.URL = "https://decisions.example/tenant/b/v1" },
			func(m *Model) { m.Model = "other-model" },
			func(m *Model) { m.Protocol = "chat" },
			func(m *Model) { m.Local = true },
		} {
			m := model
			change(&m)
			if _, err := ModelCredential(c, home, m); err == nil {
				t.Fatal("accepted credential on another binding")
			}
		}
		if _, err := ModelCredential(c, other, model); err == nil {
			t.Fatal("resolved another home's secret")
		}
	}
	checkBinding(staged)
	if err := secret.Persist(); err != nil {
		t.Fatal(err)
	}
	if err := secret.Persist(); err != nil {
		t.Fatal("retry of verified persistence", err)
	}
	if v, e := ModelCredential(ctx, home, model); e != nil || v != key {
		t.Fatal("verified credential not available after reload")
	}
	checkBinding(ctx)
	dir := filepath.Join(home, "decision-credentials")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected secret files", err)
	}
	path := filepath.Join(dir, entries[0].Name())
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(path)
		folder, _ := os.Stat(dir)
		if info.Mode().Perm() != 0600 || folder.Mode().Perm() != 0700 {
			t.Fatal("credential permissions are not private")
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := ModelCredential(ctx, home, model); err == nil {
			t.Fatal("accepted readable credential")
		}
	}
}

func TestDecisionCredentialRotationLeavesActiveReadersUntouched(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	m := Model{Model: "one", Protocol: "systemone", URL: "https://fixture.invalid"}
	old, err := NewDecisionSecret(home, m, "old-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Persist(); err != nil {
		t.Fatal(err)
	}
	pending, err := NewDecisionSecret(home, old.Model(), "new-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if pending.Model().KeyEnv == old.Model().KeyEnv {
		t.Fatal("rotation reused active reference")
	}
	probeCtx := pending.WithContext(ctx)
	// A failed candidate verification returns without publishing anything.
	if _, e := ModelCredential(ctx, home, pending.Model()); e == nil {
		t.Fatal("unverified rotation is available")
	}
	if got, e := ModelCredential(probeCtx, home, old.Model()); e != nil || got != "old-fixture" {
		t.Fatal("probe changed active credential")
	}
	if got, e := ModelCredential(probeCtx, home, pending.Model()); e != nil || got != "new-fixture" {
		t.Fatal("missing candidate")
	}
	second, err := NewDecisionSecret(home, Model{URL: m.URL, Model: "two", Protocol: m.Protocol}, "another-fixture")
	if err != nil {
		t.Fatal(err)
	}
	probeCtx = second.WithContext(probeCtx)
	if got, e := ModelCredential(probeCtx, home, pending.Model()); e != nil || got != "new-fixture" {
		t.Fatal("second probe shadowed first")
	}
	if got, e := ModelCredential(probeCtx, home, second.Model()); e != nil || got != "another-fixture" {
		t.Fatal("missing secondary probe")
	}
	if err := pending.Persist(); err != nil {
		t.Fatal(err)
	}
	if got, e := ModelCredential(ctx, home, old.Model()); e != nil || got != "old-fixture" {
		t.Fatal("rotation changed in-flight readers")
	}
	if got, e := ModelCredential(ctx, home, pending.Model()); e != nil || got != "new-fixture" {
		t.Fatal("new snapshot has no credential")
	}
}

func TestDecisionCredentialRejectsUnsafeStorageAndTokens(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	m := Model{URL: "https://example.invalid", Model: "one", Protocol: "systemone"}
	for _, key := range []string{"", " leading", "hello\r\nInjected: value", strings.Repeat("x", 4097)} {
		if _, err := NewDecisionSecret(home, m, key); err == nil {
			t.Fatal("invalid credential accepted")
		}
	}
	if _, err := NewDecisionSecret(home, Model{URL: "http://example.invalid", Model: "one", Protocol: "systemone"}, "fixture"); err == nil {
		t.Fatal("accepted plaintext remote credentials")
	}
	for _, ref := range []string{"router-secret:v1:../../some-file", "router-secret:v2:missing"} {
		t.Setenv(ref, "fixture")
		m.KeyEnv = ref
		if _, err := ModelCredential(ctx, home, m); err == nil {
			t.Fatal("accepted malformed credential reference")
		}
	}
	m.KeyEnv = "EXISTING_CLI_KEY"
	t.Setenv(m.KeyEnv, "legacy-fixture")
	if got, e := ModelCredential(ctx, home, m); e != nil || got != "legacy-fixture" {
		t.Fatal("lost CLI environment credentials")
	}
	if runtime.GOOS == "windows" {
		return
	}
	secret, err := NewDecisionSecret(home, m, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "decision-credentials")); err != nil {
		t.Fatal(err)
	}
	if err := secret.Persist(); err == nil {
		t.Fatal("accepted a redirected credential directory")
	}
}
