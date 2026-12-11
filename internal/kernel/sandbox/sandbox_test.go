//go:build darwin || linux

package sandbox

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// helperArg makes the test binary act as a sandboxed child. The test binary is
// also the router binary here, so every profile already allows it.
const helperArg = "__sandbox-test-helper"

// platformActions holds the helper actions that only one platform defines.
var platformActions = map[string]func() error{}

func TestMain(m *testing.M) {
	MaybeRunShim()
	if len(os.Args) > 1 && os.Args[1] == helperArg {
		os.Exit(runHelper(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// runHelper runs each action and prints "<action>=ok" or "<action>=errno:<n>".
func runHelper(actions []string) int {
	for _, a := range actions {
		fmt.Printf("%s=%s\n", a, outcome(helperAction(a)))
	}
	return 0
}

func outcome(err error) string {
	if err == nil {
		return "ok"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return "errno:" + strconv.Itoa(int(errno))
	}
	return "error:" + strings.ReplaceAll(err.Error(), "\n", " ")
}

func helperAction(a string) error {
	name, arg, _ := strings.Cut(a, ":")
	switch name {
	case "read":
		_, err := os.ReadFile(arg)
		return err
	case "exec":
		// Only the start matters: a started process proves exec was allowed.
		c := exec.Command(arg)
		if err := c.Start(); err != nil {
			return err
		}
		_ = c.Wait()
		return nil
	case "signal-parent":
		// The test process ignores SIGWINCH, so a delivered signal is harmless.
		return syscall.Kill(os.Getppid(), syscall.SIGWINCH)
	case "socket":
		family := map[string]int{"inet": syscall.AF_INET, "inet6": syscall.AF_INET6, "unix": syscall.AF_UNIX}[arg]
		fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
		if err == nil {
			syscall.Close(fd)
		}
		return err
	case "dial":
		c, err := net.DialTimeout("tcp", arg, 10*time.Second)
		if err == nil {
			c.Close()
		}
		return err
	case "socketpair":
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err == nil {
			syscall.Close(fds[0])
			syscall.Close(fds[1])
		}
		return err
	case "pipe":
		var p [2]int
		err := syscall.Pipe(p[:])
		if err == nil {
			syscall.Close(p[0])
			syscall.Close(p[1])
		}
		return err
	case "limits":
		for _, l := range []struct {
			name string
			res  int
		}{{"cpu", syscall.RLIMIT_CPU}, {"nofile", syscall.RLIMIT_NOFILE}, {"fsize", syscall.RLIMIT_FSIZE}, {"core", syscall.RLIMIT_CORE}} {
			var r syscall.Rlimit
			if err := syscall.Getrlimit(l.res, &r); err != nil {
				return err
			}
			fmt.Printf("limit.%s=%d/%d\n", l.name, r.Cur, r.Max)
		}
		return nil
	}
	if f, ok := platformActions[name]; ok {
		return f()
	}
	return fmt.Errorf("unknown action %q", a)
}

// testBinary is the resolved path of this test binary: the router binary.
func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// helperSpec runs the test binary as a sandboxed helper. On Linux the race
// detector reserves far more address space than the default limit allows, so
// Go helpers lift that one limit; TestLimits checks the default with a shell.
func helperSpec(t *testing.T, actions ...string) Spec {
	t.Helper()
	return Spec{
		Argv: append([]string{testBinary(t), helperArg}, actions...),
		// A race-enabled binary otherwise sleeps a second at exit.
		Env:    []string{"GORACE=atexit_sleep_ms=0"},
		Limits: Limits{AddressSpace: math.MaxUint64},
	}
}

type result struct {
	stdout, stderr string
	state          *os.ProcessState
}

// results parses the helper's "<action>=<outcome>" lines.
func (r result) results() map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(r.stdout, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[k] = v
		}
	}
	return m
}

func errnoOutcome(e syscall.Errno) string { return "errno:" + strconv.Itoa(int(e)) }

// launch runs cmd with a timeout, so a broken limit fails instead of hanging.
func launch(t *testing.T, cmd *exec.Cmd) result {
	t.Helper()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	timedOut := false
	timer := time.AfterFunc(90*time.Second, func() { timedOut = true; _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	timer.Stop()
	if timedOut {
		t.Fatalf("sandboxed process did not finish; stderr: %s", errb.String())
	}
	return result{out.String(), errb.String(), cmd.ProcessState}
}

// command builds the sandboxed command. It skips only when this kernel lacks
// the platform feature, as in an emulated container; any other error fails
// the test. CI runs on native runners, where unavailability is a failure.
func command(t *testing.T, spec Spec) *exec.Cmd {
	t.Helper()
	cmd, err := Command(spec)
	if errors.Is(err, ErrUnavailable) {
		supported := runtime.GOOS == "darwin" || runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"
		if os.Getenv("CI") != "" && supported {
			t.Fatalf("confinement is unavailable on a CI runner: %v", err)
		}
		t.Skipf("confinement is unavailable on this machine: %v", err)
	}
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	return cmd
}

func run(t *testing.T, spec Spec) result {
	t.Helper()
	return launch(t, command(t, spec))
}

// shellSpec runs script with the platform shell. macOS /bin/sh reads
// /private/var/select/sh and then runs bash, so use bash directly there.
func shellSpec(script string) Spec {
	sh := "/bin/sh"
	if runtime.GOOS == "darwin" {
		sh = "/bin/bash"
	}
	return Spec{Argv: []string{sh, "-c", script}}
}

func TestShimRefusesSocketFD(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	sock, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()

	spec := Spec{Argv: []string{"/bin/echo", "ran"}}

	// Control: the same spec without the socket runs the target.
	if r := run(t, spec); !r.state.Success() || !strings.Contains(r.stdout, "ran") {
		t.Fatalf("control run failed: %v %q %q", r.state, r.stdout, r.stderr)
	}

	// Command itself refuses a non-regular extra file.
	bad := spec
	bad.ExtraFiles = []*os.File{sock}
	if _, err := Command(bad); err == nil {
		t.Fatal("Command accepted a socket in ExtraFiles")
	}

	// The shim refuses a socket descriptor added after Command returned.
	cmd := command(t, spec)
	cmd.ExtraFiles = append(cmd.ExtraFiles, sock)
	r := launch(t, cmd)
	if r.state.ExitCode() != shimExitCode {
		t.Fatalf("exit = %v, want %d; stderr %q", r.state, shimExitCode, r.stderr)
	}
	if strings.Contains(r.stdout, "ran") {
		t.Fatal("the target ran despite an inherited socket")
	}
	if !strings.Contains(r.stderr, "socket") {
		t.Fatalf("stderr does not name the socket: %q", r.stderr)
	}
}

func TestCommandValidates(t *testing.T) {
	for name, spec := range map[string]Spec{
		"no argv":         {},
		"relative read":   {Argv: []string{"/bin/echo"}, Files: Files{Read: []string{"rel/path"}}},
		"quote in path":   {Argv: []string{"/bin/echo"}, Files: Files{Read: []string{"/tmp/a\")(allow default)"}}},
		"newline in path": {Argv: []string{"/bin/echo"}, Files: Files{Read: []string{"/tmp/a\n(allow default)"}}},
		"backslash":       {Argv: []string{"/bin/echo"}, Files: Files{Write: []string{"/tmp/a\\"}}},
		"missing target":  {Argv: []string{"/nonexistent/harness-router-target"}},
	} {
		if _, err := Command(spec); err == nil {
			t.Errorf("%s: Command accepted %+v", name, spec)
		}
	}
}

func TestLimits(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		r := run(t, helperSpec(t, "limits"))
		m := r.results()
		for k, want := range map[string]uint64{
			"limit.cpu":    DefaultLimits.CPUSeconds,
			"limit.nofile": DefaultLimits.OpenFiles,
			"limit.fsize":  DefaultLimits.FileSize,
			"limit.core":   0,
		} {
			if got, w := m[k], fmt.Sprintf("%d/%d", want, want); got != w {
				t.Errorf("%s = %q, want %q; stderr %q", k, got, w, r.stderr)
			}
		}
		if runtime.GOOS == "linux" {
			// dash and bash print the address space limit in KiB.
			r := run(t, shellSpec("ulimit -v"))
			if got, want := strings.TrimSpace(r.stdout), strconv.FormatUint(DefaultLimits.AddressSpace/1024, 10); got != want {
				t.Errorf("ulimit -v = %q, want %q; stderr %q", got, want, r.stderr)
			}
		}
	})

	t.Run("cpu", func(t *testing.T) {
		spec := shellSpec("while :; do :; done")
		spec.Limits.CPUSeconds = 1
		r := run(t, spec)
		ws, ok := r.state.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || (ws.Signal() != syscall.SIGXCPU && ws.Signal() != syscall.SIGKILL) {
			t.Fatalf("spinner was not killed by its CPU limit: %v", r.state)
		}
	})

	t.Run("runtimes", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("the address space limit is Linux only; TestDarwinRuntimesStart covers macOS")
		}
		for _, rt := range []struct{ name, flag, code string }{{"node", "-e", "0"}, {"python3", "-c", "pass"}} {
			path, err := exec.LookPath(rt.name)
			if err != nil {
				t.Logf("%s is not installed; not checked", rt.name)
				continue
			}
			r := run(t, Spec{Argv: []string{path, rt.flag, rt.code}})
			if !r.state.Success() {
				t.Errorf("%s failed under the default limits: %v %q", rt.name, r.state, r.stderr)
			}
		}
	})
}

