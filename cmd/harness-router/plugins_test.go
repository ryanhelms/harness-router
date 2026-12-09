package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"gopkg.in/yaml.v3"
)

// readBackend is the file backend with a Read that fails with err.
type readBackend struct {
	config.Backend
	err error
}

func (b readBackend) Read(context.Context, config.Key) (config.Document, error) {
	return config.Document{}, b.err
}

// noBeginBackend is the file backend with a Begin that always fails:
// startup must not open a transaction.
type noBeginBackend struct{ config.Backend }

func (noBeginBackend) Begin(context.Context, config.Key) (config.Tx, error) {
	return nil, errors.New("startup opened a transaction")
}

// linked is the real linkedPlugins, kept for tests that replace it.
var linked = linkedPlugins

// entriesWith is the linked plugins with backend as the kernel's provider,
// or with no provider when backend is nil.
func entriesWith(home string, backend config.Backend) []loader.Entry {
	entries := linked(home)
	entries[0] = kernelEntry(backend)
	return entries
}

func writeHome(t *testing.T, c *config.Config, extra string) string {
	t.Helper()
	home := t.TempDir()
	raw, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, "config.yaml"), append(raw, extra...), 0600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestBackendFailsClosed(t *testing.T) {
	home := writeHome(t, config.Unconfigured(), "")
	ctx := context.Background()

	if _, err := compose(ctx, home, entriesWith(home, nil)); !errors.Is(err, errNoBackend) {
		t.Fatalf("no provider: err = %v, want errNoBackend", err)
	}
	broken := errors.New("backend unreachable")
	if _, err := compose(ctx, home, entriesWith(home, readBackend{config.FileBackend(home), broken})); !errors.Is(err, broken) {
		t.Fatalf("Read fails: err = %v, want %v", err, broken)
	}

	// serve stops before it takes the daemon lease or routes anything.
	prior := linkedPlugins
	t.Cleanup(func() { linkedPlugins = prior })
	linkedPlugins = func(home string) []loader.Entry { return entriesWith(home, nil) }
	if err := serve(ctx, home, nil); !errors.Is(err, errNoBackend) {
		t.Fatalf("serve with no provider: err = %v", err)
	}
	linkedPlugins = func(home string) []loader.Entry {
		return entriesWith(home, readBackend{config.FileBackend(home), broken})
	}
	if err := serve(ctx, home, nil); !errors.Is(err, broken) {
		t.Fatalf("serve with a failing Read: err = %v", err)
	}
}

