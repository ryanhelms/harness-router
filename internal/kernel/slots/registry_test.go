package slots

import (
	"errors"
	"slices"
	"testing"
)

// voter stands in for a slot contract type.
type voter interface{ Vote() string }

type namedVoter string

func (v namedVoter) Vote() string { return string(v) }

// newRegistry adds each plugin as the loader would and fails the test on error.
func newRegistry(t *testing.T, plugins ...Plugin) *Registry {
	t.Helper()
	r := New()
	for _, p := range plugins {
		if err := r.AddPlugin(p); err != nil {
			t.Fatalf("AddPlugin(%s): %v", p.ID, err)
		}
	}
	return r
}

func declare(t *testing.T, r *Registry, owner string, spec SlotSpec) {
	t.Helper()
	if err := Declare[voter](r, owner, spec); err != nil {
		t.Fatalf("Declare(%s): %v", spec.ID, err)
	}
}

func contribute(t *testing.T, r *Registry, plugin, slot string, order int, v voter) {
	t.Helper()
	if err := r.Contribute(plugin, slot, order, v); err != nil {
		t.Fatalf("Contribute(%s → %s): %v", plugin, slot, err)
	}
}

func votes(r *Registry, slot string) []string {
	var out []string
	for _, v := range Get[voter](r, slot) {
		out = append(out, v.Vote())
	}
	return out
}

func TestSealedRejectsPrivateAndThirdParty(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "core", Tier: Internal},
		Plugin{ID: "images", Tier: Private},
		Plugin{ID: "outside", Tier: ThirdParty},
	)
	// MinTier says third-party, but Sealed overrides it.
	declare(t, r, Kernel, SlotSpec{ID: "kernel.pipeline", Openness: Sealed, MinTier: ThirdParty})

	for _, p := range []string{"images", "outside"} {
		if err := r.Contribute(p, "kernel.pipeline", 0, namedVoter(p)); !errors.Is(err, ErrTier) {
			t.Errorf("Contribute(%s) to sealed slot: err = %v, want ErrTier", p, err)
		}
	}
	contribute(t, r, "core", "kernel.pipeline", 0, namedVoter("core"))
	if _, err := r.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	if got := votes(r, "kernel.pipeline"); !slices.Equal(got, []string{"core"}) {
		t.Fatalf("votes = %v, want [core]", got)
	}
}

func TestMinTierRejectsLessTrustedContributor(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "images", Tier: Private},
		Plugin{ID: "outside", Tier: ThirdParty},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.generate", Openness: Extend, MinTier: Private})
	if err := r.Contribute("outside", "kernel.generate", 0, namedVoter("x")); !errors.Is(err, ErrTier) {
		t.Fatalf("third-party into MinTier Private: err = %v, want ErrTier", err)
	}
	contribute(t, r, "images", "kernel.generate", 0, namedVoter("images"))
}

func TestExtendOrdersInternalFirstThenConfigured(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "a", Tier: ThirdParty},
		Plugin{ID: "b", Tier: Private},
		Plugin{ID: "c", Tier: Internal},
		Plugin{ID: "d", Tier: Private},
		Plugin{ID: "e", Tier: Internal},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.decision.voter", Openness: Extend, MinTier: ThirdParty})
	// Configured order alone would give a, b, c, d, e. Tier comes first.
	contribute(t, r, "a", "kernel.decision.voter", 1, namedVoter("a"))
	contribute(t, r, "b", "kernel.decision.voter", 2, namedVoter("b"))
	contribute(t, r, "c", "kernel.decision.voter", 5, namedVoter("c"))
	contribute(t, r, "d", "kernel.decision.voter", 1, namedVoter("d"))
	contribute(t, r, "e", "kernel.decision.voter", 4, namedVoter("e"))
	if _, err := r.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"e", "c", "d", "b", "a"}
	if got := votes(r, "kernel.decision.voter"); !slices.Equal(got, want) {
		t.Fatalf("votes = %v, want %v", got, want)
	}
}

