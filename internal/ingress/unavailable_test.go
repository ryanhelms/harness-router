package ingress_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
)

// /v1/models lists only text generation models, so an unlinked first-party
// image model (Unavailable) is never offered to a harness.
func TestModelListOmitsUnavailableImageModels(t *testing.T) {
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	config.RestoreGeneratorCatalog(config.GeneratorCatalog{})
	models := map[string]config.Model{
		"text":              backend("http://127.0.0.1:11434", "ollama"),
		"voter":             {URL: "http://127.0.0.1:11434", Protocol: "systemone", Model: "tev1:4b", Local: true},
		config.MingModelID:  config.MingModel(),
		config.Flux3ModelID: config.Flux3Model(),
	}
	_, front := system(t, models, "text")
	req, err := http.NewRequest(http.MethodGet, front.URL+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-bearer")
	res, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body struct{ Data []struct{ ID string } }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != 200 {
		t.Fatal("unexpected catalog", res.StatusCode, err)
	}
	var ids []string
	for _, m := range body.Data {
		ids = append(ids, m.ID)
	}
	if !slices.Contains(ids, "text") || slices.Contains(ids, config.MingModelID) || slices.Contains(ids, config.Flux3ModelID) {
		t.Fatalf("listed %q", ids)
	}
}
