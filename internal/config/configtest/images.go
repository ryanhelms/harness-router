// Package configtest holds configuration fixtures for kernel tests.
// Production code must not import it.
package configtest

import (
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
)

// RegisterImageFixtures registers the first-party image models ming and
// flux3 with literal descriptors, so kernel tests do not depend on the images
// plugin or on config.init(). The generator catalog is restored when t ends.
// Callers must not run in parallel: the catalog is process-wide.
func RegisterImageFixtures(t testing.TB) {
	t.Helper()
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	for _, d := range []config.ImageWorkerCapability{
		{Version: 1, ID: config.MingModelID, Protocol: "ming", WireModel: config.MingWireModel, SquareSizes: []int{1024, 2048}},
		{Version: 1, ID: config.Flux3ModelID, Protocol: "flux3", WireModel: config.Flux3WireModel, SquareSizes: []int{1024, 2048}},
	} {
		if err := config.RegisterImageWorker(d); err != nil {
			t.Fatalf("register image fixture %s: %v", d.ID, err)
		}
	}
}
