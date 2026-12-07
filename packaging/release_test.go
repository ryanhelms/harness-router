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
			for _, want := range []string{".claude-plugin/plugin.json", ".codex-plugin/plugin.json", "skills/harness-router/SKILL.md", "references/vendoring.md", "assets/decision-eval-prompts.jsonl", "adapters/claude-code.yaml", "scripts/calibrate.sh"} {
				if _, err := os.Stat(filepath.Join(path, want)); err != nil {
					t.Fatal(err)
				}
			}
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
			exe, err := bootstrap(t, path, t.TempDir(), ca)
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
		})
	}
}
