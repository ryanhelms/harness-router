package main

import (
	"fmt"
	"go/format"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// goPackage is where one schema file's types go.
type goPackage struct {
	dir        string // relative to the output directory, slash-separated
	name       string
	file       string
	importPath string
}

var contractDoc = regexp.MustCompile(`^contracts/([a-z][a-z0-9]*)[.](v[1-9][0-9]*)$`)

// packageFor maps a schema file to its Go package. common goes to package
// wire, not package sdk, so the hand-written sdk package can use the plain
// names (SlotSpec[T], Extend, ThirdParty) and convert to and from wire.
func packageFor(name, module string) (goPackage, error) {
	var p goPackage
	switch {
	case name == "common":
		p = goPackage{dir: "wire", name: "wire", file: "zz_common.gen.go"}
	case name == "data":
		p = goPackage{dir: "data/datav1", name: "datav1", file: "zz_data.gen.go"}
	case contractDoc.MatchString(name):
		m := contractDoc.FindStringSubmatch(name)
		p = goPackage{dir: "contract/" + m[1] + m[2], name: m[1] + m[2], file: "zz_" + m[1] + ".gen.go"}
	default:
		return p, fmt.Errorf("no Go package for schema %s; want common, data or contracts/<name>.v<major>", name)
	}
	p.importPath = module + "/" + p.dir
	return p, nil
}

// generateGo returns the generated Go files keyed by slash-separated path
// relative to the output directory.
func generateGo(set *schemaSet, module string) (map[string][]byte, error) {
	pkgs := map[string]goPackage{}
	for _, d := range set.docs {
		p, err := packageFor(d.name, module)
		if err != nil {
			return nil, &schemaError{d.file, "", err.Error()}
		}
		pkgs[d.name] = p
	}
	files := map[string][]byte{}
	for _, d := range set.docs {
		f := &goFile{set: set, pkgs: pkgs, doc: d, pkg: pkgs[d.name], imports: map[string]bool{}, declared: map[string]string{}, patterns: map[string]string{}}
		src, err := f.generate()
		if err != nil {
			return nil, err
		}
		files[path.Join(f.pkg.dir, f.pkg.file)] = src
	}
	return files, nil
}

// goFile generates one package's file.
type goFile struct {
	set      *schemaSet
	pkgs     map[string]goPackage
	doc      *doc
	pkg      goPackage
	imports  map[string]bool
	declared map[string]string // Go name → JSON pointer that declared it
	patterns map[string]string // pattern → variable name
	patOrder []string
	pending  []pendingType // inline types to declare after their parent
	body     strings.Builder
}

type pendingType struct {
	name, ptr string
	node      *value
}

// goType describes the Go type of a schema node.
type goType struct {
	expr     string // Go type expression, qualified when it lives in another package
	nilable  bool   // slice, map or json.RawMessage: nil means absent
	validate bool   // has a Validate method
	nullable bool   // JSON null is a valid value (a schema with no type)
	named    bool   // a declared type, which checks itself
	node     *value // the schema, for checks on unnamed types
	ptr      string
}

func (f *goFile) fail(ptr, format string, a ...any) error {
	return &schemaError{f.doc.file, ptr, fmt.Sprintf(format, a...)}
}

func (f *goFile) declare(name, ptr string) error {
	if prev, ok := f.declared[name]; ok {
		return f.fail(ptr, "Go name %s is already declared by %s", name, prev)
	}
	f.declared[name] = ptr
	return nil
}

func (f *goFile) generate() ([]byte, error) {
	for _, m := range f.doc.defs {
		if err := f.declare(m.key, "/$defs/"+m.key); err != nil {
			return nil, err
		}
	}
	for _, m := range f.doc.defs {
		if err := f.emitNamed(m.key, m.val, "/$defs/"+m.key); err != nil {
			return nil, err
		}
	}
	var out strings.Builder
	out.WriteString(generatedHeader + "\n\n")
	fmt.Fprintf(&out, "// Package %s holds the types of the schema %s.\n", f.pkg.name, f.doc.id)
	if desc := f.doc.root.strOf("description"); desc != "" {
		out.WriteString("//\n")
		writeComment(&out, "", desc)
	}
	fmt.Fprintf(&out, "package %s\n\n", f.pkg.name)
	for _, imp := range []string{"bytes", "encoding/json", "errors", "fmt", "sort"} {
		f.imports[imp] = true
	}
	imps := make([]string, 0, len(f.imports))
	for imp := range f.imports {
		imps = append(imps, imp)
	}
	slices.Sort(imps)
	out.WriteString("import (\n")
	for _, imp := range imps {
		if !strings.Contains(imp, ".") {
			fmt.Fprintf(&out, "\t%q\n", imp)
		}
	}
	out.WriteString("\n")
	for _, imp := range imps {
		if strings.Contains(imp, ".") {
			fmt.Fprintf(&out, "\t%q\n", imp)
		}
	}
	out.WriteString(")\n\n")
	if len(f.patOrder) > 0 {
		out.WriteString("var (\n")
		for _, p := range f.patOrder {
			fmt.Fprintf(&out, "\t%s = regexp.MustCompile(%s)\n", f.patterns[p], strconv.Quote(p))
		}
		out.WriteString(")\n\n")
	}
	out.WriteString(f.body.String())
	out.WriteString(helpers)
	src, err := format.Source([]byte(out.String()))
	if err != nil {
		return nil, fmt.Errorf("codegen bug: generated %s does not parse: %v\n%s", f.pkg.file, err, out.String())
	}
	return src, nil
}

// resolveRef returns the Go type of the definition a $ref points at.
func (f *goFile) resolveRef(ptr, ref string) (goType, error) {
	td, name, err := f.set.resolve(f.doc, ref)
	if err != nil {
		return goType{}, f.fail(ptr, "%v", err)
	}
	node := td.root.get("$defs").get(name)
	t, err := f.defKind(td, node, 0)
	if err != nil {
		return goType{}, f.fail(ptr, "%v", err)
	}
	t.expr = name
	if td != f.doc {
		p := f.pkgs[td.name]
		f.imports[p.importPath] = true
		t.expr = p.name + "." + name
	}
	t.named = true
	return t, nil
}

// defKind describes a definition's Go type, following $ref chains.
func (f *goFile) defKind(d *doc, n *value, depth int) (goType, error) {
	if depth > 16 {
		return goType{}, fmt.Errorf("$ref chain too long")
	}
	if ref := n.strOf("$ref"); ref != "" {
		td, name, err := f.set.resolve(d, ref)
		if err != nil {
			return goType{}, err
		}
		return f.defKind(td, td.root.get("$defs").get(name), depth+1)
	}
	switch n.strOf("type") {
	case "":
		return goType{nilable: true, nullable: true}, nil
	case "object":
		if n.has("properties") {
			return goType{validate: true}, nil
		}
		return goType{nilable: true, validate: true}, nil
	case "array":
		return goType{nilable: true, validate: true}, nil
	default:
		return goType{validate: true}, nil
	}
}

var scalarGo = map[string]string{"string": "string", "integer": "int64", "number": "float64", "boolean": "bool"}

// typeOf returns the Go type for a schema node in a field or items position,
// declaring a named type for an inline object with properties or an inline
// enum. hint names that type.
func (f *goFile) typeOf(n *value, hint, ptr string) (goType, error) {
	if ref := n.strOf("$ref"); ref != "" {
		return f.resolveRef(ptr+"/$ref", ref)
	}
	typ := n.strOf("type")
	switch {
	case typ == "":
		f.imports["encoding/json"] = true
		return goType{expr: "json.RawMessage", nilable: true, nullable: true, ptr: ptr}, nil
	case typ == "object" && !n.has("properties"):
		return goType{expr: "map[string]json.RawMessage", nilable: true, ptr: ptr}, nil
	case typ == "object" || n.has("enum"):
		if err := f.declare(hint, ptr); err != nil {
			return goType{}, err
		}
		f.pending = append(f.pending, pendingType{hint, ptr, n})
		return goType{expr: hint, validate: true, named: true, ptr: ptr}, nil
	case typ == "array":
		items, err := f.typeOf(n.get("items"), hint+"Item", ptr+"/items")
		if err != nil {
			return goType{}, err
		}
		return goType{expr: "[]" + items.expr, nilable: true, node: n, ptr: ptr}, nil
	default:
		return goType{expr: scalarGo[typ], node: n, ptr: ptr}, nil
	}
}

// emitNamed declares the type name for the definition or inline schema n,
// then the inline types it uses.
func (f *goFile) emitNamed(name string, n *value, ptr string) error {
	mark := len(f.pending)
	var w strings.Builder
	if err := f.emitDecl(&w, name, n, ptr); err != nil {
		return err
	}
	f.body.WriteString(w.String())
	queued := slices.Clone(f.pending[mark:])
	f.pending = f.pending[:mark]
	for _, p := range queued {
		if err := f.emitNamed(p.name, p.node, p.ptr); err != nil {
			return err
		}
	}
	return nil
}

func (f *goFile) emitDecl(w *strings.Builder, name string, n *value, ptr string) error {
	fmt.Fprintf(w, "// %s is the schema type %s#%s.\n", name, f.doc.name, ptr)
	if desc := n.strOf("description"); desc != "" {
		w.WriteString("//\n")
		writeComment(w, "", desc)
	}
	if ref := n.strOf("$ref"); ref != "" {
		t, err := f.resolveRef(ptr+"/$ref", ref)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "type %s = %s\n\n", name, t.expr)
		return nil
	}
	typ := n.strOf("type")
	switch {
	case typ == "":
		fmt.Fprintf(w, "type %s = json.RawMessage\n\n", name)
		return nil
	case typ == "object" && n.has("properties"):
		return f.emitStruct(w, name, n, ptr)
	}

	var under string
	var checks strings.Builder
	switch typ {
	case "object":
		under = "map[string]json.RawMessage"
	case "array":
		items, err := f.typeOf(n.get("items"), name+"Item", ptr+"/items")
		if err != nil {
			return err
		}
		under = "[]" + items.expr
		f.checksFor(&checks, "v", "", nil, goType{expr: under, nilable: true, node: n, ptr: ptr})
	default:
		under = scalarGo[typ]
		f.checksFor(&checks, under+"(v)", "", nil, goType{expr: under, node: n, ptr: ptr})
	}
	fmt.Fprintf(w, "type %s %s\n\n", name, under)
	if err := f.emitConsts(w, name, n, ptr); err != nil {
		return err
	}
	fmt.Fprintf(w, "// Validate reports whether v is a valid %s.\nfunc (v %s) Validate() error {\n%sreturn nil\n}\n\n", name, name, checks.String())
	fmt.Fprintf(w, "// UnmarshalJSON decodes v from JSON and refuses null.\nfunc (v *%s) UnmarshalJSON(data []byte) error {\n", name)
	w.WriteString("if zzIsNull(data) {\nreturn zzErrNull\n}\n")
	if typ == "array" && f.itemsNeedNullCheck(n) {
		w.WriteString("if err := zzCheckItems(data); err != nil {\nreturn err\n}\n")
	}
	fmt.Fprintf(w, "var x %s\nif err := json.Unmarshal(data, &x); err != nil {\nreturn err\n}\n*v = %s(x)\nreturn nil\n}\n\n", under, name)
	return nil
}