func TestExtendTieFailsAtLoad(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "a", Tier: Private},
		Plugin{ID: "b", Tier: Private},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.intent", Openness: Extend, MinTier: ThirdParty})
	contribute(t, r, "a", "kernel.intent", 3, namedVoter("a"))
	contribute(t, r, "b", "kernel.intent", 3, namedVoter("b"))
	if _, err := r.Resolve(nil); !errors.Is(err, ErrTie) {
		t.Fatalf("Resolve: err = %v, want ErrTie", err)
	}
	if got := Get[voter](r, "kernel.intent"); got != nil {
		t.Fatalf("Get after failed Resolve = %v, want nil", got)
	}
}

func TestReplaceRejectsSecondProvider(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "file", Tier: Internal},
		Plugin{ID: "remote", Tier: Internal},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.config.backend", Openness: Replace, MinTier: ThirdParty})
	contribute(t, r, "file", "kernel.config.backend", 0, namedVoter("file"))
	if err := r.Contribute("remote", "kernel.config.backend", 1, namedVoter("remote")); !errors.Is(err, ErrReplaceTaken) {
		t.Fatalf("second provider: err = %v, want ErrReplaceTaken", err)
	}
}

func TestContributingToPluginSlotRequiresOwner(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "images", Tier: Private},
		Plugin{ID: "ming", Tier: ThirdParty},
		Plugin{ID: "flux", Tier: ThirdParty, Requires: []string{"images"}},
	)
	declare(t, r, "images", SlotSpec{ID: "images.worker", Openness: Extend, MinTier: ThirdParty})
	if err := r.Contribute("ming", "images.worker", 0, namedVoter("ming")); !errors.Is(err, ErrRequires) {
		t.Fatalf("contribution without requires: err = %v, want ErrRequires", err)
	}
	contribute(t, r, "flux", "images.worker", 0, namedVoter("flux"))
	// The owner contributes to its own slot without requiring itself.
	contribute(t, r, "images", "images.worker", 1, namedVoter("images"))
}

func TestRequiresCycleRejected(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "a", Tier: Private, Requires: []string{"b"}},
		Plugin{ID: "b", Tier: Private, Requires: []string{"c"}},
		Plugin{ID: "c", Tier: Private, Requires: []string{"a"}},
	)
	if _, err := r.Resolve(nil); !errors.Is(err, ErrCycle) {
		t.Fatalf("Resolve: err = %v, want ErrCycle", err)
	}

	self := newRegistry(t, Plugin{ID: "a", Tier: Private, Requires: []string{"a"}})
	if _, err := self.Resolve(nil); !errors.Is(err, ErrCycle) {
		t.Fatalf("self-require: err = %v, want ErrCycle", err)
	}
}

func TestRequiresUnknownPluginRejected(t *testing.T) {
	r := newRegistry(t, Plugin{ID: "a", Tier: Private, Requires: []string{"missing"}})
	if _, err := r.Resolve(nil); !errors.Is(err, ErrRequires) {
		t.Fatalf("Resolve: err = %v, want ErrRequires", err)
	}
}

func TestSlotIDMustCarryOwnerPrefix(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "images", Tier: Private},
		Plugin{ID: "imagesx", Tier: Private},
	)
	bad := []struct{ owner, id string }{
		{Kernel, "images.worker"},
		{Kernel, "kernelx.pipeline"},
		{Kernel, "kernel."},
		{"images", "kernel.privacy"},
		{"images", "imagesx.worker"},
		{"images", "worker"},
		{"imagesx", "images.worker"},
	}
	for _, c := range bad {
		if err := Declare[voter](r, c.owner, SlotSpec{ID: c.id, Openness: Extend, MinTier: ThirdParty}); !errors.Is(err, ErrSlotID) {
			t.Errorf("Declare(%s, %q): err = %v, want ErrSlotID", c.owner, c.id, err)
		}
	}
	declare(t, r, Kernel, SlotSpec{ID: "kernel.privacy", Openness: Extend, MinTier: ThirdParty})
	declare(t, r, "images", SlotSpec{ID: "images.worker", Openness: Extend, MinTier: ThirdParty})
	declare(t, r, "imagesx", SlotSpec{ID: "imagesx.worker", Openness: Extend, MinTier: ThirdParty})
	if err := Declare[voter](r, "images", SlotSpec{ID: "images.worker", Openness: Extend, MinTier: ThirdParty}); !errors.Is(err, ErrDuplicate) {
		t.Errorf("redeclare: err = %v, want ErrDuplicate", err)
	}
}

