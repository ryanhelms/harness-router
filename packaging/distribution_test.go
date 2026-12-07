package packaging_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"gopkg.in/yaml.v3"
)

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
}
func copyFile(t *testing.T, src, dest string) {
	t.Helper()
	b, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	put(t, dest, b)
}
func packageRoot(t *testing.T) string {
	t.Helper()
	path, e := filepath.Abs("..")
	if e != nil {
		t.Fatal(e)
	}
	return path
}
func TestManifestsAndSkill(t *testing.T) {
	root := packageRoot(t)
	for _, p := range []string{".claude-plugin/plugin.json", ".codex-plugin/plugin.json", "package.json"} {
		b, e := os.ReadFile(filepath.Join(root, p))
		if e != nil {
			t.Fatal(e)
		}
		var m struct {
			Name, Skills string
			Pi           struct{ Skills []string }
		}
		if e = json.Unmarshal(b, &m); e != nil || m.Name != "harness-router" {
			t.Fatalf("%s: invalid manifest %v", p, e)
		}
		paths := []string{m.Skills}
		if p == "package.json" {
			paths = m.Pi.Skills
		}
		if len(paths) != 1 {
			t.Fatalf("%s has %v skill roots", p, paths)
		}
		if _, e = os.Stat(filepath.Join(root, paths[0], "harness-router", "SKILL.md")); e != nil {
			t.Fatal(e)
		}
	}
	b, e := os.ReadFile(filepath.Join(root, "skills", "harness-router", "SKILL.md"))
	if e != nil {
		t.Fatal(e)
	}
	sections := strings.SplitN(string(b), "---\n", 3)
	if len(sections) != 3 || sections[0] != "" || strings.Count(string(b), "\n") >= 500 {
		t.Fatal("invalid skill frontmatter or size")
	}
	var info struct{ Name, Description string }
	if e = yaml.Unmarshal([]byte(sections[1]), &info); e != nil || info.Name != "harness-router" || info.Description == "" {
		t.Fatalf("invalid skill metadata: %v %v", info, e)
	}
}
func bootstrap(t *testing.T, root, home, cert string) (string, error) {
	t.Helper()
	script := filepath.Join(root, "scripts", "ensure-binary.sh")
	c := exec.Command("sh", script)
	if runtime.GOOS == "windows" {
		c = exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(root, "scripts", "ensure-binary.ps1"))
	}
	c.Env = append(os.Environ(), "HARNESS_ROUTER_HOME="+home, "CURL_CA_BUNDLE="+cert, "HARNESS_ROUTER_RELEASE_BASE_URL=")
	b, e := c.CombinedOutput()
	return strings.TrimSpace(string(b)), e
}
func TestBootstrapBundledAndPinnedDownload(t *testing.T) {
	target := runtime.GOOS + "-" + runtime.GOARCH
	fixtureDir := t.TempDir()
	put(t, filepath.Join(fixtureDir, "fixture.go"), []byte("package main\nimport \"fmt\"\nfunc main(){fmt.Println(\"release fixture\")}\n"))
	build := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join(fixtureDir, "fixture.exe"), filepath.Join(fixtureDir, "fixture.go"))
	build.Dir = fixtureDir
	build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build fixture: %s, %v", out, e)
	}
	fixture, err := os.ReadFile(filepath.Join(fixtureDir, "fixture.exe"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(fixture)
	hash := hex.EncodeToString(sum[:])
	manifest, _ := json.MarshalIndent(map[string]string{target: hash}, "", "  ")
	var hits atomic.Int32
	name := "harness-router"
	extension := ""
	if runtime.GOOS == "windows" {
		name += ".exe"
		extension = ".exe"
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/harness-router-"+target+extension {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		_, _ = w.Write(fixture)
	}))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	put(t, ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	for _, mode := range []string{"bundle", "vendored"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			home := t.TempDir()
			for _, script := range []string{"ensure-binary.sh", "ensure-binary.ps1"} {
				copyFile(t, filepath.Join(packageRoot(t), "scripts", script), filepath.Join(root, "scripts", script))
			}
			put(t, filepath.Join(root, "vendor", "checksums.json"), manifest)
			if mode == "bundle" {
				put(t, filepath.Join(root, "bin", target, name), fixture)
			} else {
				put(t, filepath.Join(root, "vendor", "release-url.txt"), []byte(server.URL+"/v1\n"))
			}
			start := hits.Load()
			first, e := bootstrap(t, root, home, ca)
			if e != nil {
				t.Fatalf("%s bootstrap: %s, %v", mode, first, e)
			}
			checked, e := os.ReadFile(first)
			if e != nil || string(checked) != string(fixture) {
				t.Fatal("wrong cached content", e)
			}
			cached, e := bootstrap(t, root, home, ca)
			if e != nil || cached != first {
				t.Fatalf("cached path %q vs %q: %v", cached, first, e)
			}
			expected := int32(0)
			if mode == "vendored" {
				expected = 1
			}
			if hits.Load()-start != expected {
				t.Fatalf("unexpected download count %d", hits.Load()-start)
			}
			put(t, first, []byte("damaged cached artifact"))
			repaired, e := bootstrap(t, root, home, ca)
			if e != nil || first != repaired {
				t.Fatalf("cache repair: %s %v", repaired, e)
			}
			checked, _ = os.ReadFile(first)
			if string(checked) != string(fixture) {
				t.Fatal("tampered cache was reused")
			}
			put(t, filepath.Join(root, "vendor", "checksums.json"), []byte(fmt.Sprintf("{\n  %q: %q\n}\n", target, strings.Repeat("0", 64))))
			if b, e := bootstrap(t, root, home, ca); e == nil || !strings.Contains(b, "SHA-256 mismatch") {
				t.Fatalf("bad digest accepted: %s %v", b, e)
			}
		})
	}
}

