package harnesses

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeNative struct {
	installed, logged, entitled, old atomic.Bool
	installs, logins                 atomic.Int32
}

func fixture(t *testing.T) (*Manager, *fakeNative, string) {
	t.Helper()
	f := new(fakeNative)
	f.entitled.Store(true)
	m := New(filepath.Join(t.TempDir(), "state"))
	t.Setenv("HARNESS_SPI_HOME", filepath.Join(m.home, "spi-empty"))
	t.Cleanup(m.Close)
	m.locate = func(_ string, p Profile) string {
		if f.installed.Load() {
			return filepath.Join(m.home, executableName(p.Kind))
		}
		return ""
	}
	m.probe = func(ctx context.Context, cwd string, p Profile, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "--version":
			return "1.5.26", nil
		case "app-server --help":
			if f.old.Load() {
				return "", errors.New("unavailable")
			}
			return "codex app-server", nil
		case "--help":
			return "--include-partial-messages --resume --permission-prompt-tool", nil
		case "acp --help":
			return "--login", nil
		case "login status":
			if f.logged.Load() {
				return "Logged in using ChatGPT", nil
			}
			return "Not logged in", errors.New("missing")
		case "auth status --json":
			if f.logged.Load() {
				return `{"loggedIn":true}`, nil
			}
			return `{"loggedIn":false}`, errors.New("missing")
		case "models":
			if !f.logged.Load() {
				return "Please sign in", errors.New("auth")
			}
			if f.entitled.Load() {
				return "gemini-4-neon-medium  Gemini Neon", nil
			}
			return "another-model", nil
		}
		return "", errors.New("unknown fixture command")
	}
	m.googleAuth = func(context.Context, string, Profile, string) string {
		if f.logged.Load() {
			return "signed-in"
		}
		return "signed-out"
	}
	m.install = func(context.Context, string, string) (string, error) {
		f.installs.Add(1)
		f.installed.Store(true)
		return "test", nil
	}
	m.login = func(context.Context, string, Profile, string, Request, io.Reader, io.Writer) error {
		f.logins.Add(1)
		f.logged.Store(true)
		return nil
	}
	return m, f, t.TempDir()
}
func waitOperation(t *testing.T, m *Manager, cwd, id string) Operation {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		j, e := m.GetOperation(cwd, id, false)
		if e != nil {
			t.Fatal(e)
		}
		if terminal(j.Status) {
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("onboarding did not finish")
	return Operation{}
}
func TestReadOnlyInventoryAndRequestedOnboarding(t *testing.T) {
	m, f, cwd := fixture(t)
	ctx := context.Background()
	rows, e := m.List(ctx, cwd)
	if e != nil || len(rows) != len(defaults) {
		t.Fatal(rows, e)
	}
	for _, x := range rows {
		if x.Installed || x.Ready || x.Next != "install" {
			t.Fatal(x)
		}
	}
	if _, e = os.Stat(m.home); !os.IsNotExist(e) {
		t.Fatal("inventory wrote router state", e)
	}
	q := Request{Target: "codex", Install: true, SignIn: true}
	a, e := m.Start(cwd, "ensure", q)
	if e != nil {
		t.Fatal(e)
	}
	b, e := m.Start(cwd, "ensure", q)
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []Operation{a, b} {
		result := waitOperation(t, m, cwd, op.ID)
		if result.Status != "ready" || result.Info == nil || !result.Info.Ready {
			t.Fatal(result)
		}
	}
	if f.installs.Load() != 1 || f.logins.Load() != 1 {
		t.Fatal("duplicate onboarding", f.installs.Load(), f.logins.Load())
	}
	if _, e = m.GetOperation(t.TempDir(), a.ID, false); !errors.Is(e, ErrOperation) {
		t.Fatal("workspace exposed operation", e)
	}
	f.old.Store(true)
	v, _ := m.Get(ctx, cwd, "codex")
	if v.Ready || v.Next != "upgrade" {
		t.Fatal(v)
	}
	f.entitled.Store(false)
	v, _ = m.Get(ctx, cwd, "gemini-neon")
	if v.Ready || v.Auth != "signed-in" || v.ModelState != "unavailable" {
		t.Fatal(v)
	}
	f.logged.Store(false)
	v, _ = m.Get(ctx, cwd, "claude")
	if v.Auth != "signed-out" || v.Ready {
		t.Fatal(v)
	}
}
func TestCanceledLoginOfflineInstallAndSharedProfile(t *testing.T) {
	m, f, cwd := fixture(t)
	ctx := context.Background()
	m.install = func(context.Context, string, string) (string, error) { return "", errors.New("release offline") }
	op, e := m.Start(cwd, "install", Request{Target: "codex"})
	if e != nil {
		t.Fatal(e)
	}
	if end := waitOperation(t, m, cwd, op.ID); end.Status != "failed" || end.Info != nil {
		t.Fatal(end)
	}
	f.installed.Store(true)
	began := make(chan struct{})
	m.login = func(ctx context.Context, _ string, _ Profile, _ string, _ Request, _ io.Reader, out io.Writer) error {
		io.WriteString(out, "fixture-one-time-code")
		close(began)
		<-ctx.Done()
		return ctx.Err()
	}
	op, e = m.Start(cwd, "login", Request{Target: "codex"})
	if e != nil {
		t.Fatal(e)
	}
	<-began
	if _, e = m.GetOperation(cwd, op.ID, true); e != nil {
		t.Fatal(e)
	}
	end := waitOperation(t, m, cwd, op.ID)
	if end.Status != "canceled" || strings.Contains(end.Message, "one-time") {
		t.Fatal(end)
	}
	if _, e = m.Start(cwd, "login", Request{Target: "codex", Device: true}); e == nil {
		t.Fatal("device code enabled on shared transport")
	}
	p, e := m.Profiles(cwd, "global")
	if e != nil {
		t.Fatal(e)
	}
	saved, e := m.SetProfile(ctx, cwd, "global", p.Revision, "second", &Profile{Kind: "claude", Directory: filepath.Join(cwd, "profile-b")})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.SetProfile(ctx, cwd, "workspace", p.Revision, "second", nil); e == nil {
		t.Fatal("stale save")
	}
	if _, e = m.SetProfile(ctx, cwd, "workspace", saved.Revision, "bad", &Profile{Kind: "claude", Executable: filepath.Join(cwd, "foreign")}); e == nil {
		t.Fatal("unregistered executable")
	}
	op, e = m.Start(cwd, "login", Request{Target: "second"})
	if e != nil {
		t.Fatal(e)
	}
	if end := waitOperation(t, m, cwd, op.ID); end.Status != "failed" || !strings.Contains(end.Message, "interactive") {
		t.Fatal(end)
	}
}
func TestSecureNativeArchiveAndPlatformSelection(t *testing.T) {
	if _, e := release(context.Background(), "codex", "plan9", "amd64"); e == nil {
		t.Fatal("unsupported platform")
	}
	for _, v := range []string{"http://github.com/file", "https://example.test/cli", "https://downloads.claude.ai:8080/file", "https://storage.googleapis.com/unrelated"} {
		if allowedDownload(v) {
			t.Fatal(v)
		}
	}
	dir := t.TempDir()
	f, e := os.CreateTemp(dir, "pkg")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	g := gzip.NewWriter(f)
	w := tar.NewWriter(g)
	for _, name := range []string{"../ignored", "antigravity"} {
		if e = w.WriteHeader(&tar.Header{Name: name, Mode: 0700, Size: 2}); e != nil {
			t.Fatal(e)
		}
		_, _ = w.Write([]byte("ok"))
	}
	w.Close()
	g.Close()
	var binary bytes.Buffer
	if e = unpack(artifact{member: "antigravity", address: "fixture.tar.gz"}, f, &binary); e != nil || binary.String() != "ok" {
		t.Fatal(e)
	}
	if e = unpack(artifact{member: "not-present", address: "fixture.tar.gz"}, f, io.Discard); e == nil {
		t.Fatal("missing executable accepted")
	}
}

func TestOnboardingExpiryAndIdempotency(t *testing.T) {
	m, f, cwd := fixture(t)
	f.installed.Store(true)
	m.operationDeadline = 100 * time.Millisecond
	m.login = func(ctx context.Context, _ string, _ Profile, _ string, _ Request, _ io.Reader, _ io.Writer) error {
		f.logins.Add(1)
		<-ctx.Done()
		return ctx.Err()
	}
	q := Request{Target: "codex", Key: "explicit-consent"}
	first, e := m.Start(cwd, "login", q)
	if e != nil {
		t.Fatal(e)
	}
	expired := waitOperation(t, m, cwd, first.ID)
	if expired.Status != "expired" {
		t.Fatalf("got %s", expired.Status)
	}
	again, e := m.Start(cwd, "login", q)
	if e != nil || again.ID != first.ID || f.logins.Load() != 1 {
		t.Fatalf("consent replay: %+v, %v", again, e)
	}
	if _, e = m.Start(cwd, "install", q); e == nil {
		t.Fatal("same consent key accepted for another purpose")
	}
	if _, e = m.GetOperation(t.TempDir(), first.ID, true); !errors.Is(e, ErrOperation) {
		t.Fatal(e)
	}
}

func TestUnknownNativeStatusNeverStartsAnotherLogin(t *testing.T) {
	m, f, cwd := fixture(t)
	f.installed.Store(true)
	probe := m.probe
	m.probe = func(ctx context.Context, cwd string, p Profile, exe string, args ...string) (string, error) {
		if strings.Join(args, " ") == "login status" {
			return "temporary service error", errors.New("offline")
		}
		return probe(ctx, cwd, p, exe, args...)
	}
	info, err := m.Ensure(context.Background(), cwd, Request{Target: "codex", SignIn: true})
	if err != nil || info.Ready || info.Auth != "unknown" || info.Next != "check-native-status" || f.logins.Load() != 0 {
		t.Fatal(info, err)
	}
}

func TestHarnessProfileInheritanceAndTrustedAccount(t *testing.T) {
	m, _, cwd := fixture(t)
	ctx := context.Background()
	initial, err := m.Profiles(cwd, "global")
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Kind: "codex", Directory: filepath.Join(cwd, "native-account")}
	save, err := m.SetProfile(ctx, cwd, "global", initial.Revision, "team", &p)
	if err != nil {
		t.Fatal(err)
	}
	p.Model = "workspace-model"
	view, err := m.SetProfile(ctx, cwd, "workspace", save.Revision, "mine", &p)
	if err != nil || view.Sources["mine"] != "workspace" || view.Sources["team"] != "global" {
		t.Fatal(view, err)
	}
	foreign, err := m.Profiles(t.TempDir(), "workspace")
	if err != nil || foreign.Profiles["mine"].Kind != "" {
		t.Fatal(foreign, err)
	}
	if _, err = m.SetProfile(ctx, cwd, "global", view.Revision, "team", nil); err == nil {
		t.Fatal("removed a trust binding in use by another profile")
	}
	restored, err := m.SetProfile(ctx, cwd, "workspace", view.Revision, "mine", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.SetProfile(ctx, cwd, "global", restored.Revision, "team", nil)
	if err != nil {
		t.Fatal(err)
	}
}
