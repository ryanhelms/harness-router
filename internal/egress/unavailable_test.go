package egress

import (
	"context"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
)

// Egress requires text generation, so an unlinked first-party image model
// (Unavailable) can neither be encoded for a backend nor classify a turn.
func TestEgressRejectsUnavailableModels(t *testing.T) {
	before := config.SnapshotGeneratorCatalog()
	t.Cleanup(func() { config.RestoreGeneratorCatalog(before) })
	config.RestoreGeneratorCatalog(config.GeneratorCatalog{})
	for _, m := range []config.Model{config.MingModel(), config.Flux3Model()} {
		if m.Capability() != config.Unavailable {
			t.Fatalf("%s is not unavailable", m.Model)
		}
		if _, err := Encode(&ir.Request{Protocol: "chat"}, m, false); err == nil {
			t.Fatalf("%s encoded as a text backend", m.Model)
		}
		if _, err := new(Client).Classify(context.Background(), m, "hello", ""); err == nil {
			t.Fatalf("%s classified a turn", m.Model)
		}
	}
}
