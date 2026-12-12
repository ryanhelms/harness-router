package labels_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/sdk/go/internal/assets"
	"github.com/ryanhelms/harness-router/sdk/go/labels"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// row is one line of the truth table in labels.json.
type row struct {
	Tier     wire.Tier     `json:"tier"`
	Grants   []wire.Grant  `json:"grants"`
	Locality wire.Locality `json:"locality"`
	Label    wire.Label    `json:"label"`
	Allowed  bool          `json:"allowed"`
}

func truthTable(t *testing.T) []row {
	t.Helper()
	raw, err := fs.ReadFile(assets.FS, "conformance/v0.1/labels.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Truth []row `json:"truth"`
	}
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&file); err != nil {
		t.Fatal(err)
	}
	if len(file.Truth) == 0 {
		t.Fatal("labels.json has no truth table")
	}
	return file.Truth
}

// The dimensions of the table, written here so a table that drops one is
// caught.
var (
	tiers      = []wire.Tier{wire.TierInternal, wire.TierPrivate, wire.TierThirdParty}
	grants     = []wire.Grant{labels.PromptPrivate, labels.PromptRead, labels.WorkspaceRead}
	localities = []wire.Locality{wire.LocalityNetwork, wire.LocalityLocalVerified}
	allLabels  = []wire.Label{wire.LabelPrompt, wire.LabelPrivate, wire.LabelWorkspacePath}
)

func key(tier wire.Tier, gs []wire.Grant, loc wire.Locality, l wire.Label) string {
	s := make([]string, len(gs))
	for i, g := range gs {
		s[i] = string(g)
	}
	slices.Sort(s)
	return string(tier) + "|" + strings.Join(s, ",") + "|" + string(loc) + "|" + string(l)
}

func TestLabelsTruthTable(t *testing.T) {
	for _, r := range truthTable(t) {
		if got := labels.Holds(r.Tier, r.Grants, r.Locality, r.Label); got != r.Allowed {
			t.Errorf("Holds(%s, %v, %s, %s) = %v, want %v", r.Tier, r.Grants, r.Locality, r.Label, got, r.Allowed)
		}
	}
}

func TestLabelsTableComplete(t *testing.T) {
	seen := map[string]int{}
	for _, r := range truthTable(t) {
		if !slices.Contains(tiers, r.Tier) || !slices.Contains(localities, r.Locality) || !slices.Contains(allLabels, r.Label) {
			t.Errorf("row %+v names an unknown tier, locality or label", r)
		}
		for i, g := range r.Grants {
			if !slices.Contains(grants, g) || slices.Contains(r.Grants[:i], g) {
				t.Errorf("row %+v names an unknown or repeated grant %q", r, g)
			}
		}
		seen[key(r.Tier, r.Grants, r.Locality, r.Label)]++
	}
	want := 0
	for _, tier := range tiers {
		for mask := range 1 << len(grants) {
			var gs []wire.Grant
			for i, g := range grants {
				if mask&(1<<i) != 0 {
					gs = append(gs, g)
				}
			}
			for _, loc := range localities {
				for _, l := range allLabels {
					want++
					if n := seen[key(tier, gs, loc, l)]; n != 1 {
						t.Errorf("tier %s, grants %v, locality %s, label %s: %d rows, want 1", tier, gs, loc, l, n)
					}
				}
			}
		}
	}
	if len(seen) != want {
		t.Errorf("table has %d distinct rows, want %d", len(seen), want)
	}
}

// The third-party tier never holds private, whatever its grants and
// locality. This is written out here, not read from labels.json, so an edit
// to the table and its truth rows together cannot open the gate unnoticed.
func TestLabelsThirdPartyNeverPrivate(t *testing.T) {
	for _, loc := range localities {
		if labels.Holds(wire.TierThirdParty, grants, loc, wire.LabelPrivate) {
			t.Errorf("third-party with every grant and %s holds private", loc)
		}
	}
	for _, tier := range []wire.Tier{wire.TierInternal, wire.TierPrivate} {
		if labels.Holds(tier, grants, wire.LocalityNetwork, wire.LabelPrivate) {
			t.Errorf("%s with network locality holds private", tier)
		}
		if !labels.Holds(tier, grants, wire.LocalityLocalVerified, wire.LabelPrivate) {
			t.Errorf("%s with prompt.private and local-verified does not hold private", tier)
		}
	}
}

// An unknown tier or label is refused, and an unknown locality is not
// local-verified.
func TestLabelsUnknownRefused(t *testing.T) {
	cases := []struct {
		tier wire.Tier
		loc  wire.Locality
		l    wire.Label
	}{
		{"", wire.LocalityLocalVerified, wire.LabelPrompt},
		{"kernel", wire.LocalityLocalVerified, wire.LabelPrompt},
		{wire.TierInternal, "", wire.LabelPrivate},
		{wire.TierInternal, "sandboxed", wire.LabelPrivate},
		{wire.TierInternal, wire.LocalityLocalVerified, ""},
		{wire.TierInternal, wire.LocalityLocalVerified, "secret"},
	}
	all := append(slices.Clone(grants), "other.grant")
	for _, c := range cases {
		if labels.Holds(c.tier, all, c.loc, c.l) {
			t.Errorf("Holds(%q, all, %q, %q) = true, want false", c.tier, c.loc, c.l)
		}
	}
}
