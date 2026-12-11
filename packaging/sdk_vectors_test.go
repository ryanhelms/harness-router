package packaging_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// The conformance vectors are shared by every SDK language. Each vector names
// a contract, a method, a direction (request or reply) and the $defs type
// that direction uses, and lists cases with a value and whether it is valid.
// A contract's methods are its $defs pairs <Method>Request and <Method>Reply.

const sdkVectorsFile = "../sdk/conformance/v0.1/vectors.json"

// sdkContracts lists the public contracts and their methods.
var sdkContracts = map[string][]string{
	"generate.v1":    {"admit", "describe", "run"},
	"imageworker.v1": {"describe", "ready", "render"},
	"operation.v1":   {"call", "describe"},
	"uipanel.v1":     {"describe"},
	"voter.v1":       {"confirm_rule", "describe", "score_work_types"},
}

type sdkVectorCase struct {
	name  string
	value any
	valid bool
}

type sdkVector struct {
	contract, method, direction, typ string
	cases                            []sdkVectorCase
}

func sdkTypeName(method, direction string) string {
	var b strings.Builder
	for _, part := range strings.Split(method, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String() + strings.ToUpper(direction[:1]) + direction[1:]
}

// sdkContractMethods derives a contract's methods from its $defs.
func sdkContractMethods(root map[string]any) []string {
	defs, _ := root["$defs"].(map[string]any)
	var methods []string
	for name := range defs {
		base, ok := strings.CutSuffix(name, "Request")
		if !ok || base == "" {
			continue
		}
		if _, ok := defs[base+"Reply"]; !ok {
			continue
		}
		var m strings.Builder
		for i, r := range base {
			if r >= 'A' && r <= 'Z' {
				if i > 0 {
					m.WriteByte('_')
				}
				r += 'a' - 'A'
			}
			m.WriteRune(r)
		}
		methods = append(methods, m.String())
	}
	slices.Sort(methods)
	return methods
}

func TestSDKContractSchemas(t *testing.T) {
	contractID := regexp.MustCompile(`^[a-z][a-z0-9]{0,31}[.]v[1-9][0-9]{0,2}$`)
	found := map[string]bool{}
	for _, d := range loadSDKSchemas(t) {
		name, ok := strings.CutPrefix(d.name, "contracts/")
		if !ok {
			continue
		}
		found[name] = true
		if !contractID.MatchString(name) {
			t.Errorf("%s: %q is not a contract ID", d.path, name)
		}
		want, ok := sdkContracts[name]
		if !ok {
			t.Errorf("%s: unknown contract; add it to sdkContracts", d.path)
			continue
		}
		if got := sdkContractMethods(d.root); !slices.Equal(got, want) {
			t.Errorf("%s: methods = %v, want %v", d.path, got, want)
		}
		defs, _ := d.root["$defs"].(map[string]any)
		for name := range defs {
			if base, ok := strings.CutSuffix(name, "Reply"); ok && defs[base+"Request"] == nil {
				t.Errorf("%s: $defs/%s has no %sRequest", d.path, name, base)
			}
		}
	}
	for name := range sdkContracts {
		if !found[name] {
			t.Errorf("missing %s/contracts/%s.schema.json", sdkSchemaDir, name)
		}
	}
}

func loadSDKVectors(t *testing.T) []sdkVector {
	t.Helper()
	root := readSDKJSON(t, sdkVectorsFile)
	if root["schema"] != "0.1" {
		t.Errorf("vectors: schema = %v, want 0.1", root["schema"])
	}
	contracts, ok := root["contracts"].(map[string]any)
	if !ok {
		t.Fatal("vectors: contracts must be an object keyed by contract ID")
	}
	var out []sdkVector
	for contract, cv := range contracts {
		list, ok := cv.([]any)
		if !ok {
			t.Errorf("vectors %s: must be a list of vectors", contract)
			continue
		}
		names := map[string]bool{}
		for i, raw := range list {
			ptr := fmt.Sprintf("vectors %s[%d]", contract, i)
			v, _ := raw.(map[string]any)
			for k := range v {
				if !slices.Contains([]string{"method", "direction", "type", "cases"}, k) {
					t.Errorf("%s: unknown key %q", ptr, k)
				}
			}
			vec := sdkVector{contract: contract}
			vec.method, _ = v["method"].(string)
			vec.direction, _ = v["direction"].(string)
			vec.typ, _ = v["type"].(string)
			if vec.method == "" || (vec.direction != "request" && vec.direction != "reply") {
				t.Errorf("%s: needs a method and a direction of request or reply", ptr)
				continue
			}
			if want := sdkTypeName(vec.method, vec.direction); vec.typ != want {
				t.Errorf("%s: type = %q, want %q", ptr, vec.typ, want)
			}
			cases, _ := v["cases"].([]any)
			if len(cases) == 0 {
				t.Errorf("%s: no cases", ptr)
			}
			for j, rc := range cases {
				cptr := fmt.Sprintf("%s.cases[%d]", ptr, j)
				c, _ := rc.(map[string]any)
				for k := range c {
					if !slices.Contains([]string{"name", "value", "valid"}, k) {
						t.Errorf("%s: unknown key %q", cptr, k)
					}
				}
				name, _ := c["name"].(string)
				valid, okValid := c["valid"].(bool)
				value, okValue := c["value"]
				if name == "" || !okValid || !okValue {
					t.Errorf("%s: each case needs name, value and valid", cptr)
					continue
				}
				if names[name] {
					t.Errorf("%s: duplicate case name %q in %s", cptr, name, contract)
				}
				names[name] = true
				vec.cases = append(vec.cases, sdkVectorCase{name: name, value: value, valid: valid})
			}
			out = append(out, vec)
		}
	}
	for name := range sdkContracts {
		if _, ok := contracts[name]; !ok {
			t.Errorf("vectors: no vectors for %s", name)
		}
	}
	return out
}

func TestSDKVectors(t *testing.T) {
	index := sdkSchemaIndex(t)
	vectors := loadSDKVectors(t)
	type key struct{ contract, method, direction string }
	byKey := map[key][]sdkVectorCase{}
	for _, v := range vectors {
		methods, ok := sdkContracts[v.contract]
		if !ok {
			t.Errorf("vectors: unknown contract %s", v.contract)
			continue
		}
		if !slices.Contains(methods, v.method) {
			t.Errorf("vectors %s: unknown method %s", v.contract, v.method)
			continue
		}
		base := sdkSchemaURN + "contracts/" + v.contract
		schema, err := sdkRefTarget(index, base, "#/$defs/"+v.typ)
		if err != nil {
			t.Errorf("vectors %s %s: %v", v.contract, v.typ, err)
			continue
		}
		for _, c := range v.cases {
			err := validateSDKValue(index, base, schema, c.value, "")
			if c.valid && err != nil {
				t.Errorf("vectors %s %s %q: want valid, got %v", v.contract, v.typ, c.name, err)
			}
			if !c.valid && err == nil {
				t.Errorf("vectors %s %s %q: want invalid, but it validates", v.contract, v.typ, c.name)
			}
		}
		k := key{v.contract, v.method, v.direction}
		byKey[k] = append(byKey[k], v.cases...)
	}

	// Every method has a valid request and reply, and for every required
	// field an invalid case that has all the other required fields.
	for contract, methods := range sdkContracts {
		base := sdkSchemaURN + "contracts/" + contract
		for _, method := range methods {
			for _, dir := range []string{"request", "reply"} {
				cases := byKey[key{contract, method, dir}]
				if !slices.ContainsFunc(cases, func(c sdkVectorCase) bool { return c.valid }) {
					t.Errorf("vectors %s %s %s: no valid case", contract, method, dir)
				}
				schema, err := sdkRefTarget(index, base, "#/$defs/"+sdkTypeName(method, dir))
				if err != nil {
					t.Errorf("%s: %v", contract, err)
					continue
				}
				node, _ := schema.(map[string]any)
				required, _ := node["required"].([]any)
				for _, r := range required {
					field, _ := r.(string)
					if !slices.ContainsFunc(cases, func(c sdkVectorCase) bool { return !c.valid && missesOnly(c.value, required, field) }) {
						t.Errorf("vectors %s %s %s: no invalid case that leaves out only %q", contract, method, dir, field)
					}
				}
			}
		}
	}

	// Every contract error code appears in a valid reply, so each language
	// proves it can carry it.
	for contract := range sdkContracts {
		root := index[sdkSchemaURN+"contracts/"+contract]
		defs, _ := root["$defs"].(map[string]any)
		for name, def := range defs {
			if !strings.HasSuffix(name, "ErrorCode") {
				continue
			}
			enum, _ := def.(map[string]any)["enum"].([]any)
			for _, code := range enum {
				carried := false
				for _, method := range sdkContracts[contract] {
					for _, c := range byKey[key{contract, method, "reply"}] {
						obj, _ := c.value.(map[string]any)
						e, _ := obj["error"].(map[string]any)
						carried = carried || c.valid && e["code"] == code
					}
				}
				if !carried {
					t.Errorf("vectors %s: no valid reply carries %s %v", contract, name, code)
				}
			}
		}
	}
}

func missesOnly(value any, required []any, field string) bool {
	obj, ok := value.(map[string]any)
	if !ok {
		return false
	}
	for _, r := range required {
		name, _ := r.(string)
		if _, has := obj[name]; has == (name == field) {
			return false
		}
	}
	return true
}

// validateSDKValue checks v against schema with the codegen keyword subset.
// base is the $id of the document schema sits in.
func validateSDKValue(index map[string]map[string]any, base string, schema, v any, ptr string) error {
	n, _ := schema.(map[string]any)
	if ref, ok := n["$ref"].(string); ok {
		target, err := sdkRefTarget(index, base, ref)
		if err != nil {
			return fmt.Errorf("%s: $ref %s: %v", ptr, ref, err)
		}
		if doc, _, _ := strings.Cut(ref, "#"); doc != "" {
			base = doc
		}
		return validateSDKValue(index, base, target, v, ptr)
	}
	switch n["type"] {
	case nil:
	case "string":
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("%s: want a string", ptr)
		}
		count := json.Number(strconv.Itoa(utf8.RuneCountInString(s)))
		if lim, ok := n["minLength"].(json.Number); ok && numLess(count, lim) {
			return fmt.Errorf("%s: shorter than %s", ptr, lim)
		}
		if lim, ok := n["maxLength"].(json.Number); ok && numLess(lim, count) {
			return fmt.Errorf("%s: longer than %s", ptr, lim)
		}
		if p, ok := n["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(s) {
			return fmt.Errorf("%s: does not match %s", ptr, p)
		}
	case "integer", "number":
		num, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("%s: want a %s", ptr, n["type"])
		}
		if _, err := strconv.ParseInt(string(num), 10, 64); n["type"] == "integer" && err != nil {
			return fmt.Errorf("%s: want an integer", ptr)
		}
		if lim, ok := n["minimum"].(json.Number); ok && numLess(num, lim) {
			return fmt.Errorf("%s: below %s", ptr, lim)
		}
		if lim, ok := n["maximum"].(json.Number); ok && numLess(lim, num) {
			return fmt.Errorf("%s: above %s", ptr, lim)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: want a boolean", ptr)
		}
	case "array":
		list, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: want an array", ptr)
		}
		if lim, ok := n["maxItems"].(json.Number); ok && numLess(lim, json.Number(strconv.Itoa(len(list)))) {
			return fmt.Errorf("%s: more than %s items", ptr, lim)
		}
		for i, item := range list {
			if err := validateSDKValue(index, base, n["items"], item, ptr+"/"+strconv.Itoa(i)); err != nil {
				return err
			}
		}
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: want an object", ptr)
		}
		props, closed := n["properties"].(map[string]any)
		for k, sub := range obj {
			ps, ok := props[k]
			if !ok {
				if closed {
					return fmt.Errorf("%s: unknown property %q", ptr, k)
				}
				continue
			}
			if err := validateSDKValue(index, base, ps, sub, ptr+"/"+k); err != nil {
				return err
			}
		}
		req, _ := n["required"].([]any)
		for _, r := range req {
			if _, ok := obj[r.(string)]; !ok {
				return fmt.Errorf("%s: missing %v", ptr, r)
			}
		}
	default:
		return fmt.Errorf("%s: unsupported type %v", ptr, n["type"])
	}
	if c, ok := n["const"]; ok && c != v {
		return fmt.Errorf("%s: want %v", ptr, c)
	}
	if e, ok := n["enum"].([]any); ok && !slices.Contains(e, v) {
		return fmt.Errorf("%s: %v is not one of %v", ptr, v, e)
	}
	return nil
}

