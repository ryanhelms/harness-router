package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/telemetry"
)

// errNoBackend stops startup when no internal plugin provides
// kernel.config.backend.
var errNoBackend = errors.New("no configuration backend: nothing provides " + kernelslots.ConfigBackend)

// kernelEntry is the kernel's loader entry. It declares the kernel slot
// table and contributes backend to kernel.config.backend; a nil backend
// contributes nothing.
func kernelEntry(backend config.Backend) loader.Entry {
	return loader.Entry{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *loader.Registrar) error {
		if err := kernelslots.Declare(r); err != nil {
			return err
		}
		if backend == nil {
			return nil
		}
		return r.Contribute(kernelslots.ConfigBackend, backend)
	}}
}

// linkedPlugins returns every plugin linked into this binary, kernel first.
// Until Plan E the file backend is the only kernel.config.backend provider.
// Tests replace it.
var linkedPlugins = func(home string) []loader.Entry {
	return append([]loader.Entry{kernelEntry(config.FileBackend(home))}, ingress.GeneratorEntries()...)
}

// composed is what the composition root builds before it serves: the
// decoded store, the loaded plugins and the generator selected for each
// capability. Close it at shutdown.
type composed struct {
	store      *config.Store
	loaded     *loader.Loaded
	generators *ingress.Generators
	plugins    config.Plugins // the plugins: settings Load used
}

// Close stops the loaded plugins' broker.
func (c *composed) Close() { c.loaded.Close() }

// server returns an ingress server that calls the selected generators.
func (c *composed) server(home, token string, log *telemetry.Store) *ingress.Server {
	s := ingress.New(c.store, home, token, log)
	s.UseGenerators(c.generators)
	return s
}

// compose runs the startup order: select the policy backend from internal
// contributions only, read plugins: through it, load the plugins with those
// settings, then decode the full policy. Any failure stops startup, so the
// router never routes without a backend.
func compose(ctx context.Context, home string, entries []loader.Entry) (*composed, error) {
	backend, err := selectBackend(entries)
	if err != nil {
		return nil, err
	}
	settings, err := readPluginSettings(ctx, backend)
	if err != nil {
		return nil, err
	}
	loaded, err := loader.Load(entries, settings)
	if err != nil {
		return nil, err
	}
	c := &composed{loaded: loaded, plugins: settings}
	if c.generators, err = ingress.SelectGenerators(loaded); err != nil {
		loaded.Close()
		return nil, err
	}
	// The Store reads through FileBackend(home): config.Store cannot take
	// another backend yet. The file backend is the only provider until
	// Plan E, which must hand the selected backend to the Store.
	if c.store, err = load(home); err != nil {
		loaded.Close()
		return nil, err
	}
	return c, nil
}

// selectBackend loads only the internal entries, with no settings, and
// returns the one kernel.config.backend provider. The slot is Replace with
// minimum tier internal, so a second or non-internal provider fails here.
// Registering twice is safe because Register starts nothing.
func selectBackend(entries []loader.Entry) (config.Backend, error) {
	var internal []loader.Entry
	for _, e := range entries {
		if e.Tier == slots.Internal {
			internal = append(internal, e)
		}
	}
	l, err := loader.Load(internal, config.Plugins{})
	if err != nil {
		return nil, err
	}
	defer l.Close()
	providers := slots.Get[config.Backend](l.Registry, kernelslots.ConfigBackend)
	if len(providers) == 0 {
		return nil, errNoBackend
	}
	return providers[0], nil
}

// readPluginSettings reads the plugins: section through the backend. It
// opens a transaction, so a backend that cannot begin one stops startup.
// The file backend refuses Begin while setup holds decision-setup.lock;
// the policy is then read without the lock, as Store.Reload reads it.
func readPluginSettings(ctx context.Context, b config.Backend) (config.Plugins, error) {
	var raw []byte
	tx, err := b.Begin(ctx, config.PolicyKey)
	switch {
	case err == nil:
		raw = tx.Raw()
		if err = tx.Close(); err != nil {
			return config.Plugins{}, err
		}
	case errors.Is(err, config.ErrRoutingConflict):
		doc, err := b.Read(ctx, config.PolicyKey)
		if err != nil && !errors.Is(err, config.ErrNotFound) {
			return config.Plugins{}, err
		}
		raw = doc.Raw
	default:
		return config.Plugins{}, fmt.Errorf("configuration backend: %w", err)
	}
	return config.PluginSettings(raw)
}

// samePlugins reports whether two plugins: settings disable the same
// plugins and set the same orders. A missing list or map equals an empty
// one; the order of the disabled list does not matter.
func samePlugins(a, b config.Plugins) bool {
	return slices.Equal(slices.Sorted(slices.Values(a.Disabled)), slices.Sorted(slices.Values(b.Disabled))) &&
		maps.EqualFunc(a.Order, b.Order, slices.Equal[[]string])
}
