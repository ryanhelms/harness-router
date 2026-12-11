// Package host adapts sdk/go plugins to the kernel. It turns an SDK
// plugin into a loader entry: the plugin's DeclareSlot becomes a brokered
// kernel slot, its contributions become broker.Handler values, and its
// Host is scoped to the plugin.
//
// The loader entry, never the plugin, sets the plugin's ID, tier, grants,
// locality, requires and contribution order. A manifest's grants and
// locality are only requests. The host never exposes the *Broker, the slot
// registry, config.Store or the router token: a plugin gets its own
// broker.Client, its own directory and its own encrypted state.
package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"

	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// ErrNotEnvelope is the error of an SDK contribution called with a request
// that is not an sdk.Envelope.
var ErrNotEnvelope = errors.New("host: request is not an sdk.Envelope")

// Env is what the kernel gives one SDK plugin's host.
type Env struct {
	// Home is the router home. The plugin's directory is
	// <Home>/plugins/<id>, unless the loader entry names a legacy Dir.
	Home string
	// Record receives the plugin's events. Nil refuses them.
	Record func(ctx context.Context, e telemetry.Event) error
	// Workspace resolves a working directory. Nil refuses every lookup.
	Workspace func(cwd string) (sdk.Workspace, error)
	// Settings are the plugin's own settings as JSON, or nil.
	Settings json.RawMessage
}

// kernelContracts are the kernel slots an SDK plugin may contribute to,
// with the contract each takes. Other kernel slots take kernel types.
var kernelContracts = map[string]string{
	"kernel.decision.voter": voterv1.Contract.ID(),
	"kernel.generate":       generatev1.Contract.ID(),
	"kernel.operation":      operationv1.Contract.ID(),
	"kernel.ui.panel":       uipanelv1.Contract.ID(),
}

// Entry returns e with a Register that runs p through the host. e's ID,
// tier, grants, locality, requires and Dir are used as given; e.Register is
// replaced. Register refuses a plugin whose manifest names another ID or is
// invalid, an entry for the kernel, a relative Dir and a missing home.
func Entry(e loader.Entry, p sdk.Plugin, env Env) loader.Entry {
	tier, grants := e.Tier, slices.Clone(e.Grants)
	e.Register = func(r *loader.Registrar) error {
		id := r.Plugin()
		if id == slots.Kernel {
			return fmt.Errorf("host: an SDK plugin cannot be the kernel")
		}
		if err := wire.PluginID(id).Validate(); err != nil {
			return fmt.Errorf("host: plugin ID %q: %w", id, err)
		}
		m := p.Manifest()
		if err := m.Validate(); err != nil {
			return fmt.Errorf("host: %s: manifest: %w", id, err)
		}
		if string(m.ID) != id {
			return fmt.Errorf("host: manifest ID %q does not match entry %q", m.ID, id)
		}
		dir, err := pluginDir(env.Home, id, r.Dir())
		if err != nil {
			return err
		}
		h := &host{
			id:     id,
			dir:    dir,
			client: r.Client(),
			grants: grants,
			tier:   tier,
			env:    env,
			state:  newState(dir),
			owned:  map[string]map[string]replyCheck{},
		}
		return p.Register(&registrar{r: r, h: h})
	}
	return e
}

// pluginDir returns legacy when the entry names one, else
// <home>/plugins/<id>.
func pluginDir(home, id, legacy string) (string, error) {
	if legacy != "" {
		if !filepath.IsAbs(legacy) {
			return "", fmt.Errorf("host: %s: legacy directory %q is not absolute", id, legacy)
		}
		return filepath.Clean(legacy), nil
	}
	if home == "" || !filepath.IsAbs(home) {
		return "", fmt.Errorf("host: %s: the router home %q is not absolute", id, home)
	}
	return filepath.Join(home, "plugins", id), nil
}

// registrar is the SDK Registrar over the loader's Registrar.
type registrar struct {
	r *loader.Registrar
	h *host
}

func (a *registrar) Host() sdk.Host { return a.h }