// TestShimChecksConfig runs the shim directly: it trusts nothing it parses.
func TestShimChecksConfig(t *testing.T) {
	cmd := command(t, Spec{Argv: []string{"/bin/echo", "ran"}})
	good := cmd.Args[2]
	exe := testBinary(t)
	shim := func(args ...string) result {
		c := exec.Command(exe, append([]string{shimArg}, args...)...)
		c.Env = []string{}
		return launch(t, c)
	}

	// Without a config the shim uses the strictest defaults and runs the target.
	if r := shim("--", "/bin/echo", "ran"); !r.state.Success() || !strings.Contains(r.stdout, "ran") {
		t.Fatalf("default config: %v %q %q", r.state, r.stdout, r.stderr)
	}
	if r := shim(good, "--", "/bin/echo", "ran"); !r.state.Success() || !strings.Contains(r.stdout, "ran") {
		t.Fatalf("good config: %v %q %q", r.state, r.stdout, r.stderr)
	}
	for name, cfg := range map[string]string{
		"unknown field": strings.Replace(good, `{`, `{"allow_all":true,`, 1),
		"zero limit":    strings.Replace(good, `"CPUSeconds":120`, `"CPUSeconds":0`, 1),
		"relative path": strings.Replace(good, `"target":"/`, `"target":"`, 1),
		"not json":      "{",
	} {
		if cfg == good {
			t.Fatalf("%s: the replacement did not apply to %s", name, good)
		}
		r := shim(cfg, "--", "/bin/echo", "ran")
		if r.state.ExitCode() != shimExitCode || strings.Contains(r.stdout, "ran") {
			t.Errorf("%s: shim ran the target: %v %q %q", name, r.state, r.stdout, r.stderr)
		}
	}
	if r := shim(good, "/bin/echo", "ran"); r.state.ExitCode() != shimExitCode {
		t.Errorf("missing --: %v", r.state)
	}
}
