package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"gopkg.in/yaml.v3"
)

// A conflict from the policy backend reaches the dashboard as today's 409:
// while another transaction holds the backend, a decision save neither
// probes the model nor changes the policy or the running store.
func TestDashboardDecisionSaveMapsBackendConflict(t *testing.T) {
	s, _, host, client := testDashboard(t)
	home := t.TempDir()
	store := new(config.Store)
	raw, err := yaml.Marshal(config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(home); err != nil {
		t.Fatal(err)
	}
	s.WithRouting(store, home)
	view := login(t, s, host, client, t.TempDir())
	const path = "/api/decision-settings"
	var before config.DecisionPolicySnapshot
	if err := json.Unmarshal(readView(t, client, host.URL+path, view, 200), &before); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected probe", 500)
	}))
	defer up.Close()
	min, timeout := .75, 2200
	submission := decisionSubmission{Revision: before.Revision, Models: []dashboardDecisionModel{{Provider: "systemone", Model: "fixture", URL: up.URL, APIKey: "fixture-upstream-key", ID: "evaluation"}}, Confidence: &min, TimeoutMS: &timeout}
	data, err := json.Marshal(submission)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := store.Backend(home).Begin(context.Background(), config.PolicyKey)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	active := store.Load()
	r, err := http.NewRequest(http.MethodPut, host.URL+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Origin", host.URL)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Harness-Router-View", view)
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("decision save during a backend conflict: status=%d body=%s, want 409", resp.StatusCode, body)
	}
	if hits.Load() != 0 || store.Load() != active {
		t.Fatal("a conflicting decision save probed the model or published a policy")
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(b, raw) {
		t.Fatal("a conflicting decision save changed the policy", err)
	}
	if _, err := os.Lstat(filepath.Join(home, config.SetupFile)); !os.IsNotExist(err) {
		t.Fatalf("a conflicting decision save wrote a setup receipt: %v", err)
	}
}
