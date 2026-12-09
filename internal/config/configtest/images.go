// Package configtest holds configuration fixtures for kernel tests.
// Production code must not import it.
package configtest

import (
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
)

// RegisterImageFixtures registers the first-party image models ming and
// flux3 with literal descriptors, so kernel tests do not depend on the images
// plugin or on config.init(), and sets the summary describer to list their
// sizes. The catalog and describer are restored when t ends.
// Callers must not run in parallel: the catalog is process-wide.
func RegisterImageFixtures(t testing.TB) {
	t.Helper()
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	describe := map[string]config.ImageDescription{}
	for _, d := range []config.ImageDescription{
		{Version: 1, ID: config.MingModelID, Protocol: "ming", WireModel: config.MingWireModel, Sizes: []int{1024, 2048}},
		{Version: 1, ID: config.Flux3ModelID, Protocol: "flux3", WireModel: config.Flux3WireModel, Sizes: []int{1024, 2048}},
	} {
		g := config.GeneratorModel{ID: d.ID, Protocol: d.Protocol, WireModel: d.WireModel, Capability: config.ImageGeneration}
		if err := config.RegisterGeneratorModel(g); err != nil {
			t.Fatalf("register image fixture %s: %v", d.ID, err)
		}
		describe[d.ID] = d
	}
	previous := config.SetImageDescriber(func(id string) (config.ImageDescription, bool) { d, ok := describe[id]; return d, ok })
	t.Cleanup(func() { config.SetImageDescriber(previous) })
}
