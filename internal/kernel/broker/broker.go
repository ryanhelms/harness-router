// Package broker carries every cross-plugin slot call. It checks data
// labels against the caller's and each contributor's grants, passes the
// caller's deadline down, caps nesting depth, validates replies and
// records one span per contributor call.
//
// Calls go owner → broker → contributor. A contributor that makes a nested
// call does so with the context its handler received: that context carries
// its identity, the nesting depth and the labels of the data it holds.
package broker

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// MaxDepth is the deepest nesting the broker allows. A top-level call is
// depth 1.
const MaxDepth = 4

// Handler is the contribution type of a brokered slot: declare the slot
// with slots.Declare[broker.Handler]. A handler that calls another slot
// must pass on the ctx it received.
type Handler func(ctx context.Context, req any) (any, error)

// Reply is one contributor's answer, in resolved order. Err is set, and
// Value nil, when the contributor was refused, failed, ran past the
// deadline or gave a reply the slot's validator rejected.
type Reply struct {
	Plugin string
	Value  any
	Err    error
}

// Outcome is how one contributor call ended.
type Outcome string

const (
	OutcomeOK           Outcome = "ok"
	OutcomeError        Outcome = "error"
	OutcomeDeadline     Outcome = "deadline"
	OutcomeLabelDenied  Outcome = "label-denied"
	OutcomeReplyInvalid Outcome = "reply-invalid"
	OutcomeRefused      Outcome = "refused" // the whole call was refused; Plugin is empty
)

// Span records one contributor call, or one refused call, for tracing. It
// never holds the request or reply: they may carry private data.
type Span struct {
	Caller  string
	Plugin  string
	Slot    string
	Depth   int
	Start   time.Time
	Latency time.Duration
	Outcome Outcome
}

// Broker calls slot contributions held in a resolved registry.
type Broker struct {
	reg    *slots.Registry
	onSpan func(Span)
}

// New returns a broker over a resolved registry. onSpan, if not nil,
// receives every span; it may be called from many goroutines at once.
func New(reg *slots.Registry, onSpan func(Span)) *Broker {
	return &Broker{reg: reg, onSpan: onSpan}
}

type frameKey struct{}

// frame is the running contributor, as seen by any nested call it makes.
type frame struct {
	plugin string
	depth  int
	labels []Label // labels of the data the contributor received
}

// Call delivers req to every contribution of slotID, in resolved order.
//
// The call is refused with an error, and no contributor runs, when the
// nesting depth passes MaxDepth (ErrDepth), when caller is unknown, does
// not own the slot or is not the contributor whose handler is running
// (ErrCaller), when the slot is unknown (slots.ErrUnknown), when a
// contribution is not a Handler (ErrNotHandler), or when caller does not
// hold every label the call carries (ErrLabelDenied).
//
// The call carries labels, the slot's own labels and the labels of any
// call it is nested in. A contributor that does not hold all of them is
// skipped: its Reply has ErrLabelDenied and it never sees req.
func (b *Broker) Call(ctx context.Context, caller, slotID string, labels []Label, req any) ([]Reply, error) {
	start := time.Now()
	depth := 1
	var inherited []Label
	parent, _ := ctx.Value(frameKey{}).(*frame)
	if parent != nil {
		depth = parent.depth + 1
		inherited = parent.labels
	}
	refuse := func(err error) ([]Reply, error) {
		b.record(Span{Caller: caller, Slot: slotID, Depth: depth, Start: start, Latency: time.Since(start), Outcome: OutcomeRefused})
		return nil, err
	}

	if depth > MaxDepth {
		return refuse(fmt.Errorf("%w: %s → %s at depth %d", ErrDepth, caller, slotID, depth))
	}
	if parent != nil && caller != parent.plugin {
		return refuse(fmt.Errorf("%w: %s claims to be %s", ErrCaller, parent.plugin, caller))
	}
	p, ok := b.reg.Plugin(caller)
	if !ok {
		return refuse(fmt.Errorf("%w: unknown caller %s", ErrCaller, caller))
	}
	if owner := slots.Owner(slotID); owner != caller {
		return refuse(fmt.Errorf("%w: %s does not own %s", ErrCaller, caller, slotID))
	}
	spec, ok := b.reg.Spec(slotID)
	if !ok {
		return refuse(fmt.Errorf("%w: slot %s", slots.ErrUnknown, slotID))
	}
	carried := union(spec.Labels, labels, inherited)
	if l, ok := holdsAll(caller, p.Grants, p.Locality, carried); !ok {
		return refuse(fmt.Errorf("%w: caller %s does not hold %s", ErrLabelDenied, caller, l))
	}
	cs := b.reg.Contributions(slotID)
	handlers := make([]Handler, len(cs))
	for i, c := range cs {
		h, ok := c.Value.(Handler)
		if !ok || h == nil {
			return refuse(fmt.Errorf("%w: %s in %s is %T", ErrNotHandler, c.Plugin, slotID, c.Value))
		}
		handlers[i] = h
	}

	replies := make([]Reply, len(cs))
	for i, c := range cs {
		cstart := time.Now()
		r, outcome := b.deliver(ctx, c, handlers[i], spec.Validator, depth, carried, req)
		replies[i] = r
		b.record(Span{Caller: caller, Plugin: c.Plugin, Slot: slotID, Depth: depth, Start: cstart, Latency: time.Since(cstart), Outcome: outcome})
	}
	return replies, nil
}

// deliver runs one contribution if it may receive the call's labels.
func (b *Broker) deliver(ctx context.Context, c slots.Contribution, h Handler, validate func(any) error, depth int, carried []Label, req any) (Reply, Outcome) {
	r := Reply{Plugin: c.Plugin}
	if l, ok := holdsAll(c.Plugin, c.Grants, c.Locality, carried); !ok {
		r.Err = fmt.Errorf("%w: %s does not hold %s for %s", ErrLabelDenied, c.Plugin, l, c.Slot)
		return r, OutcomeLabelDenied
	}
	if err := ctx.Err(); err != nil {
		r.Err = err
		return r, OutcomeDeadline
	}
	v, err := h(context.WithValue(ctx, frameKey{}, &frame{plugin: c.Plugin, depth: depth, labels: carried}), req)
	switch {
	case err != nil:
		r.Err = fmt.Errorf("broker: %s in %s: %w", c.Plugin, c.Slot, err)
		return r, OutcomeError
	case ctx.Err() != nil:
		// A reply after the deadline is dropped.
		r.Err = ctx.Err()
		return r, OutcomeDeadline
	}
	if validate != nil {
		if err := validate(v); err != nil {
			r.Err = fmt.Errorf("%w: %s in %s: %v", ErrReplyInvalid, c.Plugin, c.Slot, err)
			return r, OutcomeReplyInvalid
		}
	}
	r.Value = v
	return r, OutcomeOK
}

func (b *Broker) record(s Span) {
	if b.onSpan != nil {
		b.onSpan(s)
	}
}

// union returns the distinct labels of all lists, in first-seen order.
func union(lists ...[]Label) []Label {
	var out []Label
	for _, ls := range lists {
		for _, l := range ls {
			if !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
	}
	return out
}
