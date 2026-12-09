package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const mingRevision = "167212531758b9eabe443fdddc548c11d2281e22"

const flux3Revision = "4e3428b948f1c5f4ce8c5f69c776e34e237792d5"

type workerLayout struct {
	name, revision, envDir, scratch, index string
	modelDirs                              []string
}

var localWorkers = map[string]workerLayout{
	MingModelID:  {name: "ming", revision: mingRevision, envDir: "venv", scratch: "tmp", index: "index.json", modelDirs: []string{"ming_mlx"}},
	Flux3ModelID: {name: "flux3", revision: flux3Revision, envDir: "flux3-venv", scratch: "flux3-tmp", index: "config.json", modelDirs: []string{"transformer", "text_encoder", "vae"}},
}

// WorkerBackend is a reviewed Go adapter. Its capability descriptor exposes
// only model identity and sizes to policy; user-authored YAML cannot run code.
type WorkerBackend interface {
	Ready(routerHome string) bool
	Render(ctx context.Context, routerHome string, request Request, out io.Writer) error
}

var extensionWorkers = struct {
	sync.RWMutex
	byID map[string]WorkerBackend
}{byID: map[string]WorkerBackend{}}

// RegisterWorker adds a trusted adapter under its own ID. It refuses the
// first-party IDs and an ID already registered. The kernel's model catalog
// is not changed: the composition root registers the model there.
func RegisterWorker(cap WorkerCapability, backend WorkerBackend) error {
	if backend == nil {
		return errors.New("worker backend is required")
	}
	extensionWorkers.Lock()
	defer extensionWorkers.Unlock()
	if _, exists := localWorkers[cap.ID]; exists || extensionWorkers.byID[cap.ID] != nil {
		return ErrConflict
	}
	cap, err := validCapability(cap)
	if err != nil {
		return err
	}
	workers.Lock()
	defer workers.Unlock()
	if _, exists := workers.byID[cap.ID]; exists {
		return ErrConflict
	}
	workers.byID[cap.ID] = cap
	extensionWorkers.byID[cap.ID] = backend
	return nil
}
func extension(id string) WorkerBackend {
	extensionWorkers.RLock()
	defer extensionWorkers.RUnlock()
	return extensionWorkers.byID[id]
}
func (m *Manager) runWorker(ctx context.Context, r Request, out io.Writer) error {
	if b := extension(r.Model); b != nil {
		m.pool.close()
		return b.Render(ctx, m.home, r, out)
	}
	return m.renderWarm(ctx, r, out)
}
func (m *Manager) installed(id string) bool { return installed(m.home, id) }

// Ready returns the check Manager.ReadyFor runs for the router home, without
// a job queue: whether id is a known worker that is installed and verified.
// CLI commands that only route use it.
func Ready(home string) func(id string) bool {
	return func(id string) bool {
		_, known := worker(id)
		return known && installed(home, id)
	}
}

func installed(home, id string) bool {
	if b := extension(id); b != nil {
		return b.Ready(home)
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !filepath.IsAbs(home) {
		return false
	}
	w, ok := localWorkers[id]
	return ok && w.installed(filepath.Join(home, "media"))
}

func (w workerLayout) installed(base string) bool {
	snapshot := filepath.Join(w.name, w.revision)
	dirs := []string{"", w.envDir, filepath.Join(w.envDir, "bin"), w.scratch, w.name, snapshot}
	for _, name := range w.modelDirs {
		dirs = append(dirs, filepath.Join(snapshot, name))
	}
	for _, name := range dirs {
		info, err := os.Lstat(filepath.Join(base, name))
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return false
		}
	}
	marker, python := w.name+".ready", filepath.Join(w.envDir, "bin", "python")
	for _, name := range []string{marker, w.name + ".sb", w.name + "-worker.py", python, filepath.Join(snapshot, w.index)} {
		info, err := os.Lstat(filepath.Join(base, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
			return false
		}
		if name == python && info.Mode().Perm()&0100 == 0 {
			return false
		}
		if name == marker && info.Size() > 64 {
			return false
		}
	}
	b, err := os.ReadFile(filepath.Join(base, marker))
	return err == nil && strings.TrimSuffix(string(b), "\n") == w.revision
}

func (m *Manager) command(ctx context.Context, req Request) (*exec.Cmd, error) {
	if !m.installed(req.Model) {
		return nil, ErrUnavailable
	}
	base := filepath.Join(m.home, "media")
	w := localWorkers[req.Model]
	input, err := json.Marshal(struct {
		Prompt string `json:"prompt"`
		Size   int    `json:"size"`
		Seed   int64  `json:"seed"`
	}{req.Prompt, req.Size, req.Seed})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-f", filepath.Join(base, w.name+".sb"),
		filepath.Join(base, w.envDir, "bin", "python"), "-I", "-B", filepath.Join(base, w.name+"-worker.py"))
	// An abruptly terminated daemon cannot release the GPU lease until
	// its subprocess exits. A restarted daemon can then accept work.
	cmd.ExtraFiles = []*os.File{m.lock}
	cmd.Dir = base
	// The reviewed pipeline loads local tensors and tokenizer files. Only
	// private working paths and offline flags reach the worker process.
	cmd.Env = []string{"HOME=" + base, "TMPDIR=" + filepath.Join(base, w.scratch), "PATH=/usr/bin:/bin",
		"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "TOKENIZERS_PARALLELISM=false"}
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}

func (m *Manager) invoke(ctx context.Context, req Request, out io.Writer) error {
	cmd, err := m.command(ctx, req)
	if err != nil {
		return err
	}
	cmd.Stdout = out
	return cmd.Run()
}
