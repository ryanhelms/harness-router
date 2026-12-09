package sdk_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// fakeRegistrar records what a plugin registers.
type fakeRegistrar struct {
	decls   []sdk.Declaration
	contrib []sdk.Contribution
}

func (r *fakeRegistrar) Host() sdk.Host { return nil }

func (r *fakeRegistrar) Declare(d sdk.Declaration) error {
	r.decls = append(r.decls, d)
	return nil
}

func (r *fakeRegistrar) Contribute(c sdk.Contribution) error {
	r.contrib = append(r.contrib, c)
	return nil
}

// solidWorker is a minimal imageworker.v1 implementation.
type solidWorker struct{}

func (solidWorker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	return imageworkerv1.DescribeReply{
		ID: "test/solid", Protocol: "solid", WireModel: "solid", SquareSizes: []imageworkerv1.Size{64},
	}, nil
}

func (solidWorker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	return imageworkerv1.ReadyReply{Ready: true}, nil
}

func (solidWorker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	png := "iVBORw0KGgo="
	return imageworkerv1.RenderReply{PNG: &png}, nil
}

func TestTypedSlot(t *testing.T) {
	r := &fakeRegistrar{}
	workers, err := sdk.DeclareSlot(r, sdk.SlotSpec[imageworkerv1.Worker]{
		ID: "images.worker", Openness: sdk.Extend, MinTier: sdk.ThirdParty,
		Labels: []sdk.Label{sdk.Prompt},
	})
	if err != nil {
		t.Fatalf("DeclareSlot: %v", err)
	}
	if workers.ID() != "images.worker" {
		t.Errorf("handle ID = %q, want images.worker", workers.ID())
	}
	if len(r.decls) != 1 {
		t.Fatalf("declarations = %d, want 1", len(r.decls))
	}
	d := r.decls[0]
	if d.ID != "images.worker" || d.Openness != wire.OpennessExtend {
		t.Errorf("declared %q %q", d.ID, d.Openness)
	}
	if d.MinTier == nil || *d.MinTier != wire.TierThirdParty {
		t.Errorf("declared min tier = %v, want third-party", d.MinTier)
	}
	if !slices.Equal(d.Labels, wire.Labels{wire.LabelPrompt}) {
		t.Errorf("declared labels = %v, want [prompt]", d.Labels)
	}
	if d.Contract == nil || *d.Contract != "imageworker.v1" {
		t.Errorf("declared contract = %v, want imageworker.v1", d.Contract)
	}
	if d.ValidateReply == nil {
		t.Fatal("declaration has no ValidateReply")
	}
	if err := d.ValidateReply(imageworkerv1.ReadyReply{Ready: true}); err != nil {
		t.Errorf("ValidateReply(valid reply) = %v", err)
	}
	if err := d.ValidateReply(&imageworkerv1.ReadyReply{Ready: true}); err != nil {
		t.Errorf("ValidateReply(pointer to valid reply) = %v", err)
	}
	if err := d.ValidateReply(imageworkerv1.DescribeReply{}); !errors.Is(err, sdk.ErrInvalidReply) {
		t.Errorf("ValidateReply(invalid reply) = %v, want ErrInvalidReply", err)
	}
	if err := d.ValidateReply("not a reply"); !errors.Is(err, sdk.ErrInvalidReply) {
		t.Errorf("ValidateReply(wrong type) = %v, want ErrInvalidReply", err)
	}
	if err := d.ValidateReply(nil); !errors.Is(err, sdk.ErrInvalidReply) {
		t.Errorf("ValidateReply(nil) = %v, want ErrInvalidReply", err)
	}

	// The compile-time check is the signature: Slot[T].Contribute takes a
	// T, so a value that does not implement imageworkerv1.Worker does not
	// compile here.
	if err := workers.Contribute(r, solidWorker{}); err != nil {
		t.Fatalf("Contribute: %v", err)
	}
	if len(r.contrib) != 1 {
		t.Fatalf("contributions = %d, want 1", len(r.contrib))
	}
	c := r.contrib[0]
	if c.Slot != "images.worker" || c.Contract != "imageworker.v1" || c.Handler == nil {
		t.Fatalf("contribution = %+v", c.Contribution)
	}
	got, err := c.Handler(context.Background(), sdk.Envelope{Method: "ready", Value: imageworkerv1.ReadyRequest{}})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got != (imageworkerv1.ReadyReply{Ready: true}) {
		t.Errorf("handler reply = %#v", got)
	}

	// The contract package's handle reaches the same slot.
	if err := imageworkerv1.Slot.Contribute(r, solidWorker{}); err != nil {
		t.Fatalf("Contribute through imageworkerv1.Slot: %v", err)
	}
	if r.contrib[1].Slot != "images.worker" {
		t.Errorf("imageworkerv1.Slot contributes to %q", r.contrib[1].Slot)
	}

	var nilWorker imageworkerv1.Worker
	if err := workers.Contribute(r, nilWorker); err == nil {
		t.Error("Contribute(nil) succeeded")
	}
	if err := workers.Contribute(r, (*solidWorker)(nil)); err == nil {
		t.Error("Contribute(typed nil pointer) succeeded")
	}
	if len(r.contrib) != 2 {
		t.Errorf("failed contributions reached the registrar: %d", len(r.contrib))
	}
}

