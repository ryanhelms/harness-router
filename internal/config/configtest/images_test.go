package configtest_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/config/configtest"
)

// The fixture registers ming and flux3 into an empty catalog, as after
// config.init() stops registering them, and the catalog equals its earlier
// snapshot once the test that used the fixture ends.
func TestFixturesRestoreCatalog(t *testing.T) {
	original := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(original) })
	config.RestoreGeneratorCatalog(config.GeneratorCatalog{})
	empty := config.SnapshotGeneratorCatalog()

	t.Run("fixture", func(t *testing.T) {
		configtest.RegisterImageFixtures(t)
		for _, want := range []config.GeneratorModel{
			{ID: config.MingModelID, Protocol: "ming", WireModel: config.MingWireModel, Capability: config.ImageGeneration},
			{ID: config.Flux3ModelID, Protocol: "flux3", WireModel: config.Flux3WireModel, Capability: config.ImageGeneration},
		} {
			if g, ok := config.RegisteredGeneratorModel(want.ID); !ok || g != want {
				t.Fatalf("%s: registered %v %+v", want.ID, ok, g)
			}
			if w, ok := config.ImageWorker(want.ID); !ok || !slices.Equal(w.SquareSizes, []int{1024, 2048}) {
				t.Fatalf("%s: worker %v %+v", want.ID, ok, w)
			}
			if m, ok := config.ImageModel(want.ID); !ok || m.Capability() != config.ImageGeneration {
				t.Fatalf("%s: model %v %+v", want.ID, ok, m)
			}
		}
		// Registering the fixtures again is a no-op.
		configtest.RegisterImageFixtures(t)
	})

	if after := config.SnapshotGeneratorCatalog(); !reflect.DeepEqual(after, empty) {
		t.Fatal("the fixture did not restore the generator catalog")
	}
	if _, ok := config.RegisteredGeneratorModel(config.MingModelID); ok {
		t.Fatal("ming is still registered after the fixture's test ended")
	}
}
