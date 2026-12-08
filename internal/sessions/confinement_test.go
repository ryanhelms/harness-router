package sessions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWorkspaceIdentitySurvivesPathReplacement(t *testing.T) {
	parent := realDir(t)
	cwd := filepath.Join(parent, "project")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	d := &scripted{calls: map[string]int{}, run: simpleRun}
	m := openTest(t, realDir(t), basic(d))
	s := do(t, m, cwd, Request{Op: "start", Target: "codex"}).Session
	eventually(t, func() bool { return do(t, m, cwd, Request{Op: "get", ID: s.ID}).Session.Status == "ready" })
	if err := os.Rename(cwd, filepath.Join(parent, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Do(context.Background(), cwd, Request{Op: "get", ID: s.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatal("replacement directory inherited native session", err)
	}
}

func TestAntigravitySandboxRestrictsWritesToRequestedDirectory(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native filesystem sandbox not available on this platform")
	}
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("bwrap"); err != nil {
			t.Skip("Bubblewrap unavailable, sessions fail closed")
		}
	}
	cwd := realDir(t)
	writable := realDir(t)
	spec := Spec{Target: Target{Kind: "antigravity", Executable: "/bin/sh"}, TempDir: realDir(t), Workspace: cwd, Directory: cwd, Mode: "read-only"}
	probe := func(spec Spec, script string) error {
		c, err := confinedCommand(spec, []string{"-c", script, "sandbox-fixture", cwd, spec.Directory})
		if err != nil {
			return err
		}
		c.Dir = spec.Directory
		c.Env = nativeEnv(spec.Target)
		return c.Run()
	}
	if err := os.WriteFile(filepath.Join(cwd, "existing"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(writable, "sibling"), []byte("unrelated project"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := probe(spec, `test -r "$1/existing" && ! (echo changed > "$1/existing") && ! (echo new > "$1/new")`); err != nil {
		t.Fatal("read only protection failed", err)
	}
	cmd, err := confinedCommand(spec, []string{"-c", `! cat "$1" >/dev/null`, "fixture", filepath.Join(writable, "sibling")})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = cwd
	if err = cmd.Run(); err != nil {
		t.Fatal("readable sibling outside the native workspace", err)
	}
	spec.Directory = writable
	spec.Mode = "isolated"
	if err := probe(spec, `echo mine > "$2/new" && ! (echo changed > "$1/existing") && ! (cat "$1/existing" >/dev/null)`); err != nil {
		t.Fatal("writable isolation failed", err)
	}
	data, err := os.ReadFile(filepath.Join(cwd, "existing"))
	if err != nil || string(data) != "source" {
		t.Fatal("source was modified", err)
	}
}