func TestDeclareSlotRefuses(t *testing.T) {
	r := &fakeRegistrar{}
	if _, err := sdk.DeclareSlot(r, sdk.SlotSpec[io.Reader]{ID: "images.reader", Openness: sdk.Extend}); !errors.Is(err, sdk.ErrNoContract) {
		t.Errorf("non-contract type: err = %v, want ErrNoContract", err)
	}
	if err := sdk.SlotOf[io.Reader]("images.reader").Contribute(r, strings.NewReader("")); !errors.Is(err, sdk.ErrNoContract) {
		t.Errorf("contribute non-contract type: err = %v, want ErrNoContract", err)
	}
	for _, spec := range []sdk.SlotSpec[imageworkerv1.Worker]{
		{ID: "noprefix", Openness: sdk.Extend},
		{ID: "Images.worker", Openness: sdk.Extend},
		{ID: "images.worker", Openness: "open"},
		{ID: "images.worker", Openness: sdk.Extend, MinTier: "root"},
		{ID: "images.worker", Openness: sdk.Extend, Labels: []sdk.Label{"secret"}},
	} {
		if _, err := sdk.DeclareSlot(r, spec); err == nil {
			t.Errorf("DeclareSlot(%+v) succeeded", spec)
		}
	}
	if err := sdk.SlotOf[imageworkerv1.Worker]("bad slot").Contribute(r, solidWorker{}); err == nil {
		t.Error("Contribute to an invalid slot ID succeeded")
	}
	if len(r.decls) != 0 || len(r.contrib) != 0 {
		t.Errorf("refused calls reached the registrar: %d declarations, %d contributions", len(r.decls), len(r.contrib))
	}
}

// TestRegistrarTakesNoTrustOrOrder: a plugin cannot set its own order,
// tier, grants or locality through the Registrar. The only tier it passes
// is a declared slot's MinTier.
func TestRegistrarTakesNoTrustOrOrder(t *testing.T) {
	forbiddenName := func(name string) bool {
		n := strings.ToLower(name)
		for _, w := range []string{"order", "priority", "tier", "grant", "locality"} {
			if strings.Contains(n, w) {
				return true
			}
		}
		return false
	}
	forbiddenType := map[reflect.Type]bool{
		reflect.TypeOf(wire.Tier("")):     true,
		reflect.TypeOf(wire.Grant("")):    true,
		reflect.TypeOf(wire.Locality("")): true,
	}
	allowed := map[string]bool{"Declaration.SlotSpec.MinTier": true}

	var bad []string
	var check func(path string, t reflect.Type, seen map[reflect.Type]bool)
	check = func(path string, t reflect.Type, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		if forbiddenType[t] && !allowed[path] {
			bad = append(bad, path+" has type "+t.String())
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			check(path, t.Elem(), seen)
		case reflect.Map:
			check(path, t.Key(), seen)
			check(path, t.Elem(), seen)
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				p := path + "." + f.Name
				if forbiddenName(f.Name) && !allowed[p] {
					bad = append(bad, p+" is named for order or trust")
				}
				check(p, f.Type, seen)
			}
		}
	}

	rt := reflect.TypeOf((*sdk.Registrar)(nil)).Elem()
	for i := 0; i < rt.NumMethod(); i++ {
		m := rt.Method(i)
		if forbiddenName(m.Name) {
			bad = append(bad, "method "+m.Name)
		}
		for j := 0; j < m.Type.NumIn(); j++ {
			in := m.Type.In(j)
			check(in.Name(), in, map[reflect.Type]bool{})
		}
	}
	for _, b := range bad {
		t.Errorf("Registrar: %s", b)
	}
}

