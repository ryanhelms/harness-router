package ir

import (
	"strings"
	"testing"
)

func TestInlineDirectivesPreserveNativeFields(t *testing.T) {
	for _, body := range []string{`{"messages":[{"role":"user","content":"a @local b"}],"temperature":0}`, `{"input":[{"role":"user","content":[{"type":"input_text","text":"a @local b"}]}],"temperature":0}`, `{"input":"a @local b","temperature":0}`, `{"contents":[{"role":"user","parts":[{"text":"a @local b"}]}],"temperature":0}`} {
		r, e := Parse("chat", []byte(body), "h", "", "")
		if e != nil || !r.LocalHistory {
			t.Fatal(r, e)
		}
		r.Strip("@local")
		if strings.Contains(JSON(r.Raw), "@local") || strings.Contains(r.Prompt, "@local") || r.Raw["temperature"] == nil {
			t.Fatal(JSON(r.Raw))
		}
	}
}
func TestHistoricalLocalAndManagedFeatures(t *testing.T) {
	r, e := Parse("responses", []byte(`{"input":[{"role":"user","content":"@local draft notes"},{"role":"assistant","content":"ok"},{"role":"user","content":"continue"}],"tools":[{"type":"mcp","server_url":"https://test.invalid"}]}`), "h", "", "")
	if e != nil || !r.LocalHistory || !r.External {
		t.Fatal(r, e)
	}
}
