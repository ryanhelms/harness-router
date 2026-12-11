package main

// These tests build with and without -tags no_images: they prove that a
// router with the images plugin off, or not built, still routes
// provider-first.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/telemetry"
)

// imagesLinked reports whether this build links the images plugin.
func imagesLinked(home string) bool {
	return slices.ContainsFunc(linkedPlugins(home), func(p linkedPlugin) bool { return p.ID == "images" })
}

// optionalImagesVoter is a local System One voter that answers every
// question with the same score. scored counts the prompts it scores.
func optionalImagesVoter(t *testing.T) (srv *httptest.Server, scored *atomic.Int32) {
	t.Helper()
	scored = new(atomic.Int32)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			io.WriteString(w, `{"model_info":{"general.architecture":"test"},"capabilities":["decision"]}`)
		case "/v1/systemone":
			scored.Add(1)
			var body struct {
				Questions map[string]json.RawMessage `json:"questions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad request", 400)
				return
			}
			answers := map[string]any{}
			for k := range body.Questions {
				answers[k] = map[string]any{"type": "noul", "noul": 0.99}
			}
			json.NewEncoder(w).Encode(map[string]any{"answers": answers})
		default:
			http.Error(w, "unexpected path", 404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, scored
}

// optionalImagesServer composes a router over a verified home with policy
// as its config.yaml, the way serve does, and serves it.
func optionalImagesServer(t *testing.T, policy string) (*httptest.Server, string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.CompleteSetup(home, "", config.Model{}, func(c *config.Config) error { return c.Validate() }); err != nil {
		t.Fatal(err)
	}
	c, err := compose(context.Background(), home, linkedPlugins(home))
	if err != nil {
		t.Fatalf("the daemon does not start: %v", err)
	}
	t.Cleanup(c.Close)
	log, err := telemetry.Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	api := c.server(home, "optional-token", log)
	t.Cleanup(api.Close)
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	api.DashboardURL = srv.URL
	return srv, home
}

// postRouter posts body to a router path with the router token.
func postRouter(t *testing.T, srv *httptest.Server, path string, body any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer optional-token")
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("%s: HTTP %d %s", path, res.StatusCode, out)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("%s: %q: %v", path, out, err)
	}
	return v
}

// routeOutcome is what a route and a native turn decide for a prompt,
// without the fields that change per request.
func routeOutcome(t *testing.T, srv *httptest.Server, cwd, prompt, requestID string) map[string]any {
	t.Helper()
	decision := postRouter(t, srv, "/_router/test-route", map[string]any{"prompt": prompt, "cwd": cwd, "harness": "codex"})
	turn := postRouter(t, srv, "/_router/native-turn", map[string]any{
		"schema_version": 1, "harness": "codex", "cwd": cwd, "prompt": prompt, "request_id": requestID,
	})
	delete(decision, "decision_ms") // timing
	return map[string]any{"decision": decision, "turn": turn}
}

const optionalImagesBase = `models:
  voter: {model: fake-voter, protocol: systemone, url: "VOTER", local: true}
  mlx/ming: {model: amarck/Ming-Image-0.2-Design-MLX, protocol: ming, local: true}
decision_models: [voter]
routing_mode: provider_first
`

const optionalImagesWork = `work_types:
  - id: image-generation
    name: Image generation
    description: Draw an image.
    capability: image.generate
    enabled: true
    candidates: [{model: mlx/ming}]
`

// With plugins.disabled: [images], or in a build without images, a home
// with mlx/ming and an enabled image-generation work type loads, an image
// prompt routes exactly as it does with no image work type, text routing
// is unchanged, and doctor reports images disabled.
func TestImagesDisabledKeepsProviderFirst(t *testing.T) {
	voter, scored := optionalImagesVoter(t)
	base := strings.Replace(optionalImagesBase, "VOTER", voter.URL, 1)
	off, offHome := optionalImagesServer(t, base+optionalImagesWork+"plugins:\n  disabled: [images]\n")
	cfg, err := load(offHome)
	if err != nil {
		t.Fatal(err)
	}
	if w := cfg.Load().WorkTypes; len(w) != 1 || !w[0].Enabled || w[0].Capability != config.ImageGeneration {
		t.Fatalf("work types %+v", w)
	}
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	offImage := routeOutcome(t, off, cwd, "Draw a blue fox.", "optional-image-1")
	offText := routeOutcome(t, off, cwd, "Explain how a fox hunts.", "optional-text-1")
	if offImage["turn"].(map[string]any)["action"] != "provider" {
		t.Fatalf("an image prompt with images off did not continue on the provider: %v", offImage)
	}
	if _, ok := offImage["turn"].(map[string]any)["job_id"]; ok {
		t.Fatalf("images is off but queued a job: %v", offImage)
	}
	offScored := scored.Swap(0)

	// The reference: the same home with no image work type, and images on
	// where it is built.
	plain, _ := optionalImagesServer(t, base)
	plainImage := routeOutcome(t, plain, cwd, "Draw a blue fox.", "optional-image-1")
	plainText := routeOutcome(t, plain, cwd, "Explain how a fox hunts.", "optional-text-1")
	if n := scored.Load(); n != offScored {
		t.Errorf("the voter scored %d prompts with images off and %d with no image work type", offScored, n)
	}
	if !reflect.DeepEqual(offImage, plainImage) {
		t.Errorf("image prompt with images off:\n%v\nwith no image work type:\n%v", offImage, plainImage)
	}
	if !reflect.DeepEqual(offText, plainText) {
		t.Errorf("text prompt with images off:\n%v\nwith no image work type:\n%v", offText, plainText)
	}

	report, err := doctorPlugins(context.Background(), offHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Disabled) != 1 || report.Disabled[0].ID != "images" || report.Disabled[0].Linked != imagesLinked(offHome) {
		t.Fatalf("doctor plugins %+v", report)
	}
	if lines := strings.Join(report.lines(), "\n"); !strings.Contains(lines, "Plugin images is disabled") {
		t.Fatalf("doctor says %q", lines)
	}
	if raw, err := json.Marshal(report); err != nil || !strings.Contains(string(raw), `"id":"images"`) {
		t.Fatalf("doctor --json plugins %s %v", raw, err)
	}
	// A home that disables nothing reports nothing.
	plainReport, err := doctorPlugins(context.Background(), writeHome(t, config.Unconfigured(), ""))
	if err != nil || len(plainReport.Disabled) != 0 || len(plainReport.Lost) != 0 || len(plainReport.lines()) != 0 {
		t.Fatalf("doctor plugins with nothing disabled: %+v %v", plainReport, err)
	}
}
