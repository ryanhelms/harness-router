package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"

	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// Envelope is one method call on a contribution. The same adapter serves
// calls in process and, from Plan D, over stdio.
type Envelope struct {
	// Method is the contract method, such as describe or render.
	Method string
	// Params is the request as JSON, from a process or a test vector.
	Params json.RawMessage
	// Value is the request as its generated Go type (or a pointer to it),
	// in process. It skips the JSON round trip, not Validate. Set exactly
	// one of Params and Value.
	Value any
}

// Handler serves one contribution: it decodes the envelope, calls the
// implementation and returns the reply as its generated Go type.
type Handler func(ctx context.Context, env Envelope) (any, error)

// Adapter errors. The adapter wraps them with the method name; match them
// with errors.Is. An implementation's own error is returned unchanged.
var (
	// ErrInvalidRequest: the request did not decode, or failed Validate.
	// The implementation did not run.
	ErrInvalidRequest = errors.New("sdk: invalid request")
	// ErrInvalidReply: the implementation's reply failed Validate.
	ErrInvalidReply = errors.New("sdk: invalid reply")
	// ErrUnknownMethod: the contract has no such method.
	ErrUnknownMethod = errors.New("sdk: unknown method")
)

// validator is the method every generated type has.
type validator interface{ Validate() error }

// Method is one contract method bound to the contract interface I.
type Method[I any] struct {
	name  string
	reply reflect.Type
	call  func(ctx context.Context, impl I, env Envelope) (any, error)
}

// Bind binds a contract method to its implementation, given as a method
// expression such as Worker.Render. Req and Rep are the method's generated
// <Method>Request and <Method>Reply types.
func Bind[I any, Req, Rep validator](name string, fn func(I, context.Context, Req) (Rep, error)) Method[I] {
	return Method[I]{
		name:  name,
		reply: typeOf[Rep](),
		call: func(ctx context.Context, impl I, env Envelope) (any, error) {
			req, err := decodeRequest[Req](env)
			if err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrInvalidRequest, name, err)
			}
			if err := req.Validate(); err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrInvalidRequest, name, err)
			}
			rep, err := fn(impl, ctx, req)
			if err != nil {
				return nil, err
			}
			if err := rep.Validate(); err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrInvalidReply, name, err)
			}
			return rep, nil
		},
	}
}

func decodeRequest[Req any](env Envelope) (Req, error) {
	var req Req
	switch {
	case env.Value != nil && len(env.Params) > 0:
		return req, errors.New("both params and value set")
	case env.Value != nil:
		switch v := env.Value.(type) {
		case Req:
			return v, nil
		case *Req:
			if v == nil {
				return req, errors.New("nil value")
			}
			return *v, nil
		default:
			return req, fmt.Errorf("value of type %T, want %T", env.Value, req)
		}
	case len(env.Params) > 0:
		if err := json.Unmarshal(env.Params, &req); err != nil {
			return req, err
		}
		return req, nil
	default:
		return req, errors.New("no params")
	}
}

// Contract is a public contract, such as imageworker.v1, bound to its Go
// interface I. Each contract package creates one with NewContract.
type Contract[I any] struct {
	id      wire.ContractID
	methods map[string]Method[I]
	replies map[reflect.Type]bool
}

// contract is the untyped view of a Contract, found by its interface type.
type contract struct {
	id            wire.ContractID
	adapt         func(impl any) (Handler, error)
	validateReply func(reply any) error
}

var (
	contractsMu sync.RWMutex
	contracts   = map[reflect.Type]*contract{}
)

// NewContract creates the contract id with its methods and registers it
// for the interface I, so slots of type I find it. It panics on an invalid
// or duplicate ID, method name or interface: contract packages call it
// while they initialize.
func NewContract[I any](id string, methods ...Method[I]) *Contract[I] {
	t := typeOf[I]()
	if t.Kind() != reflect.Interface {
		panic(fmt.Sprintf("sdk: contract %s: %v is not an interface", id, t))
	}
	if err := wire.ContractID(id).Validate(); err != nil {
		panic(fmt.Sprintf("sdk: contract %s: %v", id, err))
	}
	c := &Contract[I]{
		id:      wire.ContractID(id),
		methods: make(map[string]Method[I], len(methods)),
		replies: make(map[reflect.Type]bool, len(methods)),
	}
	for _, m := range methods {
		if err := wire.MethodName(m.name).Validate(); err != nil {
			panic(fmt.Sprintf("sdk: contract %s: method %q: %v", id, m.name, err))
		}
		if _, ok := c.methods[m.name]; ok {
			panic(fmt.Sprintf("sdk: contract %s: duplicate method %s", id, m.name))
		}
		c.methods[m.name] = m
		c.replies[m.reply] = true
	}
	contractsMu.Lock()
	defer contractsMu.Unlock()
	if _, ok := contracts[t]; ok {
		panic(fmt.Sprintf("sdk: contract %s: interface %v already registered", id, t))
	}
	contracts[t] = &contract{
		id: c.id,
		adapt: func(impl any) (Handler, error) {
			i, ok := impl.(I)
			if !ok {
				return nil, fmt.Errorf("sdk: contract %s: %T does not implement %v", id, impl, t)
			}
			return c.Adapt(i)
		},
		validateReply: c.ValidateReply,
	}
	return c
}

func contractFor[T any]() (*contract, error) {
	t := typeOf[T]()
	contractsMu.RLock()
	c, ok := contracts[t]
	contractsMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %v", ErrNoContract, t)
	}
	return c, nil
}

// ID returns the contract ID, such as imageworker.v1.
func (c *Contract[I]) ID() string { return string(c.id) }

// Methods returns the contract's method names, sorted.
func (c *Contract[I]) Methods() []string {
	names := make([]string, 0, len(c.methods))
	for n := range c.methods {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Adapt turns impl into one Handler. The handler validates the request
// before the call and the reply after it.
func (c *Contract[I]) Adapt(impl I) (Handler, error) {
	if isNil(impl) {
		return nil, fmt.Errorf("sdk: contract %s: nil implementation", c.id)
	}
	return func(ctx context.Context, env Envelope) (any, error) {
		m, ok := c.methods[env.Method]
		if !ok {
			return nil, fmt.Errorf("%w: %s: %q", ErrUnknownMethod, c.id, env.Method)
		}
		return m.call(ctx, impl, env)
	}, nil
}

// ValidateReply checks that reply is one of the contract's reply types, or
// a non-nil pointer to one, and that it passes Validate. A failure wraps
// ErrInvalidReply.
func (c *Contract[I]) ValidateReply(reply any) error {
	v := reflect.ValueOf(reply)
	if v.Kind() == reflect.Pointer && !v.IsNil() && c.replies[v.Type().Elem()] {
		v = v.Elem()
	}
	if !v.IsValid() || !c.replies[v.Type()] {
		return fmt.Errorf("%w: %s: reply of type %T", ErrInvalidReply, c.id, reply)
	}
	if err := v.Interface().(validator).Validate(); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrInvalidReply, c.id, err)
	}
	return nil
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return r.IsNil()
	}
	return false
}
