//go:build darwin

package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// tempDir returns a resolved temporary directory, as Command resolves paths.
func tempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinDenyByDefault(t *testing.T) {
	dir := tempDir(t)
	listed := filepath.Join(dir, "listed", "file")
	outside := filepath.Join(dir, "outside", "file")
	writeFile(t, listed)
	writeFile(t, outside)

	spec := helperSpec(t, "read:"+listed, "read:"+outside, "exec:/usr/bin/open", "exec:/bin/launchctl", "signal-parent", "socket:inet")
	spec.Files.Read = []string{filepath.Dir(listed)}
	spec.DenyNetwork = true
	r := run(t, spec)
	if !r.state.Success() {
		t.Fatalf("helper failed: %v %q", r.state, r.stderr)
	}
	m := r.results()
	t.Logf("outcomes: %v", m)
	if m["read:"+listed] != "ok" {
		t.Errorf("a listed file is unreadable: %q", m["read:"+listed])
	}
	for _, a := range []string{"read:" + outside, "exec:/usr/bin/open", "exec:/bin/launchctl", "signal-parent"} {
		if m[a] != errnoOutcome(syscall.EPERM) {
			t.Errorf("%s = %q, want EPERM from the profile", a, m[a])
		}
	}
}

func TestDarwinNetwork(t *testing.T) {
	// A plain socket opens either way; connecting is what the profile governs.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()
	platformDial := "dial:" + addr

	deny := helperSpec(t, platformDial)
	deny.DenyNetwork = true
	if m := run(t, deny).results(); m[platformDial] == "ok" {
		t.Errorf("DenyNetwork allowed a TCP connection")
	}
	if r := run(t, helperSpec(t, platformDial)); r.results()[platformDial] != "ok" {
		t.Errorf("network allowed, dial = %q; stderr %q", r.results()[platformDial], r.stderr)
	}
}

func TestProfileComment(t *testing.T) {
	dir := tempDir(t)
	// A ';' starts a comment in SBPL. Quoting keeps it inside the string, so
	// the rule for the next path still applies and nothing after it is lost.
	semi := filepath.Join(dir, "a;b (c) #|x")
	plain := filepath.Join(dir, "plain")
	secret := filepath.Join(dir, "secret")
	writeFile(t, filepath.Join(semi, "f"))
	writeFile(t, filepath.Join(plain, "f"))
	writeFile(t, filepath.Join(secret, "f"))

	spec := helperSpec(t, "read:"+filepath.Join(semi, "f"), "read:"+filepath.Join(plain, "f"), "read:"+filepath.Join(secret, "f"), "exec:/usr/bin/open")
	spec.Files.Read = []string{semi, plain}
	r := run(t, spec)
	if !r.state.Success() {
		t.Fatalf("helper failed: %v %q", r.state, r.stderr)
	}
	m := r.results()
	for _, p := range []string{semi, plain} {
		if got := m["read:"+filepath.Join(p, "f")]; got != "ok" {
			t.Errorf("listed %q unreadable: %q", p, got)
		}
	}
	if got := m["read:"+filepath.Join(secret, "f")]; got == "ok" {
		t.Error("an unlisted file became readable")
	}
	if got := m["exec:/usr/bin/open"]; got == "ok" {
		t.Error("a later deny rule was lost")
	}

	profile, err := composeProfile(mustConfig(t, spec))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(profile, "\n") {
		if strings.Contains(line, "a;b") && !strings.Contains(line, `"`+semi+`"`) {
			t.Errorf("path is not quoted whole: %s", line)
		}
	}
	if strings.Contains(profile, "(allow default)") {
		t.Error("profile allows by default")
	}
}

func TestDarwinRuntimesStart(t *testing.T) {
	for _, rt := range []struct{ name, flag, code, probe string }{
		{"node", "-e", "require('os').cpus(); require('os').hostname(); process.exit(0)", "process.execPath"},
		{"python3", "-c", "import os, json, ssl, platform; platform.platform()", "import os,sys; print(os.path.realpath(sys.executable))"},
	} {
		t.Run(rt.name, func(t *testing.T) {
			path, err := exec.LookPath(rt.name)
			if err != nil {
				t.Skipf("%s is not installed", rt.name)
			}
			flag := "-p"
			if rt.name == "python3" {
				flag = "-c"
			}
			out, err := exec.Command(path, flag, rt.probe).Output()
			if err != nil {
				t.Skipf("%s does not start outside the sandbox: %v", rt.name, err)
			}
			real := strings.TrimSpace(string(out))
			spec := Spec{Argv: []string{real, rt.flag, rt.code}}
			spec.Files.Read = []string{interpreterRoot(real)}
			// A framework Python re-executes its app bundle binary.
			app := filepath.Join(filepath.Dir(filepath.Dir(real)), "Resources", "Python.app", "Contents", "MacOS", "Python")
			if _, err := os.Stat(app); err == nil {
				spec.Files.Exec = []string{app}
			}
			r := run(t, spec)
			if !r.state.Success() {
				t.Errorf("%s failed to start under the profile: %v %q", rt.name, r.state, r.stderr)
			}
		})
	}
}

// interpreterRoot is the install prefix a plugin host would list for an
// interpreter. Homebrew links dylibs across its whole prefix.
func interpreterRoot(exe string) string {
	for _, root := range []string{"/opt/homebrew", "/usr/local"} {
		if strings.HasPrefix(exe, root+"/") {
			return root
		}
	}
	return filepath.Dir(filepath.Dir(exe))
}

func mustConfig(t *testing.T, spec Spec) *config {
	t.Helper()
	c, err := newConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
