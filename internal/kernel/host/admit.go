package host

import (
	"context"
	"fmt"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/router"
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
	return admitter{namespace: namespace, admit: admit}
}

type admitter struct {
	namespace string
	admit     AdmitFunc
}

func (a admitter) Namespace() string { return a.namespace }

func (a admitter) Admit(ctx context.Context, r *ir.Request, d router.Decision, preview bool, w config.WorkType, candidates []string) (router.Admission, error) {
	env, _, err := AdmitEnvelope(r, d, preview, w, candidates)
	if err != nil {
		return router.Admission{}, err
	}
	reply, err := a.admit(ctx, env.Value.(generatev1.AdmitRequest))
	if err != nil {
		return router.Admission{}, err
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
