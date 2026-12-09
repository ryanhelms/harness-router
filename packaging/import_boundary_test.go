package packaging_test

import (
	"bufio"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The import boundary keeps plugin code off the kernel. This is the plugin
// half (C2 Phase 8): code under internal/plugins/private/, test files
// included, may import only
//   - the standard library,
//   - modules go.mod requires (sdk/go among them),
//   - its own plugin's tree, internal/plugins/private/<plugin>/..., and
//   - the root bundle package (images/media reads the package version).
// The kernel half comes with C2 Phase 14.

const pluginsDir = "internal/plugins/private"

// pluginImportAllowlist holds the only exceptions, per file and import.
// Every entry names the phase or decision that removes it. An entry the
// file no longer needs fails the test, so the list cannot grow quietly.
var pluginImportAllowlist = map[string]map[string]string{
	// The end-to-end native image test builds a whole ingress server.
	"internal/plugins/private/images/media/native_submission_test.go": {
		"github.com/ryanhelms/harness-router/internal/config":      "C2 Phase 10",
		"github.com/ryanhelms/harness-router/internal/ingress":     "C2 Phase 10",
		"github.com/ryanhelms/harness-router/internal/kernel/host": "C2 Phase 10",
		"github.com/ryanhelms/harness-router/internal/router":      "C2 Phase 10",
		"github.com/ryanhelms/harness-router/internal/telemetry":   "C2 Phase 10",
	},
}

func TestImportBoundaryPlugins(t *testing.T) {
	module, requires := readGoMod(t, "../go.mod")
	bad, used, err := pluginImportViolations("..", module, requires, pluginImportAllowlist)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range bad {
		t.Error(v)
	}
	for file, imports := range pluginImportAllowlist {
		for path, phase := range imports {
			if !used[file+" "+path] {
				t.Errorf("stale allowlist entry: %s no longer imports %s; remove it (was due in %s)", file, path, phase)
			}
		}
	}

	// The checker fails on a plugin that imports the kernel configuration.
	bad, _, err = pluginImportViolations("testdata/boundary", module, requires, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "internal/plugins/private/bad/bad_test.go imports github.com/ryanhelms/harness-router/internal/config"
	if !slices.Contains(bad, want) || len(bad) != 2 {
		t.Fatalf("fixture violations %q, want %q and the sibling plugin import", bad, want)
	}
}

// pluginImportViolations parses every .go file under root/pluginsDir and
// returns each import outside the boundary as "file imports path", with
// file relative to root. used records the allowlist entries that matched,
// keyed "file path".
func pluginImportViolations(root, module string, requires []string, allow map[string]map[string]string) (bad []string, used map[string]bool, err error) {
	used = map[string]bool{}
	err = filepath.WalkDir(filepath.Join(root, pluginsDir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != filepath.Join(root, pluginsDir) && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		// rel is internal/plugins/private/<plugin>/...
		own := module + "/" + strings.Join(strings.SplitN(rel, "/", 5)[:4], "/")
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if allowedPluginImport(path, own, module, requires) {
				continue
			}
			if _, ok := allow[rel][path]; ok {
				used[rel+" "+path] = true
				continue
			}
			bad = append(bad, fmt.Sprintf("%s imports %s", rel, path))
		}
		return nil
	})
	return bad, used, err
}

func allowedPluginImport(path, own, module string, requires []string) bool {
	if !strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
		return true // standard library
	}
	if path == module || underPath(path, own) {
		return true // the root bundle package, or the plugin's own tree
	}
	for _, r := range requires {
		if underPath(path, r) {
			return true
		}
	}
	return false
}

// underPath reports whether path is base or a package below it.
func underPath(path, base string) bool {
	return path == base || strings.HasPrefix(path, base+"/")
}

// requireLine is a module path in a require directive or block.
var requireLine = regexp.MustCompile(`^(?:require\s+)?([^\s()]+)\s+v\S+`)

// readGoMod returns the module path and the required module paths.
func readGoMod(t *testing.T, path string) (module string, requires []string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	inRequire := false
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		switch {
		case strings.HasPrefix(line, "module "):
			module = strings.TrimSpace(strings.TrimPrefix(line, "module "))
		case line == "require (":
			inRequire = true
		case inRequire && line == ")":
			inRequire = false
		case inRequire || strings.HasPrefix(line, "require "):
			if m := requireLine.FindStringSubmatch(line); m != nil {
				requires = append(requires, m[1])
			}
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if module == "" || len(requires) == 0 {
		t.Fatalf("%s: no module path or requires", path)
	}
	return module, requires
}

// The kernel no longer holds the image worker shim (C2 Phase 8): sizes are
// images data, and config, router and egress name none of its API.
func TestKernelHasNoImageWorkerShim(t *testing.T) {
	shim := regexp.MustCompile(`\bImageWorkerCapability\b|\bRegisterImageWorker\b|\bImageWorker\(|\bSupportsSize\b|\bSquareSizes\b`)
	for _, dir := range []string{"../internal/config", "../internal/router", "../internal/egress"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if m := shim.FindString(line); m != "" {
					t.Errorf("%s:%d references %s", p, i+1, m)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
