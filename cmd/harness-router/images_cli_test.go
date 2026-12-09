//go:build !no_images

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// enable-images refuses a home whose plugins: settings disable images, and
// leaves config.yaml as it was.
func TestEnableImagesDisabled(t *testing.T) {
	home := writeVerifiedHome(t, voterOnlyConfig+"plugins:\n  disabled: [images]\n")
	before, _ := readConfigYAML(t, home)
	err := enableImages(home, nil)
	if err == nil || !strings.Contains(err.Error(), "plugins.disabled") {
		t.Fatalf("enable-images with images disabled: %v", err)
	}
	if after, _ := readConfigYAML(t, home); !bytes.Equal(before, after) {
		t.Fatal("enable-images rewrote config.yaml with images disabled")
	}
	// The same home without the setting registers the work type as today.
	enabled := writeVerifiedHome(t, voterOnlyConfig)
	if err := runEnableImages(enabled, ""); err != nil {
		t.Fatal(err)
	}
	if _, cfg := readConfigYAML(t, enabled); imageWorkTypeYAML(t, cfg) == nil {
		t.Fatal("enable-images registered no image work type")
	}
}

// config try routes an image prompt through the images admitter, with the
// worker readiness media reports for the home, and builds no job queue:
// config_command.go does not import media.
func TestConfigTryNoMedia(t *testing.T) {
	// No server: the try uses the admitter the CLI process's init sets.
	registerFakeImageWorkers(t)
	voter := newFakeVoter(t, 0.99)
	home := writeVerifiedHome(t, `models:
  voter: {model: fake-voter, protocol: systemone, url: "`+voter.srv.URL+`", local: true}
  `+fakeImageID+`: {model: test/fake-image-wire, protocol: fakeimg, local: true}
decision_models: [voter]
work_types:
  - id: `+fakeImageType+`
    name: Image generation
    description: Draw an image.
    capability: image.generate
    enabled: true
    candidates: [{model: `+fakeImageID+`}]
`)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	try := func() map[string]any {
		t.Helper()
		prior, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chdir(cwd); err != nil {
			t.Fatal(err)
		}
		defer os.Chdir(prior)
		var out bytes.Buffer
		if err := configCommand(context.Background(), home, []string{"try"}, strings.NewReader(`{"prompt":"Draw a fox reading a book."}`), &out); err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := try(); got["work_type"] != fakeImageType || got["model"] != fakeImageID {
		t.Fatalf("config try with a ready worker: %v", got)
	}
	setFakeImageReady(false)
	if got := try(); got["model"] == fakeImageID {
		t.Fatalf("config try selected a worker that is not ready: %v", got)
	}

	f, err := parser.ParseFile(token.NewFileSet(), "config_command.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range f.Imports {
		if path, _ := strconv.Unquote(spec.Path.Value); strings.Contains(path, "internal/plugins/") {
			t.Fatalf("config_command.go imports %s", path)
		}
	}
}