func TestPluginIDKernelIsReserved(t *testing.T) {
	r := New()
	for _, id := range []string{Kernel, "", "a.b"} {
		if err := r.AddPlugin(Plugin{ID: id, Tier: Internal}); err == nil {
			t.Errorf("AddPlugin(%q) accepted", id)
		}
	}
	if err := r.AddPlugin(Plugin{ID: "notier"}); !errors.Is(err, ErrTier) {
		t.Errorf("AddPlugin without tier: err = %v, want ErrTier", err)
	}
}

func TestDisablingOwnerDisablesContributionsAndReportsThem(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "core", Tier: Internal},
		Plugin{ID: "images", Tier: Private},
		Plugin{ID: "flux", Tier: ThirdParty, Requires: []string{"images"}},
		Plugin{ID: "ming", Tier: ThirdParty, Requires: []string{"images"}},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.generate", Openness: Extend, MinTier: ThirdParty})
	declare(t, r, "images", SlotSpec{ID: "images.worker", Openness: Extend, MinTier: ThirdParty})
	contribute(t, r, "images", "kernel.generate", 1, namedVoter("images"))
	contribute(t, r, "flux", "kernel.generate", 2, namedVoter("flux"))
	contribute(t, r, "flux", "images.worker", 1, namedVoter("flux"))
	contribute(t, r, "ming", "images.worker", 2, namedVoter("ming"))

	if _, err := r.Resolve([]string{"core"}); !errors.Is(err, ErrNotDisableable) {
		t.Fatalf("disabling an internal plugin: err = %v, want ErrNotDisableable", err)
	}

	report, err := r.Resolve([]string{"images"})
	if err != nil {
		t.Fatal(err)
	}
	var affected []string
	for _, c := range report {
		affected = append(affected, c.Plugin+"→"+c.Slot)
	}
	if want := []string{"flux→images.worker", "ming→images.worker"}; !slices.Equal(affected, want) {
		t.Fatalf("report = %v, want %v", affected, want)
	}
	if got := Get[voter](r, "images.worker"); len(got) != 0 {
		t.Fatalf("images.worker still has %d contributions", len(got))
	}
	// The disabled plugin's own contributions go; others' stay.
	if got := votes(r, "kernel.generate"); !slices.Equal(got, []string{"flux"}) {
		t.Fatalf("kernel.generate = %v, want [flux]", got)
	}
}

