//go:build darwin || linux

package media

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Upstream's convenience CLI opens a file when a prompt looks like a path.
// Exercise our actual Python entry point with a tiny stand-in for the GPU.
func TestWorkerTreatsFileNamesAsLiteralPrompts(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python unavailable")
	}
	dir := t.TempDir()
	model := filepath.Join(dir, "ming", mingRevision)
	for _, pkg := range []string{"ming_mlx", "mlx"} {
		if err = os.MkdirAll(filepath.Join(model, pkg), 0700); err != nil {
			t.Fatal(err)
		}
	}
	fake := `class MingPipeline:
    @classmethod
    def load(cls, _):
        return cls()
    def encode(self, prompt):
        self.prompt = prompt
        return (None, None)
    def release_encoder(self): pass
    def denoise(self, *args): pass
    def decode(self, _): pass
    def to_pil(self, _): return self
    def save(self, stream, format): stream.write(self.prompt.encode())
`
	write := func(path string, data []byte) {
		t.Helper()
		if e := os.WriteFile(path, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(filepath.Join(model, "ming_mlx", "pipeline.py"), []byte(fake))
	write(filepath.Join(model, "mlx", "core.py"), []byte("def reset_peak_memory(): pass\n"))
	write(filepath.Join(model, "mlx", "__init__.py"), nil)
	worker, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "scripts", "ming-worker.py"))
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "ming-worker.py")
	write(entry, worker)
	inputPath := filepath.Join(dir, "sensitive")
	write(inputPath, []byte("must never be read"))
	body, err := json.Marshal(map[string]any{"prompt": inputPath, "size": 1024, "seed": 42})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", "-B", entry)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(string(body))
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != inputPath {
		t.Fatalf("worker did not preserve the literal filename: %q (%v)", out, err)
	}
}
