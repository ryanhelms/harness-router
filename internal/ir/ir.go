package ir

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

type Object = map[string]any

func Obj(v any) Object { o, _ := v.(map[string]any); return o }
func Str(v any) string { s, _ := v.(string); return s }
func List(v any) []any { a, _ := v.([]any); return a }
func Num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}
func JSON(v any) string { b, _ := json.Marshal(v); return string(b) }

type Block struct {
	Kind, Text, ID, Name, URL, Mime, Data string
	Args                                  any
}
type Message struct {
	Role   string
	Blocks []Block
}
type Tool struct {
	Name, Description string
	Schema            any
}
type Request struct {
	Protocol, Model, Harness, Cwd, Repo, Session, Previous, Prompt                                      string
	Raw                                                                                                 Object
	Messages                                                                                            []Message
	Tools                                                                                               []Tool
	Stream, Continuation, Vision, Reasoning, External, NeedsTools, ForeignState, NewHuman, LocalHistory bool
	Tokens, OutputBudget                                                                                int
	SensitiveText                                                                                       string
}

func content(v any) []Block {
	if s, ok := v.(string); ok {
		return []Block{{Kind: "text", Text: s}}
	}
	var out []Block
	for _, item := range List(v) {
		o := Obj(item)
		kind := Str(o["type"])
		b := Block{}
		switch {
		case kind == "thinking" || kind == "redacted_thinking" || kind == "reasoning":
			continue
		case kind == "tool_use":
			b = Block{Kind: "call", Name: Str(o["name"]), ID: Str(o["id"]), Args: o["input"]}
		case kind == "tool_result":
			b = Block{Kind: "result", ID: Str(o["tool_use_id"]), Text: textOf(o["content"])}
		case o["functionCall"] != nil:
			f := Obj(o["functionCall"])
			b = Block{Kind: "call", Name: Str(f["name"]), ID: Str(f["id"]), Args: f["args"]}
		case o["functionResponse"] != nil:
			f := Obj(o["functionResponse"])
			b = Block{Kind: "result", ID: Str(f["id"]), Name: Str(f["name"]), Text: JSON(f["response"])}
		case kind == "image" || kind == "document":
			s := Obj(o["source"])
			b = Block{Kind: kind, Mime: Str(s["media_type"]), Data: Str(s["data"]), URL: Str(s["url"])}
		case kind == "image_url" || kind == "input_image":
			u := Str(o["image_url"])
			if u == "" {
				u = Str(Obj(o["image_url"])["url"])
			}
			b = Block{Kind: "image", URL: u}
		case o["inlineData"] != nil:
			s := Obj(o["inlineData"])
			b = Block{Kind: "image", Mime: Str(s["mimeType"]), Data: Str(s["data"])}
		case o["fileData"] != nil:
			s := Obj(o["fileData"])
			b = Block{Kind: "image", URL: Str(s["fileUri"]), Mime: Str(s["mimeType"])}
		case o["text"] != nil:
			b = Block{Kind: "text", Text: Str(o["text"])}
		default:
			continue
		}
		out = append(out, b)
	}
	return out
}
func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var a []string
	for _, b := range content(v) {
		if b.Kind == "text" {
			a = append(a, b.Text)
		}
	}
	if len(a) > 0 {
		return strings.Join(a, "\n")
	}
	return JSON(v)
}
func addInput(r *Request, x any) {
	o := Obj(x)
	role := Str(o["role"])
	if role == "model" {
		role = "assistant"
	}
	if role == "developer" {
		role = "system"
	}
	if role == "" {
		role = "user"
	}
	blocks := content(o["content"])
	if o["parts"] != nil {
		blocks = content(o["parts"])
	}
	switch Str(o["type"]) {
	case "reasoning":
		return
	case "function_call":
		role = "assistant"
		blocks = []Block{{Kind: "call", Name: Str(o["name"]), ID: Str(o["call_id"]), Args: parseArgs(o["arguments"])}}
	case "function_call_output":
		role = "user"
		blocks = []Block{{Kind: "result", ID: Str(o["call_id"]), Text: textOf(o["output"])}}
	}
	if role == "tool" {
		role = "user"
		blocks = []Block{{Kind: "result", ID: Str(o["tool_call_id"]), Name: Str(o["name"]), Text: textOf(o["content"])}}
	}
	for _, t := range List(o["tool_calls"]) {
		f := Obj(Obj(t)["function"])
		blocks = append(blocks, Block{Kind: "call", ID: Str(Obj(t)["id"]), Name: Str(f["name"]), Args: parseArgs(f["arguments"])})
	}
	if len(blocks) > 0 {
		r.Messages = append(r.Messages, Message{role, blocks})
	}
}
func parseArgs(v any) any {
	if s, ok := v.(string); ok {
		var a any
		if json.Unmarshal([]byte(s), &a) == nil {
			return a
		}
	}
	return v
}
func collect(v any, b *strings.Builder) {
	switch x := v.(type) {
	case string:
		b.WriteString(x)
		b.WriteByte('\n')
	case []any:
		for _, j := range x {
			collect(j, b)
		}
	case map[string]any:
		for k, j := range x {
			b.WriteString(k)
			b.WriteByte('=')
			collect(j, b)
		}
	}
}
func Parse(proto string, raw []byte, h, cwd, repo string) (*Request, error) {
	var o Object
	if e := json.Unmarshal(raw, &o); e != nil || o == nil {
		return nil, fmt.Errorf("invalid JSON object")
	}
	r := &Request{Protocol: proto, Raw: o, Harness: h, Cwd: cwd, Repo: repo, Model: Str(o["model"]), Previous: Str(o["previous_response_id"]), Tokens: (len(raw) + 3) / 4}
	r.ForeignState = bytes.Contains(raw, []byte(`"signature"`)) || bytes.Contains(raw, []byte(`"thoughtSignature"`))
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		r.OutputBudget = max(r.OutputBudget, Num(o[k]))
	}
	r.OutputBudget = max(r.OutputBudget, Num(Obj(o["generationConfig"])["maxOutputTokens"]))
	r.Stream, _ = o["stream"].(bool)
	r.Reasoning = o["reasoning"] != nil || o["thinking"] != nil || o["reasoning_effort"] != nil
	var sensitive strings.Builder
	collect(o, &sensitive)
	r.External = hasRemoteResource(o)
	r.SensitiveText = sensitive.String()
	for _, k := range []string{"system", "instructions", "systemInstruction"} {
		if v := o[k]; v != nil {
			if p := Obj(v); p != nil {
				v = p["parts"]
			}
			r.Messages = append(r.Messages, Message{"system", content(v)})
		}
	}
	for _, k := range []string{"messages", "input", "contents"} {
		if s, ok := o[k].(string); ok {
			r.Messages = append(r.Messages, Message{"user", content(s)})
		}
		for _, x := range List(o[k]) {
			addInput(r, x)
		}
	}
	for _, t := range List(o["tools"]) {
		r.NeedsTools = true
		tool := Obj(t)
		kind := Str(tool["type"])
		if strings.HasPrefix(kind, "web_search") || strings.HasPrefix(kind, "web_fetch") || kind == "mcp" || tool["googleSearch"] != nil || tool["urlContext"] != nil {
			r.External = true
		}
		v := Obj(t)
		all := []any{v}
		if f := v["function"]; f != nil {
			all = []any{f}
		}
		if decl := List(v["functionDeclarations"]); decl != nil {
			all = decl
		}
		for _, f := range all {
			a := Obj(f)
			s := a["parameters"]
			if s == nil {
				s = a["parametersJsonSchema"]
			}
			if s == nil {
				s = a["input_schema"]
			}
			if name := Str(a["name"]); name != "" {
				r.Tools = append(r.Tools, Tool{name, Str(a["description"]), s})
			}
		}
	}
	var first, system string
	for i, m := range r.Messages {
		var parts []string
		for _, b := range m.Blocks {
			if b.Kind == "call" || b.Kind == "result" {
				r.NeedsTools = true
			}
			if b.Kind == "image" || b.Kind == "document" {
				r.Vision = true
				// Base64 pixels do not occupy one tokenizer token per four
				// characters. Reserve an explicit vision estimate per image.
				if b.Kind == "image" {
					encoded := len(b.Data)
					if strings.HasPrefix(b.URL, "data:") {
						encoded = len(b.URL)
					}
					r.Tokens = max(0, r.Tokens-encoded/4) + 1024
				}
				if b.URL != "" && !strings.HasPrefix(b.URL, "data:") {
					r.External = true
				}
			}
			if b.Kind == "text" {
				if m.Role == "user" && strings.Contains(b.Text, "@") {
					for _, word := range strings.Fields(b.Text) {
						if word == "@local" || word == "@private" {
							r.LocalHistory = true
							break
						}
					}
				}
				parts = append(parts, b.Text)
			}
			if i == len(r.Messages)-1 && b.Kind == "result" {
				r.Continuation = true
			}
		}
		s := strings.Join(parts, "\n")
		if m.Role == "system" && system == "" {
			system = s
		}
		if i == len(r.Messages)-1 && m.Role == "user" && !r.Continuation {
			r.NewHuman = true
		}
		if m.Role == "user" && s != "" {
			if first == "" {
				first = s
			}
			r.Prompt = s
		}
	}
	if len(first) > 512 {
		first = first[:512]
	}
	if len(system) > 512 {
		system = system[:512]
	}
	sum := sha256.Sum256([]byte(h + "\x00" + cwd + "\x00" + system + "\x00" + first))
	r.Session = hex.EncodeToString(sum[:16])
	return r, nil
}

