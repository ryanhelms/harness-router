package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeAdapterErrorsStopTheHostSubmission(t *testing.T) {
	for _, tc := range []struct {
		command []string
		body    string
		want    string
	}{
		{[]string{"native-turn"}, `{"schema_version":1,"prompt":"hello"}`, "harness name"},
		{[]string{"native-turn", "--harness", "codex"}, `{"schema_version":1,"harness":"claude-code","prompt":"hello"}`, "disagrees"},
		{[]string{"native-turn"}, `{"schema_version":2,"harness":"codex"}`, "version 1"},
		{[]string{"native-hook", "--harness", "claude-code"}, `null!`, "version 1"},
	} {
		var out bytes.Buffer
		if err := nativeCommand(tc.command, strings.NewReader(tc.body), &out); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Version  int `json:"schema_version"`
			Action   string
			Decision string
			Text     string
			Reason   string
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if tc.command[0] == "native-hook" {
			if result.Decision != "block" || !strings.Contains(result.Reason, tc.want) {
				t.Fatal(out.String())
			}
		} else if result.Version != 1 || result.Action != "block" || !strings.Contains(result.Text, tc.want) {
			t.Fatal(out.String())
		}
	}
}