func TestBootstrapChecksOutPinnedSubmoduleSnapshot(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(root, "vendor", "source")
	copyFile(t, filepath.Join(packageRoot(t), "scripts/ensure-binary.sh"), filepath.Join(root, "scripts/ensure-binary.sh"))
	copyFile(t, filepath.Join(packageRoot(t), "scripts/ensure-binary.ps1"), filepath.Join(root, "scripts/ensure-binary.ps1"))
	put(t, filepath.Join(src, "go.mod"), []byte("module example.com/testfixture\n\ngo 1.23.0\n"))
	main := filepath.Join(src, "cmd/harness-router/main.go")
	put(t, main, []byte("package main\nimport \"fmt\"\nfunc main(){fmt.Println(\"trusted snapshot\")}\n"))
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", src, "-c", "core.hooksPath=" + filepath.Join(root, "empty-hooks")}, args...)...)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture git: %s, %v", output, err)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-q")
	git("add", "go.mod", "cmd")
	git("-c", "user.name=Test", "-c", "user.email=test@invalid.local", "-c", "commit.gpgSign=false", "commit", "-qm", "fixture")
	commit := git("rev-parse", "HEAD")
	put(t, filepath.Join(root, "vendor/source.commit"), []byte(commit+"\n"))
	put(t, main, []byte("this uncommitted edit would break a working-tree build"))
	path, err := bootstrap(t, root, home, "")
	if err != nil {
		t.Fatalf("build pinned commit: %s, %v", path, err)
	}
	version, err := exec.Command(path).CombinedOutput()
	if err != nil || string(version) != "trusted snapshot\n" {
		t.Fatalf("wrong build: %q, %v", version, err)
	}
	put(t, filepath.Join(root, "vendor/source.commit"), []byte(strings.Repeat("1", 40)+"\n"))
	if output, err := bootstrap(t, root, home, ""); err == nil {
		t.Fatalf("wrong commit accepted: %s", output)
	}
}

func TestInstalledSkillBootstrapsStandalone(t *testing.T) {
	root := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	exe := filepath.Join(root, "installer"+suffix)
	build := exec.Command("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", exe, "./cmd/harness-router")
	build.Dir = packageRoot(t)
	build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %s %v", out, err)
	}
	want, err := exec.Command(exe, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(root, "skills")
	cmd := exec.Command(exe, "install-skill", "--dir", skills)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HARNESS_ROUTER_HOME="+filepath.Join(root, "installer-home"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install skill: %s %v", out, err)
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	isolated := filepath.Join(skills, "harness-router")
	if _, err := os.Stat(filepath.Join(isolated, "go.mod")); !os.IsNotExist(err) {
		t.Fatal("standalone copy unexpectedly contains source module")
	}
	if runtime.GOOS != "windows" {
		// Leave only basic shell utilities available. The installed skill has to
		// bootstrap without a globally installed router, Go toolchain, or Git.
		path := filepath.Join(root, "tools")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		for _, tool := range []string{"sh", "dirname", "uname", "awk", "tr", "sha256sum", "shasum", "mkdir", "mktemp", "chmod", "mv", "cp", "rm"} {
			if p, err := exec.LookPath(tool); err == nil {
				if e := os.Symlink(p, filepath.Join(path, tool)); e != nil {
					t.Fatal(e)
				}
			}
		}
		t.Setenv("PATH", path)
	}
	path, err := bootstrap(t, isolated, filepath.Join(root, "standalone-home"), "")
	if err != nil {
		t.Fatalf("standalone bootstrap: %s %v", path, err)
	}
	cli := exec.Command(path, "version")
	cli.Dir = root
	got, err := cli.Output()
	if err != nil || string(got) != string(want) {
		t.Fatalf("installed binary version %q, want %q: %v", got, want, err)
	}
}