// itemsNeedNullCheck reports whether an array's items are an unnamed typed
// schema, which encoding/json would let decode null into a zero value.
func (f *goFile) itemsNeedNullCheck(n *value) bool {
	items := n.get("items")
	if items.has("$ref") || items.strOf("type") == "" {
		return false
	}
	t := items.strOf("type")
	return !(t == "object" && items.has("properties")) && !items.has("enum")
}

func (f *goFile) emitConsts(w *strings.Builder, name string, n *value, ptr string) error {
	if e := n.get("enum"); e != nil {
		fmt.Fprintf(w, "// %s values.\nconst (\n", name)
		for i, x := range e.elems {
			cname := name + enumWords(x.str)
			if err := f.declare(cname, ptr+"/enum/"+strconv.Itoa(i)); err != nil {
				return err
			}
			fmt.Fprintf(w, "%s %s = %s\n", cname, name, strconv.Quote(x.str))
		}
		w.WriteString(")\n\n")
	}
	if c := n.get("const"); c != nil {
		cname := name + "Value"
		if err := f.declare(cname, ptr+"/const"); err != nil {
			return err
		}
		fmt.Fprintf(w, "// %s is the only valid %s.\nconst %s %s = %s\n\n", cname, name, cname, name, constLiteral(c))
	}
	return nil
}

