package imageworkerv1

import (
	"context"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// Worker is the imageworker.v1 contract: one method per
// <Method>Request/<Method>Reply pair. This file is hand-written; keep it in
// step with the schema.
type Worker interface {
	Describe(ctx context.Context, req DescribeRequest) (DescribeReply, error)
	Ready(ctx context.Context, req ReadyRequest) (ReadyReply, error)
	Render(ctx context.Context, req RenderRequest) (RenderReply, error)
}

// Contract binds imageworker.v1 to Worker.
var Contract = sdk.NewContract[Worker]("imageworker.v1",
	sdk.Bind("describe", Worker.Describe),
	sdk.Bind("ready", Worker.Ready),
	sdk.Bind("render", Worker.Render),
)

// Slot is images.worker, the slot imageworker.v1 contributions fill.
var Slot = sdk.SlotOf[Worker]("images.worker")
