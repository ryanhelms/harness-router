package service

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func freeCoord(t *testing.T) string {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}
func TestSingletonDiscoveredAcrossHomes(t *testing.T) {
	t.Setenv("HARNESS_ROUTER_TOKEN", "test-only-token")
	h := t.TempDir()
	coord := freeCoord(t)
	ctx := context.Background()
	lease, rt, e := acquire(ctx, h, "1.0", false, coord)
	if e != nil {
		t.Fatal(e)
	}
	server := &http.Server{Handler: http.HandlerFunc(lease.Health)}
	go server.Serve(lease.Listener)
	defer server.Close()
	defer lease.Close()
	if rt.Host != "127.0.0.1" || rt.URL != publicURL(rt.Port) || rt.PID != os.Getpid() || rt.Version != "1.0" {
		t.Fatalf("runtime %#v", rt)
	}
	if !lockHeld(h) {
		t.Fatal("kernel lock not held")
	}
	b, e := os.ReadFile(filepath.Join(h, "runtime.json"))
	var published Runtime
	if e != nil || json.Unmarshal(b, &published) != nil || !published.StartedAt.Equal(rt.StartedAt) {
		t.Fatal("runtime metadata not durable")
	}
	for _, home := range []string{h, t.TempDir()} {
		other, reused, e := acquire(ctx, home, "2.0", false, coord)
		if e != nil || other != nil || reused.PID != rt.PID || reused.Port != rt.Port {
			t.Fatalf("reuse home %s: %v %#v", home, e, reused)
		}
	}
	t.Setenv("HARNESS_ROUTER_TOKEN", "different-account")
	if _, e = statusAt(ctx, t.TempDir(), coord); e == nil {
		t.Fatal("accepted daemon with different identity")
	}
}
func TestRecoverReleasedKernelLock(t *testing.T) {
	t.Setenv("HARNESS_ROUTER_TOKEN", "test")
	h := t.TempDir()
	coord := freeCoord(t)
	p := filepath.Join(h, "runtime.json")
	if e := os.WriteFile(p, []byte("{broken metadata"), 0600); e != nil {
		t.Fatal(e)
	}
	l, rt, e := acquire(context.Background(), h, "test", false, coord)
	if e != nil || l == nil {
		t.Fatal(e)
	}
	if rt.Host != "127.0.0.1" {
		t.Fatal(rt)
	}
	if e = l.Close(); e != nil {
		t.Fatal(e)
	}
	if lockHeld(h) {
		t.Fatal("lock still held")
	}
	if _, e = os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("stale runtime after close")
	}
	old := l
	for i := 0; i < 32; i++ {
		l, _, e = acquire(context.Background(), h, "restart", false, coord)
		if e != nil || l == nil {
			t.Fatalf("restart %d: %v", i, e)
		}
		// Repeated Close on an older lease must leave its successor's runtime
		// document and lock alone.
		if e = old.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(p); e != nil {
			t.Fatal("obsolete lease removed current runtime", e)
		}
		if e = l.Close(); e != nil {
			t.Fatal(e)
		}
		old = l
	}
}
func TestUntrustedHealthCannotImpersonate(t *testing.T) {
	t.Setenv("HARNESS_ROUTER_TOKEN", "secret-test")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("secret leaked to unverified endpoint")
		}
		w.Write([]byte("{}"))
	}))
	defer mock.Close()
	rt := Runtime{PID: 1, Host: "127.0.0.1", Port: mock.Listener.Addr().(*net.TCPAddr).Port}
	if _, e := health(context.Background(), rt); e == nil {
		t.Fatal("unverified server accepted")
	}
}
func TestServiceTemplates(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	exe := "/tmp/with & spaces/harness-router"
	for _, platform := range []string{"darwin", "linux", "windows"} {
		for _, port := range []bool{false, true} {
			files := filesFor(platform, dir, dir, exe, "person & co", port)
			for _, f := range files {
				switch platform {
				case "darwin", "windows":
					var doc any
					if e := xml.Unmarshal([]byte(f.content), &doc); e != nil {
						t.Fatal(platform, e)
					}
					if !strings.Contains(f.content, "&amp;") {
						t.Errorf("%s lost escaping", platform)
					}
					if platform == "darwin" {
						if port != strings.Contains(f.content, "127.0.0.1") || port != strings.Contains(f.content, "inetdCompatibility") {
							t.Fatal("launchd handoff", f.content)
						}
						if runtime.GOOS == "darwin" {
							plist := filepath.Join(t.TempDir(), "service.plist")
							os.WriteFile(plist, []byte(f.content), 0600)
							if out, e := exec.Command("plutil", "-lint", plist).CombinedOutput(); e != nil {
								t.Fatal(e, string(out))
							}
						}
					} else if !strings.Contains(f.content, "InteractiveToken") || port != strings.Contains(f.content, "--port-80") {
						t.Fatal("scheduled task options")
					}
				case "linux":
					if strings.HasSuffix(f.path, ".socket") {
						if !port || !strings.Contains(f.content, "ListenStream=127.0.0.1:80") {
							t.Fatal(f.content)
						}
					} else if !strings.Contains(f.content, "ExecStart=\""+exe+"\" serve") || !strings.Contains(f.content, "Environment=") {
						t.Fatal(f.content)
					}
				}
			}
			if platform == "linux" && port && len(files) != 2 {
				t.Fatal("missing systemd socket")
			}
		}
	}
	msg, e := Manage(context.Background(), "install", dir, exe, true, true)
	if e != nil || msg == "" {
		t.Fatal(msg, e)
	}
}
func TestCrossProcessLock(t *testing.T) {
	if p := os.Getenv("HR_TEST_LOCK"); p != "" {
		f, e := os.OpenFile(p, os.O_RDWR, 0)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if ok, e := tryLock(f); ok || e != nil {
			t.Fatal(ok, e)
		}
		return
	}
	h := t.TempDir()
	path := filepath.Join(h, "daemon.lock")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if e := WithFileLock(ctx, path, func() error {
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrossProcessLock$")
		c.Env = append(os.Environ(), "HR_TEST_LOCK="+path)
		o, e := c.CombinedOutput()
		if e != nil {
			t.Log(string(o))
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
