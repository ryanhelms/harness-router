package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/egress"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
)

// errNoBackend stops startup when no internal plugin provides
// kernel.config.backend.
var errNoBackend = errors.New("no configuration backend: nothing provides " + kernelslots.ConfigBackend)

// init registers the images plugin's generator models with the kernel
// catalog. config.init() registers the same descriptors until C2 Phase 11,
// so this is a no-op; a descriptor that differs from a reserved one panics.
// The images plugin also describes its models, sizes included, for
// work-type summaries.
func init() {
	for _, w := range media.LocalWorkers() {
		if err := config.RegisterGeneratorModel(imageGeneratorModel(w)); err != nil {
			panic(fmt.Errorf("register %s: %w", w.ID, err))
		}
	}
	config.SetImageDescriber(describeImageWorker)
	linkImagesAdmission()
}

// describeImageWorker describes a worker the images plugin can run.
func describeImageWorker(id string) (config.ImageDescription, bool) {
	w, ok := media.Worker(id)
	if !ok {
		return config.ImageDescription{}, false
	}
	return imageDescription(w), true
}

// imageDescription is the summary's image_worker for an images worker.
func imageDescription(w media.WorkerCapability) config.ImageDescription {
	return config.ImageDescription{Version: w.Version, ID: w.ID, Protocol: w.Protocol, WireModel: w.WireModel, Sizes: w.SquareSizes}
}

// linkImagesAdmission sets the images plugin's admit and voter hint for
// image.generate, through the kernel host's adapter. C2 Phase 10 moves
// this behind kernel.generate.
func linkImagesAdmission() {
	router.SetAdmitter(config.ImageGeneration, func(ready func(string) bool) router.Admitter {
		return host.Admitter(images.ID, images.Admitter{Ready: ready}.Admit)
	})
	h := images.VoterHint()
	egress.SetVoterHint(config.ImageGeneration, &egress.VoterHint{Yes: h.Yes, No: h.No})
}

// imageGeneratorModel is the kernel catalog entry for an images worker.
func imageGeneratorModel(w media.WorkerCapability) config.GeneratorModel {
	return config.GeneratorModel{ID: w.ID, Protocol: w.Protocol, WireModel: w.WireModel, Capability: config.ImageGeneration}
}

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

// readPluginSettings reads the plugins: section through the backend,
// exactly as Store.Reload reads the policy: without a transaction, so
// startup never takes decision-setup.lock or creates files, and setup may
// hold the lock while the daemon starts. A missing policy gives no
// settings; the full decode then fails as it always has. Any other read
// error stops startup.
func readPluginSettings(ctx context.Context, b config.Backend) (config.Plugins, error) {
	doc, err := b.Read(ctx, config.PolicyKey)
	if errors.Is(err, config.ErrNotFound) {
		return config.Plugins{}, nil
	}
	if err != nil {
		return config.Plugins{}, fmt.Errorf("configuration backend: %w", err)
	}
	return config.PluginSettings(doc.Raw)
}

// samePlugins reports whether two plugins: settings disable the same
// plugins and set the same orders. A missing list or map equals an empty
// one; the order of the disabled list does not matter.
func samePlugins(a, b config.Plugins) bool {
	return slices.Equal(slices.Sorted(slices.Values(a.Disabled)), slices.Sorted(slices.Values(b.Disabled))) &&
		maps.EqualFunc(a.Order, b.Order, slices.Equal[[]string])
}
