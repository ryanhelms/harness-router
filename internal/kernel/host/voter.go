package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
)

// This file is the kernel side of voter.v1. It builds a voter's request
// from the router's inputs, attaches the labels the call must carry, calls
// one named kernel.decision.voter contribution and checks the reply. It
// applies no routing rules: the router keeps the confidence floor and the
// other verdict checks. Nothing here logs or traces a request or a reply.

// ErrVoterQuestion is the error of a call that asks a voter a question its
// describe reply did not list, or a voter whose describe failed.
var ErrVoterQuestion = errors.New("host: voter does not answer this question")

// Voter is one kernel.decision.voter contribution, as ListVoters found it.
type Voter struct {
	Plugin string
	Tier   slots.Tier
	// Name and Questions come from the voter's describe reply.
	Name      string
	Questions []voterv1.Question
	// Err is set when describe failed. Such a voter is asked nothing.
	Err error
}

// ListVoters returns every kernel.decision.voter contribution of reg in
// loader order, with its describe reply. kernel is the kernel's own
// broker client. describe carries no data labels.
func ListVoters(ctx context.Context, kernel *broker.Client, reg *slots.Registry) []Voter {
	cs := reg.Contributions(kernelslots.DecisionVoter)
	out := make([]Voter, 0, len(cs))
	for _, c := range cs {
		v := Voter{Plugin: c.Plugin, Tier: c.Tier}
		d, err := describeVoter(ctx, kernel, c.Plugin)
		if err != nil {
			v.Err = err
		} else {
			v.Name, v.Questions = d.Name, slices.Clone(d.Questions)
		}
		out = append(out, v)
	}
	return out
}

func describeVoter(ctx context.Context, kernel *broker.Client, plugin string) (voterv1.DescribeReply, error) {
	r, err := kernel.CallPlugin(ctx, kernelslots.DecisionVoter, plugin, nil, sdk.Envelope{Method: "describe", Value: voterv1.DescribeRequest{}})
	if err == nil {
		err = r.Err
	}
	if err != nil {
		return voterv1.DescribeReply{}, err
	}
	d, err := replyAs[voterv1.DescribeReply](r.Value)
	if err != nil {
		return voterv1.DescribeReply{}, voterReplyError(plugin, "describe", err)
	}
	return d, nil
}

// VoterQuestion is one question for a voter, in the router's types. Set
// Rule for confirm_rule, or WorkTypes for score_work_types.
type VoterQuestion struct {
	// Rule is the matched rule to confirm, and LatestHuman the latest
	// human text of the turn.
	Rule        *config.Rule
	LatestHuman string
	// WorkTypes are the eligible work types to score against Prompt.
	WorkTypes []config.WorkType
	Prompt    string
	// Private is set for a private turn. LocalOnly is the router's
	// local-only check of the turn's work-type metadata; the router is its
	// only source. Either one adds the private label.
	Private   bool
	LocalOnly bool
}

// question returns the voter.v1 question q asks.
func (q VoterQuestion) question() (voterv1.Question, error) {
	switch {
	case q.Rule != nil && q.WorkTypes != nil:
		return "", errors.New("host: voter question sets both a rule and work types")
	case q.Rule != nil:
		return voterv1.QuestionConfirmRule, nil
	case q.WorkTypes != nil:
		return voterv1.QuestionScoreWorkTypes, nil
	}
	return "", errors.New("host: voter question sets neither a rule nor work types")
}

// VoterLabels returns the labels of a voter call: prompt always, and
// private when the turn is private or local-only.
func VoterLabels(private, localOnly bool) []broker.Label {
	labels := []broker.Label{broker.Prompt}
	if private || localOnly {
		labels = append(labels, broker.Private)
	}
	return labels
}

// VoterEnvelope returns the voter.v1 call of q and the labels it must
// carry. The request is validated here, so a conversion the contract
// would refuse fails before any voter runs. A rule's workspace is never
// sent, only whether it was set; candidate models are never named.
func VoterEnvelope(q VoterQuestion) (sdk.Envelope, []broker.Label, error) {
	question, err := q.question()
	if err != nil {
		return sdk.Envelope{}, nil, err
	}
	labels := VoterLabels(q.Private, q.LocalOnly)
	if question == voterv1.QuestionConfirmRule {
		keywords := slices.Clone(q.Rule.Keywords)
		if keywords == nil {
			keywords = []string{}
		}
		req := voterv1.ConfirmRuleRequest{
			Rule: voterv1.Rule{
				Name:             q.Rule.Name,
				Harness:          q.Rule.Harness,
				WorkspaceMatched: q.Rule.Workspace != "",
				Keywords:         keywords,
				Target:           q.Rule.Target,
			},
			LatestHuman: q.LatestHuman,
		}
		if err := req.Validate(); err != nil {
			return sdk.Envelope{}, nil, fmt.Errorf("host: confirm_rule request: %w", err)
		}
		return sdk.Envelope{Method: string(question), Value: req}, labels, nil
	}

	if len(q.WorkTypes) == 0 {
		return sdk.Envelope{}, nil, errors.New("host: score_work_types request: no work types")
	}
	req := voterv1.ScoreWorkTypesRequest{WorkTypes: make([]voterv1.WorkType, 0, len(q.WorkTypes)), Prompt: q.Prompt}
	seen := make(map[string]bool, len(q.WorkTypes))
	for _, w := range q.WorkTypes {
		if seen[w.ID] {
			return sdk.Envelope{}, nil, fmt.Errorf("host: score_work_types request: duplicate work type %q", w.ID)
		}
		seen[w.ID] = true
		req.WorkTypes = append(req.WorkTypes, convertVoterWorkType(w))
	}
	if err := req.Validate(); err != nil {
		return sdk.Envelope{}, nil, fmt.Errorf("host: score_work_types request: %w", err)
	}
	return sdk.Envelope{Method: string(question), Value: req}, labels, nil
}

