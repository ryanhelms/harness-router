package host_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
)

// recordingVoter is a voter.v1 implementation that counts the questions
// it is asked.
type recordingVoter struct {
	questions  []voterv1.Question // nil: both
	describe   error
	confidence voterv1.Probability
	// matches, if not nil, replaces the default reply of 0.5 per work type.
	matches []voterv1.Match

	confirms, scores atomic.Int32
}

func (v *recordingVoter) Describe(context.Context, voterv1.DescribeRequest) (voterv1.DescribeReply, error) {
	if v.describe != nil {
		return voterv1.DescribeReply{}, v.describe
	}
	qs := v.questions
	if qs == nil {
		qs = []voterv1.Question{voterv1.QuestionConfirmRule, voterv1.QuestionScoreWorkTypes}
	}
	return voterv1.DescribeReply{Name: "Recording voter", Questions: qs}, nil
}

func (v *recordingVoter) ConfirmRule(context.Context, voterv1.ConfirmRuleRequest) (voterv1.ConfirmRuleReply, error) {
	v.confirms.Add(1)
	return voterv1.ConfirmRuleReply{Decision: voterv1.DecisionLocal, Confidence: v.confidence}, nil
}

func (v *recordingVoter) ScoreWorkTypes(_ context.Context, req voterv1.ScoreWorkTypesRequest) (voterv1.ScoreWorkTypesReply, error) {
	v.scores.Add(1)
	if v.matches != nil {
		return voterv1.ScoreWorkTypesReply{Matches: v.matches}, nil
	}
	matches := []voterv1.Match{}
	for _, w := range req.WorkTypes {
		matches = append(matches, voterv1.Match{WorkType: w.ID, Probability: 0.5})
	}
	return voterv1.ScoreWorkTypesReply{Matches: matches}, nil
}

// voterEntry returns a loader entry for an SDK voter.
func voterEntry(t *testing.T, id string, tier slots.Tier, v voterv1.Voter) loader.Entry {
	e := loader.Entry{ID: id, Tier: tier, Grants: []slots.Grant{broker.PromptRead}}
	p := &plugin{id: id, register: func(r sdk.Registrar) error { return voterv1.Slot.Contribute(r, v) }}
	return host.Entry(e, p, host.Env{Home: t.TempDir()})
}

// rawVoterEntry returns an internal plugin that contributes a raw
// broker.Handler, which no SDK adapter checks. It answers describe and
// returns reply for every other method.
func rawVoterEntry(id string, reply any) loader.Entry {
	h := broker.Handler(func(_ context.Context, req any) (any, error) {
		if env, ok := req.(sdk.Envelope); ok && env.Method == "describe" {
			return voterv1.DescribeReply{Name: "Raw", Questions: []voterv1.Question{voterv1.QuestionConfirmRule, voterv1.QuestionScoreWorkTypes}}, nil
		}
		return reply, nil
	})
	return loader.Entry{ID: id, Tier: slots.Internal, Register: func(r *loader.Registrar) error {
		return r.Contribute(kernelslots.DecisionVoter, h)
	}}
}

func kernelClient(t *testing.T, l *loader.Loaded) *broker.Client {
	t.Helper()
	k, ok := l.Client(slots.Kernel)
	if !ok {
		t.Fatal("no kernel client")
	}
	return k
}

// findVoter returns the listed voter of plugin.
func findVoter(t *testing.T, vs []host.Voter, plugin string) host.Voter {
	t.Helper()
	for _, v := range vs {
		if v.Plugin == plugin {
			return v
		}
	}
	t.Fatalf("voter %s not listed in %+v", plugin, vs)
	return host.Voter{}
}

func testRule() *config.Rule {
	return &config.Rule{Name: "Docs", Enabled: true, Harness: "claude", Workspace: "/home/me/secret-project", Keywords: []string{"write docs"}, Target: "local"}
}

func testWorkTypes() []config.WorkType {
	return []config.WorkType{
		{ID: "docs", Name: "Docs", Description: "Writing documentation.", Capability: "text.generate", Enabled: true, PositiveExamples: []string{"write a README"}},
		{ID: "review", Name: "Review", Description: "Reviewing code.", Capability: "text.generate", Enabled: true,
			Candidates: []config.WorkCandidate{{Model: "a", Preference: "short diffs"}, {Model: "b"}}},
	}
}

