package host

import (
	"context"
	"fmt"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/router"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
)

// AdmitFunc is a generator's generate.v1 admit.
type AdmitFunc func(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error)

// Admitter adapts a generate.v1 admit to the router's Admitter. namespace
// is the plugin ID: the router stores the admit extension under it. The
// request and reply are validated, so a conversion the contract would
// refuse fails the admission, and the router treats the work type as
// ineligible.
func Admitter(namespace string, admit AdmitFunc) router.Admitter {
	return admitter{namespace: namespace, call: func(ctx context.Context, env sdk.Envelope, _ []broker.Label) (any, error) {
		return admit(ctx, env.Value.(generatev1.AdmitRequest))
	}}
}

// CallAdmitter is the admit of plugin's kernel.generate contribution,
// called through the kernel's client c with the labels AdmitEnvelope
// gives: prompt always, and private for a private decision. A plugin that
// may not receive them fails the admission. prepare, if not nil, derives
// each call's context.
func CallAdmitter(c *broker.Client, plugin string, prepare func(context.Context) context.Context) router.Admitter {
	return admitter{namespace: plugin, call: func(ctx context.Context, env sdk.Envelope, labels []broker.Label) (any, error) {
		if prepare != nil {
			ctx = prepare(ctx)
		}
		r, err := c.CallPlugin(ctx, kernelslots.Generate, plugin, labels, env)
		if err == nil {
			err = r.Err
		}
		return r.Value, err
	}}
}

type admitter struct {
	namespace string
	call      func(ctx context.Context, env sdk.Envelope, labels []broker.Label) (any, error)
}

func (a admitter) Namespace() string { return a.namespace }

func (a admitter) Admit(ctx context.Context, r *ir.Request, d router.Decision, preview bool, w config.WorkType, candidates []string) (router.Admission, error) {
	env, labels, err := AdmitEnvelope(r, d, preview, w, candidates)
	if err != nil {
		return router.Admission{}, err
	}
	v, err := a.call(ctx, env, labels)
	if err != nil {
		return router.Admission{}, err
	}
	var reply generatev1.AdmitReply
	switch got := v.(type) {
	case generatev1.AdmitReply:
		reply = got
	case *generatev1.AdmitReply:
		if got == nil {
			return router.Admission{}, fmt.Errorf("host: admit reply: nil")
		}
		reply = *got
	default:
		return router.Admission{}, fmt.Errorf("host: admit reply of type %T", v)
	}
	if err := reply.Validate(); err != nil {
		return router.Admission{}, fmt.Errorf("host: admit reply: %w", err)
	}
	out := router.Admission{Candidates: make([]string, 0, len(reply.Candidates)), Extension: reply.Extension}
	for _, c := range reply.Candidates {
		out.Candidates = append(out.Candidates, string(c))
	}
	if reply.Readiness != nil {
		out.Readiness = string(*reply.Readiness)
	}
	out.DeclineTurn = reply.DeclineTurn != nil && *reply.DeclineTurn
	return out, nil
}