// methodNames returns the method names of the interface I, sorted.
func methodNames[I any]() []string {
	t := reflect.TypeOf((*I)(nil)).Elem()
	var names []string
	for i := 0; i < t.NumMethod(); i++ {
		names = append(names, t.Method(i).Name)
	}
	return names
}

// TestHostMethods pins Host's method set, so a method that leaks a kernel
// pointer or a path outside the plugin's directory breaks this test.
func TestHostMethods(t *testing.T) {
	want := []string{"Broker", "Config", "Dir", "Record", "State", "Workspace"}
	if got := methodNames[sdk.Host](); !slices.Equal(got, want) {
		t.Fatalf("Host methods = %v, want %v", got, want)
	}
	ht := reflect.TypeOf((*sdk.Host)(nil)).Elem()
	const module = "github.com/ryanhelms/harness-router/sdk/go"
	for i := 0; i < ht.NumMethod(); i++ {
		m := ht.Method(i)
		for j := 0; j < m.Type.NumOut(); j++ {
			out := m.Type.Out(j)
			if p := out.PkgPath(); p != "" && p != module && !strings.HasPrefix(p, module+"/") {
				t.Errorf("Host.%s returns %v from outside the SDK", m.Name, out)
			}
		}
	}
	dir, _ := ht.MethodByName("Dir")
	if dir.Type.NumIn() != 0 || dir.Type.NumOut() != 1 || dir.Type.Out(0).Kind() != reflect.String {
		t.Errorf("Host.Dir has type %v, want func() string", dir.Type)
	}
}

func TestStateLimits(t *testing.T) {
	if got, want := methodNames[sdk.State](), []string{"Delete", "Get", "Put"}; !slices.Equal(got, want) {
		t.Fatalf("State methods = %v, want %v", got, want)
	}
	for _, key := range []string{"a", "jobs.index", "a-b_c.9", strings.Repeat("k", sdk.MaxStateKeyLen)} {
		if err := sdk.CheckStateKey(key); err != nil {
			t.Errorf("CheckStateKey(%q) = %v", key, err)
		}
	}
	for _, key := range []string{"", strings.Repeat("k", sdk.MaxStateKeyLen+1), "Key", "a/b", "a b", "é", "a\x00"} {
		if err := sdk.CheckStateKey(key); !errors.Is(err, sdk.ErrStateKey) {
			t.Errorf("CheckStateKey(%q) = %v, want ErrStateKey", key, err)
		}
	}
	if sdk.MaxStateValueLen != 1<<20 {
		t.Errorf("MaxStateValueLen = %d, want 1 MiB", sdk.MaxStateValueLen)
	}
	for _, n := range []int{0, 1, sdk.MaxStateValueLen} {
		if err := sdk.CheckStateValue(make([]byte, n)); err != nil {
			t.Errorf("CheckStateValue(%d bytes) = %v", n, err)
		}
	}
	if err := sdk.CheckStateValue(make([]byte, sdk.MaxStateValueLen+1)); !errors.Is(err, sdk.ErrStateValue) {
		t.Errorf("CheckStateValue(1 MiB + 1) = %v, want ErrStateValue", err)
	}
}
