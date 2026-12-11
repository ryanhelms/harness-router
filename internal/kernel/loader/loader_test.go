package loader

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// reply returns a handler that answers v.
func reply(v any) broker.Handler {
	return func(context.Context, any) (any, error) { return v, nil }
}

// load runs Load and closes the result when the test ends.
func load(t *testing.T, entries []Entry, settings config.Plugins) *Loaded {
	t.Helper()
	l, err := Load(entries, settings)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Cleanup(l.Close)
	return l
}

// noop registers nothing.
func noop(*Registrar) error { return nil }

func plugin(t *testing.T, l *Loaded, id string) slots.Plugin {
	t.Helper()
	p, ok := l.Registry.Plugin(id)
	if !ok {
		t.Fatalf("plugin %s not in the registry", id)
	}
	return p
}

func TestInternalGrants(t *testing.T) {
	l := load(t, []Entry{
		// The entry lists no grants and Network; the loader still gives an
		// internal plugin every grant and LocalVerified.
		{ID: "core", Tier: slots.Internal, Register: noop},
		{ID: "core2", Tier: slots.Internal, Grants: []slots.Grant{broker.PromptRead}, Locality: slots.Network, Register: noop},
	}, config.Plugins{})
	want := []slots.Grant{broker.PromptPrivate, broker.PromptRead, broker.WorkspaceRead}
	for _, id := range []string{"core", "core2"} {
		p := plugin(t, l, id)
		got := slices.Clone(p.Grants)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s grants = %v; want %v", id, got, want)
		}
		if p.Locality != slots.LocalVerified {
			t.Errorf("%s locality = %v; want LocalVerified", id, p.Locality)
		}
		if p.Tier != slots.Internal {
			t.Errorf("%s tier = %v; want internal", id, p.Tier)
		}
	}
}

func TestPrivateGetsExactlyListedGrants(t *testing.T) {
	l := load(t, []Entry{
		{ID: "imgs", Tier: slots.Private, Grants: []slots.Grant{broker.PromptRead}, Register: noop},
		{ID: "bare", Tier: slots.Private, Register: noop},
		{ID: "local", Tier: slots.Private, Grants: []slots.Grant{broker.PromptRead, broker.PromptPrivate}, Locality: slots.LocalVerified, Register: noop},
	}, config.Plugins{})
	cases := []struct {
		id     string
		grants []slots.Grant
		loc    slots.Locality
	}{
		{"imgs", []slots.Grant{broker.PromptRead}, slots.Network},
		{"bare", nil, slots.Network},
		{"local", []slots.Grant{broker.PromptRead, broker.PromptPrivate}, slots.LocalVerified},
	}
	for _, c := range cases {
		p := plugin(t, l, c.id)
		if !slices.Equal(p.Grants, c.grants) {
			t.Errorf("%s grants = %v; want %v", c.id, p.Grants, c.grants)
		}
		if p.Locality != c.loc {
			t.Errorf("%s locality = %v; want %v", c.id, p.Locality, c.loc)
		}
	}
}

func TestEntryChecks(t *testing.T) {
	ok := func(*Registrar) error { return nil }
	cases := []struct {
		name    string
		entries []Entry
	}{
		{"unknown grant", []Entry{{ID: "p", Tier: slots.Private, Grants: []slots.Grant{"net.raw"}, Register: ok}}},
		{"third-party claims LocalVerified", []Entry{{ID: "p", Tier: slots.ThirdParty, Locality: slots.LocalVerified, Register: ok}}},
		{"no tier", []Entry{{ID: "p", Register: ok}}},
		{"no Register", []Entry{{ID: "p", Tier: slots.Private}}},
		{"duplicate ID", []Entry{{ID: "p", Tier: slots.Private, Register: ok}, {ID: "p", Tier: slots.Private, Register: ok}}},
		{"kernel not internal", []Entry{{ID: slots.Kernel, Tier: slots.Private, Register: ok}}},
		{"Register fails", []Entry{{ID: "p", Tier: slots.Private, Register: func(*Registrar) error { return errors.New("boom") }}}},
		{"Register panics", []Entry{{ID: "p", Tier: slots.Private, Register: func(*Registrar) error { panic("boom") }}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if l, err := Load(c.entries, config.Plugins{}); err == nil {
				l.Close()
				t.Fatal("Load succeeded")
			}
		})
	}
}