func TestVoterEnvelopeLabels(t *testing.T) {
	for _, tc := range []struct {
		name               string
		private, localOnly bool
		want               []broker.Label
	}{
		{"plain", false, false, []broker.Label{broker.Prompt}},
		{"private", true, false, []broker.Label{broker.Prompt, broker.Private}},
		{"local-only", false, true, []broker.Label{broker.Prompt, broker.Private}},
		{"both", true, true, []broker.Label{broker.Prompt, broker.Private}},
	} {
		for _, q := range []host.VoterQuestion{
			{Rule: testRule(), LatestHuman: "please write docs"},
			{WorkTypes: testWorkTypes(), Prompt: "please write docs"},
		} {
			q.Private, q.LocalOnly = tc.private, tc.localOnly
			env, labels, err := host.VoterEnvelope(q)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if !slices.Equal(labels, tc.want) {
				t.Errorf("%s %s: labels = %v, want %v", tc.name, env.Method, labels, tc.want)
			}
		}
	}

	env, _, err := host.VoterEnvelope(host.VoterQuestion{Rule: testRule(), LatestHuman: "please write docs"})
	if err != nil {
		t.Fatal(err)
	}
	confirm, ok := env.Value.(voterv1.ConfirmRuleRequest)
	if env.Method != "confirm_rule" || !ok {
		t.Fatalf("confirm envelope = %s %T", env.Method, env.Value)
	}
	want := voterv1.ConfirmRuleRequest{
		Rule:        voterv1.Rule{Name: "Docs", Harness: "claude", WorkspaceMatched: true, Keywords: []string{"write docs"}, Target: "local"},
		LatestHuman: "please write docs",
	}
	if confirm.LatestHuman != want.LatestHuman || confirm.Rule.Name != want.Rule.Name || confirm.Rule.Harness != want.Rule.Harness ||
		confirm.Rule.WorkspaceMatched != want.Rule.WorkspaceMatched || !slices.Equal(confirm.Rule.Keywords, want.Rule.Keywords) || confirm.Rule.Target != want.Rule.Target {
		t.Errorf("confirm request = %+v, want %+v", confirm, want)
	}

	env, _, err = host.VoterEnvelope(host.VoterQuestion{WorkTypes: testWorkTypes(), Prompt: "please write docs"})
	if err != nil {
		t.Fatal(err)
	}
	score, ok := env.Value.(voterv1.ScoreWorkTypesRequest)
	if env.Method != "score_work_types" || !ok {
		t.Fatalf("score envelope = %s %T", env.Method, env.Value)
	}
	if score.Prompt != "please write docs" || len(score.WorkTypes) != 2 {
		t.Fatalf("score request = %+v", score)
	}
	if w := score.WorkTypes[0]; w.ID != "docs" || w.Name != "Docs" || !slices.Equal(w.PositiveExamples, []string{"write a README"}) {
		t.Errorf("work type 0 = %+v", w)
	}
	if w := score.WorkTypes[1]; !slices.Equal(w.Preferences, []string{"short diffs"}) {
		t.Errorf("work type 1 preferences = %v", w.Preferences)
	}

	for name, q := range map[string]host.VoterQuestion{
		"no question":   {LatestHuman: "x"},
		"both":          {Rule: testRule(), WorkTypes: testWorkTypes()},
		"no work types": {WorkTypes: []config.WorkType{}, Prompt: "x"},
		"duplicate IDs": {WorkTypes: append(testWorkTypes(), testWorkTypes()[0]), Prompt: "x"},
		"bad rule":      {Rule: &config.Rule{Name: "r"}, LatestHuman: "x"},
	} {
		if _, _, err := host.VoterEnvelope(q); err == nil {
			t.Errorf("%s: VoterEnvelope accepted", name)
		}
	}
}