func constLiteral(c *value) string {
	switch c.kind {
	case 's':
		return strconv.Quote(c.str)
	case 'b':
		return strconv.FormatBool(c.b)
	default:
		return string(c.num)
	}
}

type goField struct {
	prop     string
	goName   string
	t        goType
	required bool
	pointer  bool
	desc     string
}

func (f *goFile) emitStruct(w *strings.Builder, name string, n *value, ptr string) error {
	required := map[string]bool{}
	if req := n.get("required"); req != nil {
		for _, r := range req.elems {
			required[r.str] = true
		}
	}
	var fields []goField
	seen := map[string]string{}
	for _, m := range n.get("properties").members {
		fptr := ptr + "/properties/" + m.key
		gname := goName(m.key)
		if prev, ok := seen[gname]; ok {
			return f.fail(fptr, "Go field name %s is already used by property %s", gname, prev)
		}
		if gname == "Validate" || gname == "UnmarshalJSON" {
			return f.fail(fptr, "Go field name %s clashes with a generated method", gname)
		}
		seen[gname] = m.key
		t, err := f.typeOf(m.val, name+gname, fptr)
		if err != nil {
			return err
		}
		fd := goField{prop: m.key, goName: gname, t: t, required: required[m.key], desc: m.val.strOf("description")}
		fd.pointer = !fd.required && !t.nilable
		fields = append(fields, fd)
	}

	fmt.Fprintf(w, "type %s struct {\n", name)
	for _, fd := range fields {
		if fd.desc != "" {
			writeComment(w, "", fd.desc)
		}
		typ, tag := fd.t.expr, fd.prop
		if fd.pointer {
			typ = "*" + typ
		}
		if !fd.required {
			tag += ",omitempty"
		}
		fmt.Fprintf(w, "%s %s `json:%s`\n", fd.goName, typ, strconv.Quote(tag))
	}
	w.WriteString("}\n\n")

	fmt.Fprintf(w, "// Validate reports whether v is a valid %s.\nfunc (v %s) Validate() error {\n", name, name)
	for _, fd := range fields {
		expr := "v." + fd.goName
		var checks strings.Builder
		if fd.pointer {
			f.checksFor(&checks, "(*"+expr+")", fd.prop, nil, fd.t)
			if checks.Len() > 0 {
				fmt.Fprintf(w, "if %s != nil {\n%s}\n", expr, checks.String())
			}
			continue
		}
		if fd.required && fd.t.nilable {
			fmt.Fprintf(w, "if %s == nil {\nreturn %s\n}\n", expr, errExpr(fd.prop, nil, "is required"))
		}
		f.checksFor(&checks, expr, fd.prop, nil, fd.t)
		w.WriteString(checks.String())
	}
	w.WriteString("return nil\n}\n\n")

	fmt.Fprintf(w, "var zz%sFields = []zzField{\n", name)
	for _, fd := range fields {
		var flags []string
		if fd.required {
			flags = append(flags, "required: true")
		}
		if fd.t.nullable {
			flags = append(flags, "nullable: true")
		}
		if !fd.t.named && fd.t.node != nil && fd.t.node.strOf("type") == "array" && f.itemsNeedNullCheck(fd.t.node) {
			flags = append(flags, "noNullItems: true")
		}
		fmt.Fprintf(w, "{name: %s", strconv.Quote(fd.prop))
		for _, fl := range flags {
			w.WriteString(", " + fl)
		}
		w.WriteString("},\n")
	}
	w.WriteString("}\n\n")

	w.WriteString("// UnmarshalJSON decodes v from JSON. It refuses unknown properties, missing\n// required ones, and null where the schema has a type.\n")
	fmt.Fprintf(w, "func (v *%s) UnmarshalJSON(data []byte) error {\nif err := zzCheckObject(data, zz%sFields); err != nil {\nreturn err\n}\n", name, name)
	fmt.Fprintf(w, "type plain %s\nvar p plain\nif err := json.Unmarshal(data, &p); err != nil {\nreturn err\n}\n*v = %s(p)\nreturn nil\n}\n\n", name, name)
	return nil
}

