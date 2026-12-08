package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"unicode/utf8"
)

const MaxRuleCommandBytes = 1 << 20

type RuleCommandInput struct {
	ID       string `json:"id,omitempty"`
	Scope    string `json:"scope"`
	Revision string `json:"revision"`
	Rules    []Rule `json:"rules"`
	Prompt   string `json:"prompt"`
	Harness  string `json:"harness"`
}

// ruleShape is the small set of JSON Schema types used by the rule commands.
// Its decoder also drives the CLI, so MCP clients and the local editor accept
// the same field names, required values, array bounds and primitive types.
type ruleShape struct {
	kind, description, pattern string
	minLen, maxLen, maxItems   int
	enum, required             []string
	properties                 map[string]ruleShape
	items                      *ruleShape
}

func ruleString(description string, minLen, maxLen int) ruleShape {
	return ruleShape{kind: "string", description: description, minLen: minLen, maxLen: maxLen}
}

func (s ruleShape) schema() map[string]any {
	out := map[string]any{"type": s.kind}
	if s.description != "" {
		out["description"] = s.description
	}
	if s.minLen > 0 {
		out["minLength"] = s.minLen
	}
	if s.maxLen > 0 {
		out["maxLength"] = s.maxLen
		out["x-maxBytes"] = s.maxLen
	}
	if len(s.enum) > 0 {
		out["enum"] = s.enum
	}
	if s.pattern != "" {
		out["pattern"] = s.pattern
	}
	switch s.kind {
	case "array":
		out["items"] = s.items.schema()
		out["maxItems"] = s.maxItems
	case "object":
		props := make(map[string]any, len(s.properties))
		for name, prop := range s.properties {
			props[name] = prop.schema()
		}
		out["properties"] = props
		out["additionalProperties"] = false
		if len(s.required) != 0 {
			out["required"] = s.required
		}
	}
	return out
}

func editableRuleShape() ruleShape {
	phrase := ruleString("A trimmed, case-insensitive literal phrase in the latest human message.", 1, maxRulePhrase)
	return ruleShape{
		kind: "object", required: []string{"name", "enabled", "target"},
		description: "At least one nonempty selector is required. Harness, workspace and keywords are ANDed. Keywords are alternatives. The first enabled match wins. String limits are UTF-8 bytes.",
		properties: map[string]ruleShape{
			"id":        ruleString("Stable ID returned by get. Preserve it on rename.", 1, 64),
			"name":      ruleString("Trimmed name, unique without regard to case.", 1, maxRuleName),
			"enabled":   {kind: "boolean"},
			"harness":   ruleString("Exact harness ID. An empty string matches all harnesses.", 0, maxRuleHarness),
			"workspace": ruleString("Use . or $cwd for the invoking canonical directory and its subtree. The exact invoking directory is also accepted. An empty string matches every workspace.", 0, maxRuleWorkspace),
			"keywords":  {kind: "array", maxItems: maxRulePhrases, items: &phrase},
			"target":    ruleString("Configured model, tier or work-type ID from get.targets.", 1, maxRuleTarget),
		},
	}
}

const revisionPattern = "^([a-f0-9]{64}|unconfigured)$"

var ruleRevisionRE = regexp.MustCompile(revisionPattern)

func commandShape(verb string) (ruleShape, bool) {
	fields := map[string]ruleShape{}
	s := ruleShape{kind: "object", properties: fields}
	if verb == "schema" {
		return s, true
	}
	fields["scope"] = ruleShape{kind: "string", enum: []string{"global", "workspace"}, description: "Global by default. Workspace refers to the current canonical directory."}
	if verb == "get" {
		return s, true
	}
	fields["revision"] = ruleShape{kind: "string", pattern: revisionPattern, description: "Exact revision returned by get."}
	s.required = []string{"revision"}
	if verb == "reset" {
		fields["id"] = ruleString("Optional workspace rule ID to restore individually.", 1, 64)
		return s, true
	}
	if verb != "preview" && verb != "apply" {
		return ruleShape{}, false
	}
	rule := editableRuleShape()
	fields["rules"] = ruleShape{kind: "array", items: &rule, maxItems: maxRules, description: "Full ordered replacement of the visible rules. An empty list clears them."}
	s.required = append(s.required, "rules")
	if verb == "preview" {
		fields["prompt"] = ruleString("Optional sample prompt for a deterministic preview. No model is called.", 1, 65536)
		fields["harness"] = ruleString("Optional harness ID for the sample prompt.", 1, maxRuleHarness)
	}
	return s, true
}

