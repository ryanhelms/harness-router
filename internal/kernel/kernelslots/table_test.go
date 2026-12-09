package kernelslots_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// designOpenness is the kernel slot table in design/plugin-architecture.md.
var designOpenness = map[string]slots.Openness{
	"kernel.pipeline":         slots.Sealed,
	"kernel.native-turn":      slots.Sealed,
	"kernel.setup-receipt":    slots.Sealed,
	"kernel.config.decode":    slots.Sealed,
	"kernel.execution.policy": slots.Sealed,
	"kernel.state":            slots.Sealed,
	"kernel.config.backend":   slots.Replace,
	"kernel.config.layer":     slots.Extend,
	"kernel.privacy":          slots.Extend,
	"kernel.decision.voter":   slots.Extend,
	"kernel.generate":         slots.Extend,
	"kernel.intent":           slots.Extend,
	"kernel.adapter":          slots.Extend,
	"kernel.rules.matcher":    slots.Extend,
	"kernel.augment":          slots.Extend,
	"kernel.budget":           slots.Extend,
	"kernel.observe":          slots.Extend,
	"kernel.observe.sink":     slots.Extend,
	"kernel.operation":        slots.Extend,
	"kernel.ui.panel":         slots.Extend,
	"kernel.secrets":          slots.Extend,
}

// minTier is the least trusted tier each slot accepts. The design gives
// openness only; these are the table's choices.
var minTier = map[string]slots.Tier{
	"kernel.config.backend": slots.Internal,
	"kernel.config.layer":   slots.Private,
	"kernel.secrets":        slots.Private,
}

func kernelEntry(extra func(*loader.Registrar) error) loader.Entry {
	return loader.Entry{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *loader.Registrar) error {
		if err := kernelslots.Declare(r); err != nil {
			return err
		}
		if extra != nil {
			return extra(r)
		}
		return nil
	}}
}

func contributes(id string, tier slots.Tier, slotID string, value any) loader.Entry {
	return loader.Entry{ID: id, Tier: tier, Register: func(r *loader.Registrar) error { return r.Contribute(slotID, value) }}
}

func noop(context.Context, any) (any, error) { return nil, nil }

func TestKernelSlotTable(t *testing.T) {
	l, err := loader.Load([]loader.Entry{kernelEntry(nil)}, config.Plugins{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	var ids []string
	for _, s := range kernelslots.Table() {
		ids = append(ids, s.Spec.ID)
	}
	if got, want := slices.Sorted(slices.Values(ids)), slices.Sorted(maps.Keys(designOpenness)); !slices.Equal(got, want) {
		t.Fatalf("table slots = %v\nwant %v", got, want)
	}
	for id, openness := range designOpenness {
		spec, ok := l.Registry.Spec(id)
		if !ok {
			t.Fatalf("%s is not declared", id)
		}
		want, ok := minTier[id]
		switch {
		case ok:
		case openness == slots.Sealed:
			want = slots.Internal
		default:
			want = slots.ThirdParty
		}
		if spec.Openness != openness || spec.MinTier != want || len(spec.Labels) != 0 {
			t.Errorf("%s = openness %v, min tier %v, labels %v; want %v, %v, none", id, spec.Openness, spec.MinTier, spec.Labels, openness, want)
		}
	}

	t.Run("sealed slots refuse a private contribution", func(t *testing.T) {
		for id, openness := range designOpenness {
			if openness != slots.Sealed {
				continue
			}
			_, err := loader.Load([]loader.Entry{kernelEntry(nil), contributes("outsider", slots.Private, id, broker.Handler(noop))}, config.Plugins{})
			if !errors.Is(err, slots.ErrTier) {
				t.Errorf("private contribution to %s: err = %v, want ErrTier", id, err)
			}
		}
	})

	t.Run("sealed slots accept an internal contribution", func(t *testing.T) {
		l, err := loader.Load([]loader.Entry{kernelEntry(nil), contributes("core", slots.Internal, kernelslots.Pipeline, broker.Handler(noop))}, config.Plugins{})
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
	})

	t.Run("generate takes third-party handlers", func(t *testing.T) {
		l, err := loader.Load([]loader.Entry{kernelEntry(nil), contributes("outside", slots.ThirdParty, kernelslots.Generate, broker.Handler(noop))}, config.Plugins{})
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		_, err = loader.Load([]loader.Entry{kernelEntry(nil), contributes("outside", slots.Internal, kernelslots.Generate, "not a handler")}, config.Plugins{})
		if !errors.Is(err, slots.ErrType) {
			t.Fatalf("non-handler generator: err = %v, want ErrType", err)
		}
	})

	t.Run("config backend takes one internal provider", func(t *testing.T) {
		backend := config.FileBackend(t.TempDir())
		withBackend := kernelEntry(func(r *loader.Registrar) error { return r.Contribute(kernelslots.ConfigBackend, backend) })
		l, err := loader.Load([]loader.Entry{withBackend}, config.Plugins{})
		if err != nil {
			t.Fatal(err)
		}
		got := slots.Get[config.Backend](l.Registry, kernelslots.ConfigBackend)
		l.Close()
		if len(got) != 1 || got[0] != backend {
			t.Fatalf("backend slot = %v", got)
		}

		_, err = loader.Load([]loader.Entry{withBackend, contributes("second", slots.Internal, kernelslots.ConfigBackend, config.FileBackend(t.TempDir()))}, config.Plugins{})
		if !errors.Is(err, slots.ErrReplaceTaken) {
			t.Fatalf("second internal provider: err = %v, want ErrReplaceTaken", err)
		}
		_, err = loader.Load([]loader.Entry{kernelEntry(nil), contributes("remote", slots.Private, kernelslots.ConfigBackend, config.FileBackend(t.TempDir()))}, config.Plugins{})
		if !errors.Is(err, slots.ErrTier) {
			t.Fatalf("private provider: err = %v, want ErrTier", err)
		}
		_, err = loader.Load([]loader.Entry{kernelEntry(nil), contributes("core", slots.Internal, kernelslots.ConfigBackend, broker.Handler(noop))}, config.Plugins{})
		if !errors.Is(err, slots.ErrType) {
			t.Fatalf("handler as backend: err = %v, want ErrType", err)
		}
	})

	t.Run("only the kernel declares the table", func(t *testing.T) {
		_, err := loader.Load([]loader.Entry{{ID: "impostor", Tier: slots.Internal, Register: kernelslots.Declare}}, config.Plugins{})
		if !errors.Is(err, slots.ErrSlotID) {
			t.Fatalf("non-kernel Declare: err = %v, want ErrSlotID", err)
		}
	})
}