// checksFor writes statements that return an error when expr, of type t,
// breaks its schema. path and args form the error's prefix, a format string
// with one %d per enclosing array.
func (f *goFile) checksFor(w *strings.Builder, expr, path string, args []string, t goType) {
	if t.named {
		if t.validate {
			fmt.Fprintf(w, "if err := %s.Validate(); err != nil {\nreturn %s\n}\n", expr, wrapExpr(path, args))
		}
		return
	}
	n := t.node
	if n == nil {
		return
	}
	switch n.strOf("type") {
	case "string":
		s := expr // a plain string, or string(v) for a named type
		if c := n.get("const"); c != nil {
			fmt.Fprintf(w, "if %s != %s {\nreturn %s\n}\n", s, strconv.Quote(c.str), errExpr(path, args, "must be "+strconv.Quote(c.str)))
		}
		if e := n.get("enum"); e != nil {
			var vals, quoted []string
			for _, x := range e.elems {
				vals = append(vals, x.str)
				quoted = append(quoted, strconv.Quote(x.str))
			}
			fmt.Fprintf(w, "switch %s {\ncase %s:\ndefault:\nreturn %s\n}\n", s, strings.Join(quoted, ", "), errExpr(path, args, "must be one of "+strings.Join(vals, ", ")))
		}
		if v := n.get("minLength"); v != nil {
			f.imports["unicode/utf8"] = true
			fmt.Fprintf(w, "if utf8.RuneCountInString(%s) < %s {\nreturn %s\n}\n", s, v.num, errExpr(path, args, "is shorter than minLength "+string(v.num)))
		}
		if v := n.get("maxLength"); v != nil {
			f.imports["unicode/utf8"] = true
			fmt.Fprintf(w, "if utf8.RuneCountInString(%s) > %s {\nreturn %s\n}\n", s, v.num, errExpr(path, args, "is longer than maxLength "+string(v.num)))
		}
		if p := n.strOf("pattern"); p != "" {
			f.imports["regexp"] = true
			pv, ok := f.patterns[p]
			if !ok {
				pv = "zzPattern" + strconv.Itoa(len(f.patOrder))
				f.patterns[p] = pv
				f.patOrder = append(f.patOrder, p)
			}
			fmt.Fprintf(w, "if !%s.MatchString(%s) {\nreturn %s\n}\n", pv, s, errExpr(path, args, "does not match pattern "+p))
		}
	case "integer", "number", "boolean":
		if c := n.get("const"); c != nil {
			lit := constLiteral(c)
			fmt.Fprintf(w, "if %s != %s {\nreturn %s\n}\n", expr, lit, errExpr(path, args, "must be "+lit))
		}
		if v := n.get("minimum"); v != nil {
			fmt.Fprintf(w, "if %s < %s {\nreturn %s\n}\n", expr, v.num, errExpr(path, args, "is less than minimum "+string(v.num)))
		}
		if v := n.get("maximum"); v != nil {
			fmt.Fprintf(w, "if %s > %s {\nreturn %s\n}\n", expr, v.num, errExpr(path, args, "is greater than maximum "+string(v.num)))
		}
	case "array":
		if v := n.get("maxItems"); v != nil {
			fmt.Fprintf(w, "if len(%s) > %s {\nreturn %s\n}\n", expr, v.num, errExpr(path, args, "has more than maxItems "+string(v.num)+" items"))
		}
		items := n.get("items")
		it, _ := f.itemType(items, t.ptr+"/items")
		idx := "i" + strconv.Itoa(len(args))
		elem := "x" + strconv.Itoa(len(args))
		var inner strings.Builder
		f.checksFor(&inner, elem, path+"[%d]", append(slices.Clone(args), idx), it)
		if inner.Len() > 0 {
			fmt.Fprintf(w, "for %s, %s := range %s {\n%s}\n", idx, elem, expr, inner.String())
		}
	}
}

