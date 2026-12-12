package revocation

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	listedPin   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	unlistedPin = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func useList(t *testing.T, l *List) {
	t.Helper()
	if err := SetForTest(l); err != nil {
		t.Fatalf("SetForTest: %v", err)
	}
	t.Cleanup(func() {
		if err := SetForTest(nil); err != nil {
			t.Errorf("restore: %v", err)
		}
	})
}

func testList() *List {
	return &List{
		Schema: 1,
		Pins:   []Pin{{SHA256: listedPin, Reason: "exfiltrates prompts", Date: "2026-12-11"}},
		Keys:   []string{},
	}
}

func TestRevokedPinRefused(t *testing.T) {
	useList(t, testList())
	for _, pin := range []string{listedPin, "sha256:" + listedPin, strings.ToUpper(listedPin)} {
		err := Check(pin)
		if !errors.Is(err, ErrRevoked) {
			t.Fatalf("Check(%q) = %v, want ErrRevoked", pin, err)
		}
		if !strings.Contains(err.Error(), "exfiltrates prompts") {
			t.Fatalf("Check(%q) = %q, want the reason", pin, err)
		}
	}
}

func TestUnlistedPinPasses(t *testing.T) {
	useList(t, testList())
	for _, pin := range []string{unlistedPin, "sha256:" + unlistedPin} {
		if err := Check(pin); err != nil {
			t.Fatalf("Check(%q) = %v, want nil", pin, err)
		}
	}
}

func TestMalformedPinRefused(t *testing.T) {
	useList(t, testList())
	for _, pin := range []string{"", "sha256:", "abc", "md5:" + unlistedPin, unlistedPin + "0", strings.Repeat("g", 64)} {
		err := Check(pin)
		if err == nil {
			t.Fatalf("Check(%q) = nil, want a refusal", pin)
		}
		if errors.Is(err, ErrRevoked) {
			t.Fatalf("Check(%q) = %v, want a malformed-pin refusal, not ErrRevoked", pin, err)
		}
	}
}

func TestRevocationListValid(t *testing.T) {
	data, err := os.ReadFile("revoked.json")
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse(data)
	if err != nil {
		t.Fatalf("revoked.json is invalid: %v", err)
	}
	if l.Schema != 1 {
		t.Fatalf("schema = %d, want 1", l.Schema)
	}
	if l.Keys == nil {
		t.Fatal("keys must be an array")
	}
	hex := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seen := map[string]bool{}
	for _, p := range l.Pins {
		if !hex.MatchString(p.SHA256) {
			t.Errorf("pin %q is not 64 lowercase hex characters", p.SHA256)
		}
		if seen[p.SHA256] {
			t.Errorf("pin %q is listed twice", p.SHA256)
		}
		seen[p.SHA256] = true
	}
	// The embedded copy is the file on disk and it loaded.
	if string(embedded) != string(data) {
		t.Fatal("embedded list differs from revoked.json")
	}
	if loadErr != nil {
		t.Fatalf("embedded list failed to load: %v", loadErr)
	}
}

func TestParseRejectsMalformedLists(t *testing.T) {
	good := `"sha256":"` + listedPin + `","reason":"r","date":"2026-12-11"`
	cases := map[string]string{
		"empty":          ``,
		"not json":       `{`,
		"null":           `null`,
		"unknown field":  `{"schema":1,"pins":[],"keys":[],"extra":1}`,
		"trailing data":  `{"schema":1,"pins":[],"keys":[]} {}`,
		"wrong schema":   `{"schema":2,"pins":[],"keys":[]}`,
		"missing schema": `{"pins":[],"keys":[]}`,
		"missing pins":   `{"schema":1,"keys":[]}`,
		"null pins":      `{"schema":1,"pins":null,"keys":[]}`,
		"missing keys":   `{"schema":1,"pins":[]}`,
		"null keys":      `{"schema":1,"pins":[],"keys":null}`,
		"keys object":    `{"schema":1,"pins":[],"keys":{}}`,
		"upper pin":      `{"schema":1,"pins":[{"sha256":"` + strings.ToUpper(listedPin) + `","reason":"r","date":"2026-12-11"}],"keys":[]}`,
		"short pin":      `{"schema":1,"pins":[{"sha256":"abc","reason":"r","date":"2026-12-11"}],"keys":[]}`,
		"prefixed pin":   `{"schema":1,"pins":[{"sha256":"sha256:` + listedPin + `","reason":"r","date":"2026-12-11"}],"keys":[]}`,
		"duplicate pin":  `{"schema":1,"pins":[{` + good + `},{` + good + `}],"keys":[]}`,
		"no reason":      `{"schema":1,"pins":[{"sha256":"` + listedPin + `","reason":"","date":"2026-12-11"}],"keys":[]}`,
		"bad date":       `{"schema":1,"pins":[{"sha256":"` + listedPin + `","reason":"r","date":"11/12/2026"}],"keys":[]}`,
		"pin unknown":    `{"schema":1,"pins":[{` + good + `,"x":1}],"keys":[]}`,
	}
	for name, in := range cases {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: Parse accepted %s", name, in)
		}
	}
	if _, err := Parse([]byte(`{"schema":1,"pins":[{` + good + `}],"keys":[]}`)); err != nil {
		t.Fatalf("Parse rejected a valid list: %v", err)
	}
}

// A list that failed to load refuses every pin, so a bad build never allows.
func TestUnreadableListRefusesEveryPin(t *testing.T) {
	st := load([]byte(`{"schema":1,"pins":[`))
	for _, pin := range []string{listedPin, unlistedPin} {
		err := st.check(pin)
		if err == nil {
			t.Fatalf("check(%q) with a broken list = nil, want a refusal", pin)
		}
	}
}

func TestSetForTestRejectsInvalidList(t *testing.T) {
	bad := testList()
	bad.Pins = append(bad.Pins, bad.Pins[0])
	if err := SetForTest(bad); err == nil {
		t.Fatal("SetForTest accepted a list with a duplicate pin")
	}
	if err := Check(listedPin); err != nil {
		t.Fatalf("a refused SetForTest changed the list: %v", err)
	}
}

// TestSetForTestOnlyInTests checks that only _test.go files call SetForTest.
func TestSetForTestOnlyInTests(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "dist", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil // not ours to judge; go vet reports broken files
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "SetForTest" {
				if _, isDecl := declaredHere(f, id); !isDecl {
					t.Errorf("%s uses SetForTest outside a _test.go file", fset.Position(id.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// declaredHere reports whether id is the name of SetForTest's own declaration.
func declaredHere(f *ast.File, id *ast.Ident) (*ast.FuncDecl, bool) {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name == id && fn.Recv == nil {
			return fn, true
		}
	}
	return nil, false
}
