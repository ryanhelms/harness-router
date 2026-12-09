//go:build !no_images

package main

// Characterization tests for the image CLI and configuration (C2 Phase 1).
// Do not edit the assertions here to make a later phase pass. Change
// images_fixture_test.go instead; any assertion change must name a
// compatibility decision in plans/plugin-architecture/decisions.md.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

const reservedImageConfig = `models:
  voter: {model: fake-voter, protocol: systemone, url: "http://127.0.0.1:1", local: true}
  mlx/ming: {model: amarck/Ming-Image-0.2-Design-MLX, protocol: ming, local: true}
  mlx/flux3-klein: {model: VisualInference/FLUX-3-Image-Klein-MLX-8bit, protocol: flux3, local: true}
decision_models: [voter]
work_types:
  - id: image-generation
    name: Image generation
    description: Draw an image.
    capability: image.generate
    enabled: true
    candidates: [{model: mlx/ming}, {model: mlx/flux3-klein}]
`

const operatorImageConfig = `models:
  voter: {model: fake-voter, protocol: systemone, url: "http://127.0.0.1:1", local: true}
  mlx/ming: {model: amarck/Ming-Image-0.2-Design-MLX, protocol: ming, local: true}
decision_models: [voter]
work_types:
  - id: image-generation
    name: Studio art
    description: The operator's own image description.
    capability: image.generate
    enabled: false
    positive_examples: [Draw the moon., Paint our office.]
    negative_examples: [Explain the moon.]
    candidates: [{model: mlx/ming}]
`

const voterOnlyConfig = `models:
  voter: {model: fake-voter, protocol: systemone, url: "http://127.0.0.1:1", local: true}
decision_models: [voter]
`

func readConfigYAML(t *testing.T, home string) ([]byte, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err = yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return raw, v
}

func imageWorkTypeYAML(t *testing.T, cfg map[string]any) map[string]any {
	t.Helper()
	types, _ := cfg["work_types"].([]any)
	for _, w := range types {
		if m, _ := w.(map[string]any); m["id"] == "image-generation" {
			return m
		}
	}
	t.Fatalf("no image-generation work type in %v", cfg)
	return nil
}