func TestContributionCarriesLoaderGrantsAndLocality(t *testing.T) {
	r := newRegistry(t,
		Plugin{ID: "local", Tier: Private, Grants: []Grant{"prompt.read", "prompt.private"}, Locality: LocalVerified},
		Plugin{ID: "net", Tier: ThirdParty, Grants: []Grant{"prompt.read"}},
	)
	declare(t, r, Kernel, SlotSpec{ID: "kernel.decision.voter", Openness: Extend, MinTier: ThirdParty})
	contribute(t, r, "local", "kernel.decision.voter", 1, namedVoter("local"))
	contribute(t, r, "net", "kernel.decision.voter", 1, namedVoter("net"))
	if _, err := r.Resolve(nil); err != nil {
		t.Fatal(err)
	}

	got := r.Contributions("kernel.decision.voter")
	if len(got) != 2 {
		t.Fatalf("contributions = %d, want 2", len(got))
	}
	if c := got[0]; c.Plugin != "local" || c.Tier != Private || c.Locality != LocalVerified ||
		!slices.Equal(c.Grants, []Grant{"prompt.read", "prompt.private"}) {
		t.Fatalf("local contribution = %+v", c)
	}
	// Locality the loader did not set is Network, never LocalVerified.
	if c := got[1]; c.Plugin != "net" || c.Tier != ThirdParty || c.Locality != Network ||
		!slices.Equal(c.Grants, []Grant{"prompt.read"}) {
		t.Fatalf("net contribution = %+v", c)
	}

	// Changing a returned copy does not change the registry.
	got[1].Grants[0] = "prompt.private"
	got[1].Locality = LocalVerified
	again := r.Contributions("kernel.decision.voter")
	if again[1].Locality != Network || again[1].Grants[0] != "prompt.read" {
		t.Fatalf("registry changed through a returned copy: %+v", again[1])
	}
}

func TestContributeRejectsWrongValueType(t *testing.T) {
	r := newRegistry(t, Plugin{ID: "a", Tier: Internal})
	declare(t, r, Kernel, SlotSpec{ID: "kernel.intent", Openness: Extend, MinTier: ThirdParty})
	if err := r.Contribute("a", "kernel.intent", 0, "not a voter"); !errors.Is(err, ErrType) {
		t.Fatalf("wrong type: err = %v, want ErrType", err)
	}
}

func TestRegistryFreezesAfterResolve(t *testing.T) {
	r := newRegistry(t, Plugin{ID: "a", Tier: Internal})
	declare(t, r, Kernel, SlotSpec{ID: "kernel.intent", Openness: Extend, MinTier: ThirdParty})
	if got := Get[voter](r, "kernel.intent"); got != nil {
		t.Fatalf("Get before Resolve = %v, want nil", got)
	}
	if _, err := r.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Contribute("a", "kernel.intent", 0, namedVoter("a")); !errors.Is(err, ErrResolved) {
		t.Fatalf("Contribute after Resolve: err = %v, want ErrResolved", err)
	}
	if err := r.AddPlugin(Plugin{ID: "b", Tier: Private}); !errors.Is(err, ErrResolved) {
		t.Fatalf("AddPlugin after Resolve: err = %v, want ErrResolved", err)
	}
	if _, err := r.Resolve(nil); !errors.Is(err, ErrResolved) {
		t.Fatalf("second Resolve: err = %v, want ErrResolved", err)
	}
}

func TestSpecKeepsValidator(t *testing.T) {
	r := New()
	sentinel := errors.New("bad reply")
	declare(t, r, Kernel, SlotSpec{
		ID: "kernel.generate", Openness: Extend, MinTier: ThirdParty,
		Labels:    []Label{"prompt"},
		Validator: func(any) error { return sentinel },
	})
	spec, ok := r.Spec("kernel.generate")
	if !ok || spec.Validator == nil || !errors.Is(spec.Validator(nil), sentinel) ||
		!slices.Equal(spec.Labels, []Label{"prompt"}) {
		t.Fatalf("Spec = %+v, %v", spec, ok)
	}
	if owner := Owner("images.worker"); owner != "images" {
		t.Fatalf("Owner = %q", owner)
	}
}

func TestConcurrentReadsAfterResolve(t *testing.T) {
	r := newRegistry(t, Plugin{ID: "a", Tier: Internal})
	declare(t, r, Kernel, SlotSpec{ID: "kernel.intent", Openness: Extend, MinTier: ThirdParty})
	contribute(t, r, "a", "kernel.intent", 0, namedVoter("a"))
	if _, err := r.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	for range 8 {
		go func() {
			defer func() { done <- struct{}{} }()
			for range 100 {
				_ = Get[voter](r, "kernel.intent")
				_ = r.Contributions("kernel.intent")
			}
		}()
	}
	for range 8 {
		<-done
	}
}
