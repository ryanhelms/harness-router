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
	OutcomePanic        Outcome = "panic"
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
	reg   *slots.Registry
	spans *spanQueue // nil when nobody consumes spans
}

// New returns a broker over a resolved registry. onSpan, if not nil,
// receives every span from one goroutine, after the call that made it. It
// may be slow or block: spans wait in a bounded queue, and a full queue
// drops new spans and counts them (DroppedSpans). Call Close to stop the
// span goroutine.
func New(reg *slots.Registry, onSpan func(Span)) *Broker {
	b := &Broker{reg: reg}
	if onSpan != nil {
		b.spans = newSpanQueue(onSpan)
	}
	return b
}

type frameKey struct{}

// frame is the running contributor, as seen by any nested call it makes.
type frame struct {
	plugin string
	depth  int
	labels []Label // labels of the data the contributor received
}

// call is a checked call, ready to deliver.
type call struct {
	caller   string
	slotID   string
	depth    int
	start    time.Time
	carried  []Label
	validate func(any) error
	cs       []slots.Contribution
	handlers []Handler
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
//
// Handlers run in this process and share req. A handler must not keep or
// change req after it returns, so a caller passes a copy of any mutable
// value. When ctx can be cancelled, each handler runs in its own goroutine
// and the broker stops waiting when ctx is done: the Reply has the
// context's error and OutcomeDeadline. A handler that ignores ctx keeps
// running until it returns, and its late reply is dropped. A handler that
// panics yields ErrPanic and OutcomePanic; later contributors still run.
func (b *Broker) Call(ctx context.Context, caller, slotID string, labels []Label, req any) ([]Reply, error) {
	c, err := b.check(ctx, caller, slotID, labels)
	if err != nil {
		return nil, err
	}
	replies := make([]Reply, len(c.cs))
	for i := range c.cs {
		replies[i] = b.deliver(ctx, c, i, req)
	}
	return replies, nil
}

// CallPlugin delivers req only to plugin's contribution to slotID. It
// applies every check of Call, and the same handler rules. It is refused
// with ErrNoContributor, and nothing runs, when plugin does not contribute
// to the slot, for example because it is unknown or disabled. Otherwise
// the contributor's outcome, such as ErrLabelDenied, is in Reply.Err.
func (b *Broker) CallPlugin(ctx context.Context, caller, slotID, plugin string, labels []Label, req any) (Reply, error) {
	c, err := b.check(ctx, caller, slotID, labels)
	if err != nil {
		return Reply{}, err
	}
	for i, con := range c.cs {
		if con.Plugin == plugin {
			return b.deliver(ctx, c, i, req), nil
		}
	}
	return Reply{}, b.refuse(c.caller, c.slotID, c.depth, c.start, fmt.Errorf("%w: %s in %s", ErrNoContributor, plugin, slotID))
}

// check runs the call-level checks shared by Call and CallPlugin. A
// refused call records one span with no plugin.
func (b *Broker) check(ctx context.Context, caller, slotID string, labels []Label) (*call, error) {
	start := time.Now()
	depth := 1
	var inherited []Label
	parent, _ := ctx.Value(frameKey{}).(*frame)
	if parent != nil {
		depth = parent.depth + 1
		inherited = parent.labels
	}
	refuse := func(err error) (*call, error) {
		return nil, b.refuse(caller, slotID, depth, start, err)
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
	if l, ok := holdsAll(caller, p.Tier, p.Grants, p.Locality, carried); !ok {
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
	return &call{
		caller: caller, slotID: slotID, depth: depth, start: start,
		carried: carried, validate: spec.Validator, cs: cs, handlers: handlers,
	}, nil
}

func (b *Broker) refuse(caller, slotID string, depth int, start time.Time, err error) error {
	b.record(Span{Caller: caller, Slot: slotID, Depth: depth, Start: start, Latency: time.Since(start), Outcome: OutcomeRefused})
	return err
}

// deliver runs contribution i of a checked call and records its span.
func (b *Broker) deliver(ctx context.Context, c *call, i int, req any) Reply {
	start := time.Now()
	r, outcome := b.run(ctx, c, i, req)
	b.record(Span{Caller: c.caller, Plugin: c.cs[i].Plugin, Slot: c.slotID, Depth: c.depth, Start: start, Latency: time.Since(start), Outcome: outcome})
	return r
}

// run runs one contribution if it may receive the call's labels.
func (b *Broker) run(ctx context.Context, c *call, i int, req any) (Reply, Outcome) {
	con := c.cs[i]
	r := Reply{Plugin: con.Plugin}
	if l, ok := holdsAll(con.Plugin, con.Tier, con.Grants, con.Locality, c.carried); !ok {
		r.Err = fmt.Errorf("%w: %s does not hold %s for %s", ErrLabelDenied, con.Plugin, l, con.Slot)
		return r, OutcomeLabelDenied
	}
	if err := ctx.Err(); err != nil {
		r.Err = err
		return r, OutcomeDeadline
	}
	hctx := context.WithValue(ctx, frameKey{}, &frame{plugin: con.Plugin, depth: c.depth, labels: c.carried})
	var res result
	if done := ctx.Done(); done == nil {
		// ctx can never end, so there is nothing to stop waiting for.
		res = invoke(hctx, c.handlers[i], req)
	} else {
		ch := make(chan result, 1) // buffered: an abandoned handler still exits
		go func() { ch <- invoke(hctx, c.handlers[i], req) }()
		select {
		case res = <-ch:
		case <-done:
			r.Err = ctx.Err()
			return r, OutcomeDeadline
		}
	}
	switch {
	case res.panicked:
		r.Err = fmt.Errorf("%w: %s in %s: %v", ErrPanic, con.Plugin, con.Slot, res.err)
		return r, OutcomePanic
	case res.err != nil:
		r.Err = fmt.Errorf("broker: %s in %s: %w", con.Plugin, con.Slot, res.err)
		return r, OutcomeError
	case ctx.Err() != nil:
		// A reply after the deadline is dropped.
		r.Err = ctx.Err()
		return r, OutcomeDeadline
	}
	if c.validate != nil {
		if err := c.validate(res.value); err != nil {
			r.Err = fmt.Errorf("%w: %s in %s: %v", ErrReplyInvalid, con.Plugin, con.Slot, err)
			return r, OutcomeReplyInvalid
		}
	}
	r.Value = res.value
	return r, OutcomeOK
}

// result is what a handler returned, or the value it panicked with.
type result struct {
	value    any
	err      error
	panicked bool
}

// invoke calls h and turns a panic into a result.
func invoke(ctx context.Context, h Handler, req any) (res result) {
	defer func() {
		if p := recover(); p != nil {
			res = result{err: fmt.Errorf("%v", p), panicked: true}
		}
	}()
	v, err := h(ctx, req)
	return result{value: v, err: err}
}

func (b *Broker) record(s Span) {
	if b.spans != nil {
		b.spans.add(s)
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
