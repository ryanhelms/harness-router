package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	schemaDialect = "https://json-schema.org/draft/2020-12/schema"
	schemaURN     = "urn:harness-router:schema:"
)

// keywords is the JSON Schema subset codegen supports. $schema and $id are
// allowed only at a document's root, where $defs is required.
var keywords = []string{
	"$ref", "description",
	"type", "properties", "required", "additionalProperties", "items",
	"enum", "const", "minLength", "maxLength", "pattern",
	"minimum", "maximum", "maxItems",
}

var schemaTypes = []string{"string", "integer", "number", "boolean", "object", "array"}

// value is a parsed JSON value that keeps object members in document order,
// so the generated code follows the schema's order.
type value struct {
	kind    byte // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	members []member
	elems   []*value
	str     string
	num     json.Number
	b       bool
}

type member struct {
	key string
	val *value
}

func (v *value) get(key string) *value {
	if v == nil || v.kind != 'o' {
		return nil
	}
	for _, m := range v.members {
		if m.key == key {
			return m.val
		}
	}
	return nil
}

func (v *value) has(key string) bool { return v.get(key) != nil }

func (v *value) strOf(key string) string {
	if x := v.get(key); x != nil && x.kind == 's' {
		return x.str
	}
	return ""
}

func parseJSON(data []byte) (*value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON document")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (*value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			v := &value{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key := kt.(string)
				if v.get(key) != nil {
					return nil, fmt.Errorf("duplicate key %q", key)
				}
				sub, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.members = append(v.members, member{key, sub})
			}
			_, err := dec.Token()
			return v, err
		case '[':
			v := &value{kind: 'a'}
			for dec.More() {
				sub, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.elems = append(v.elems, sub)
			}
			_, err := dec.Token()
			return v, err
		}
	case string:
		return &value{kind: 's', str: t}, nil
	case json.Number:
		return &value{kind: 'n', num: t}, nil
	case bool:
		return &value{kind: 'b', b: t}, nil
	case nil:
		return &value{kind: 'z'}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// doc is one schema file.
type doc struct {
	file string // path as found on disk, for errors
	name string // $id suffix, such as common or contracts/generate.v1
	id   string // full $id
	root *value
	defs []member
}

// schemaSet is every schema file of one schema version.
type schemaSet struct {
	version string // such as 0.1
	docs    []*doc
	byID    map[string]*doc
}

// schemaError names the file and JSON pointer a problem is at.
type schemaError struct {
	file, ptr, msg string
}

func (e *schemaError) Error() string { return e.file + "#" + e.ptr + ": " + e.msg }

