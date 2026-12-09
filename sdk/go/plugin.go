// Package sdk is the hand-written Go runtime for Harness Router plugins.
//
// A plugin implements Plugin. In Register it declares its own slots with
// DeclareSlot and fills slots with Contribute. Contributions are typed: a
// Slot[T] accepts only an implementation of the contract interface T, such
// as imageworkerv1.Worker. The contract's adapter turns that implementation
// into one untyped Handler, which validates every request and reply.
//
// A plugin never chooses its own tier, grants, locality or contribution
// order: the loader decides them from configuration.
//
// The generated wire types live in package wire; this package converts to
// and from them.
package sdk

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// Manifest is what a plugin says about itself. Its grants and locality are
// requests; the loader decides both.
type Manifest = wire.Manifest

// Plugin is a Harness Router plugin.
type Plugin interface {
	Manifest() Manifest
	// Register declares the plugin's slots and adds its contributions. It
	// must start nothing: no goroutines, workers or I/O. A disabled plugin
	// still runs Register.
	Register(r Registrar) error
}

// Openness says who may contribute to a slot.
type Openness = wire.Openness

// Openness values.
const (
	// Sealed: only the owner's tier can contribute.
	Sealed = wire.OpennessSealed
	// Extend: others can add contributions, but not replace or reorder the
	// owner's.
	Extend = wire.OpennessExtend
	// Replace: exactly one provider, chosen outside the policy.
	Replace = wire.OpennessReplace
)

// Tier is how trusted a plugin is. A slot's MinTier is the least trusted
// tier that may contribute to it.
type Tier = wire.Tier

// Tier values. PrivateTier is named so, because Private is a Label.
const (
	Internal    = wire.TierInternal
	PrivateTier = wire.TierPrivate
	ThirdParty  = wire.TierThirdParty
)

// Label marks the data a slot call carries. The broker delivers a label
// only to a contributor whose grants cover it.
type Label = wire.Label

// Label values.
const (
	Prompt        = wire.LabelPrompt
	Private       = wire.LabelPrivate
	WorkspacePath = wire.LabelWorkspacePath
)

// SlotSpec describes a slot a plugin declares. T is the contract interface
// its contributors implement, such as imageworkerv1.Worker. The slot's owner
// is the prefix of ID, which must be the declaring plugin's ID.
type SlotSpec[T any] struct {
	ID       string
	Openness Openness
	// MinTier is the least trusted tier that may contribute. Empty leaves
	// it to the host. Sealed slots ignore it.
	MinTier Tier
	// Labels are the data labels the slot's calls carry.
	Labels []Label
}

// Slot is a typed handle to a slot whose contributors implement T.
type Slot[T any] struct {
	id string
}

// SlotOf returns the handle of a slot that another plugin or the kernel
// declares, so this plugin can contribute to it.
func SlotOf[T any](id string) Slot[T] {
	return Slot[T]{id: id}
}

// ID returns the slot's ID.
func (s Slot[T]) ID() string { return s.id }

// Declaration is a slot as the host receives it: its wire spec, with the
// contract ID set from T, and the contract's reply check.
type Declaration struct {
	wire.SlotSpec
	// ValidateReply checks a contributor's reply against the contract. The
	// host uses it as the slot's validator.
	ValidateReply func(reply any) error
}

// Contribution is one contribution as the host receives it: the slot, the
// contract, and the adapted handler. It carries no order, tier, grant or
// locality; the loader supplies them.
type Contribution struct {
	wire.Contribution
	Handler Handler
}

// Registrar is the host's side of Register. Plugins call it through
// DeclareSlot and Contribute, which keep contributions typed.
type Registrar interface {
	// Host returns the plugin's scoped host. Handlers keep it for later
	// calls; Register itself must not do I/O through it.
	Host() Host
	// Declare adds a slot owned by this plugin.
	Declare(d Declaration) error
	// Contribute adds a contribution to a slot.
	Contribute(c Contribution) error
}

// ErrNoContract means T is not a contract interface: no contract package
// registered it with NewContract.
var ErrNoContract = errors.New("sdk: type is not a registered contract")

// DeclareSlot declares the slot spec describes and returns its typed
// handle. T must be a contract interface.
func DeclareSlot[T any](r Registrar, spec SlotSpec[T]) (Slot[T], error) {
	c, err := contractFor[T]()
	if err != nil {
		return Slot[T]{}, err
	}
	ws := wire.SlotSpec{
		ID:       wire.SlotID(spec.ID),
		Openness: spec.Openness,
		Contract: &c.id,
	}
	if spec.MinTier != "" {
		t := spec.MinTier
		ws.MinTier = &t
	}
	if len(spec.Labels) > 0 {
		ws.Labels = append(wire.Labels(nil), spec.Labels...)
	}
	if err := ws.Validate(); err != nil {
		return Slot[T]{}, fmt.Errorf("sdk: slot %q: %w", spec.ID, err)
	}
	if err := r.Declare(Declaration{SlotSpec: ws, ValidateReply: c.validateReply}); err != nil {
		return Slot[T]{}, err
	}
	return Slot[T]{id: spec.ID}, nil
}

// Contribute adds impl to the slot. The slot's type parameter fixes the
// contract at compile time: impl must implement T.
func (s Slot[T]) Contribute(r Registrar, impl T) error {
	c, err := contractFor[T]()
	if err != nil {
		return err
	}
	h, err := c.adapt(impl)
	if err != nil {
		return err
	}
	wc := wire.Contribution{Slot: wire.SlotID(s.id), Contract: c.id}
	if err := wc.Validate(); err != nil {
		return fmt.Errorf("sdk: contribution to %q: %w", s.id, err)
	}
	return r.Contribute(Contribution{Contribution: wc, Handler: h})
}

// typeOf returns the reflect.Type of T, also when T is an interface.
func typeOf[T any]() reflect.Type {
	return reflect.TypeOf((*T)(nil)).Elem()
}
