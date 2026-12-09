package packaging_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The SDK schema is the source of truth for every SDK language. These tests
// hold it to the keyword subset that sdk/tools/codegen supports, so Go, TS
// and Python validate the same documents the same way.

const (
	sdkSchemaDir     = "../sdk/schema/v0.1"
	sdkSchemaDialect = "https://json-schema.org/draft/2020-12/schema"
	sdkSchemaURN     = "urn:harness-router:schema:0.1:"
)

// sdkSchemaKeywords is the only keyword subset a schema may use. $schema and
// $id appear only at a document's root.
var sdkSchemaKeywords = []string{
	"$schema", "$id", "$defs", "$ref", "description",
	"type", "properties", "required", "additionalProperties", "items",
	"enum", "const", "minLength", "maxLength", "pattern",
	"minimum", "maximum", "maxItems",
}

var sdkSchemaTypes = []string{"string", "integer", "number", "boolean", "object", "array"}

// sdkSchemaDefs names the definitions other phases build on.
var sdkSchemaDefs = map[string][]string{
	"common": {"Manifest", "Tier", "Openness", "Label", "Grant", "Locality", "SlotSpec", "Error"},
	"data":   {"Request", "Decision", "Event", "Extensions"},
}

type sdkDoc struct {
	path string // relative to sdkSchemaDir, slash-separated
	name string // $id suffix, e.g. "common" or "contracts/generate.v1"
	root map[string]any
}

// loadSDKSchemas reads every *.schema.json under sdkSchemaDir, recursively.
func loadSDKSchemas(t *testing.T) []sdkDoc {
	t.Helper()
	var docs []sdkDoc
	err := filepath.WalkDir(sdkSchemaDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".schema.json") {
			return nil
		}
		rel, err := filepath.Rel(sdkSchemaDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		root := readSDKJSON(t, p)
		docs = append(docs, sdkDoc{path: rel, name: strings.TrimSuffix(rel, ".schema.json"), root: root})
		return nil
	})
	if err != nil {
		t.Fatalf("read %s: %v", sdkSchemaDir, err)
	}
	for name := range sdkSchemaDefs {
		if !slices.ContainsFunc(docs, func(d sdkDoc) bool { return d.name == name }) {
			t.Fatalf("missing %s/%s.schema.json", sdkSchemaDir, name)
		}
	}
	return docs
}

func readSDKJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if dec.More() {
		t.Fatalf("%s: trailing data after the JSON document", path)
	}
	return root
}

func TestSDKSchemaFiles(t *testing.T) {
	docs := loadSDKSchemas(t)
	ids := map[string]string{}
	for _, d := range docs {
		if got := d.root["$schema"]; got != sdkSchemaDialect {
			t.Errorf("%s: $schema = %v, want %s", d.path, got, sdkSchemaDialect)
		}
		id, _ := d.root["$id"].(string)
		if want := sdkSchemaURN + d.name; id != want {
			t.Errorf("%s: $id = %q, want %q", d.path, id, want)
		}
		if prev, dup := ids[id]; dup {
			t.Errorf("%s: $id %q already used by %s", d.path, id, prev)
		}
		ids[id] = d.path
		defs, _ := d.root["$defs"].(map[string]any)
		if len(defs) == 0 {
			t.Errorf("%s: no $defs", d.path)
		}
		for _, name := range sdkSchemaDefs[d.name] {
			if _, ok := defs[name]; !ok {
				t.Errorf("%s: missing $defs/%s", d.path, name)
			}
		}
	}
}

// TestSDKSchemaKeywords holds every schema to the codegen subset and to
// patterns that RE2, ECMA-262 and Python re read the same way.
func TestSDKSchemaKeywords(t *testing.T) {
	for _, d := range loadSDKSchemas(t) {
		defs, _ := d.root["$defs"].(map[string]any)
		for name, def := range defs {
			checkSDKSchemaNode(t, d.path+"#/$defs/"+name, def)
		}
		for k := range d.root {
			if k != "$schema" && k != "$id" && k != "$defs" && k != "description" {
				t.Errorf("%s: keyword %q not allowed at the root", d.path, k)
			}
		}
	}
}

