//go:build !no_images && (darwin || linux)

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
)

// A native image turn queues one job in the images plugin's queue, replays
// it for the same request ID, and links it with a receipt scoped to that
// job. It runs through the daemon's composition (moved from media in C2
// Phase 10); the fake workers stand in for Ming and FLUX3, whose IDs take
// no fake backend.
func TestNativeImageSubmissionReplayAndScopedReceipt(t *testing.T) {
	t.Run("Worker", func(t *testing.T) { nativeImageReceipt(t, fakeImageID, false) })
	t.Run("SecondWorker", func(t *testing.T) { nativeImageReceipt(t, fakeImageSmallID, false) })
	t.Run("WorkerFailure", func(t *testing.T) { nativeImageReceipt(t, fakeImageID, true) })
}

func nativeImageReceipt(t *testing.T, modelID string, failRender bool) {
	// The only decision model is remote: the turn is not private.
	s := newImageServer(t, imageServerOptions{remoteVoter: true, candidates: []string{modelID}})
	workspace := s.Workspace
	finish := holdFakeImageRenders(t)
	setFakeImageFail(failRender)
	queue := s.images.Manager()
	submit := func(prompt string) ingress.NativeResult {
		t.Helper()
		status, raw := s.do(t, http.MethodPost, "/_router/native-turn", s.bearer(), ingress.NativeTurn{Version: 1, Harness: "codex", Cwd: workspace, Prompt: prompt, RequestID: "stable-harness-submission"})
		var result ingress.NativeResult
		if err := json.Unmarshal(raw, &result); err != nil || status != 200 || result.Version != 1 {
			t.Fatal("invalid native response", status, err)
		}
		return result
	}
	const prompt = "Draw a blue fox."
	first := submit(prompt)
	if first.Action != "local" || len(first.JobID) != 32 || first.JobURL == "" {
		t.Fatal("missing local job receipt", first)
	}
	waitFor(t, "the worker to start", func() bool { return fakeImageRenders() > 0 })
	again := submit(prompt)
	if again.Action != "local" || again.JobID != first.JobID {
		t.Fatal("duplicate submission failed to reuse the accepted job")
	}
	conflict := submit("Draw a green fox.")
	if conflict.Action != "block" || conflict.JobID != "" || fakeImageRenders() != 1 {
		t.Fatal("conflicting replay did not block", conflict)
	}
	list, err := queue.List(workspace)
	if err != nil || len(list) != 1 || list[0].Model != modelID || list[0].WorkType != fakeImageType {
		t.Fatal("wrong queued records", list, err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = queue.Get(other, first.JobID); !errors.Is(err, media.ErrNotFound) {
		t.Fatal("receipt discoverable in another workspace", err)
	}
	link, err := url.Parse(first.JobURL)
	if err != nil || link.Path != "/job.html" {
		t.Fatal("invalid dashboard link", err)
	}
	keys, err := url.ParseQuery(link.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	receipt := keys.Get("receipt")
	if receipt == "" {
		t.Fatal("missing scoped credential")
	}
	get := func(path string, want int) {
		t.Helper()
		status, raw := s.do(t, http.MethodGet, path, http.Header{"X-Harness-Router-Receipt": {receipt}}, nil)
		if status != want || bytes.Contains(raw, []byte(prompt)) {
			t.Fatal("invalid receipt access or prompt disclosure", path, status)
		}
	}
	get("/api/jobs/"+first.JobID, 200)
	get("/api/jobs/"+strings.Repeat("a", 32), 401)
	get("/api/work-types", 401)
	finish()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := queue.Get(workspace, first.JobID)
		if err != nil {
			t.Fatal(err)
		}
		if failRender && j.Status == "failed" {
			if j.Error != "Local image generation failed." || j.Artifact != "" {
				t.Fatal("incorrect failed job receipt", j)
			}
			if _, err := queue.OpenArtifact(workspace, j.ID); !errors.Is(err, media.ErrNotFound) {
				t.Fatal("failed job exposed output")
			}
			// A queue failure after the vote must block the turn.
			queue.Close()
			if result := submit(prompt); result.Action != "block" || result.JobID != "" {
				t.Fatal("queue refusal did not block", result)
			}
			return
		}
		if j.Status == "succeeded" {
			if failRender {
				t.Fatal("worker failure produced an artifact")
			}
			break
		}
		if j.Status == "failed" || time.Now().After(deadline) {
			t.Fatal("PNG job did not complete", j.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if third := submit(prompt); third.Action != "local" || third.JobID != first.JobID || fakeImageRenders() != 1 {
		t.Fatal("completed replay regenerated the image")
	}
	f, err := queue.OpenArtifact(workspace, first.JobID)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	spec, err := png.DecodeConfig(f)
	if err != nil || spec.Width != 1024 || spec.Height != 1024 {
		t.Fatal("invalid PNG", spec, err)
	}
	// The voter answered only votes and model checks.
	for path := range s.voter.snapshot() {
		if path != "/v1/systemone" && path != "/api/show" {
			t.Fatalf("unexpected model call %s", path)
		}
	}
}
