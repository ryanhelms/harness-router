package main

import (
	"bytes"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/out from testdata/in")

const (
	goldenSchema      = "testdata/in/schema"
	goldenConformance = "testdata/in/conformance"
	goldenOut         = "testdata/out"
	realSchema        = "../../schema"
)

// runCodegen runs the command in process and returns its exit code and stderr.
func runCodegen(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stderr.String()
}

func generateGolden(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	if code, stderr := runCodegen(t, "-schema", goldenSchema, "-conformance", goldenConformance, "-out", out); code != 0 {
		t.Fatalf("codegen exit %d: %s", code, stderr)
	}
	return out
}

// readTree returns every file under dir, keyed by slash-separated relative path.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		files[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func diffTrees(t *testing.T, want, got map[string][]byte) {
	t.Helper()
	for name, w := range want {
		g, ok := got[name]
		switch {
		case !ok:
			t.Errorf("%s: not generated", name)
		case !bytes.Equal(w, g):
			t.Errorf("%s: differs from the golden file (run go test ./sdk/tools/codegen -update to see)\n--- got ---\n%s", name, g)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: generated but has no golden file", name)
		}
	}
}

func TestGolden(t *testing.T) {
	out := generateGolden(t)
	got := readTree(t, out)
	if *update {
		if err := os.RemoveAll(goldenOut); err != nil {
			t.Fatal(err)
		}
		for name, b := range got {
			p := filepath.Join(goldenOut, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := readTree(t, goldenOut)
	diffTrees(t, want, got)
	for _, name := range []string{
		"wire/zz_common.gen.go",
		"data/datav1/zz_data.gen.go",
		"contract/demov1/zz_demo.gen.go",
		"internal/assets/zz_assets.gen.go",
		"internal/assets/schema/v0.1/common.schema.json",
		"internal/assets/schema/v0.1/openrpc.json",
		"internal/assets/conformance/v0.1/vectors.json",
	} {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: not generated", name)
		}
	}
	for name, b := range got {
		if strings.HasSuffix(name, ".go") && !bytes.HasPrefix(b, []byte(generatedHeader+"\n")) {
			t.Errorf("%s: does not start with %q", name, generatedHeader)
		}
	}
}

func TestDeterministic(t *testing.T) {
	a := readTree(t, generateGolden(t))
	b := readTree(t, generateGolden(t))
	diffTrees(t, a, b)
}

// TestGeneratedImportsStdlibOnly checks that generated code imports only the
// standard library and the SDK's own packages.
func TestGeneratedImportsStdlibOnly(t *testing.T) {
	for name, b := range readTree(t, generateGolden(t)) {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		for _, imp := range goImports(b) {
			if strings.Contains(strings.SplitN(imp, "/", 2)[0], ".") && !strings.HasPrefix(imp, defaultModule+"/") {
				t.Errorf("%s: imports %s", name, imp)
			}
		}
	}
}

// goImports returns the quoted import paths of a gofmt'd Go file.
func goImports(src []byte) []string {
	var imps []string
	in := false
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "import (":
			in = true
		case in && line == ")":
			in = false
		case in && line != "":
			imps = append(imps, strings.Trim(line, `"`))
		case strings.HasPrefix(line, "import \""):
			imps = append(imps, strings.Trim(strings.TrimPrefix(line, "import "), `"`))
		}
	}
	return imps
}

