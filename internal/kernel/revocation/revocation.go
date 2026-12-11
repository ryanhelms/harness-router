// Package revocation holds the list of plugin pins that this router release
// refuses to install or load.
//
// The list ships inside the binary (revoked.json, embedded at build time), so
// a new revocation needs a router release; there is no network fetch. The
// check fails closed: a list that does not parse, or a pin that is not a
// SHA-256 digest, is refused, never allowed.
package revocation

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Schema is the list format version this router reads.
const Schema = 1

// ErrRevoked reports that a pin is on the revocation list.
var ErrRevoked = errors.New("plugin pin is revoked")

// List is the revocation list.
type List struct {
	// Schema is the format version; it must equal [Schema].
	Schema int `json:"schema"`
	// Pins are the revoked archive digests.
	Pins []Pin `json:"pins"`
	// Keys is reserved for revoked release keys; it is empty until a release
	// key exists.
	Keys []string `json:"keys"`
}

// Pin is one revoked archive digest.
type Pin struct {
	// SHA256 is the archive digest: 64 lowercase hex characters.
	SHA256 string `json:"sha256"`
	// Reason says why the pin is revoked.
	Reason string `json:"reason"`
	// Date is the revocation date, YYYY-MM-DD.
	Date string `json:"date"`
}

//go:embed revoked.json
var embedded []byte

// state is a validated list indexed by pin, or the error that stopped it
// loading. A state with a non-nil err refuses every pin.
type state struct {
	reasons map[string]string
	err     error
}

var (
	embeddedState = load(embedded)
	loadErr       = embeddedState.err
	current       atomic.Pointer[state]
)

func init() { current.Store(embeddedState) }

// Check returns nil when pin may be installed or loaded. pin is a SHA-256
// digest, bare or with a "sha256:" prefix. A revoked pin returns an error
// that wraps [ErrRevoked] and carries the reason. A malformed pin, or a list
// that failed to load, also returns an error: callers refuse on any error.
func Check(pin string) error {
	return current.Load().check(pin)
}

// SetForTest replaces the list for the rest of the test binary; nil restores
// the embedded list. Nil Pins or Keys count as empty. It returns an error outside `go test` and for an invalid
// list, and then leaves the list unchanged.
func SetForTest(l *List) error {
	if !testing.Testing() {
		return errors.New("revocation: SetForTest is only allowed in tests")
	}
	if l == nil {
		current.Store(embeddedState)
		return nil
	}
	c := *l
	if c.Pins == nil {
		c.Pins = []Pin{}
	}
	if c.Keys == nil {
		c.Keys = []string{}
	}
	data, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("revocation: %w", err)
	}
	st := load(data)
	if st.err != nil {
		return st.err
	}
	current.Store(st)
	return nil
}

// Parse decodes and validates a revocation list strictly: unknown fields,
// trailing data, a missing or null field, a wrong schema, a pin that is not
// 64 lowercase hex characters, a duplicate pin, an empty reason or a date
// that is not YYYY-MM-DD are all errors.
func Parse(data []byte) (List, error) {
	var raw struct {
		Schema *int      `json:"schema"`
		Pins   *[]rawPin `json:"pins"`
		Keys   *[]string `json:"keys"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return List{}, fmt.Errorf("revocation: parse list: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return List{}, errors.New("revocation: parse list: trailing data")
	}
	switch {
	case raw.Schema == nil:
		return List{}, errors.New("revocation: list has no schema")
	case *raw.Schema != Schema:
		return List{}, fmt.Errorf("revocation: list schema %d, want %d", *raw.Schema, Schema)
	case raw.Pins == nil:
		return List{}, errors.New("revocation: list pins must be an array")
	case raw.Keys == nil:
		return List{}, errors.New("revocation: list keys must be an array")
	}
	l := List{Schema: *raw.Schema, Pins: make([]Pin, 0, len(*raw.Pins)), Keys: *raw.Keys}
	seen := make(map[string]bool, len(*raw.Pins))
	for i, rp := range *raw.Pins {
		if rp.SHA256 == nil || rp.Reason == nil || rp.Date == nil {
			return List{}, fmt.Errorf("revocation: pin %d needs sha256, reason and date", i)
		}
		p := Pin{SHA256: *rp.SHA256, Reason: *rp.Reason, Date: *rp.Date}
		if !isDigest(p.SHA256) {
			return List{}, fmt.Errorf("revocation: pin %d %q is not 64 lowercase hex characters", i, p.SHA256)
		}
		if seen[p.SHA256] {
			return List{}, fmt.Errorf("revocation: pin %s is listed twice", p.SHA256)
		}
		seen[p.SHA256] = true
		if strings.TrimSpace(p.Reason) == "" {
			return List{}, fmt.Errorf("revocation: pin %s has no reason", p.SHA256)
		}
		if _, err := time.Parse(time.DateOnly, p.Date); err != nil {
			return List{}, fmt.Errorf("revocation: pin %s date %q is not YYYY-MM-DD", p.SHA256, p.Date)
		}
		l.Pins = append(l.Pins, p)
	}
	for i, k := range l.Keys {
		if strings.TrimSpace(k) == "" {
			return List{}, fmt.Errorf("revocation: key %d is empty", i)
		}
	}
	return l, nil
}

type rawPin struct {
	SHA256 *string `json:"sha256"`
	Reason *string `json:"reason"`
	Date   *string `json:"date"`
}

func load(data []byte) *state {
	l, err := Parse(data)
	if err != nil {
		return &state{err: err}
	}
	reasons := make(map[string]string, len(l.Pins))
	for _, p := range l.Pins {
		reasons[p.SHA256] = p.Reason
	}
	return &state{reasons: reasons}
}

func (s *state) check(pin string) error {
	if s.err != nil {
		return fmt.Errorf("revocation list unusable, refusing every plugin: %w", s.err)
	}
	digest := strings.ToLower(strings.TrimPrefix(pin, "sha256:"))
	if !isDigest(digest) {
		return fmt.Errorf("revocation: pin %q is not a SHA-256 digest", pin)
	}
	if reason, ok := s.reasons[digest]; ok {
		return fmt.Errorf("%w: sha256:%s: %s", ErrRevoked, digest, reason)
	}
	return nil
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