// RuleSchema describes the ordered-rule record independent of its transport.
func RuleSchema() map[string]any {
	out := editableRuleShape().schema()
	out["anyOf"] = []map[string]any{
		selectorRequired("harness", "minLength"),
		selectorRequired("workspace", "minLength"),
		selectorRequired("keywords", "minItems"),
	}
	return out
}

func selectorRequired(field, minimum string) map[string]any {
	return map[string]any{"required": []string{field}, "properties": map[string]any{field: map[string]any{minimum: 1}}}
}

func RuleCommandSchema(verb string) map[string]any {
	s, ok := commandShape(verb)
	if !ok {
		return nil
	}
	out := s.schema()
	if verb == "apply" || verb == "preview" {
		out["properties"].(map[string]any)["rules"].(map[string]any)["items"] = RuleSchema()
	}
	if verb == "preview" {
		out["dependentRequired"] = map[string][]string{"harness": {"prompt"}}
	}
	return out
}

// visit consumes exactly one value of the expected type. Unlike decoding an
// object directly into a Go struct it rejects duplicate keys, case variants
// and nulls. Error messages contain field names from the schema only.
func (s ruleShape) visit(d *json.Decoder) error {
	v, err := d.Token()
	if err != nil {
		return fmt.Errorf("expected %s", s.kind)
	}
	switch s.kind {
	case "object":
		if v != json.Delim('{') {
			return fmt.Errorf("expected an object")
		}
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			name, ok := token.(string)
			field, known := s.properties[name]
			if err != nil || !ok || !known || seen[name] {
				return fmt.Errorf("unknown or repeated field")
			}
			seen[name] = true
			if err = field.visit(d); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		for _, name := range s.required {
			if !seen[name] {
				return fmt.Errorf("missing %s", name)
			}
		}
		if t, err := d.Token(); err != nil || t != json.Delim('}') {
			return fmt.Errorf("unterminated object")
		}
	case "array":
		if v != json.Delim('[') {
			return fmt.Errorf("expected an array")
		}
		for i := 0; d.More(); i++ {
			if i >= s.maxItems {
				return fmt.Errorf("allows at most %d entries", s.maxItems)
			}
			if err := s.items.visit(d); err != nil {
				return fmt.Errorf("entry %d: %w", i+1, err)
			}
		}
		if t, err := d.Token(); err != nil || t != json.Delim(']') {
			return fmt.Errorf("unterminated array")
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return fmt.Errorf("expected a string")
		}
		if len(str) < s.minLen || (s.maxLen > 0 && len(str) > s.maxLen) {
			return fmt.Errorf("expected %d–%d UTF-8 bytes", s.minLen, s.maxLen)
		}
		if len(s.enum) > 0 && !slices.Contains(s.enum, str) {
			return fmt.Errorf("unrecognized value")
		}
		if s.pattern == revisionPattern && !ruleRevisionRE.MatchString(str) {
			return fmt.Errorf("expected a revision from get")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("expected a boolean")
		}
	}
	return nil
}

func ReadRuleCommand(verb string, in io.Reader) (RuleCommandInput, error) {
	var input RuleCommandInput
	s, ok := commandShape(verb)
	if !ok {
		return input, fmt.Errorf("%w: unknown rules command", ErrInvalidRouting)
	}
	b, err := io.ReadAll(io.LimitReader(in, MaxRuleCommandBytes+1))
	if err != nil || len(b) > MaxRuleCommandBytes || !utf8.Valid(b) {
		return input, fmt.Errorf("%w: expected UTF-8 JSON of at most 1 MiB", ErrInvalidRouting)
	}
	if len(bytes.TrimSpace(b)) == 0 && (verb == "get" || verb == "schema") {
		b = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if err := s.visit(d); err != nil {
		return input, fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return input, fmt.Errorf("%w: provide one JSON object", ErrInvalidRouting)
	}
	if err := json.Unmarshal(b, &input); err != nil {
		return input, fmt.Errorf("%w: invalid rule input", ErrInvalidRouting)
	}
	if input.Scope == "" {
		input.Scope = "global"
	}
	if input.Harness != "" && input.Prompt == "" {
		return input, fmt.Errorf("%w: harness requires a sample prompt", ErrInvalidRouting)
	}
	return input, nil
}

// DraftRules applies the CLI's required fields, duplicate-key checks and
// size limits when another API embeds the same editable rule array.
type DraftRules []Rule

func (rules *DraftRules) UnmarshalJSON(raw []byte) error {
	item := editableRuleShape()
	shape := ruleShape{kind: "array", maxItems: maxRules, items: &item}
	d := json.NewDecoder(bytes.NewReader(raw))
	if err := shape.visit(d); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRouting, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("%w: expected one rule list", ErrInvalidRouting)
	}
	var parsed []Rule
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	*rules = parsed
	return nil
}