// removeTag changes a whitespace-delimited routing directive without rewriting
// the remainder of a user's whitespace-sensitive code or instructions.
func removeTag(s, tag string) (string, bool) {
	offset := 0
	for _, word := range strings.FieldsFunc(s, unicode.IsSpace) {
		i := strings.Index(s[offset:], word) + offset
		if word == tag {
			return strings.TrimSpace(s[:i] + s[i+len(tag):]), true
		}
		offset = i + len(word)
	}
	return s, false
}

// stripRaw updates the same user field the native codec forwards. Other provider
// options and signed blocks can pass through without reconstructing the payload.
func stripRaw(o Object, tag string) {
	cut := func(s string) (string, bool) { return removeTag(s, tag) }
	if s, ok := o["input"].(string); ok {
		if v, ok := cut(s); ok {
			o["input"] = v
		}
		return
	}
	for _, key := range []string{"messages", "contents", "input"} {
		seq := List(o[key])
		for i := len(seq) - 1; i >= 0; i-- {
			m := Obj(seq[i])
			if role := Str(m["role"]); role != "" && role != "user" {
				continue
			}
			for _, field := range []string{"content", "parts"} {
				if s, ok := m[field].(string); ok {
					if v, ok := cut(s); ok {
						m[field] = v
						return
					}
				}
				for _, a := range List(m[field]) {
					p := Obj(a)
					if s, ok := p["text"].(string); ok {
						if v, ok := cut(s); ok {
							p["text"] = v
							return
						}
					}
				}
			}
			return
		}
	}
}
func (r *Request) Strip(tag string) {
	stripRaw(r.Raw, tag)
	r.Prompt, _ = removeTag(r.Prompt, tag)
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Role != "user" {
			continue
		}
		for j := range r.Messages[i].Blocks {
			b := &r.Messages[i].Blocks[j]
			if b.Kind == "text" {
				if value, ok := removeTag(b.Text, tag); ok {
					b.Text = value
					return
				}
			}
		}
	}
}

func hasRemoteResource(v any) bool {
	switch a := v.(type) {
	case []any:
		for _, item := range a {
			if hasRemoteResource(item) {
				return true
			}
		}
	case map[string]any:
		for k, v := range a {
			switch k {
			case "parameters", "input_schema", "parametersJsonSchema", "properties":
				continue
			case "file_id", "file_uri", "fileUri", "server_url", "file_url", "container_id", "url_context", "fileSearch", "google_search", "codeExecution", "mcp_servers":
				return true
			case "url", "image_url":
				if u := Str(v); u != "" && !strings.HasPrefix(u, "data:") {
					return true
				}
			case "type":
				switch Str(v) {
				case "url", "file_search", "computer_use_preview", "code_interpreter", "mcp":
					return true
				}
			}
			if hasRemoteResource(v) {
				return true
			}
		}
	}
	return false
}
