package broker

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// TestClientFixedIdentity checks that a Client always calls as its own
// plugin. a owns a.s; b requires a, contributes to a.s and owns b.s. When
// a calls a.s, b's handler runs with b's identity in its context: b's own
// client may call b.s with it, while a's client is refused with it.
func TestClientFixedIdentity(t *testing.T) {
	c := &calls{}
	s := newSetup(t,
		slots.Plugin{ID: "a", Tier: slots.Private},
		slots.Plugin{ID: "b", Tier: slots.Private, Requires: []string{"a"}},
	)
	s.declare("a", slots.SlotSpec{ID: "a.s", Openness: slots.Extend})
	s.declare("b", slots.SlotSpec{ID: "b.s", Openness: slots.Extend})
	s.contribute("b", "b.s", 0, c.handler("b", "inner"))

	var a, bc *Client
	var ownErr, spoofCallErr, spoofPluginErr error
	s.contribute("b", "a.s", 0, Handler(func(ctx context.Context, _ any) (any, error) {
		replies, err := bc.Call(ctx, "b.s", nil, nil)
		switch {
		case err != nil:
			ownErr = err
		case len(replies) != 1 || replies[0].Err != nil || replies[0].Value != "inner":
			ownErr = errors.New("nested call through b's own client did not reach b.s")
		}
		_, spoofCallErr = a.Call(ctx, "a.s", nil, nil)
		_, spoofPluginErr = a.CallPlugin(ctx, "a.s", "b", nil, nil)
		return "outer", nil
	}))
	b := s.broker()
	a, bc = b.For("a"), b.For("b")
	if a.Plugin() != "a" || bc.Plugin() != "b" {
		t.Fatalf("Plugin() = %q, %q; want a, b", a.Plugin(), bc.Plugin())
	}

	replies, err := a.Call(context.Background(), "a.s", nil, nil)
	if err != nil {
		t.Fatalf("a.Call: %v", err)
	}
	if r := replyOf(t, replies, "b"); r.Err != nil || r.Value != "outer" {
		t.Fatalf("b's reply = %+v", r)
	}
	if ownErr != nil {
		t.Fatalf("own client in own handler: %v", ownErr)
	}
	if !errors.Is(spoofCallErr, ErrCaller) {
		t.Fatalf("a.Call with b's context = %v; want ErrCaller", spoofCallErr)
	}
	if !errors.Is(spoofPluginErr, ErrCaller) {
		t.Fatalf("a.CallPlugin with b's context = %v; want ErrCaller", spoofPluginErr)
	}

	// A client cannot call a slot its plugin does not own.
	if _, err := bc.Call(context.Background(), "a.s", nil, nil); !errors.Is(err, ErrCaller) {
		t.Fatalf("b.Call(a.s) = %v; want ErrCaller", err)
	}
	if _, err := bc.CallPlugin(context.Background(), "a.s", "b", nil, nil); !errors.Is(err, ErrCaller) {
		t.Fatalf("b.CallPlugin(a.s) = %v; want ErrCaller", err)
	}
	// CallPlugin through the client reaches the named contributor.
	r, err := bc.CallPlugin(context.Background(), "b.s", "b", nil, nil)
	if err != nil || r.Err != nil || r.Value != "inner" {
		t.Fatalf("b.CallPlugin(b.s, b) = %+v, %v", r, err)
	}
}

// TestClientExposesNoBroker checks that a Client gives a plugin no way to
// reach the *Broker or the registry: it has no exported fields, its
// methods are exactly Call, CallPlugin and Plugin, and no method takes or
// returns a *Broker or *slots.Registry.
func TestClientExposesNoBroker(t *testing.T) {
	typ := reflect.TypeFor[Client]()
	for i := range typ.NumField() {
		if f := typ.Field(i); f.IsExported() {
			t.Errorf("Client has exported field %s", f.Name)
		}
	}
	ptr := reflect.PointerTo(typ)
	var names []string
	forbidden := []reflect.Type{reflect.TypeFor[*Broker](), reflect.TypeFor[Broker](), reflect.TypeFor[*slots.Registry](), reflect.TypeFor[slots.Registry]()}
	for j := range ptr.NumMethod() {
		m := ptr.Method(j)
		names = append(names, m.Name)
		for i := range m.Type.NumIn() {
			for _, bad := range forbidden {
				if m.Type.In(i) == bad {
					t.Errorf("Client.%s takes %s", m.Name, bad)
				}
			}
		}
		for i := range m.Type.NumOut() {
			for _, bad := range forbidden {
				if m.Type.Out(i) == bad {
					t.Errorf("Client.%s returns %s", m.Name, bad)
				}
			}
		}
	}
	want := []string{"Call", "CallPlugin", "Plugin"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("Client methods = %v; want %v", names, want)
	}
}
