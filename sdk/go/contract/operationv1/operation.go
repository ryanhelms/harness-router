package operationv1

import (
	"context"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// Operation is the operation.v1 contract: one method per
// <Method>Request/<Method>Reply pair. This file is hand-written; keep it in
// step with the schema.
type Operation interface {
	Describe(ctx context.Context, req DescribeRequest) (DescribeReply, error)
	Call(ctx context.Context, req CallRequest) (CallReply, error)
}

// Contract binds operation.v1 to Operation.
var Contract = sdk.NewContract[Operation]("operation.v1",
	sdk.Bind("describe", Operation.Describe),
	sdk.Bind("call", Operation.Call),
)

// Slot is kernel.operation, the slot operation.v1 contributions fill.
var Slot = sdk.SlotOf[Operation]("kernel.operation")