// itemType returns the already-declared Go type of an array's items.
func (f *goFile) itemType(items *value, ptr string) (goType, error) {
	if ref := items.strOf("$ref"); ref != "" {
		return f.resolveRef(ptr+"/$ref", ref)
	}
	typ := items.strOf("type")
	if typ == "" || (typ == "object" && !items.has("properties")) {
		return goType{nilable: true}, nil
	}
	if typ == "object" || items.has("enum") {
		// Declared by typeOf under the hint; it validates itself.
		return goType{validate: true, named: true}, nil
	}
	return goType{node: items, nilable: typ == "array", ptr: ptr}, nil
}

// errExpr returns a Go expression for the error "<path>: <msg>". path holds
// property names and one [%d] per element of args; msg is literal text.
func errExpr(path string, args []string, msg string) string {
	if len(args) == 0 {
		if path != "" {
			msg = path + ": " + msg
		}
		return "errors.New(" + strconv.Quote(msg) + ")"
	}
	format := path + ": " + strings.ReplaceAll(msg, "%", "%%")
	return "fmt.Errorf(" + strconv.Quote(format) + ", " + strings.Join(args, ", ") + ")"
}

// wrapExpr returns a Go expression that prefixes err with path.
func wrapExpr(path string, args []string) string {
	if path == "" {
		return "err"
	}
	a := ""
	for _, x := range args {
		a += x + ", "
	}
	return "fmt.Errorf(" + strconv.Quote(path+": %w") + ", " + a + "err)"
}

