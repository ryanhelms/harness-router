// Package operation defines the fixed CLI actions available through other clients.
package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

type Call struct {
	Command   string          `json:"command"`
	Action    string          `json:"action"`
	Arguments json.RawMessage `json:"arguments"`
}

var groups = map[string][]string{
	"harness": {"list", "doctor", "profiles", "set-profile", "reset-profile", "install", "login", "ensure", "operation", "cancel"},
	"session": {"start", "list", "get", "claim", "release", "send", "events", "approve", "interrupt", "stop", "diff", "retry"},
	"fanout":  {"run", "results", "events", "retry", "synthesize", "share"},
	"stats":   {"get", "traces"},
	"jobs":    {"list", "get", "cancel", "retry"},
}

func Known(group, action string) bool { return slices.Contains(groups[group], action) }
func Decode(raw []byte, dest any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 1<<20 {
		return errors.New("request exceeds 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dest); err != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid command arguments")
	}
	return nil
}
