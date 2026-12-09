package generatev1

import (
	"context"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// Generator is the generate.v1 contract: one method per
// <Method>Request/<Method>Reply pair. This file is hand-written; keep it in
// step with the schema.
type Generator interface {
	Describe(ctx context.Context, req DescribeRequest) (DescribeReply, error)
	Admit(ctx context.Context, req AdmitRequest) (AdmitReply, error)
	Run(ctx context.Context, req RunRequest) (RunReply, error)
}

// Contract binds generate.v1 to Generator.
var Contract = sdk.NewContract[Generator]("generate.v1",
	sdk.Bind("describe", Generator.Describe),
	sdk.Bind("admit", Generator.Admit),
	sdk.Bind("run", Generator.Run),
)

// Slot is kernel.generate, the slot generate.v1 contributions fill.
var Slot = sdk.SlotOf[Generator]("kernel.generate")