// writeSchema writes one schema file with a single definition into a fresh
// schema tree and returns the tree's root and the file's path.
func writeSchema(t *testing.T, def string) (root, file string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "schema")
	file = filepath.Join(root, "v0.1", "common.schema.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "urn:harness-router:schema:0.1:common",
  "$defs": { "Bad": ` + def + ` }
}`
	if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, file
}

func expectRejected(t *testing.T, def, wantPtr string) {
	t.Helper()
	root, file := writeSchema(t, def)
	code, stderr := runCodegen(t, "-schema", root, "-conformance", filepath.Join(root, "none"), "-out", t.TempDir())
	if code == 0 {
		t.Fatalf("%s: accepted", def)
	}
	if want := file + "#" + wantPtr; !strings.Contains(stderr, want) {
		t.Fatalf("%s: stderr %q does not name %s", def, stderr, want)
	}
}

func TestRejectsUnsupportedKeyword(t *testing.T) {
	cases := []struct{ def, ptr string }{
		{`{"oneOf": [{"type": "string"}, {"type": "integer"}]}`, "/$defs/Bad/oneOf"},
		{`{"type": "string", "if": {"type": "string"}}`, "/$defs/Bad/if"},
		{`{"type": "object", "patternProperties": {"^a$": {"type": "string"}}}`, "/$defs/Bad/patternProperties"},
		{`{"type": "string", "format": "uri"}`, "/$defs/Bad/format"},
		{`{"type": "object", "properties": {"x": {"type": "string", "format": "date-time"}}, "additionalProperties": false}`, "/$defs/Bad/properties/x/format"},
		{`{"type": "array", "maxItems": 2, "items": {"type": "string", "minItems": 1}}`, "/$defs/Bad/items/minItems"},
		{`{"type": "object", "properties": {}, "additionalProperties": true}`, "/$defs/Bad/additionalProperties"},
		{`{"type": "object", "properties": {"x": {"type": "string"}}}`, "/$defs/Bad"},
		{`{"type": "array", "items": {"type": "string"}}`, "/$defs/Bad"},
		{`{"type": "null"}`, "/$defs/Bad/type"},
		{`{"$ref": "#/$defs/Bad", "type": "string"}`, "/$defs/Bad"},
		{`{"$ref": "#/$defs/Missing"}`, "/$defs/Bad/$ref"},
		{`{"$ref": "common#/$defs/Bad"}`, "/$defs/Bad/$ref"},
		{`{"type": "integer", "enum": ["a"]}`, "/$defs/Bad/enum"},
		{`{"type": "integer", "minimum": 1.5}`, "/$defs/Bad/minimum"},
		{`{"maxLength": 3}`, "/$defs/Bad/maxLength"},
		{`{"type": "string", "$id": "x"}`, "/$defs/Bad/$id"},
	}
	for _, c := range cases {
		expectRejected(t, c.def, c.ptr)
	}
}

func TestRejectsNonPortablePattern(t *testing.T) {
	for _, p := range []string{
		`^(?=a)[a-z]{1,3}$`, // lookahead
		`^(?!a)[a-z]{1,3}$`, // negative lookahead
		`^([a-z])\\1$`,      // backreference
		`^\\p{L}{1,3}$`,     // Unicode class
		`^[\\w]{1,3}$`,      // shorthand class
		`^\\d{1,3}$`,        // shorthand
		`^a(b)$`,            // group
		`^a|b$`,             // alternation
		`^.{1,3}$`,          // any
		`^a*$`,              // unbounded
		`^a{1,}$`,           // unbounded
		`^a{1,2000}$`,       // too large
		`[a-z]`,             // unanchored
		`^é{1,2}$`,          // non-ASCII
	} {
		expectRejected(t, `{"type": "string", "pattern": "`+p+`"}`, "/$defs/Bad/pattern")
	}
}

func TestAcceptsPortablePattern(t *testing.T) {
	for _, p := range []string{`^[a-z][a-z0-9-]{0,62}$`, `^[0-9]{1,5}[.][0-9]{1,5}$`, `^[a-z0-9._-]{1,128}$`, `^[0-9]{1,5}\\.[0-9]{1,5}$`} {
		root, _ := writeSchema(t, `{"type": "string", "pattern": "`+p+`"}`)
		if code, stderr := runCodegen(t, "-schema", root, "-conformance", filepath.Join(root, "none"), "-out", t.TempDir()); code != 0 {
			t.Errorf("%s: rejected: %s", p, stderr)
		}
	}
}

func TestCheckDetectsDrift(t *testing.T) {
	out := generateGolden(t)
	args := []string{"-schema", goldenSchema, "-conformance", goldenConformance, "-out", out, "-check"}
	if code, stderr := runCodegen(t, args...); code != 0 {
		t.Fatalf("fresh output: -check exit %d: %s", code, stderr)
	}

	// A hand-written file in an output package is not codegen's to judge.
	handWritten := filepath.Join(out, "wire", "plugin.go")
	if err := os.WriteFile(handWritten, []byte("package wire\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stderr := runCodegen(t, args...); code != 0 {
		t.Fatalf("hand-written file: -check exit %d: %s", code, stderr)
	}

	edited := filepath.Join(out, "wire", "zz_common.gen.go")
	b, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edited, append(b, "// edited\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(out, "internal", "assets", "schema", "v0.1", "data.schema.json")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(out, "contract", "oldv1", "zz_old.gen.go")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte(generatedHeader+"\n\npackage oldv1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, stderr := runCodegen(t, args...)
	if code == 0 {
		t.Fatal("-check exit 0 on drifted output")
	}
	for _, p := range []string{edited, missing, stale} {
		if !strings.Contains(stderr, p) {
			t.Errorf("-check output does not name %s:\n%s", p, stderr)
		}
	}
	if strings.Contains(stderr, handWritten) {
		t.Errorf("-check names the hand-written %s", handWritten)
	}

	// Write mode repairs the drift and keeps the hand-written file.
	if code, stderr := runCodegen(t, args[:len(args)-1]...); code != 0 {
		t.Fatalf("regenerate: exit %d: %s", code, stderr)
	}
	if code, stderr := runCodegen(t, args...); code != 0 {
		t.Fatalf("after regenerate: -check exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale %s not removed: %v", stale, err)
	}
	if _, err := os.Stat(handWritten); err != nil {
		t.Errorf("hand-written file removed: %v", err)
	}
}

func TestDefaultFlags(t *testing.T) {
	fs := newFlagSet(&bytes.Buffer{})
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"schema": "sdk/schema", "out": "sdk/go", "conformance": "sdk/conformance", "module": defaultModule} {
		if got := fs.Lookup(name).Value.String(); got != want {
			t.Errorf("-%s default = %q, want %q", name, got, want)
		}
	}
}

// goTool returns the go command of the toolchain running the tests.
func goTool(t *testing.T) string {
	t.Helper()
	if p := filepath.Join(runtime.GOROOT(), "bin", "go"); runtime.GOROOT() != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	return p
}

// goRun runs the go command in dir, offline and outside any workspace.
func goRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(goTool(t), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

func writeModule(t *testing.T, dir string) {
	t.Helper()
	mod := "module " + defaultModule + "\n\ngo 1.23.0\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestGeneratedBehaviour compiles the golden output as the sdk/go module and
// runs testdata/behaviour against it. That test checks that decoding plus
// Validate enforces required, additionalProperties false, enum, const,
// string and array bounds, pattern and numeric bounds.
func TestGeneratedBehaviour(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a module")
	}
	out := generateGolden(t)
	writeModule(t, out)
	src, err := os.ReadFile("testdata/behaviour/wire_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "wire", "behaviour_test.go"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	goRun(t, out, "vet", "./...")
	goRun(t, out, "test", "-count=1", "./...")
}

// TestRealSchema generates the committed sdk/schema and checks the result
// compiles and vets as the sdk/go module.
func TestRealSchema(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a module")
	}
	out := t.TempDir()
	if code, stderr := runCodegen(t, "-schema", realSchema, "-conformance", "../../conformance", "-out", out); code != 0 {
		t.Fatalf("codegen exit %d: %s", code, stderr)
	}
	got := readTree(t, out)
	for _, name := range []string{"wire/zz_common.gen.go", "data/datav1/zz_data.gen.go", "internal/assets/schema/v0.1/openrpc.json"} {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: not generated", name)
		}
	}
	writeModule(t, out)
	goRun(t, out, "vet", "./...")
}