func TestVoterCallsOnlyNamedPlugin(t *testing.T) {
	a, b := &recordingVoter{confidence: 0.9}, &recordingVoter{confidence: 0.8}
	l := load(t, kernelEntry(), voterEntry(t, "alpha", slots.ThirdParty, a), voterEntry(t, "beta", slots.ThirdParty, b))
	kernel := kernelClient(t, l)
	ctx := ctxTimeout(t)
	voters := host.ListVoters(ctx, kernel, l.Registry)

	got, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "beta"), host.VoterQuestion{Rule: testRule(), LatestHuman: "please write docs"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Local || got.Confidence != 0.8 {
		t.Errorf("verdict = %+v, want local at 0.8", got)
	}
	if a.confirms.Load() != 0 || b.confirms.Load() != 1 {
		t.Errorf("confirm calls: alpha %d, beta %d; want 0, 1", a.confirms.Load(), b.confirms.Load())
	}

	got, err = host.CallVoter(ctx, kernel, findVoter(t, voters, "alpha"), host.VoterQuestion{WorkTypes: testWorkTypes(), Prompt: "please write docs"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]float64{"docs": 0.5, "review": 0.5}; len(got.Scores.Matches) != len(want) || got.Scores.Matches["docs"] != 0.5 || got.Scores.Matches["review"] != 0.5 {
		t.Errorf("scores = %+v, want %v", got.Scores, want)
	}
	if a.scores.Load() != 1 || b.scores.Load() != 0 {
		t.Errorf("score calls: alpha %d, beta %d; want 1, 0", a.scores.Load(), b.scores.Load())
	}
}

// A local-only call carries private, which the broker never gives the
// third-party tier, even when the caller does not skip the voter.
func TestVoterLocalOnlyDeniedToThirdParty(t *testing.T) {
	third, internal := &recordingVoter{confidence: 0.9}, &recordingVoter{confidence: 0.9}
	l := load(t, kernelEntry(), voterEntry(t, "outside", slots.ThirdParty, third), voterEntry(t, "inside", slots.Internal, internal))
	kernel := kernelClient(t, l)
	ctx := ctxTimeout(t)
	voters := host.ListVoters(ctx, kernel, l.Registry)

	for _, q := range []host.VoterQuestion{
		{Rule: testRule(), LatestHuman: "please write docs", LocalOnly: true},
		{WorkTypes: testWorkTypes(), Prompt: "please write docs", LocalOnly: true},
		{Rule: testRule(), LatestHuman: "please write docs", Private: true},
	} {
		if _, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "outside"), q); !errors.Is(err, broker.ErrLabelDenied) {
			t.Errorf("third-party %+v: err = %v, want ErrLabelDenied", q, err)
		}
		if _, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "inside"), q); err != nil {
			t.Errorf("internal %+v: %v", q, err)
		}
	}
	if n := third.confirms.Load() + third.scores.Load(); n != 0 {
		t.Errorf("third-party voter ran %d times", n)
	}
	if internal.confirms.Load() != 2 || internal.scores.Load() != 1 {
		t.Errorf("internal voter: %d confirms, %d scores; want 2, 1", internal.confirms.Load(), internal.scores.Load())
	}
}

func TestVoterInvalidReplyIsReplyInvalid(t *testing.T) {
	confirm := host.VoterQuestion{Rule: testRule(), LatestHuman: "please write docs"}
	score := host.VoterQuestion{WorkTypes: testWorkTypes(), Prompt: "please write docs"}
	for _, tc := range []struct {
		name  string
		entry func(t *testing.T) loader.Entry
		q     host.VoterQuestion
	}{
		{"sdk confidence 1.5", func(t *testing.T) loader.Entry {
			return voterEntry(t, "v", slots.ThirdParty, &recordingVoter{confidence: 1.5})
		}, confirm},
		{"sdk unknown work type", func(t *testing.T) loader.Entry {
			return voterEntry(t, "v", slots.ThirdParty, &recordingVoter{matches: []voterv1.Match{{WorkType: "other", Probability: 0.5}}})
		}, score},
		{"sdk duplicate work type", func(t *testing.T) loader.Entry {
			return voterEntry(t, "v", slots.ThirdParty, &recordingVoter{matches: []voterv1.Match{{WorkType: "docs", Probability: 0.5}, {WorkType: "docs", Probability: 0.9}}})
		}, score},
		{"raw confidence 1.5", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ConfirmRuleReply{Decision: voterv1.DecisionLocal, Confidence: 1.5})
		}, confirm},
		{"raw NaN confidence", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ConfirmRuleReply{Decision: voterv1.DecisionLocal, Confidence: voterv1.Probability(math.NaN())})
		}, confirm},
		{"raw NaN probability", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ScoreWorkTypesReply{Matches: []voterv1.Match{{WorkType: "docs", Probability: voterv1.Probability(math.NaN())}}})
		}, score},
		{"raw unknown work type", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", &voterv1.ScoreWorkTypesReply{Matches: []voterv1.Match{{WorkType: "other", Probability: 0.5}}})
		}, score},
		{"raw invalid work-type key", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ScoreWorkTypesReply{Matches: []voterv1.Match{{WorkType: "Not A Key", Probability: 0.5}}})
		}, score},
		{"raw nil matches", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ScoreWorkTypesReply{})
		}, score},
		{"raw wrong reply type", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", voterv1.ScoreWorkTypesReply{Matches: []voterv1.Match{}})
		}, confirm},
		{"raw nil pointer", func(*testing.T) loader.Entry {
			return rawVoterEntry("v", (*voterv1.ConfirmRuleReply)(nil))
		}, confirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := load(t, kernelEntry(), tc.entry(t))
			kernel := kernelClient(t, l)
			ctx := ctxTimeout(t)
			v := findVoter(t, host.ListVoters(ctx, kernel, l.Registry), "v")
			got, err := host.CallVoter(ctx, kernel, v, tc.q)
			if !errors.Is(err, broker.ErrReplyInvalid) {
				t.Fatalf("err = %v, want ErrReplyInvalid", err)
			}
			if got.Local || got.Confidence != 0 || got.Scores.Matches != nil {
				t.Errorf("verdict with error = %+v, want zero", got)
			}
		})
	}

	// A valid raw reply, by value or pointer, passes.
	l := load(t, kernelEntry(), rawVoterEntry("v", &voterv1.ConfirmRuleReply{Decision: voterv1.DecisionProvider, Confidence: 0.7}))
	kernel := kernelClient(t, l)
	ctx := ctxTimeout(t)
	got, err := host.CallVoter(ctx, kernel, findVoter(t, host.ListVoters(ctx, kernel, l.Registry), "v"), confirm)
	if err != nil || got.Local || got.Confidence != 0.7 {
		t.Fatalf("valid raw reply: %+v, %v", got, err)
	}
}

