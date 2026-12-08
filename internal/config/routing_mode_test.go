package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRoutingModeLegacyAndExplicitPolicies(t *testing.T) {
	for _, tc := range []struct {
		name, declaration string
		tierFirst         bool
	}{
		{"legacy file", "", false},
		{"explicit provider", "routing_mode: provider_first\n", false},
		{"explicit tiers", "routing_mode: tier_first\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := editorConfig + tc.declaration
			s, home, path := routingFixture(t, raw)
			if s.Load().TierFirst() != tc.tierFirst {
				t.Fatalf("unexpected mode %q", s.Load().RoutingMode)
			}
			workspace := filepath.Join(home, "workspace")
			snap, err := s.RoutingFor(home, workspace)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.SaveRoutingFor(home, workspace, snap.Revision, snap.RoutingSettings); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != raw {
				t.Fatal("loading or saving an unchanged draft altered the file", err)
			}
			snap.Tiers["coding"] = []string{"local"}
			snap, err = s.SaveRoutingFor(home, workspace, snap.Revision, snap.RoutingSettings)
			if err != nil || s.Load().ForWorkspace(workspace).TierFirst() != tc.tierFirst {
				t.Fatal("workspace edit lost global routing policy", err)
			}
			b, err = json.Marshal(snap.RoutingSettings)
			var editable map[string]json.RawMessage
			if err != nil || json.Unmarshal(b, &editable) != nil || editable["routing_mode"] != nil {
				t.Fatal("mode is present in editable draft settings", err)
			}
			if err = s.Reload(home); err != nil || s.Load().ForWorkspace(workspace).TierFirst() != tc.tierFirst {
				t.Fatal("reload changed the routing policy", err)
			}
		})
	}
}

func TestUnknownRoutingModeRejectsReload(t *testing.T) {
	s, home, path := routingFixture(t, editorConfig)
	previous := s.Load()
	if err := os.WriteFile(path, []byte(editorConfig+"routing_mode: other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err == nil || s.Load() != previous {
		t.Fatal("invalid routing_mode replaced active config", err)
	}
}