// loadSchemas reads every *.schema.json under dir/v<major>.<minor>. Other
// files, such as openrpc.json, are copied as assets but generate no code.
func loadSchemas(dir string) (*schemaSet, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	versionDir := regexp.MustCompile(`^v([0-9]+[.][0-9]+)$`)
	var versions []string
	for _, e := range entries {
		if m := versionDir.FindStringSubmatch(e.Name()); e.IsDir() && m != nil {
			versions = append(versions, m[1])
		}
	}
	if len(versions) != 1 {
		return nil, fmt.Errorf("%s: want exactly one v<major>.<minor> directory, found %d", dir, len(versions))
	}
	set := &schemaSet{version: versions[0], byID: map[string]*doc{}}
	vdir := filepath.Join(dir, "v"+set.version)
	err = filepath.WalkDir(vdir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".schema.json") {
			return err
		}
		rel, err := filepath.Rel(vdir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		root, err := parseJSON(data)
		if err != nil {
			return &schemaError{p, "", err.Error()}
		}
		d0 := &doc{file: p, name: strings.TrimSuffix(filepath.ToSlash(rel), ".schema.json"), root: root}
		set.docs = append(set.docs, d0)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(set.docs) == 0 {
		return nil, fmt.Errorf("%s: no *.schema.json files", vdir)
	}
	slices.SortFunc(set.docs, func(a, b *doc) int { return strings.Compare(a.name, b.name) })
	var errs []error
	for _, d := range set.docs {
		if err := set.checkRoot(d); err != nil {
			errs = append(errs, err)
			continue
		}
		set.byID[d.id] = d
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	for _, d := range set.docs {
		for _, m := range d.defs {
			errs = append(errs, set.checkNode(d, "/$defs/"+escapePtr(m.key), m.val)...)
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return set, nil
}

func escapePtr(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func (s *schemaSet) urn(name string) string { return schemaURN + s.version + ":" + name }

func (s *schemaSet) checkRoot(d *doc) error {
	bad := func(ptr, f string, a ...any) error { return &schemaError{d.file, ptr, fmt.Sprintf(f, a...)} }
	if d.root.kind != 'o' {
		return bad("", "schema is not an object")
	}
	for _, m := range d.root.members {
		switch m.key {
		case "$schema", "$id", "$defs", "description":
		default:
			return bad("/"+escapePtr(m.key), "keyword %q is not allowed at the root", m.key)
		}
	}
	if got := d.root.strOf("$schema"); got != schemaDialect {
		return bad("/$schema", "must be %s", schemaDialect)
	}
	d.id = d.root.strOf("$id")
	if want := s.urn(d.name); d.id != want {
		return bad("/$id", "is %q, want %q", d.id, want)
	}
	defs := d.root.get("$defs")
	if defs == nil || defs.kind != 'o' || len(defs.members) == 0 {
		return bad("/$defs", "must be a non-empty object")
	}
	for _, m := range defs.members {
		if !goIdent.MatchString(m.key) {
			return bad("/$defs/"+escapePtr(m.key), "definition name must be an exported Go identifier")
		}
	}
	d.defs = defs.members
	return nil
}

var goIdent = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

// resolve returns the document and definition a $ref in d points at.
func (s *schemaSet) resolve(d *doc, ref string) (*doc, string, error) {
	target, frag, ok := strings.Cut(ref, "#")
	name, isDef := strings.CutPrefix(frag, "/$defs/")
	if !ok || !isDef || strings.Contains(name, "/") {
		return nil, "", errors.New("must point at #/$defs/<name>")
	}
	td := d
	if target != "" {
		if !strings.HasPrefix(target, schemaURN) {
			return nil, "", fmt.Errorf("cross-file refs must use an absolute %s<version>:<name> URN", schemaURN)
		}
		if td = s.byID[target]; td == nil {
			return nil, "", fmt.Errorf("no schema with $id %s", target)
		}
	}
	if td.root.get("$defs").get(name) == nil {
		return nil, "", fmt.Errorf("no definition %s in %s", name, td.name)
	}
	return td, name, nil
}

// checkNode returns every way the schema at ptr leaves the supported subset.
func (s *schemaSet) checkNode(d *doc, ptr string, n *value) []error {
	var errs []error
	bad := func(p, f string, a ...any) { errs = append(errs, &schemaError{d.file, p, fmt.Sprintf(f, a...)}) }
	if n.kind != 'o' {
		bad(ptr, "schema is not an object")
		return errs
	}
	for _, m := range n.members {
		if !slices.Contains(keywords, m.key) {
			bad(ptr+"/"+escapePtr(m.key), "keyword %q is outside the codegen subset", m.key)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	if desc := n.get("description"); desc != nil && desc.kind != 's' {
		bad(ptr+"/description", "must be a string")
	}
	if ref := n.get("$ref"); ref != nil {
		for _, m := range n.members {
			if m.key != "$ref" && m.key != "description" {
				bad(ptr, "$ref may sit only beside description, found %q", m.key)
			}
		}
		if ref.kind != 's' {
			bad(ptr+"/$ref", "must be a string")
		} else if _, _, err := s.resolve(d, ref.str); err != nil {
			bad(ptr+"/$ref", "%q: %v", ref.str, err)
		}
		return errs
	}
	typ := n.strOf("type")
	if t := n.get("type"); t != nil && (t.kind != 's' || !slices.Contains(schemaTypes, typ)) {
		bad(ptr+"/type", "must be one of %s", strings.Join(schemaTypes, ", "))
		return errs
	}
	// Each keyword applies to one type only.
	allowed := map[string][]string{
		"properties": {"object"}, "required": {"object"}, "additionalProperties": {"object"},
		"items": {"array"}, "maxItems": {"array"},
		"enum": {"string"}, "minLength": {"string"}, "maxLength": {"string"}, "pattern": {"string"},
		"minimum": {"integer", "number"}, "maximum": {"integer", "number"},
		"const": {"string", "integer", "number", "boolean"},
	}
	for _, m := range n.members {
		if types, ok := allowed[m.key]; ok && !slices.Contains(types, typ) {
			if typ == "" {
				bad(ptr+"/"+m.key, "%s needs a type", m.key)
			} else {
				bad(ptr+"/"+m.key, "%s does not apply to type %s", m.key, typ)
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	nonNegInt := func(key string) {
		if v := n.get(key); v != nil {
			if i, err := strconv.ParseInt(string(v.num), 10, 64); v.kind != 'n' || err != nil || i < 0 {
				bad(ptr+"/"+key, "must be a non-negative integer")
			}
		}
	}
	switch typ {
	case "object":
		props := n.get("properties")
		ap := n.get("additionalProperties")
		if ap != nil && (ap.kind != 'b' || ap.b) {
			bad(ptr+"/additionalProperties", "may only be false")
		}
		if props == nil {
			if ap != nil {
				bad(ptr+"/additionalProperties", "additionalProperties without properties")
			}
			if n.has("required") {
				bad(ptr+"/required", "required without properties")
			}
			break
		}
		if props.kind != 'o' {
			bad(ptr+"/properties", "must be an object")
			break
		}
		if ap == nil {
			bad(ptr, "an object with properties needs additionalProperties false")
		}
		for _, m := range props.members {
			if !propName.MatchString(m.key) {
				bad(ptr+"/properties/"+escapePtr(m.key), "property name must match %s", propName)
				continue
			}
			errs = append(errs, s.checkNode(d, ptr+"/properties/"+escapePtr(m.key), m.val)...)
		}
		if req := n.get("required"); req != nil {
			seen := map[string]bool{}
			if req.kind != 'a' {
				bad(ptr+"/required", "must be a list")
			}
			for i, r := range req.elems {
				if r.kind != 's' || props.get(r.str) == nil || seen[r.str] {
					bad(ptr+"/required/"+strconv.Itoa(i), "must name a property once")
				}
				seen[r.str] = true
			}
		}
	case "array":
		items := n.get("items")
		if items == nil {
			bad(ptr, "an array needs items")
		}
		if !n.has("maxItems") {
			bad(ptr, "an array needs maxItems")
		}
		nonNegInt("maxItems")
		if items != nil {
			if items.kind == 'o' && items.strOf("type") == "array" && !items.has("$ref") {
				bad(ptr+"/items", "an array of inline arrays is not supported; use a definition")
			}
			errs = append(errs, s.checkNode(d, ptr+"/items", items)...)
		}
	case "string":
		nonNegInt("minLength")
		nonNegInt("maxLength")
		if p := n.get("pattern"); p != nil {
			if p.kind != 's' {
				bad(ptr+"/pattern", "must be a string")
			} else if err := checkPortablePattern(p.str); err != nil {
				bad(ptr+"/pattern", "%v", err)
			}
		}
		if e := n.get("enum"); e != nil {
			seen := map[string]bool{}
			if e.kind != 'a' || len(e.elems) == 0 {
				bad(ptr+"/enum", "must be a non-empty list of strings")
			}
			for i, x := range e.elems {
				if x.kind != 's' || seen[x.str] || enumWords(x.str) == "" {
					bad(ptr+"/enum/"+strconv.Itoa(i), "must be a unique string of letters, digits, '-', '_' or '.'")
				}
				seen[x.str] = true
			}
		}
	case "integer", "number":
		for _, key := range []string{"minimum", "maximum"} {
			v := n.get(key)
			if v == nil {
				continue
			}
			f, err := strconv.ParseFloat(string(v.num), 64)
			if v.kind != 'n' || err != nil || math.IsInf(f, 0) {
				bad(ptr+"/"+key, "must be a number")
			} else if _, err := strconv.ParseInt(string(v.num), 10, 64); typ == "integer" && err != nil {
				bad(ptr+"/"+key, "must be an integer for type integer")
			}
		}
	case "":
		for _, m := range n.members {
			if m.key != "description" {
				bad(ptr+"/"+m.key, "%s needs a type", m.key)
			}
		}
	}
	if c := n.get("const"); c != nil {
		okConst := map[string]byte{"string": 's', "integer": 'n', "number": 'n', "boolean": 'b'}[typ] == c.kind
		if okConst && typ == "integer" {
			_, err := strconv.ParseInt(string(c.num), 10, 64)
			okConst = err == nil
		}
		if !okConst {
			bad(ptr+"/const", "must be a %s", typ)
		}
	}
	return errs
}

var propName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var patternBound = regexp.MustCompile(`\{([0-9]+)(,([0-9]*))?\}`)

// checkPortablePattern accepts anchors, ASCII character classes and bounded
// quantifiers only, so RE2, ECMA-262 and Python re read a pattern the same
// way. Groups, alternation, '.', '*', '+', '?', lookaround, backreferences
// and shorthand or Unicode classes are refused. It matches the check in
// packaging/sdk_schema_test.go.
func checkPortablePattern(p string) error {
	if !strings.HasPrefix(p, "^") || !strings.HasSuffix(p, "$") {
		return errors.New("must be anchored with ^ and $")
	}
	for i, inClass := 0, false; i < len(p); i++ {
		c := p[i]
		switch {
		case c > 0x7e || c < 0x20:
			return errors.New("non-ASCII or control byte")
		case c == '\\':
			// Only an escaped punctuation literal: no shorthand classes,
			// backreferences or code-point escapes. \- only inside a class.
			if i+1 >= len(p) || !strings.ContainsRune(`.[]{}()^$\/*+?|`, rune(p[i+1])) && !(inClass && p[i+1] == '-') {
				return errors.New("escape is not a punctuation literal")
			}
			i++
		case c == '[':
			if inClass {
				return errors.New("nested [")
			}
			inClass = true
		case c == ']':
			inClass = false
		case inClass:
		case strings.IndexByte("().*+?|", c) >= 0:
			return fmt.Errorf("uses %q outside a class", c)
		case (c == '^' && i != 0) || (c == '$' && i != len(p)-1):
			return fmt.Errorf("anchor %q inside the pattern", c)
		}
	}
	if _, err := regexp.Compile(p); err != nil {
		return err
	}
	for _, m := range patternBound.FindAllStringSubmatch(p, -1) {
		hi := m[1]
		if m[3] != "" {
			hi = m[3]
		} else if m[2] != "" {
			return fmt.Errorf("unbounded quantifier %s", m[0])
		}
		if n, _ := strconv.Atoi(hi); n > 1000 {
			return fmt.Errorf("quantifier %s exceeds 1000", m[0])
		}
	}
	return nil
}