func TestCharacterizationReservedImageModelsLoad(t *testing.T) {
	home := writeVerifiedHome(t, reservedImageConfig)
	if err := loadHome(home); err != nil {
		t.Fatalf("config with mlx/ming and mlx/flux3-klein: %v", err)
	}
	s := serveHome(t, home)
	status, raw := s.dashboardGet(t, "/api/work-types")
	if status != 200 {
		t.Fatalf("/api/work-types HTTP %d: %s", status, raw)
	}
	var snapshot struct {
		WorkTypes []struct {
			ID         string `json:"id"`
			Capability string `json:"capability"`
		} `json:"work_types"`
		Models []struct {
			ID          string `json:"id"`
			Model       string `json:"model"`
			Local       bool   `json:"local"`
			Capability  string `json:"capability"`
			ImageWorker *struct {
				Version     int    `json:"version"`
				ID          string `json:"id"`
				Protocol    string `json:"protocol"`
				WireModel   string `json:"wire_model"`
				SquareSizes []int  `json:"square_sizes"`
			} `json:"image_worker"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.WorkTypes) != 1 || snapshot.WorkTypes[0].ID != "image-generation" || snapshot.WorkTypes[0].Capability != "image.generate" {
		t.Fatalf("work types %s", raw)
	}
	want := map[string][2]string{"mlx/ming": {"ming", "amarck/Ming-Image-0.2-Design-MLX"}, "mlx/flux3-klein": {"flux3", "VisualInference/FLUX-3-Image-Klein-MLX-8bit"}}
	seen := 0
	for _, m := range snapshot.Models {
		w, ok := want[m.ID]
		if !ok {
			continue
		}
		seen++
		if m.ImageWorker == nil || m.Capability != "image.generate" || !m.Local || m.Model != w[1] ||
			m.ImageWorker.Version != 1 || m.ImageWorker.ID != m.ID || m.ImageWorker.Protocol != w[0] || m.ImageWorker.WireModel != w[1] ||
			!reflect.DeepEqual(m.ImageWorker.SquareSizes, []int{1024, 2048}) {
			t.Fatalf("image model summary %s: %s", m.ID, raw)
		}
	}
	if seen != 2 {
		t.Fatalf("image models missing from the summary: %s", raw)
	}
}

func TestCharacterizationEnableImagesKeepsOperatorChoices(t *testing.T) {
	home := writeVerifiedHome(t, operatorImageConfig)
	_, before := readConfigYAML(t, home)
	if err := runEnableImages(home, "flux3"); err != nil {
		t.Fatal(err)
	}
	raw, after := readConfigYAML(t, home)
	w, prior := imageWorkTypeYAML(t, after), imageWorkTypeYAML(t, before)
	for _, k := range []string{"name", "description", "capability", "enabled", "positive_examples", "negative_examples"} {
		if !reflect.DeepEqual(w[k], prior[k]) {
			t.Fatalf("enable-images changed %s: %v -> %v", k, prior[k], w[k])
		}
	}
	if w["enabled"] != false {
		t.Fatalf("enable-images enabled a disabled work type: %s", raw)
	}
	if !reflect.DeepEqual(w["candidates"], []any{map[string]any{"model": "mlx/flux3-klein"}}) {
		t.Fatalf("candidates %v", w["candidates"])
	}
	models, _ := after["models"].(map[string]any)
	flux, _ := models["mlx/flux3-klein"].(map[string]any)
	if flux["model"] != "VisualInference/FLUX-3-Image-Klein-MLX-8bit" || flux["protocol"] != "flux3" || flux["local"] != true || models["mlx/ming"] == nil {
		t.Fatalf("registered models %v", models)
	}
	// Re-running without --model keeps the current selection byte for byte.
	if err := runEnableImages(home, ""); err != nil {
		t.Fatal(err)
	}
	if again, _ := readConfigYAML(t, home); !bytes.Equal(raw, again) {
		t.Fatal("enable-images without --model rewrote config.yaml")
	}
	if err := loadHome(home); err != nil {
		t.Fatal(err)
	}
}

func TestCharacterizationEnableImagesSeedsWorkType(t *testing.T) {
	home := writeVerifiedHome(t, voterOnlyConfig)
	if err := runEnableImages(home, ""); err != nil {
		t.Fatal(err)
	}
	_, cfg := readConfigYAML(t, home)
	w := imageWorkTypeYAML(t, cfg)
	examples, _ := w["positive_examples"].([]any)
	if w["name"] != "Image generation" || w["capability"] != "image.generate" || w["enabled"] != true || len(examples) != 5 || examples[0] != "Draw a fox reading a book." ||
		!reflect.DeepEqual(w["candidates"], []any{map[string]any{"model": "mlx/ming"}}) {
		t.Fatalf("seeded work type %v", w)
	}
	models, _ := cfg["models"].(map[string]any)
	if ming, _ := models["mlx/ming"].(map[string]any); ming["protocol"] != "ming" || ming["model"] != "amarck/Ming-Image-0.2-Design-MLX" || ming["local"] != true {
		t.Fatalf("registered models %v", models)
	}
}

// The rules preview has no availability hook: an image candidate is eligible
// with unknown readiness, and the decision is pending.
func TestCharacterizationRulesPreviewImageReadiness(t *testing.T) {
	home := writeVerifiedHome(t, reservedImageConfig)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	view, err := runRulesCommand(t, home, cwd, "get", "")
	if err != nil {
		t.Fatal(err)
	}
	revision, _ := view["revision"].(string)
	input, _ := json.Marshal(map[string]any{"revision": revision, "rules": []any{}, "prompt": "Draw a blue fox."})
	result, err := runRulesCommand(t, home, cwd, "preview", string(input))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := result["decision"].(map[string]any)
	if d["worker_readiness"] != "unknown" || d["reason"] != "Eligible image candidate; worker readiness and decision pending" ||
		d["destination"] != "pending" || d["stage"] != "B" || d["private"] != false ||
		!reflect.DeepEqual(d["eligible_models"], []any{"mlx/ming", "mlx/flux3-klein"}) {
		t.Fatalf("preview decision %v", d)
	}
	// A coding prompt is not an image candidate in the preview either.
	input, _ = json.Marshal(map[string]any{"revision": revision, "rules": []any{}, "prompt": "Write code to generate thumbnails."})
	if result, err = runRulesCommand(t, home, cwd, "preview", string(input)); err != nil {
		t.Fatal(err)
	}
	if d, _ = result["decision"].(map[string]any); d["destination"] != "provider" || d["worker_readiness"] != "" {
		t.Fatalf("coding preview decision %v", d)
	}
}