func checkSDKSchemaNode(t *testing.T, ptr string, v any) {
	t.Helper()
	n, ok := v.(map[string]any)
	if !ok {
		t.Errorf("%s: schema is not an object", ptr)
		return
	}
	for k := range n {
		if !slices.Contains(sdkSchemaKeywords, k) || k == "$schema" || k == "$id" || k == "$defs" {
			t.Errorf("%s: keyword %q is outside the codegen subset", ptr, k)
		}
	}
	if _, ok := n["$ref"]; ok {
		for k := range n {
			if k != "$ref" && k != "description" {
				t.Errorf("%s: $ref may sit only beside description, found %q", ptr, k)
			}
		}
		return
	}
	typ, hasType := n["type"]
	if hasType {
		s, ok := typ.(string)
		if !ok || !slices.Contains(sdkSchemaTypes, s) {
			t.Errorf("%s: type %v must be one of %v", ptr, typ, sdkSchemaTypes)
		}
	}
	if ap, ok := n["additionalProperties"]; ok && ap != false {
		t.Errorf("%s: additionalProperties may only be false", ptr)
	}
	if props, ok := n["properties"]; ok {
		// An object with properties is closed. An object without them is an
		// open map from string to any JSON value (codegen: map[string]json.RawMessage).
		if n["type"] != "object" || n["additionalProperties"] != false {
			t.Errorf("%s: an object with properties needs type object and additionalProperties false", ptr)
		}
		pm, _ := props.(map[string]any)
		for name, sub := range pm {
			checkSDKSchemaNode(t, ptr+"/properties/"+name, sub)
		}
		req, _ := n["required"].([]any)
		for _, r := range req {
			if s, _ := r.(string); pm[s] == nil {
				t.Errorf("%s: required %v is not a property", ptr, r)
			}
		}
	} else if _, ok := n["additionalProperties"]; ok {
		t.Errorf("%s: additionalProperties without properties", ptr)
	} else if _, ok := n["required"]; ok {
		t.Errorf("%s: required without properties", ptr)
	}
	if items, ok := n["items"]; ok {
		if n["type"] != "array" {
			t.Errorf("%s: items without type array", ptr)
		}
		checkSDKSchemaNode(t, ptr+"/items", items)
	}
	if n["type"] == "array" {
		if _, ok := n["items"]; !ok {
			t.Errorf("%s: array without items", ptr)
		}
		if _, ok := n["maxItems"]; !ok {
			t.Errorf("%s: array without maxItems", ptr)
		}
	}
	if p, ok := n["pattern"]; ok {
		s, _ := p.(string)
		if err := checkPortablePattern(s); err != nil {
			t.Errorf("%s: pattern %q: %v", ptr, s, err)
		}
	}
	if e, ok := n["enum"]; ok {
		list, _ := e.([]any)
		if len(list) == 0 || n["type"] != "string" {
			t.Errorf("%s: enum must be a non-empty list of strings", ptr)
		}
		for _, x := range list {
			if _, ok := x.(string); !ok {
				t.Errorf("%s: enum value %v is not a string", ptr, x)
			}
		}
	}
}

var (
	patternBound = regexp.MustCompile(`\{([0-9]+)(,([0-9]*))?\}`)
)