// TestThirdPartyNeverPrivateLoader checks the loader's gate on its own: a
// third-party entry that lists prompt.private never loads, whatever its
// other grants and locality.
func TestThirdPartyNeverPrivateLoader(t *testing.T) {
	cases := []struct {
		name   string
		grants []slots.Grant
	}{
		{"alone", []slots.Grant{broker.PromptPrivate}},
		{"with every grant", []slots.Grant{broker.PromptRead, broker.PromptPrivate, broker.WorkspaceRead}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, err := Load([]Entry{
				{ID: "trusted", Tier: slots.Private, Grants: []slots.Grant{broker.PromptRead, broker.PromptPrivate}, Locality: slots.LocalVerified, Register: noop},
				{ID: "acme", Tier: slots.ThirdParty, Grants: c.grants, Register: noop},
			}, config.Plugins{})
			if err == nil {
				l.Close()
				t.Fatal("Load succeeded; a third-party entry holds prompt.private")
			}
			if !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), string(broker.PromptPrivate)) {
				t.Fatalf("Load error %q does not name the plugin and the grant", err)
			}
		})
	}
	// The same entry without prompt.private loads.
	load(t, []Entry{{ID: "acme", Tier: slots.ThirdParty, Grants: []slots.Grant{broker.PromptRead, broker.WorkspaceRead}, Register: noop}}, config.Plugins{})
}

// orderEntries links a then b, each contributing to kernel.x, which the
// kernel entry declares last.
func orderEntries() []Entry {
	return []Entry{
		{ID: "a", Tier: slots.Private, Register: func(r *Registrar) error {
			return r.Contribute("kernel.x", reply("a"))
		}},
		{ID: "b", Tier: slots.Private, Register: func(r *Registrar) error {
			return r.Contribute("kernel.x", reply("b"))
		}},
		{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *Registrar) error {
			return Declare[broker.Handler](r, slots.SlotSpec{ID: "kernel.x", Openness: slots.Extend, MinTier: slots.ThirdParty})
		}},
	}
}

func contributors(l *Loaded, slotID string) []string {
	var ids []string
	for _, c := range l.Registry.Contributions(slotID) {
		ids = append(ids, c.Plugin)
	}
	return ids
}

func TestConfiguredOrder(t *testing.T) {
	// No order configured: list position.
	l := load(t, orderEntries(), config.Plugins{})
	if got := contributors(l, "kernel.x"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("default order = %v; want [a b]", got)
	}

	// plugins.order wins over list position.
	l = load(t, orderEntries(), config.Plugins{Order: map[string][]string{"kernel.x": {"b", "a"}}})
	if got := contributors(l, "kernel.x"); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("configured order = %v; want [b a]", got)
	}

	// Listed plugins come first; unlisted ones follow in list position.
	entries := append(orderEntries(), Entry{ID: "c", Tier: slots.Private, Register: func(r *Registrar) error {
		return r.Contribute("kernel.x", reply("c"))
	}})
	l = load(t, entries, config.Plugins{Order: map[string][]string{"kernel.x": {"c"}}})
	if got := contributors(l, "kernel.x"); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Errorf("partial order = %v; want [c a b]", got)
	}

	// The internal tier still runs first, whatever the configured order.
	entries = append(orderEntries(), Entry{ID: "core", Tier: slots.Internal, Register: func(r *Registrar) error {
		return r.Contribute("kernel.x", reply("core"))
	}})
	l = load(t, entries, config.Plugins{Order: map[string][]string{"kernel.x": {"b", "a", "core"}}})
	if got := contributors(l, "kernel.x"); !slices.Equal(got, []string{"core", "b", "a"}) {
		t.Errorf("tiered order = %v; want [core b a]", got)
	}

	// A plugin cannot pass its own order: Contribute takes only a slot ID
	// and a value.
	m, ok := reflect.TypeFor[*Registrar]().MethodByName("Contribute")
	if !ok {
		t.Fatal("Registrar has no Contribute method")
	}
	in := []reflect.Type{reflect.TypeFor[*Registrar](), reflect.TypeFor[string](), reflect.TypeFor[any]()}
	if m.Type.NumIn() != len(in) {
		t.Fatalf("Registrar.Contribute is %s; want func(string, any) error", m.Type)
	}
	for i, typ := range in {
		if m.Type.In(i) != typ {
			t.Fatalf("Registrar.Contribute is %s; want func(string, any) error", m.Type)
		}
	}
}