// Declare records a brokered slot owned by the plugin. A slot without a
// MinTier takes only internal contributions.
func (a *registrar) Declare(d sdk.Declaration) error {
	if err := d.SlotSpec.Validate(); err != nil {
		return fmt.Errorf("host: slot %q: %w", d.ID, err)
	}
	id := string(d.ID)
	if slots.Owner(id) != a.h.id {
		return fmt.Errorf("host: %w: %s declares %s", slots.ErrSlotID, a.h.id, id)
	}
	if d.ValidateReply == nil || d.Contract == nil {
		return fmt.Errorf("host: slot %s has no contract or reply check", id)
	}
	checks, ok := replyChecks[string(*d.Contract)]
	if !ok {
		return fmt.Errorf("host: contract %s has no reply checks in this host", *d.Contract)
	}
	openness, err := openness(d.Openness)
	if err != nil {
		return err
	}
	min := slots.Internal
	if d.MinTier != nil {
		if min, err = tier(*d.MinTier); err != nil {
			return err
		}
	}
	spec := slots.SlotSpec{
		ID:        id,
		Openness:  openness,
		MinTier:   min,
		Labels:    labels(d.Labels),
		Validator: d.ValidateReply,
	}
	if err := loader.Declare[broker.Handler](a.r, spec); err != nil {
		return err
	}
	a.h.mu.Lock()
	a.h.owned[id] = checks
	a.h.mu.Unlock()
	return nil
}

// Contribute records the adapted handler as a broker.Handler. A kernel
// slot takes only its own contract.
func (a *registrar) Contribute(c sdk.Contribution) error {
	if err := c.Contribution.Validate(); err != nil {
		return fmt.Errorf("host: contribution: %w", err)
	}
	if c.Handler == nil {
		return fmt.Errorf("host: contribution to %s has no handler", c.Slot)
	}
	slot := string(c.Slot)
	if slots.Owner(slot) == slots.Kernel {
		want, ok := kernelContracts[slot]
		if !ok {
			return fmt.Errorf("host: %s takes no SDK contributions", slot)
		}
		if string(c.Contract) != want {
			return fmt.Errorf("host: %s takes %s, not %s", slot, want, c.Contract)
		}
	}
	checks, ok := replyChecks[string(c.Contract)]
	if !ok {
		return fmt.Errorf("host: contract %s has no reply checks in this host", c.Contract)
	}
	return a.r.Contribute(slot, handler(c.Handler, checks))
}

// replyCheck checks one method's reply: its type is the method's
// <Method>Reply, or a non-nil pointer to it, and it passes the rules
// Validate cannot express.
type replyCheck func(reply any) error

// replyChecks maps each contract the host knows to its methods' reply
// checks. Contract.ValidateReply accepts any of a contract's reply types,
// so the host checks the type of the method that was called. A contract
// missing here is refused: the host cannot check its replies.
var replyChecks = map[string]map[string]replyCheck{
	generatev1.Contract.ID(): {
		"describe": replyOf[generatev1.DescribeReply](nil),
		"admit":    replyOf[generatev1.AdmitReply](nil),
		"run":      replyOf[generatev1.RunReply](nil),
	},
	imageworkerv1.Contract.ID(): {
		"describe": replyOf[imageworkerv1.DescribeReply](nil),
		"ready":    replyOf[imageworkerv1.ReadyReply](nil),
		"render": replyOf(func(r imageworkerv1.RenderReply) error {
			return exactlyOne("png", r.PNG != nil, "error", r.Error != nil)
		}),
	},
	operationv1.Contract.ID(): {
		"describe": replyOf[operationv1.DescribeReply](nil),
		"call": replyOf(func(r operationv1.CallReply) error {
			return exactlyOne("result", len(r.Result) > 0, "error", r.Error != nil)
		}),
	},
	uipanelv1.Contract.ID(): {
		"describe": replyOf[uipanelv1.DescribeReply](nil),
	},
	voterv1.Contract.ID(): {
		"describe":         replyOf[voterv1.DescribeReply](nil),
		"confirm_rule":     replyOf[voterv1.ConfirmRuleReply](nil),
		"score_work_types": replyOf[voterv1.ScoreWorkTypesReply](nil),
	},
}