// checkPortablePattern accepts anchors, ASCII character classes and bounded
// quantifiers only. Groups, alternation, '.', '*', '+', '?' and shorthand
// classes read differently across RE2, ECMA-262 and Python re, or invite
// unbounded input.
func checkPortablePattern(p string) error {
	if !strings.HasPrefix(p, "^") || !strings.HasSuffix(p, "$") {
		return fmt.Errorf("must be anchored with ^ and $")
	}
	if _, err := regexp.Compile(p); err != nil {
		return err
	}
	for i, inClass := 0, false; i < len(p); i++ {
		c := p[i]
		switch {
		case c > 0x7e || c < 0x20:
			return fmt.Errorf("non-ASCII or control byte")
		case c == '\\':
			// Only an escaped punctuation literal; no shorthand classes,
			// backreferences or code-point escapes. \- is allowed only in a
			// class: ECMA-262 refuses it elsewhere in unicode mode.
			if i+1 >= len(p) || !strings.ContainsRune(`.[]{}()^$\/*+?|`, rune(p[i+1])) && !(inClass && p[i+1] == '-') {
				return fmt.Errorf("escape is not a punctuation literal")
			}
			i++
		case c == '[':
			if inClass {
				return fmt.Errorf("nested [")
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

func TestSDKSchemaPortablePatternCheck(t *testing.T) {
	for _, ok := range []string{`^[a-z][a-z0-9-]{0,62}$`, `^[a-z0-9._-]{1,128}$`, `^[0-9]{1,5}\.[0-9]{1,5}$`, `^[a\-z]{1,2}$`} {
		if err := checkPortablePattern(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{`[a-z]`, `^a(b)$`, `^a|b$`, `^.{1,3}$`, `^a*$`, `^\d{1,3}$`, `^a{1,}$`, `^a{1,2000}$`, `^a$b$`, `^(?=a)$`, `^[\w]{1,3}$`, `^a\1$`, `^a\-b$`} {
		if checkPortablePattern(bad) == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

// sdkRefTarget resolves ref, found in the document with $id base, through the
// $id index. Every target must be a definition under $defs.
func sdkRefTarget(index map[string]map[string]any, base, ref string) (any, error) {
	doc, frag, ok := strings.Cut(ref, "#")
	if !ok || !strings.HasPrefix(frag, "/$defs/") {
		return nil, fmt.Errorf("must point at #/$defs/<name>")
	}
	if doc == "" {
		doc = base
	} else if !strings.HasPrefix(doc, sdkSchemaURN) {
		return nil, fmt.Errorf("cross-file refs must use an absolute %s<name> URN", sdkSchemaURN)
	}
	root, ok := index[doc]
	if !ok {
		return nil, fmt.Errorf("no schema with $id %s", doc)
	}
	var node any = root
	for _, part := range strings.Split(strings.TrimPrefix(frag, "/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := node.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is not an object", part)
		}
		if node, ok = m[part]; !ok {
			return nil, fmt.Errorf("no %s", part)
		}
	}
	return node, nil
}

// walkSDKRefs calls f for every $ref value in v.
func walkSDKRefs(v any, ptr string, f func(ptr, ref string)) {
	switch n := v.(type) {
	case map[string]any:
		for k, sub := range n {
			if s, ok := sub.(string); ok && k == "$ref" {
				f(ptr, s)
				continue
			}
			walkSDKRefs(sub, ptr+"/"+k, f)
		}
	case []any:
		for i, sub := range n {
			walkSDKRefs(sub, ptr+"/"+strconv.Itoa(i), f)
		}
	}
}

func sdkSchemaIndex(t *testing.T) map[string]map[string]any {
	t.Helper()
	index := map[string]map[string]any{}
	for _, d := range loadSDKSchemas(t) {
		id, _ := d.root["$id"].(string)
		index[id] = d.root
	}
	return index
}

func TestSDKSchemaRefs(t *testing.T) {
	index := sdkSchemaIndex(t)
	seen := 0
	for _, d := range loadSDKSchemas(t) {
		base, _ := d.root["$id"].(string)
		walkSDKRefs(d.root, d.path+"#", func(ptr, ref string) {
			seen++
			if _, err := sdkRefTarget(index, base, ref); err != nil {
				t.Errorf("%s: $ref %q: %v", ptr, ref, err)
			}
		})
	}
	rpc := readSDKJSON(t, filepath.Join(sdkSchemaDir, "openrpc.json"))
	walkSDKRefs(rpc, "openrpc.json#", func(ptr, ref string) {
		seen++
		if doc, _, _ := strings.Cut(ref, "#"); doc == "" {
			t.Errorf("%s: $ref %q: openrpc.json must use absolute schema URNs", ptr, ref)
			return
		}
		if _, err := sdkRefTarget(index, "", ref); err != nil {
			t.Errorf("%s: $ref %q: %v", ptr, ref, err)
		}
	})
	if seen == 0 {
		t.Fatal("no $ref found; the schemas should share definitions")
	}
}

func TestSDKSchemaOpenRPC(t *testing.T) {
	index := sdkSchemaIndex(t)
	rpc := readSDKJSON(t, filepath.Join(sdkSchemaDir, "openrpc.json"))
	if v, _ := rpc["openrpc"].(string); !strings.HasPrefix(v, "1.") {
		t.Errorf("openrpc = %q, want 1.x", v)
	}
	info, _ := rpc["info"].(map[string]any)
	if info["title"] == nil || info["version"] != "0.1.0" {
		t.Errorf("info = %v, want a title and version 0.1.0", info)
	}
	want := []string{"initialize", "register", "slot.call", "host.state.get", "host.state.put", "host.state.delete", "host.record"}
	var got []string
	methods, _ := rpc["methods"].([]any)
	for i, m := range methods {
		method, _ := m.(map[string]any)
		name, _ := method["name"].(string)
		got = append(got, name)
		if method["paramStructure"] != "by-name" {
			t.Errorf("%s: paramStructure must be by-name", name)
		}
		checkRef := func(where string, cd any) {
			d, _ := cd.(map[string]any)
			pname, _ := d["name"].(string)
			if pname == "" {
				t.Errorf("%s %s: content descriptor without a name", name, where)
			}
			schema, _ := d["schema"].(map[string]any)
			ref, _ := schema["$ref"].(string)
			if len(schema) != 1 || ref == "" {
				t.Errorf("%s %s %s: schema must be exactly one $ref", name, where, pname)
				return
			}
			if _, err := sdkRefTarget(index, "", ref); err != nil {
				t.Errorf("%s %s %s: $ref %q: %v", name, where, pname, ref, err)
			}
		}
		params, ok := method["params"].([]any)
		if !ok {
			t.Errorf("methods[%d] %s: params must be a list", i, name)
		}
		names := map[string]bool{}
		for _, p := range params {
			pd, _ := p.(map[string]any)
			pname, _ := pd["name"].(string)
			if names[pname] {
				t.Errorf("%s: duplicate param %s", name, pname)
			}
			names[pname] = true
			checkRef("param", p)
		}
		if method["result"] == nil {
			t.Errorf("%s: no result", name)
			continue
		}
		checkRef("result", method["result"])
	}
	if !slices.Equal(got, want) {
		t.Errorf("methods = %v, want %v", got, want)
	}
}

// TestSDKSchemaDataPrivacy checks that the data types a plugin receives hold
// no request body, credential or path outside the workspace. cwd, the turn's
// own workspace directory, is allowed: it travels under the workspace-path
// label.
func TestSDKSchemaDataPrivacy(t *testing.T) {
	denied := regexp.MustCompile(`^(raw|body|bodies|messages|tools|headers|header|authorization|auth|token|tokens|secret|secrets|password|credential|credentials|cookie|cookies|key|keys|key_env|api_key|sensitive_text|repo|repo_root|home|home_dir|dir|path|paths|file|files)$|(^|_)(key|token|secret|password|credential|cookie)s?($|_)`)
	var data sdkDoc
	for _, d := range loadSDKSchemas(t) {
		if d.name == "data" {
			data = d
		}
	}
	count := 0
	var walk func(ptr string, v any)
	walk = func(ptr string, v any) {
		switch n := v.(type) {
		case map[string]any:
			if props, ok := n["properties"].(map[string]any); ok {
				for name, sub := range props {
					count++
					if denied.MatchString(name) {
						t.Errorf("%s/properties/%s: data types must not carry request bodies, credentials or paths outside the workspace", ptr, name)
					}
					walk(ptr+"/properties/"+name, sub)
				}
			}
			for _, k := range []string{"$defs", "items"} {
				if sub, ok := n[k]; ok {
					walk(ptr+"/"+k, sub)
				}
			}
			if ptr == "data#/$defs" {
				for name, sub := range n {
					walk(ptr+"/"+name, sub)
				}
			}
		}
	}
	walk("data#", data.root)
	if count == 0 {
		t.Fatal("data.schema.json declares no properties")
	}
	if !denied.MatchString("api_key") || !denied.MatchString("raw") || denied.MatchString("cwd") || denied.MatchString("work_type") {
		t.Fatal("denylist self-check failed")
	}
}
