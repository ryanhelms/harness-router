// Package capability maps a decision's capability to the executor that runs it.
package capability

import (
	"errors"
	"fmt"
	"sync"
)

var (
	ErrDuplicate = errors.New("capability: already registered")
	ErrName      = errors.New("capability: empty name")
	ErrNil       = errors.New("capability: nil registry")
)

// Registry maps capability names to executors. An empty capability means
// the text capability named in New. The zero value is not usable; a nil
// *Registry finds nothing, so callers choose their own fallback.
type Registry[E any] struct {
	mu        sync.RWMutex
	text      string
	executors map[string]E
}

// New returns an empty registry where Lookup("") resolves to text.
func New[E any](text string) *Registry[E] {
	return &Registry[E]{text: text, executors: map[string]E{}}
}

// Register adds the executor for a capability. A name registers once.
func (r *Registry[E]) Register(name string, e E) error {
	if r == nil {
		return ErrNil
	}
	if name == "" {
		return ErrName
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.executors[name]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicate, name)
	}
	r.executors[name] = e
	return nil
}

// Lookup returns the executor for a capability; "" means text.
func (r *Registry[E]) Lookup(name string) (E, bool) {
	var zero E
	if r == nil {
		return zero, false
	}
	if name == "" {
		name = r.text
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.executors[name]
	if !ok {
		return zero, false
	}
	return e, true
}