// convertVoterWorkType returns the voter.v1 work type of w. Preferences
// are sent only when there are candidates to choose between, as the
// decision models are asked today.
func convertVoterWorkType(w config.WorkType) voterv1.WorkType {
	out := voterv1.WorkType{
		ID:               voterv1.WorkTypeID(w.ID),
		Name:             w.Name,
		Description:      w.Description,
		PositiveExamples: slices.Clone(w.PositiveExamples),
		NegativeExamples: slices.Clone(w.NegativeExamples),
	}
	if len(w.Candidates) >= 2 {
		for _, c := range w.Candidates {
			if c.Preference != "" {
				out.Preferences = append(out.Preferences, c.Preference)
			}
		}
	}
	return out
}

// VoterVerdict is a voter's checked answer, in the router's types. A
// confirm_rule answer sets Local and Confidence; a score_work_types answer
// sets Scores.Matches, keyed by the work-type IDs that were sent.
type VoterVerdict struct {
	Local      bool
	Confidence float64
	Scores     config.WorkScores
}

// CallVoter asks v the question q through kernel, the kernel's own broker
// client, and returns the checked reply. It reaches only v's contribution.
//
// It fails with ErrVoterQuestion, and v never runs, when v's describe
// reply did not list the question. The broker's refusals pass through: a
// call that carries private fails with broker.ErrLabelDenied at a voter
// that does not hold it, such as any third-party voter. A reply of the
// wrong type, one that fails Validate, a NaN, or a match for a work type
// that was not sent or was scored twice fails with broker.ErrReplyInvalid.
func CallVoter(ctx context.Context, kernel *broker.Client, v Voter, q VoterQuestion) (VoterVerdict, error) {
	question, err := q.question()
	if err != nil {
		return VoterVerdict{}, err
	}
	if v.Err != nil || !slices.Contains(v.Questions, question) {
		return VoterVerdict{}, fmt.Errorf("%w: %s: %s", ErrVoterQuestion, v.Plugin, question)
	}
	env, labels, err := VoterEnvelope(q)
	if err != nil {
		return VoterVerdict{}, err
	}
	r, err := kernel.CallPlugin(ctx, kernelslots.DecisionVoter, v.Plugin, labels, env)
	if err == nil {
		err = r.Err
	}
	if err != nil {
		return VoterVerdict{}, err
	}
	var verdict VoterVerdict
	if question == voterv1.QuestionConfirmRule {
		verdict, err = confirmVerdict(r.Value)
	} else {
		verdict, err = scoreVerdict(r.Value, env.Value.(voterv1.ScoreWorkTypesRequest).WorkTypes)
	}
	if err != nil {
		return VoterVerdict{}, voterReplyError(v.Plugin, env.Method, err)
	}
	return verdict, nil
}

func confirmVerdict(value any) (VoterVerdict, error) {
	r, err := replyAs[voterv1.ConfirmRuleReply](value)
	if err != nil {
		return VoterVerdict{}, err
	}
	if math.IsNaN(float64(r.Confidence)) {
		return VoterVerdict{}, errors.New("confidence: is NaN")
	}
	return VoterVerdict{Local: r.Decision == voterv1.DecisionLocal, Confidence: float64(r.Confidence)}, nil
}

// scoreVerdict checks a score_work_types reply against the work types
// that were sent: each match names one of them, at most once.
func scoreVerdict(value any, sent []voterv1.WorkType) (VoterVerdict, error) {
	r, err := replyAs[voterv1.ScoreWorkTypesReply](value)
	if err != nil {
		return VoterVerdict{}, err
	}
	known := make(map[voterv1.WorkTypeID]bool, len(sent))
	for _, w := range sent {
		known[w.ID] = true
	}
	matches := make(map[string]float64, len(r.Matches))
	for i, m := range r.Matches {
		if math.IsNaN(float64(m.Probability)) {
			return VoterVerdict{}, fmt.Errorf("matches[%d]: probability: is NaN", i)
		}
		if !known[m.WorkType] {
			return VoterVerdict{}, fmt.Errorf("matches[%d]: work type was not sent", i)
		}
		if _, dup := matches[string(m.WorkType)]; dup {
			return VoterVerdict{}, fmt.Errorf("matches[%d]: work type scored twice", i)
		}
		matches[string(m.WorkType)] = float64(m.Probability)
	}
	return VoterVerdict{Scores: config.WorkScores{Matches: matches}}, nil
}

// validator is a generated voter.v1 type.
type validator interface{ Validate() error }

// replyAs returns value as R, or a non-nil *R dereferenced, after
// Validate. kernel.decision.voter has no slot validator, and a contributor
// need not use the SDK adapter, so the kernel checks every reply here.
func replyAs[R validator](value any) (R, error) {
	var r R
	switch v := value.(type) {
	case R:
		r = v
	case *R:
		if v == nil {
			return r, fmt.Errorf("nil %T", v)
		}
		r = *v
	default:
		return r, fmt.Errorf("reply of type %T, want %T", value, r)
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	return r, nil
}

// voterReplyError wraps a reply check's error like the host's other
// reply checks: it matches broker.ErrReplyInvalid and sdk.ErrInvalidReply.
func voterReplyError(plugin, method string, err error) error {
	return fmt.Errorf("%w: %w: %s in %s: %s: %v", broker.ErrReplyInvalid, sdk.ErrInvalidReply, plugin, kernelslots.DecisionVoter, method, err)
}