var initialisms = map[string]string{
	"id": "ID", "url": "URL", "uri": "URI", "json": "JSON", "http": "HTTP",
	"api": "API", "ms": "MS", "ui": "UI", "rpc": "RPC", "png": "PNG",
}

// goName turns a snake_case property name into an exported Go name.
func goName(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "_") {
		if up, ok := initialisms[part]; ok {
			b.WriteString(up)
		} else if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

// enumWords turns an enum value into the suffix of its constant's name, such
// as third-party into ThirdParty. It returns "" for a value it cannot name.
func enumWords(s string) string {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return goName(strings.NewReplacer("-", "_", ".", "_").Replace(s))
}

// writeComment writes text as // comment lines of at most about 76 columns.
func writeComment(w *strings.Builder, indent, text string) {
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len(line)+1+len(word) > 76 {
			fmt.Fprintf(w, "%s// %s\n", indent, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		fmt.Fprintf(w, "%s// %s\n", indent, line)
	}
}

// helpers is the decoding support every generated package carries, so the
// packages need nothing but the standard library.
const helpers = `
var zzErrNull = errors.New("null is not allowed")

// zzIsNull reports whether data is the JSON literal null.
func zzIsNull(data []byte) bool { return string(bytes.TrimSpace(data)) == "null" }

// zzField describes one property of a closed object.
type zzField struct {
	name        string
	required    bool
	nullable    bool // the schema has no type, so null is a value
	noNullItems bool // an array of unnamed typed items
}

// zzCheckObject refuses a JSON object with a property its schema does not
// declare (matched exactly, unlike encoding/json), without a required
// property, or with null where the schema has a type.
func zzCheckObject(data []byte, fields []zzField) error {
	if zzIsNull(data) {
		return zzErrNull
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		i := 0
		for i < len(fields) && fields[i].name != k {
			i++
		}
		if i == len(fields) {
			return fmt.Errorf("unknown property %q", k)
		}
		if !fields[i].nullable && zzIsNull(raw[k]) {
			return fmt.Errorf("%s: %w", k, zzErrNull)
		}
		if fields[i].noNullItems {
			if err := zzCheckItems(raw[k]); err != nil {
				return fmt.Errorf("%s%w", k, err)
			}
		}
	}
	for _, f := range fields {
		if _, ok := raw[f.name]; f.required && !ok {
			return fmt.Errorf("missing required property %q", f.name)
		}
	}
	return nil
}

// zzCheckItems refuses a JSON array with a null item.
func zzCheckItems(data []byte) error {
	var items []json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	for i, x := range items {
		if zzIsNull(x) {
			return fmt.Errorf("[%d]: %w", i, zzErrNull)
		}
	}
	return nil
}
`