func numLess(a, b json.Number) bool {
	x, _ := a.Float64()
	y, _ := b.Float64()
	return x < y
}

func TestSDKValidatorSelfCheck(t *testing.T) {
	index := sdkSchemaIndex(t)
	base := sdkSchemaURN + "common"
	manifest, err := sdkRefTarget(index, base, "#/$defs/Manifest")
	if err != nil {
		t.Fatal(err)
	}
	decode := func(s string) any {
		var v any
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := validateSDKValue(index, base, manifest, decode(`{"id":"a","version":"1.2.3","schema":"0.1"}`), ""); err != nil {
		t.Errorf("valid manifest: %v", err)
	}
	for _, bad := range []string{`{"id":"a","version":"1.2.3"}`, `{"id":"A","version":"1.2.3","schema":"0.1"}`, `{"id":"a","version":"1.2.3","schema":"0.2"}`, `{"id":"a","version":"1.2.3","schema":"0.1","x":1}`, `{"id":"a","version":"1.2.3","schema":"0.1","locality":"cloud"}`} {
		if validateSDKValue(index, base, manifest, decode(bad), "") == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
	if !missesOnly(decode(`{"a":1}`), []any{"a", "b"}, "b") || missesOnly(decode(`{}`), []any{"a", "b"}, "b") {
		t.Error("missesOnly self-check failed")
	}
	if got := sdkTypeName("set_profile", "reply"); got != "SetProfileReply" {
		t.Errorf("sdkTypeName = %s", got)
	}
}
