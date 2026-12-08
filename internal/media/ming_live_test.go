//go:build darwin && arm64

package media

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt in only on a machine with an installed MLX worker. The private router
// home in this environment variable is also the destination for review images.
func TestRealMingImages(t *testing.T) {
	home := os.Getenv("HARNESS_ROUTER_VERIFY_MING")
	if home == "" {
		t.Skip("set HARNESS_ROUTER_VERIFY_MING to the installed router home")
	}
	m := New(home)
	if !m.Ready() {
		t.Fatal("worker not installed")
	}
	defer m.Close()
	base := filepath.Join(home, "media", "verification")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	w, err := os.MkdirTemp(base, "ming-")
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(w)
	if err != nil {
		t.Fatal(err)
	}
	type measurement struct {
		Seconds      float64 `json:"seconds"`
		MLXPeakBytes int64   `json:"mlx_peak_bytes"`
	}
	timings := make(chan measurement, 1)
	m.run = func(ctx context.Context, req Request, dest io.Writer) error {
		cmd, err := m.command(ctx, req)
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, "MING_MEASURE=1")
		var stats bytes.Buffer
		cmd.Stdout = dest
		cmd.Stderr = &stats
		if err = cmd.Run(); err != nil {
			t.Log(stats.String())
			return err
		}
		lines := bytes.Split(bytes.TrimSpace(stats.Bytes()), []byte{'\n'})
		var measure measurement
		if err = json.Unmarshal(lines[len(lines)-1], &measure); err != nil {
			return err
		}
		timings <- measure
		return nil
	}
	type result struct {
		Size        int     `json:"size"`
		Fixture     string  `json:"fixture"`
		Artifact    string  `json:"artifact"`
		Prompt      string  `json:"prompt"`
		WallSeconds float64 `json:"queue_to_artifact_seconds"`
		measurement
	}
	samples := []struct {
		name   string
		size   int
		prompt string
	}{
		{"photograph", 1024, "An editorial still-life photograph of a single matte orange ceramic teapot and a small matching cup on dark navy blue linen, soft early-morning side light from a window on the left, muted plaster wall behind, natural texture, simple composition, no text."},
		{"illustration", 2048, "A square hand-cut paper illustration of a red fox curled up beneath a large yellow moon, dark teal spruce trees framing the fox, layers of visibly cut paper with offset soft shadows, deep indigo sky, restrained colors, no text or letters."},
		{"poster", 1024, "A square, minimalist typographic poster printed in black ink on warm cream paper. Two centered lines of monumental bold sans-serif capitals. Render this exact two-line headline.\nMAKE ROOM\nFOR ART\n\nKeep the lettering clear and the margins generous. No extra words, punctuation, symbols or illustrations."},
	}
	results := []result{}
	for i, sample := range samples {
		t0 := time.Now()
		j, err := m.Submit(workspace, Request{Prompt: sample.prompt, Size: sample.size, Seed: int64(420 + i), IdempotencyKey: sample.name})
		if err != nil {
			t.Fatal(err)
		}
		m.wg.Wait()
		j, err = m.Get(workspace, j.ID)
		if err != nil || j.Status != "succeeded" {
			t.Fatal(j, err)
		}
		image, err := m.OpenArtifact(workspace, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		dims, err := png.DecodeConfig(image)
		image.Close()
		if err != nil || dims.Width != sample.size || dims.Height != sample.size {
			t.Fatal(dims, err)
		}
		r := result{Fixture: sample.name, Size: sample.size, Artifact: j.Artifact, Prompt: sample.prompt, WallSeconds: time.Since(t0).Seconds(), measurement: <-timings}
		results = append(results, r)
		t.Logf("%s %s: %.2fs queue to PNG; %.2f GiB peak MLX", sample.name, filepath.Join(workspace, j.Artifact), r.WallSeconds, float64(r.MLXPeakBytes)/(1<<30))
	}
	b, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(workspace, "measurements.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}