// replyOf returns the check of a method whose reply type is R. extra, if
// not nil, checks what Validate cannot.
func replyOf[R any](extra func(R) error) replyCheck {
	return func(reply any) error {
		var r R
		switch v := reply.(type) {
		case R:
			r = v
		case *R:
			if v == nil {
				return fmt.Errorf("nil %T", v)
			}
			r = *v
		default:
			return fmt.Errorf("reply of type %T, want %T", reply, r)
		}
		if extra != nil {
			return extra(r)
		}
		return nil
	}
}

// exactlyOne reports an error unless exactly one of two fields is set.
func exactlyOne(a string, aSet bool, b string, bSet bool) error {
	if aSet == bSet {
		return fmt.Errorf("exactly one of %s and %s must be set", a, b)
	}
	return nil
}

// handler wraps an SDK handler for the broker. The broker request must be
// an sdk.Envelope. The reply must be the called method's reply type and
// pass checks. A reply the adapter or the checks refused reaches the
// caller as broker.ErrReplyInvalid, like a reply the slot's validator
// refused, and also matches sdk.ErrInvalidReply.
func handler(h sdk.Handler, checks map[string]replyCheck) broker.Handler {
	return func(ctx context.Context, req any) (any, error) {
		var env sdk.Envelope
		switch v := req.(type) {
		case sdk.Envelope:
			env = v
		case *sdk.Envelope:
			if v == nil {
				return nil, ErrNotEnvelope
			}
			env = *v
		default:
			return nil, fmt.Errorf("%w: %T", ErrNotEnvelope, req)
		}
		v, err := h(ctx, env)
		if errors.Is(err, sdk.ErrInvalidReply) {
			return nil, fmt.Errorf("%w: %w", broker.ErrReplyInvalid, err)
		}
		if err != nil {
			return nil, err
		}
		check, ok := checks[env.Method]
		if !ok {
			return nil, fmt.Errorf("%w: %q", sdk.ErrUnknownMethod, env.Method)
		}
		if err := check(v); err != nil {
			return nil, fmt.Errorf("%w: %w: %s: %v", broker.ErrReplyInvalid, sdk.ErrInvalidReply, env.Method, err)
		}
		return v, nil
	}
}

func openness(o wire.Openness) (slots.Openness, error) {
	switch o {
	case wire.OpennessSealed:
		return slots.Sealed, nil
	case wire.OpennessExtend:
		return slots.Extend, nil
	case wire.OpennessReplace:
		return slots.Replace, nil
	}
	return 0, fmt.Errorf("host: unknown openness %q", o)
}

func tier(t wire.Tier) (slots.Tier, error) {
	switch t {
	case wire.TierInternal:
		return slots.Internal, nil
	case wire.TierPrivate:
		return slots.Private, nil
	case wire.TierThirdParty:
		return slots.ThirdParty, nil
	}
	return 0, fmt.Errorf("host: unknown tier %q", t)
}

// labels converts labels one to one. A label the broker does not know is
// kept: the broker lets only the kernel carry it.
func labels(ls []sdk.Label) []broker.Label {
	if len(ls) == 0 {
		return nil
	}
	out := make([]broker.Label, len(ls))
	for i, l := range ls {
		out[i] = broker.Label(l)
	}
	return out
}

// host is one plugin's sdk.Host.
type host struct {
	id     string
	dir    string
	client *broker.Client
	grants []slots.Grant
	tier   slots.Tier
	env    Env
	state  *state

	mu sync.RWMutex
	// owned maps each slot the plugin declared to its contract's reply
	// checks, which its broker applies to every reply.
	owned map[string]map[string]replyCheck
}

var _ sdk.Host = (*host)(nil)

func (h *host) Config() sdk.Config { return settings{raw: h.env.Settings} }

func (h *host) Broker() sdk.Broker { return client{c: h.client, h: h} }

// checksFor returns the reply checks of a slot the plugin declared.
func (h *host) checksFor(slot string) map[string]replyCheck {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.owned[slot]
}

