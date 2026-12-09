//go:build !no_images

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/egress"
)

// dashboardHeaders opens a workspace dashboard session and returns the
// headers its API calls need.
func (s *imageServer) dashboardHeaders(t *testing.T) http.Header {
	t.Helper()
	status, raw := s.do(t, http.MethodPost, "/_router/ui/ticket", s.bearer(), map[string]any{"cwd": s.Workspace})
	if status != 200 {
		t.Fatalf("ticket HTTP %d: %s", status, raw)
	}
	ticket, _ := decodeObject(t, raw)["ticket"].(string)
	b, _ := json.Marshal(map[string]string{"ticket": ticket})
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/_router/ui/exchange", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	exchanged, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("exchange HTTP %d: %s", res.StatusCode, exchanged)
	}
	view, _ := decodeObject(t, exchanged)["view"].(string)
	h := http.Header{"X-Harness-Router-View": {view}, "Origin": {s.URL}}
	for _, c := range res.Cookies() {
		h.Add("Cookie", c.Name+"="+c.Value)
	}
	return h
}

// The dashboard's "try a prompt" engine uses the server's admitters: an
// image work type is eligible when its worker is ready, and not when it is
// unready (C2 Phase 7 replaced the copied availability check).
func TestDashboardTryPromptAdmitsImageWorkType(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	h := s.dashboardHeaders(t)
	status, raw := s.do(t, http.MethodGet, "/api/work-types", h, nil)
	if status != 200 {
		t.Fatalf("work types HTTP %d: %s", status, raw)
	}
	var snap struct {
		Revision  string            `json:"revision"`
		WorkTypes []json.RawMessage `json:"work_types"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	try := func() map[string]any {
		t.Helper()
		status, raw := s.do(t, http.MethodPost, "/api/work-types/try", h, map[string]any{"revision": snap.Revision, "work_types": snap.WorkTypes, "prompt": "Draw a blue fox."})
		if status != 200 {
			t.Fatalf("try HTTP %d: %s", status, raw)
		}
		return decodeObject(t, raw)
	}
	if d := try(); d["destination"] != "local" || d["work_type"] != fakeImageType || d["model"] != fakeImageID {
		t.Fatalf("ready worker: %v", d)
	}
	setFakeImageReady(false)
	if d := try(); d["destination"] != "provider" || d["model"] != "" {
		t.Fatalf("unready worker: %v", d)
	}
}

// The binary links the images voter hint: the voter's question for an image
// work type carries it, not the text hint (egress TestVoterPromptUnchanged
// pins the full body).
func TestBinaryLinksImagesVoterHint(t *testing.T) {
	var body string
	v := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		io.WriteString(w, `{"answers":{"work_0":{"noul":0.9}}}`)
	}))
	defer v.Close()
	c := egress.NewForHome(t.TempDir())
	defer c.HTTP.CloseIdleConnections()
	art := config.WorkType{ID: "art", Name: "Art", Description: "Create an illustration.", Capability: config.ImageGeneration, Enabled: true, Candidates: []config.WorkCandidate{{Model: config.MingModelID}}}
	if _, err := c.ScoreWorkTypes(context.Background(), config.Model{URL: v.URL, Protocol: "systemone", Model: "fixture"}, []config.WorkType{art}, "Draw a fox.", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "The user wants a newly rendered image as the answer.") || strings.Contains(body, "The user wants a standalone text answer.") {
		t.Fatalf("voter body %s", body)
	}
}
