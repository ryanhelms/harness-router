package media

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// kernelOnlyTestFiles may import kernel packages. native_submission_test.go
// drives a request end to end through ingress; C2 Phase 10 moves it to
// cmd/harness-router and removes this exception.
var kernelOnlyTestFiles = []string{"native_submission_test.go"}

// TestMediaHasNoKernelImports checks that media, its test files and
// everything they import reach no kernel configuration, ingress or
// telemetry package.
func TestMediaHasNoKernelImports(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command unavailable")
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{"."}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || slices.Contains(kernelOnlyTestFiles, name) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if path != "C" && !slices.Contains(roots, path) {
				roots = append(roots, path)
			}
		}
	}
	cmd := exec.Command("go", append([]string{"list", "-mod=readonly", "-deps"}, roots...)...)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const module = "github.com/ryanhelms/harness-router/"
	for _, dep := range strings.Fields(string(out)) {
		for _, kernel := range []string{"internal/config", "internal/ingress", "internal/telemetry"} {
			if dep == module+kernel || strings.HasPrefix(dep, module+kernel+"/") {
				t.Errorf("media reaches kernel package %s", dep)
			}
		}
	}
	if t.Failed() {
		t.Logf("checked %s", strings.Join(roots, " "))
	}
}
