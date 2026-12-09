package media

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// The first-party image models. Their IDs and wire models must stay equal,
// byte for byte, to the descriptors the kernel reserves for them: the
// kernel refuses any other descriptor for a reserved ID.
const (
	MingModelID    = "mlx/ming"
	MingWireModel  = "amarck/Ming-Image-0.2-Design-MLX"
	Flux3ModelID   = "mlx/flux3-klein"
	Flux3WireModel = "VisualInference/FLUX-3-Image-Klein-MLX-8bit"
)

// WorkerCapability describes a trusted adapter's versioned wire contract.
// Register adapters from Go at startup. YAML cannot supply a program or endpoint.
type WorkerCapability struct {
	Version     int    `json:"version"`
	ID          string `json:"id"`
	Protocol    string `json:"protocol"`
	WireModel   string `json:"wire_model"`
	SquareSizes []int  `json:"square_sizes"`
}

// SupportsSize reports whether the worker renders size × size images.
func (w WorkerCapability) SupportsSize(size int) bool {
	return slices.Contains(w.SquareSizes, size)
}

// LocalWorkers returns the descriptors of the first-party local workers.
func LocalWorkers() []WorkerCapability {
	return []WorkerCapability{
		{1, MingModelID, "ming", MingWireModel, []int{1024, 2048}},
		{1, Flux3ModelID, "flux3", Flux3WireModel, []int{1024, 2048}},
	}
}

// workers holds every worker media can run: the local workers and the
// adapters RegisterWorker added.
var workers = struct {
	sync.RWMutex
	byID map[string]WorkerCapability
}{byID: map[string]WorkerCapability{}}

func init() {
	for _, w := range LocalWorkers() {
		workers.byID[w.ID] = w
	}
}

// validCapability checks a descriptor and returns it with sorted sizes.
func validCapability(w WorkerCapability) (WorkerCapability, error) {
	if w.Version != 1 || w.ID == "" || w.Protocol == "" || w.WireModel == "" || len(w.SquareSizes) == 0 || len(w.SquareSizes) > 32 {
		return w, errors.New("invalid image worker capability")
	}
	w.SquareSizes = slices.Clone(w.SquareSizes)
	slices.Sort(w.SquareSizes)
	for i, n := range w.SquareSizes {
		if n < 1 || n > 2048 || i > 0 && n == w.SquareSizes[i-1] {
			return w, errors.New("invalid image worker sizes")
		}
	}
	return w, nil
}

// Worker returns the descriptor media holds for id: a local worker or a
// registered adapter. The images admitter reads square sizes from it.
func Worker(id string) (WorkerCapability, bool) { return worker(id) }

// Workers returns every worker media can run, sorted by ID: the local
// workers and the adapters RegisterWorker added.
func Workers() []WorkerCapability {
	workers.RLock()
	defer workers.RUnlock()
	out := make([]WorkerCapability, 0, len(workers.byID))
	for _, w := range workers.byID {
		w.SquareSizes = slices.Clone(w.SquareSizes)
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b WorkerCapability) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// worker returns the descriptor media holds for id.
func worker(id string) (WorkerCapability, bool) {
	workers.RLock()
	defer workers.RUnlock()
	w, ok := workers.byID[id]
	w.SquareSizes = slices.Clone(w.SquareSizes)
	return w, ok
}

// atomicWrite replaces path with b through a synced temporary file in the
// same directory.
func atomicWrite(path string, b []byte, mode os.FileMode) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".router-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
