// Package labels answers whether a plugin may receive or pass data with a
// label. It reads the rules from the shared, language-neutral table
// sdk/conformance/v0.1/labels.json, which the kernel broker and every SDK
// testkit follow.
//
// The kernel itself holds every label. That exception is not in the table;
// it stays in the kernel broker.
package labels

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"

	"github.com/ryanhelms/harness-router/sdk/go/internal/assets"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// Grants that cover labels.
const (
	PromptRead    wire.Grant = "prompt.read"    // covers prompt
	PromptPrivate wire.Grant = "prompt.private" // covers private
	WorkspaceRead wire.Grant = "workspace.read" // covers workspace-path
)

// tablePath is labels.json in assets.FS.
const tablePath = "conformance/v0.1/labels.json"

// rule is what a plugin needs to hold one label.
type rule struct {
	Grant    wire.Grant    `json:"grant"`
	Tiers    []wire.Tier   `json:"tiers"`    // empty: every tier
	Locality wire.Locality `json:"locality"` // empty: any locality
}

type table struct {
	Tiers      []wire.Tier          `json:"tiers"`
	Localities []wire.Locality      `json:"localities"`
	Labels     map[wire.Label]*rule `json:"labels"`
}

// load decodes the table once. A table that fails to load refuses every
// label.
var load = sync.OnceValues(func() (*table, error) {
	raw, err := fs.ReadFile(assets.FS, tablePath)
	if err != nil {
		return nil, err
	}
	var t table
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&t); err != nil {
		return nil, fmt.Errorf("labels: %s: %w", tablePath, err)
	}
	if err := t.validate(); err != nil {
		return nil, fmt.Errorf("labels: %s: %w", tablePath, err)
	}
	return &t, nil
})

func (t *table) validate() error {
	if len(t.Tiers) == 0 || len(t.Localities) == 0 || len(t.Labels) == 0 {
		return errors.New("tiers, localities and labels must not be empty")
	}
	for _, tier := range t.Tiers {
		if err := tier.Validate(); err != nil {
			return fmt.Errorf("tier %q: %w", tier, err)
		}
	}
	for _, loc := range t.Localities {
		if err := loc.Validate(); err != nil {
			return fmt.Errorf("locality %q: %w", loc, err)
		}
	}
	for l, r := range t.Labels {
		if err := l.Validate(); err != nil {
			return fmt.Errorf("label %q: %w", l, err)
		}
		if r == nil || r.Grant.Validate() != nil {
			return fmt.Errorf("label %s: no valid grant", l)
		}
		for _, tier := range r.Tiers {
			if !slices.Contains(t.Tiers, tier) {
				return fmt.Errorf("label %s: unknown tier %q", l, tier)
			}
		}
		if r.Locality != "" && !slices.Contains(t.Localities, r.Locality) {
			return fmt.Errorf("label %s: unknown locality %q", l, r.Locality)
		}
	}
	return nil
}

// Holds reports whether a plugin of this tier, with these grants and
// locality, may receive or pass data with label l. Each label needs its
// grant. Private data also needs local-verified locality and the internal
// or private tier: the third-party tier never holds private, whatever its
// grants and locality. An unknown tier or label is refused, and an unknown
// locality is not local-verified.
func Holds(tier wire.Tier, grants []wire.Grant, loc wire.Locality, l wire.Label) bool {
	t, err := load()
	if err != nil || !slices.Contains(t.Tiers, tier) {
		return false
	}
	r, ok := t.Labels[l]
	if !ok || !slices.Contains(grants, r.Grant) {
		return false
	}
	if len(r.Tiers) > 0 && !slices.Contains(r.Tiers, tier) {
		return false
	}
	return r.Locality == "" || loc == r.Locality
}