func (h *host) State() sdk.State { return h.state }

func (h *host) Dir() string { return h.dir }

// Record converts e and passes it to the kernel. A plugin writes only its
// own extension namespace.
func (h *host) Record(ctx context.Context, e datav1.Event) error {
	if err := e.Validate(); err != nil {
		return fmt.Errorf("host: %s: event: %w", h.id, err)
	}
	for ns := range e.Extensions {
		if ns != h.id {
			return fmt.Errorf("host: %s may not write extension namespace %q", h.id, ns)
		}
	}
	if h.env.Record == nil {
		return fmt.Errorf("host: %s: no event recorder", h.id)
	}
	return h.env.Record(ctx, ConvertEvent(e))
}

// Workspace resolves cwd for a plugin that holds workspace.read. An
// internal plugin always holds it.
func (h *host) Workspace(cwd string) (sdk.Workspace, error) {
	if h.tier != slots.Internal && !slices.Contains(h.grants, broker.WorkspaceRead) {
		return sdk.Workspace{}, fmt.Errorf("host: %s: %w: %s", h.id, broker.ErrLabelDenied, broker.WorkspaceRead)
	}
	if h.env.Workspace == nil {
		return sdk.Workspace{}, fmt.Errorf("host: %s: no workspace resolver", h.id)
	}
	return h.env.Workspace(cwd)
}

// settings is the plugin's read-only configuration view.
type settings struct{ raw json.RawMessage }

// Decode decodes the settings into v, refusing unknown fields. Without
// settings it leaves v unchanged.
func (c settings) Decode(v any) error {
	if len(c.raw) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(c.raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("host: settings: %w", err)
	}
	if d.More() {
		return errors.New("host: settings: trailing data")
	}
	return nil
}

// client is the plugin's sdk.Broker over its own broker.Client.
type client struct {
	c *broker.Client
	h *host
}

func (c client) Call(ctx context.Context, slot string, ls []sdk.Label, env sdk.Envelope) ([]sdk.Reply, error) {
	rs, err := c.c.Call(ctx, slot, labels(ls), env)
	if err != nil {
		return nil, err
	}
	out := make([]sdk.Reply, len(rs))
	for i, r := range rs {
		out[i] = c.reply(slot, env.Method, r)
	}
	return out, nil
}

func (c client) CallPlugin(ctx context.Context, slot, plugin string, ls []sdk.Label, env sdk.Envelope) (sdk.Reply, error) {
	r, err := c.c.CallPlugin(ctx, slot, plugin, labels(ls), env)
	if err != nil {
		return sdk.Reply{}, err
	}
	return c.reply(slot, env.Method, r), nil
}

// reply converts a broker reply. On a slot the plugin declared, a reply
// must be the called method's reply type: Contract.ValidateReply, the
// slot's validator, accepts any of the contract's reply types, and a
// contributor need not use the SDK adapter. A reply the slot's validator
// or this check refused matches both broker.ErrReplyInvalid and
// sdk.ErrInvalidReply, the error SDK code knows.
func (c client) reply(slot, method string, r broker.Reply) sdk.Reply {
	err := r.Err
	if err == nil {
		if checks := c.h.checksFor(slot); checks != nil {
			check, ok := checks[method]
			if !ok {
				err = fmt.Errorf("%w: %w: %s in %s: unknown method %q", broker.ErrReplyInvalid, sdk.ErrInvalidReply, r.Plugin, slot, method)
			} else if cerr := check(r.Value); cerr != nil {
				err = fmt.Errorf("%w: %w: %s in %s: %s: %v", broker.ErrReplyInvalid, sdk.ErrInvalidReply, r.Plugin, slot, method, cerr)
			}
			if err != nil {
				return sdk.Reply{Plugin: r.Plugin, Err: err}
			}
		}
	}
	if errors.Is(err, broker.ErrReplyInvalid) && !errors.Is(err, sdk.ErrInvalidReply) {
		err = fmt.Errorf("%w: %w", sdk.ErrInvalidReply, err)
	}
	return sdk.Reply{Plugin: r.Plugin, Value: r.Value, Err: err}
}
