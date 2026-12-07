package ingress_test

import (
	"bytes"
	"encoding/json"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"os"
	"testing"
)

func TestLiveLocalGateway(t *testing.T) {
	base := os.Getenv("HARNESS_ROUTER_LIVE_DECISION_URL")
	if base == "" {
		t.Skip("requires a direct, running Ollama engine")
	}
	c := config.Defaults()
	id := c.Decision[0]
	m := c.Models[id]
	m.URL = base
	_, front := system(t, map[string]config.Model{id: m}, id)
	for _, tc := range []struct {
		name, path string
		body       obj
		field      string
	}{
		{"chat", "/v1/chat/completions", obj{"model": "private", "messages": []obj{{"role": "user", "content": "Reply with the single word hello."}}, "max_tokens": 8}, "choices"},
		{"messages", "/v1/messages", obj{"model": "private", "messages": []obj{{"role": "user", "content": "Reply with the single word hello."}}, "max_tokens": 8}, "content"},
		{"responses", "/v1/responses", obj{"model": "private", "input": "Reply with the single word hello.", "max_output_tokens": 8}, "output"},
		{"gemini", "/v1beta/models/private:generateContent", obj{"contents": []obj{{"role": "user", "parts": []obj{{"text": "Reply with the single word hello."}}}}, "generationConfig": obj{"maxOutputTokens": 8}}, "candidates"},
		{"count", "/v1/messages/count_tokens", obj{"model": "private", "messages": []obj{{"role": "user", "content": "How many tokens with tools?"}}, "tools": []obj{{"name": "read", "description": "Read a local file", "input_schema": obj{"type": "object", "properties": obj{"path": obj{"type": "string"}}}}}}, "input_tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, b := call(t, front, tc.path, tc.body)
			var out obj
			if code != 200 || json.Unmarshal(b, &out) != nil || out[tc.field] == nil {
				t.Fatalf("%d: %s", code, b)
			}
			if tc.name == "count" {
				if n, _ := out[tc.field].(float64); n < 8 {
					t.Fatalf("invalid count: %s", b)
				}
				return
			}
			p := tc.path
			if tc.name == "gemini" {
				p = "/v1beta/models/private:streamGenerateContent"
			} else {
				tc.body["stream"] = true
			}
			code, h, b := call(t, front, p, tc.body)
			if code != 200 || !bytes.Contains([]byte(h.Get("Content-Type")), []byte("text/event-stream")) || !bytes.Contains(bytes.ToLower(b), []byte("hello")) {
				t.Fatalf("%d %s %s", code, h.Get("Content-Type"), b)
			}
		})
	}
}
