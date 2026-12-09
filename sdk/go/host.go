package sdk

import (
	"context"
	"errors"
	"fmt"

	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// Host is a plugin's scoped view of the router. It holds only what the
// plugin's grants allow. It never returns a kernel pointer, and no path it
// returns lies outside the plugin's own directory, except workspace paths
// the plugin's grants cover.
type Host interface {
	// Config returns the plugin's read-only configuration view.
	Config() Config
	// Broker returns a client that calls slots as this plugin, and only as
	// this plugin.
	Broker() Broker
	// Recorder records the plugin's events.
	Recorder
	// Workspace resolves cwd to its workspace. It needs the workspace.read
	// grant.
	Workspace(cwd string) (Workspace, error)
	// State returns the plugin's private key-value store.
	State() State
	// Dir returns the plugin's own data directory, under the router home.
	// The plugin may read and write only inside it.
	Dir() string
}

// Config is a plugin's read-only configuration view.
type Config interface {
	// Decode decodes the plugin's own settings into v, strictly. When the
	// plugin has no settings, Decode leaves v unchanged.
	Decode(v any) error
}

// Broker calls slots as one fixed plugin. Inside a handler, pass on the ctx
// the handler received: the broker uses it for the deadline and nesting.
type Broker interface {
	// Call delivers env to every contributor of the slot, in the order the
	// loader set, and returns one Reply each.
	Call(ctx context.Context, slot string, labels []Label, env Envelope) ([]Reply, error)
	// CallPlugin delivers env to the one contribution of plugin in the
	// slot.
	CallPlugin(ctx context.Context, slot, plugin string, labels []Label, env Envelope) (Reply, error)
}

// Reply is one contributor's answer. Err is set, and Value nil, when the
// contributor was refused, failed, ran past the deadline or gave an invalid
// reply. In process, Value is the generated Go reply type.
type Reply struct {
	Plugin string
	Value  any
	Err    error
}

// Recorder records events. The kernel adds the ID, time, harness,
// workspace and decision fields.
type Recorder interface {
	Record(ctx context.Context, event datav1.Event) error
}

// Workspace is a resolved workspace.
type Workspace struct {
	// ID is the router's opaque ID for the workspace.
	ID string
	// Cwd is the absolute, symlink-free working directory.
	Cwd string
	// Repo is the repository root, or empty outside a repository.
	Repo string
}

// State is a plugin's private key-value store. Keys are 1 to 128 bytes of
// [a-z0-9._-]; values are at most 1 MiB. Implementations check both with
// CheckStateKey and CheckStateValue.
type State interface {
	// Get returns the value of key. found is false when key has no value.
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	// Put sets the value of key.
	Put(ctx context.Context, key string, value []byte) error
	// Delete removes key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// State limits.
const (
	MaxStateKeyLen   = 128
	MaxStateValueLen = 1 << 20
)

var (
	ErrStateKey   = errors.New("sdk: invalid state key")
	ErrStateValue = errors.New("sdk: state value too large")
)

// CheckStateKey reports whether key is a valid state key: 1 to 128 bytes of
// [a-z0-9._-]. A valid key may still be "." or "..": a store must not use
// keys as file names.
func CheckStateKey(key string) error {
	if err := wire.StateKey(key).Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrStateKey, err)
	}
	return nil
}

// CheckStateValue reports whether value fits a state value: at most 1 MiB.
func CheckStateValue(value []byte) error {
	if len(value) > MaxStateValueLen {
		return fmt.Errorf("%w: %d bytes, limit %d", ErrStateValue, len(value), MaxStateValueLen)
	}
	return nil
}