func TestVoterListInLoaderOrder(t *testing.T) {
	l := load(t, kernelEntry(),
		voterEntry(t, "zeta", slots.ThirdParty, &recordingVoter{}),
		voterEntry(t, "alpha", slots.ThirdParty, &recordingVoter{}),
		voterEntry(t, "mid", slots.Private, &recordingVoter{questions: []voterv1.Question{voterv1.QuestionScoreWorkTypes}}),
		voterEntry(t, "broken", slots.ThirdParty, &recordingVoter{describe: errors.New("no")}),
	)
	kernel := kernelClient(t, l)
	ctx := ctxTimeout(t)
	got := host.ListVoters(ctx, kernel, l.Registry)

	cs := l.Registry.Contributions(kernelslots.DecisionVoter)
	if len(got) != len(cs) || len(cs) != 4 {
		t.Fatalf("ListVoters = %+v, contributions = %+v", got, cs)
	}
	for i, c := range cs {
		if got[i].Plugin != c.Plugin || got[i].Tier != c.Tier {
			t.Errorf("voter %d = %s/%v, want %s/%v", i, got[i].Plugin, got[i].Tier, c.Plugin, c.Tier)
		}
	}
	var thirdParty []string
	for _, v := range got {
		if v.Tier == slots.ThirdParty {
			thirdParty = append(thirdParty, v.Plugin)
		}
	}
	if !slices.Equal(thirdParty, []string{"zeta", "alpha", "broken"}) {
		t.Errorf("third-party order = %v, want load order", thirdParty)
	}
	if v := findVoter(t, got, "zeta"); v.Name != "Recording voter" || len(v.Questions) != 2 || v.Err != nil {
		t.Errorf("zeta = %+v", v)
	}
	if v := findVoter(t, got, "broken"); v.Err == nil || len(v.Questions) != 0 {
		t.Errorf("broken = %+v, want a describe error and no questions", v)
	}
}

// The kernel asks a voter only the questions its describe reply lists.
func TestVoterAsksOnlyDescribedQuestions(t *testing.T) {
	scoresOnly := &recordingVoter{questions: []voterv1.Question{voterv1.QuestionScoreWorkTypes}}
	broken := &recordingVoter{describe: errors.New("no")}
	l := load(t, kernelEntry(), voterEntry(t, "scores", slots.ThirdParty, scoresOnly), voterEntry(t, "broken", slots.ThirdParty, broken))
	kernel := kernelClient(t, l)
	ctx := ctxTimeout(t)
	voters := host.ListVoters(ctx, kernel, l.Registry)

	confirm := host.VoterQuestion{Rule: testRule(), LatestHuman: "please write docs"}
	score := host.VoterQuestion{WorkTypes: testWorkTypes(), Prompt: "please write docs"}
	if _, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "scores"), confirm); !errors.Is(err, host.ErrVoterQuestion) {
		t.Errorf("undescribed question: err = %v, want ErrVoterQuestion", err)
	}
	if _, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "scores"), score); err != nil {
		t.Errorf("described question: %v", err)
	}
	for _, q := range []host.VoterQuestion{confirm, score} {
		if _, err := host.CallVoter(ctx, kernel, findVoter(t, voters, "broken"), q); !errors.Is(err, host.ErrVoterQuestion) {
			t.Errorf("voter whose describe failed: err = %v, want ErrVoterQuestion", err)
		}
	}
	if scoresOnly.confirms.Load() != 0 || scoresOnly.scores.Load() != 1 || broken.confirms.Load()+broken.scores.Load() != 0 {
		t.Errorf("calls: scores-only %d/%d, broken %d/%d", scoresOnly.confirms.Load(), scoresOnly.scores.Load(), broken.confirms.Load(), broken.scores.Load())
	}
}