// Setup holds decision-setup.lock through its live probes. Startup reads
// plugins: without a transaction, so it never needs the lock.
func TestBackendLockedBySetup(t *testing.T) {
	home := writeHome(t, config.Unconfigured(), "plugins:\n  order:\n    kernel.generate: [image]\n")
	c, err := compose(context.Background(), home, entriesWith(home, noBeginBackend{config.FileBackend(home)}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := c.plugins.Order[kernelslots.Generate]; len(got) != 1 || got[0] != "image" {
		t.Fatalf("plugins = %+v", c.plugins)
	}
}

// The same, with the real lock: setup's transaction stays open while the
// daemon starts.
func TestBackendLockHeldBySetup(t *testing.T) {
	home := writeHome(t, config.Unconfigured(), "plugins:\n  disabled: [images]\n")
	tx, err := config.FileBackend(home).Begin(context.Background(), config.PolicyKey)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	c, err := compose(context.Background(), home, linkedPlugins(home))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if len(c.plugins.Disabled) != 1 || c.plugins.Disabled[0] != "images" {
		t.Fatalf("plugins read under the setup lock = %+v", c.plugins)
	}
}

// Startup on a fresh home fails as before and creates nothing: no home
// directory and no lock file.
func TestStartupCreatesNothing(t *testing.T) {
	ctx := context.Background()
	missing := filepath.Join(t.TempDir(), "home")
	if _, err := compose(ctx, missing, linkedPlugins(missing)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing home: err = %v, want a missing config.yaml", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("startup created the home directory: %v", err)
	}
	empty := t.TempDir()
	if _, err := compose(ctx, empty, linkedPlugins(empty)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty home: err = %v, want a missing config.yaml", err)
	}
	if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
		t.Fatalf("startup created files in an empty home: %v %v", entries, err)
	}
}

func TestComposeStartupOrder(t *testing.T) {
	ctx := context.Background()
	t.Run("missing config.yaml fails as before", func(t *testing.T) {
		home := t.TempDir()
		_, err := compose(ctx, home, linkedPlugins(home))
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want a missing config.yaml", err)
		}
	})
	t.Run("an unconfigured home loads", func(t *testing.T) {
		home := writeHome(t, config.Unconfigured(), "")
		c, err := compose(ctx, home, linkedPlugins(home))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if c.store.Load() == nil || len(c.loaded.Disabled) != 0 {
			t.Fatalf("store %v, disabled %v", c.store.Load(), c.loaded.Disabled)
		}
		got := slots.Get[config.Backend](c.loaded.Registry, kernelslots.ConfigBackend)
		if len(got) != 1 {
			t.Fatalf("backend slot = %v", got)
		}
	})
	t.Run("an invalid plugins: section stops startup", func(t *testing.T) {
		home := writeHome(t, config.Unconfigured(), "plugins:\n  disabled: [kernel]\n")
		if _, err := compose(ctx, home, linkedPlugins(home)); err == nil || !strings.Contains(err.Error(), "kernel cannot be disabled") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an internal generator cannot be disabled", func(t *testing.T) {
		// The full decode accepts this section; only Load, which runs on
		// the plugins: settings read before it, refuses it.
		home := writeHome(t, config.Unconfigured(), "plugins:\n  disabled: [text]\n")
		if _, err := compose(ctx, home, linkedPlugins(home)); !errors.Is(err, slots.ErrNotDisableable) {
			t.Fatalf("err = %v, want ErrNotDisableable", err)
		}
	})
	t.Run("an existing verified home keeps routing", func(t *testing.T) {
		policy := config.Unconfigured()
		policy.Models["voter"] = config.Model{URL: "http://127.0.0.1:9", Model: "fake-voter", Protocol: "systemone", Local: true}
		policy.Decision = []string{"voter"}
		home := writeHome(t, policy, "plugins:\n  disabled: [images]\n")
		if err := config.CompleteSetup(home, "", config.Model{}, func(c *config.Config) error { return c.Validate() }); err != nil {
			t.Fatal(err)
		}
		c, err := compose(ctx, home, linkedPlugins(home))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if !c.store.Load().SetupVerified() {
			t.Fatal("a verified home lost its setup receipt")
		}
		if len(c.plugins.Disabled) != 1 || c.plugins.Disabled[0] != "images" {
			t.Fatalf("plugins = %+v", c.plugins)
		}
	})
}

func TestPluginsChangeNeedsRestart(t *testing.T) {
	same := []struct{ a, b config.Plugins }{
		{config.Plugins{}, config.Plugins{Disabled: []string{}, Order: map[string][]string{}}},
		{config.Plugins{Disabled: []string{"images"}}, config.Plugins{Disabled: []string{"images"}}},
	}
	for _, tc := range same {
		if !samePlugins(tc.a, tc.b) {
			t.Errorf("%+v and %+v differ", tc.a, tc.b)
		}
	}
	differ := []struct{ a, b config.Plugins }{
		{config.Plugins{}, config.Plugins{Disabled: []string{"images"}}},
		{config.Plugins{Order: map[string][]string{"kernel.generate": {"a", "b"}}}, config.Plugins{Order: map[string][]string{"kernel.generate": {"b", "a"}}}},
	}
	for _, tc := range differ {
		if samePlugins(tc.a, tc.b) {
			t.Errorf("%+v and %+v are the same", tc.a, tc.b)
		}
	}
}

// The images plugin's descriptors equal the kernel catalog's entries for
// ming and flux3, sizes included, so routing and job validation agree.
func TestImagesDescriptorsMatchKernelCatalog(t *testing.T) {
	for _, w := range media.LocalWorkers() {
		if g, ok := config.RegisteredGeneratorModel(w.ID); !ok || g != imageGeneratorModel(w) {
			t.Fatalf("%s: catalog has %v %+v, images has %+v", w.ID, ok, g, imageGeneratorModel(w))
		}
		if c, ok := config.ImageWorker(w.ID); !ok || !reflect.DeepEqual(c, config.ImageWorkerCapability(w)) {
			t.Fatalf("%s: catalog worker %v %+v, images worker %+v", w.ID, ok, c, w)
		}
	}
}