func TestOnePluginContributesTwiceWithoutTie(t *testing.T) {
	// The kernel contributes two handlers (text and image) to one slot.
	l := load(t, []Entry{{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *Registrar) error {
		if err := Declare[broker.Handler](r, slots.SlotSpec{ID: "kernel.gen", Openness: slots.Extend, MinTier: slots.ThirdParty}); err != nil {
			return err
		}
		if err := r.Contribute("kernel.gen", reply("text")); err != nil {
			return err
		}
		return r.Contribute("kernel.gen", reply("image"))
	}}}, config.Plugins{})
	cs := l.Registry.Contributions("kernel.gen")
	if len(cs) != 2 || cs[0].Value.(broker.Handler) == nil {
		t.Fatalf("contributions = %+v", cs)
	}
	c, _ := l.Client(slots.Kernel)
	replies, err := c.Call(context.Background(), "kernel.gen", nil, nil)
	if err != nil || len(replies) != 2 || replies[0].Value != "text" || replies[1].Value != "image" {
		t.Fatalf("replies = %+v, %v; want text then image", replies, err)
	}
}

func TestDisabled(t *testing.T) {
	entries := func() []Entry {
		return []Entry{
			{ID: "core", Tier: slots.Internal, Register: noop},
			{ID: "imgs", Tier: slots.Private, Register: func(r *Registrar) error {
				if err := Declare[broker.Handler](r, slots.SlotSpec{ID: "imgs.worker", Openness: slots.Extend, MinTier: slots.ThirdParty}); err != nil {
					return err
				}
				return r.Contribute("kernel.x", reply("imgs"))
			}},
			// worker contributes to imgs' slot; it is lost when imgs is off.
			{ID: "worker", Tier: slots.Private, Requires: []string{"imgs"}, Register: func(r *Registrar) error {
				return r.Contribute("imgs.worker", reply("worker"))
			}},
			{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *Registrar) error {
				return Declare[broker.Handler](r, slots.SlotSpec{ID: "kernel.x", Openness: slots.Extend, MinTier: slots.ThirdParty})
			}},
		}
	}

	l := load(t, entries(), config.Plugins{Disabled: []string{"imgs"}})
	if got := contributors(l, "kernel.x"); len(got) != 0 {
		t.Errorf("kernel.x contributors = %v; want none with imgs disabled", got)
	}
	if len(l.Lost) != 1 || l.Lost[0].Plugin != "worker" || l.Lost[0].Slot != "imgs.worker" {
		t.Errorf("Lost = %+v; want worker's contribution to imgs.worker", l.Lost)
	}
	if !slices.Equal(l.Disabled, []string{"imgs"}) {
		t.Errorf("Disabled = %v; want [imgs]", l.Disabled)
	}
	if _, ok := l.Client("imgs"); ok {
		t.Error("a disabled plugin has a client")
	}
	if _, ok := l.Client("worker"); !ok {
		t.Error("worker has no client")
	}

	// A disabled ID that no entry links is ignored.
	l = load(t, entries(), config.Plugins{Disabled: []string{"not-linked"}})
	if len(l.Disabled) != 0 || len(l.Lost) != 0 {
		t.Errorf("Disabled = %v, Lost = %v; want none", l.Disabled, l.Lost)
	}

	// Disabling an internal plugin fails.
	if l, err := Load(entries(), config.Plugins{Disabled: []string{"core"}}); !errors.Is(err, slots.ErrNotDisableable) {
		if l != nil {
			l.Close()
		}
		t.Fatalf("disable internal: %v; want ErrNotDisableable", err)
	}
}

