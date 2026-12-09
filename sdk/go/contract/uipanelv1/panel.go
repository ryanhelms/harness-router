package uipanelv1

import (
	"context"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// Panel is the uipanel.v1 contract: one method per
// <Method>Request/<Method>Reply pair. This file is hand-written; keep it in
// step with the schema. It covers the panel's metadata only; the in-process
// asset files and HTTP handler come later.
type Panel interface {
	Describe(ctx context.Context, req DescribeRequest) (DescribeReply, error)
}

// Contract binds uipanel.v1 to Panel.
var Contract = sdk.NewContract[Panel]("uipanel.v1",
	sdk.Bind("describe", Panel.Describe),
)

// Slot is kernel.ui.panel, the slot uipanel.v1 contributions fill.
var Slot = sdk.SlotOf[Panel]("kernel.ui.panel")
