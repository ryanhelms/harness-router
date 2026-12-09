// Package operation defines the fixed CLI actions available through other clients.
//
// The kernel serves most groups itself. A plugin serves a group through
// kernel.operation: the group's name and actions stay reserved here, so the
// CLI, which never runs the loader, accepts them in its own process, and
// ingress dispatches them to the plugin. With no plugin serving the group,
// its actions answer 503. jobs is the one such group, served by images; new
// plugin operations are namespaced by plugin ID instead (decisions.md,
// "jobs stays a reserved operation name").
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

// plugins maps each group a plugin serves to that plugin's ID. It holds a
// name only: the group's code lives in the plugin.
var plugins = map[string]string{"jobs": "images"}

func Known(group, action string) bool { return slices.Contains(groups[group], action) }

// Plugin returns the ID of the plugin that serves group, if a plugin
// serves it.
func Plugin(group string) (string, bool) {
	p, ok := plugins[group]
	return p, ok
}

// Builtin reports whether the kernel serves group itself.
func Builtin(group string) bool {
	_, known := groups[group]
	_, plugin := plugins[group]
	return known && !plugin
}

// Error codes of a plugin operation's failure: the operation.v1 contract's
// ErrorCode values.
const (
	NotFound    = "not_found"
	Conflict    = "conflict"
	QueueFull   = "queue_full"
	Unavailable = "unavailable"
	Invalid     = "invalid"
)

// Error is a plugin operation's failure. Its text is Message, which the
// kernel shows the caller unchanged.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Status is the HTTP status of an operation error code. An unknown code is
// a bad request.
func Status(code string) int {
	switch code {
	case NotFound:
		return 404
	case Conflict:
		return 409
	case QueueFull:
		return 429
	case Unavailable:
		return 503
	}
	return 400
}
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
