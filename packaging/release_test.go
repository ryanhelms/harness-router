package packaging_test

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Unpack regular files just as a marketplace installer would, then exercise the
// shipping archive without access to the source tree through its plugin root.
func extractArchive(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tarball := tar.NewReader(gz)
	dest := t.TempDir()
	for {
		entry, err := tarball.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		rel := filepath.FromSlash(entry.Name)
		if !filepath.IsLocal(rel) {
			t.Fatalf("invalid archive path %s", entry.Name)
		}
		out := filepath.Join(dest, rel)
		switch entry.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(out, 0700); err != nil {
				t.Fatal(err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
				t.Fatal(err)
			}
			handle, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, entry.FileInfo().Mode().Perm())
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(handle, tarball)
			ce := handle.Close()
			if err != nil || ce != nil {
				t.Fatalf("extract %s: %v %v", entry.Name, err, ce)
			}
		default:
			t.Fatalf("unexpected archive entry %s", entry.Name)
		}
	}
	return dest
}

func TestReleaseArchives(t *testing.T) {
	dist := os.Getenv("HARNESS_ROUTER_TEST_DIST")
	if dist == "" {
		t.Skip("make check-release tests actual built archives")
	}
	mirrors := httptest.NewTLSServer(http.FileServer(http.Dir(filepath.Join(dist, "release"))))
	defer mirrors.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	put(t, ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: mirrors.Certificate().Raw}))
	for _, mode := range []string{"bundle", "thin"} {
		t.Run(mode, func(t *testing.T) {
			path := extractArchive(t, filepath.Join(dist, "harness-router-"+mode+".tar.gz"))
			for _, want := range []string{".claude-plugin/plugin.json", ".codex-plugin/plugin.json", ".mcp.json", "references/mcp-configuration.md", "skills/harness-router/SKILL.md", "references/vendoring.md", "references/decision-models.md", "references/native-turn.md", "references/routing-flow.svg", "references/routing-flow.mmd", "assets/decision-eval-prompts.jsonl", "adapters/claude-code.yaml", "hooks/claude-code.json", "hooks/codex.json", "adapters/native-hook.cjs", "adapters/pi-native.mjs", "scripts/calibrate.sh",
				"references/local-images.md", "scripts/install-ming.py", "scripts/ming-requirements.txt", "scripts/ming-worker.py", "scripts/ming-sandbox.py",
				"scripts/install-flux3.py", "scripts/flux3-manifest.json", "scripts/flux3-worker.py", "scripts/flux3-requirements.txt"} {
				if _, err := os.Stat(filepath.Join(path, want)); err != nil {
					t.Fatal(err)
				}
			}
			launcher := readMCPLauncher(t, path)
			var hashes map[string]string
			raw, err := os.ReadFile(filepath.Join(path, "vendor", "checksums.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &hashes); err != nil || len(hashes) != 6 {
				t.Fatal("incomplete platform pins", err)
			}
			if mode == "thin" {
				if _, e := os.Stat(filepath.Join(path, "bin")); !os.IsNotExist(e) {
					t.Fatal("thin distribution contains binaries")
				}
				if _, e := os.Stat(filepath.Join(path, "adapters", "embed.go")); !os.IsNotExist(e) {
					t.Fatal("thin distribution contains the Go adapter embedder")
				}
				releaseURL, err := os.ReadFile(filepath.Join(path, "vendor", "release-url.txt"))
				if err != nil || !strings.HasPrefix(strings.TrimSpace(string(releaseURL)), "https://") {
					t.Fatalf("thin distribution needs a versioned HTTPS release URL: %q, %v", releaseURL, err)
				}
				// An owner may package this same wrapper for any HTTPS mirror of the pins.
				put(t, filepath.Join(path, "vendor", "release-url.txt"), []byte(mirrors.URL+"\n"))
			}
			home := t.TempDir()
			exe, err := bootstrap(t, path, home, ca)
			if err != nil {
				t.Fatalf("archive bootstrap failed: %s %v", exe, err)
			}
			bin, err := os.Open(exe)
			if err != nil {
				t.Fatal(err)
			}
			defer bin.Close()
			h := sha256.New()
			if _, err = io.Copy(h, bin); err != nil {
				t.Fatal(err)
			}
			target := runtime.GOOS + "-" + runtime.GOARCH
			if hex.EncodeToString(h.Sum(nil)) != hashes[target] {
				t.Fatal("bootstrap output differs from published hash")
			}
			cmd := exec.Command(launcher.Command, launcher.Args...)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "HARNESS_ROUTER_HOME="+home)
			cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"package-test","version":"1"}}}` + "\n" +
				`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_config","arguments":{"scope":"workspace"}}}` + "\n")
			raw, err = cmd.Output()
			if err != nil {
				t.Fatalf("packaged MCP failed: %v", err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != 2 {
				t.Fatalf("unexpected MCP frame count: %d", len(lines))
			}
			var call struct {
				Result struct {
					IsError           bool
					StructuredContent struct{ Scope, Workspace string }
				}
			}
			cwd, err := filepath.EvalSymlinks(cmd.Dir)
			if err != nil || json.Unmarshal([]byte(lines[1]), &call) != nil || call.Result.IsError ||
				call.Result.StructuredContent.Scope != "workspace" || call.Result.StructuredContent.Workspace != cwd {
				t.Fatal("packaged get_config did not return the host workspace")
			}
		})
	}
}
