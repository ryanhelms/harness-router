package host

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
)

// These converters turn kernel types into SDK data types, so plugin code
// uses only SDK types and kernel types can change freely. They copy named
// fields only: a converted request never holds the raw body, the messages
// or the sensitive text of an ir.Request.

// Turn is what a native turn adds to an ir.Request. The kernel's ingress
// fills it from its own turn type.
type Turn struct {
	RequestID      string
	HasAttachments bool
}

// maxReason is the longest decision reason datav1.Decision accepts.
const maxReason = 1024

// Private reports whether a decision is about a private turn. It is the
// rule the kernel's generate dispatch uses.
func Private(d router.Decision) bool { return d.Private || d.Tier == "private" }

// ConvertRequest returns the SDK request of a turn: its prompt, harness,
// working directory and the turn's request ID and attachment flag.
func ConvertRequest(req *ir.Request, turn Turn) datav1.Request {
	out := datav1.Request{Prompt: req.Prompt, Harness: req.Harness, Cwd: req.Cwd}
	if turn.RequestID != "" {
		id := turn.RequestID
		out.RequestID = &id
	}
	if turn.HasAttachments {
		yes := true
		out.HasAttachments = &yes
	}
	return out
}

// ConvertDecision returns the SDK decision. An empty capability is text
// generation, as in the capability registry. A reason longer than the
// schema allows is cut.
func ConvertDecision(d router.Decision) datav1.Decision {
	capability := d.Capability
	if capability == "" {
		capability = config.TextGeneration
	}
	out := datav1.Decision{
		Capability:        capability,
		SelectedCandidate: d.SelectedCandidate,
		Chain:             slices.Clone(d.Chain),
		Private:           Private(d),
	}
	if d.WorkType != "" {
		wt := d.WorkType
		out.WorkType = &wt
	}
	if d.Reason != "" {
		r := []rune(d.Reason)
		if len(r) > maxReason {
			r = r[:maxReason]
		}
		reason := string(r)
		out.Reason = &reason
	}
	if len(d.Extensions) > 0 {
		out.Extensions = make(datav1.Extensions, len(d.Extensions))
		for k, v := range d.Extensions {
			out.Extensions[k] = slices.Clone(v)
		}
	}
	return out
}

// ConvertWorkType returns the SDK work type: its ID, capability and
// positive examples.
func ConvertWorkType(w config.WorkType) generatev1.WorkType {
	return generatev1.WorkType{
		ID:               w.ID,
		Capability:       generatev1.Capability(w.Capability),
		PositiveExamples: slices.Clone(w.PositiveExamples),
	}
}

// RequestLabels returns the labels of a call that carries req about d:
// prompt always, private for a private decision, and workspace-path when
// the request names a working directory.
func RequestLabels(req datav1.Request, d datav1.Decision) []broker.Label {
	labels := []broker.Label{broker.Prompt}
	if d.Private {
		labels = append(labels, broker.Private)
	}
	if req.Cwd != "" {
		labels = append(labels, broker.WorkspacePath)
	}
	return labels
}

// RunEnvelope returns a generate.v1 run call for a local decision, with
// the labels the call must carry. The request is validated here, so a
// conversion the contract would refuse fails before any plugin runs.
func RunEnvelope(req *ir.Request, turn Turn, d router.Decision) (sdk.Envelope, []broker.Label, error) {
	run := generatev1.RunRequest{Request: ConvertRequest(req, turn), Decision: ConvertDecision(d)}
	if err := run.Validate(); err != nil {
		return sdk.Envelope{}, nil, fmt.Errorf("host: run request: %w", err)
	}
	return sdk.Envelope{Method: "run", Value: run}, RequestLabels(run.Request, run.Decision), nil
}

// AdmitEnvelope returns a generate.v1 admit call for a turn's prompt, the
// matched work type and its candidates, with the labels the call must
// carry: prompt always, and private for a private decision.
func AdmitEnvelope(req *ir.Request, d router.Decision, preview bool, w config.WorkType, candidates []string) (sdk.Envelope, []broker.Label, error) {
	admit := generatev1.AdmitRequest{
		Facts: generatev1.PromptFacts{
			Prompt:      req.Prompt,
			Private:     Private(d),
			MatchedRule: d.MatchedRule != "",
			Preview:     preview,
		},
		WorkType:   ConvertWorkType(w),
		Candidates: make([]generatev1.ModelID, 0, len(candidates)),
	}
	for _, c := range candidates {
		admit.Candidates = append(admit.Candidates, generatev1.ModelID(c))
	}
	if err := admit.Validate(); err != nil {
		return sdk.Envelope{}, nil, fmt.Errorf("host: admit request: %w", err)
	}
	labels := []broker.Label{broker.Prompt}
	if admit.Facts.Private {
		labels = append(labels, broker.Private)
	}
	return sdk.Envelope{Method: "admit", Value: admit}, labels, nil
}

// ConvertEvent returns the telemetry event of an event a plugin recorded.
// The kernel adds the ID, time, harness, workspace and decision fields.
func ConvertEvent(e datav1.Event) telemetry.Event {
	out := telemetry.Event{Status: int(e.Status)}
	if e.WorkType != nil {
		out.WorkType = *e.WorkType
	}
	if e.SelectedModel != nil {
		out.SelectedModel = *e.SelectedModel
	}
	if e.DurationMS != nil {
		out.DurationMS = *e.DurationMS
	}
	if len(e.Extensions) > 0 {
		out.Extensions = make(map[string]json.RawMessage, len(e.Extensions))
		for k, v := range e.Extensions {
			out.Extensions[k] = slices.Clone(v)
		}
	}
	return out
}