func TestClients(t *testing.T) {
	var kept *Registrar
	l := load(t, []Entry{
		{ID: "a", Tier: slots.Private, Dir: "/legacy/a", Register: func(r *Registrar) error {
			kept = r
			if r.Plugin() != "a" || r.Dir() != "/legacy/a" {
				t.Errorf("Registrar = %s, %s", r.Plugin(), r.Dir())
			}
			if c := r.Client(); c == nil || c.Plugin() != "a" {
				t.Errorf("Registrar.Client = %v", c)
			}
			return Declare[broker.Handler](r, slots.SlotSpec{ID: "a.s", Openness: slots.Extend, MinTier: slots.ThirdParty})
		}},
		{ID: "b", Tier: slots.Private, Requires: []string{"a"}, Register: func(r *Registrar) error {
			return r.Contribute("a.s", reply("b"))
		}},
	}, config.Plugins{})

	a, ok := l.Client("a")
	if !ok || a.Plugin() != "a" {
		t.Fatalf("Client(a) = %v, %v", a, ok)
	}
	replies, err := a.Call(context.Background(), "a.s", nil, nil)
	if err != nil || len(replies) != 1 || replies[0].Value != "b" {
		t.Fatalf("a.Call = %+v, %v", replies, err)
	}
	b, ok := l.Client("b")
	if !ok {
		t.Fatal("b has no client")
	}
	if _, err := b.Call(context.Background(), "a.s", nil, nil); !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("b.Call(a.s) = %v; want ErrCaller", err)
	}
	if k, ok := l.Client(slots.Kernel); !ok || k.Plugin() != slots.Kernel {
		t.Fatalf("Client(kernel) = %v, %v", k, ok)
	}
	if _, ok := l.Client("nobody"); ok {
		t.Fatal("Client(nobody) exists")
	}
	if d, _ := l.Dir("a"); d != "/legacy/a" {
		t.Fatalf("Dir(a) = %q", d)
	}

	// A Registrar kept past Load refuses further registration.
	if err := kept.Contribute("a.s", reply("late")); !errors.Is(err, ErrClosed) {
		t.Fatalf("late Contribute = %v; want ErrClosed", err)
	}
	if err := Declare[broker.Handler](kept, slots.SlotSpec{ID: "a.late", MinTier: slots.ThirdParty}); !errors.Is(err, ErrClosed) {
		t.Fatalf("late Declare = %v; want ErrClosed", err)
	}
}

func TestRegistrationErrorsSurface(t *testing.T) {
	cases := []struct {
		name    string
		entries []Entry
		want    error
	}{
		{"unknown slot", []Entry{{ID: "p", Tier: slots.Private, Register: func(r *Registrar) error {
			return r.Contribute("kernel.none", reply(1))
		}}}, slots.ErrUnknown},
		{"slot outside own namespace", []Entry{{ID: "p", Tier: slots.Private, Register: func(r *Registrar) error {
			return Declare[broker.Handler](r, slots.SlotSpec{ID: "q.s", MinTier: slots.ThirdParty})
		}}}, slots.ErrSlotID},
		{"requires cycle", []Entry{
			{ID: "p", Tier: slots.Private, Requires: []string{"q"}, Register: noop},
			{ID: "q", Tier: slots.Private, Requires: []string{"p"}, Register: noop},
		}, slots.ErrCycle},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, err := Load(c.entries, config.Plugins{})
			if !errors.Is(err, c.want) {
				if l != nil {
					l.Close()
				}
				t.Fatalf("Load = %v; want %v", err, c.want)
			}
		})
	}
}

func TestWithSpans(t *testing.T) {
	spans := make(chan broker.Span, 4)
	l, err := Load([]Entry{{ID: slots.Kernel, Tier: slots.Internal, Register: func(r *Registrar) error {
		if err := Declare[broker.Handler](r, slots.SlotSpec{ID: "kernel.x", Openness: slots.Extend, MinTier: slots.ThirdParty}); err != nil {
			return err
		}
		return r.Contribute("kernel.x", reply("k"))
	}}}, config.Plugins{}, WithSpans(func(s broker.Span) { spans <- s }))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	defer l.Close()
	k, _ := l.Client(slots.Kernel)
	if _, err := k.Call(context.Background(), "kernel.x", nil, nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
	// Spans arrive asynchronously; wait for the one this call made.
	if s := <-spans; s.Slot != "kernel.x" || s.Outcome != broker.OutcomeOK {
		t.Fatalf("span = %+v", s)
	}
}
