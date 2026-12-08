package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHeadlessDecisionSetupValidatesAndPublishes(t *testing.T) {
	home := t.TempDir()
	store := new(Store)
	view, err := store.DecisionPolicyView(home)
	if err != nil || view.Revision != UnconfiguredRevision || view.SetupVerified {
		t.Fatalf("fresh snapshot = %+v, %v", view, err)
	}
	policy := DecisionPolicy{
		Models: []string{"local-voter"}, MinConfidence: .65, TimeoutMS: 1500,
		Definitions: map[string]Model{"local-voter": {Protocol: "systemone", Model: "tev1:4b", URL: "http://127.0.0.1:11434", Local: true}},
	}
	if _, err := store.PreviewDecisionPolicy(home, view.Revision, policy); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDecisionPolicy(home, view.Revision, policy, func(*Config) error { return errors.New("probe failed") }, nil); !errors.Is(err, ErrDecisionVerification) {
		t.Fatalf("failed probe returned %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("preview or failed verification wrote the configuration: %v", err)
	}
	if err := store.SaveDecisionPolicy(home, view.Revision, policy, func(*Config) error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	view, err = store.DecisionPolicyView(home)
	if err != nil || !view.SetupVerified || view.Revision == UnconfiguredRevision || len(view.DecisionModels) != 1 || view.DecisionModels[0] != "local-voter" {
		t.Fatalf("setup snapshot = %+v, %v", view, err)
	}
	if _, err := store.PreviewDecisionPolicy(home, UnconfiguredRevision, policy); !errors.Is(err, ErrRoutingConflict) {
		t.Fatalf("stale revision returned %v", err)
	}
}
