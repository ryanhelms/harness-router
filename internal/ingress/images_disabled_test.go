package ingress_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/config/configtest"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/telemetry"
)

// imagesOffServer serves a verified provider-first home with a text model
// and a local voter; with images, it also holds mlx/ming and an enabled
// image-generation work type. The server has no images contribution: no
// jobs operation and no panel.
func imagesOffServer(t *testing.T, images bool) *httptest.Server {
	t.Helper()
	c := config.Unconfigured()
	c.Models["text"] = backend("http://127.0.0.1:11434", "ollama")
	c.Models["voter"] = config.Model{URL: "http://127.0.0.1:11434", Protocol: "systemone", Model: "tev1:4b", Local: true}
	c.Decision = []string{"voter"}
	if images {
		c.Models[config.MingModelID] = config.MingModel()
		c.WorkTypes = []config.WorkType{{ID: "image-generation", Name: "Image generation", Description: "Draw an image.", Enabled: true,
			Capability: config.ImageGeneration, Candidates: []config.WorkCandidate{{Model: config.MingModelID}}}}
	}
	home := t.TempDir()
	store := fixtureConfig(t, home, c)
	log, err := telemetry.Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	api := ingress.New(store, home, "test-bearer", log)
	t.Cleanup(api.Close)
	front := httptest.NewServer(api)
	t.Cleanup(front.Close)
	return front
}

func imagesOffRequest(t *testing.T, front *httptest.Server, method, path, body string, bearer bool) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, front.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer {
		req.Header.Set("Authorization", "Bearer test-bearer")
	}
	res, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, raw
}

// modelIDs is the /v1/models list.
func modelIDs(t *testing.T, front *httptest.Server) []string {
	t.Helper()
	status, raw := imagesOffRequest(t, front, http.MethodGet, "/v1/models", "", true)
	var body struct {
		Object string
		Data   []struct{ ID, Object string }
	}
	if err := json.Unmarshal(raw, &body); err != nil || status != 200 || body.Object != "list" {
		t.Fatalf("/v1/models: HTTP %d %s %v", status, raw, err)
	}
	var ids []string
	for _, m := range body.Data {
		ids = append(ids, m.ID)
	}
	return ids
}

// A server with no images contribution answers jobs with 503, has no job
// page or job API, and lists the same models it lists with images built or
// with no image work type.
func TestImagesDisabledIngress(t *testing.T) {
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	config.RestoreGeneratorCatalog(config.GeneratorCatalog{}) // images is not built
	front := imagesOffServer(t, true)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwdJSON, _ := json.Marshal(cwd)
	for _, action := range []string{"list", "get", "cancel", "retry"} {
		status, raw := imagesOffRequest(t, front, http.MethodPost, "/_router/operate",
			`{"cwd":`+string(cwdJSON)+`,"command":"jobs","action":"`+action+`","arguments":{}}`, true)
		var p struct{ Error struct{ Message string } }
		if err := json.Unmarshal(raw, &p); err != nil || status != 503 || p.Error.Message != "images is disabled" {
			t.Fatalf("jobs %s without images: HTTP %d %s", action, status, raw)
		}
	}
	for _, path := range []string{"/api/jobs", "/api/jobs/" + strings.Repeat("a", 32), "/api/jobs/" + strings.Repeat("a", 32) + "/image", "/job.html"} {
		for _, bearer := range []bool{false, true} {
			if status, raw := imagesOffRequest(t, front, http.MethodGet, path, "", bearer); status != 404 {
				t.Fatalf("%s without images: HTTP %d %s", path, status, raw)
			}
		}
	}

	unbuilt := modelIDs(t, front)
	if !slices.Contains(unbuilt, "text") || slices.Contains(unbuilt, config.MingModelID) || slices.Contains(unbuilt, "image-generation") {
		t.Fatalf("/v1/models without images: %q", unbuilt)
	}
	if plain := modelIDs(t, imagesOffServer(t, false)); !slices.Equal(unbuilt, plain) {
		t.Fatalf("/v1/models without images %q, with no image work type %q", unbuilt, plain)
	}
	configtest.RegisterImageFixtures(t)
	if built := modelIDs(t, imagesOffServer(t, true)); !slices.Equal(unbuilt, built) {
		t.Fatalf("/v1/models without images %q, with images built %q", unbuilt, built)
	}
}
