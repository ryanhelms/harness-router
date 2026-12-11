package voterv1

import (
	"context"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// Voter is the voter.v1 contract: one method per
// <Method>Request/<Method>Reply pair. This file is hand-written; keep it in
// step with the schema.
type Voter interface {
	Describe(ctx context.Context, req DescribeRequest) (DescribeReply, error)
	ConfirmRule(ctx context.Context, req ConfirmRuleRequest) (ConfirmRuleReply, error)
	ScoreWorkTypes(ctx context.Context, req ScoreWorkTypesRequest) (ScoreWorkTypesReply, error)
}

// Contract binds voter.v1 to Voter.
var Contract = sdk.NewContract[Voter]("voter.v1",
	sdk.Bind("describe", Voter.Describe),
	sdk.Bind("confirm_rule", Voter.ConfirmRule),
	sdk.Bind("score_work_types", Voter.ScoreWorkTypes),
)

// Slot is kernel.decision.voter, the slot voter.v1 contributions fill.
var Slot = sdk.SlotOf[Voter]("kernel.decision.voter")
