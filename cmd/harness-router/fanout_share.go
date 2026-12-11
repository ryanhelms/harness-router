package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ryanhelms/harness-router/internal/operation"
	"github.com/ryanhelms/harness-router/internal/spi"
)

var (
	busRoomName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
	busGroupID  = regexp.MustCompile(`^fan_[a-f0-9]{32}$`)
	busTarget   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)
	busID       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
)

type shareRequest struct {
	ID   string `json:"id"`
	Room string `json:"room"`
}

type shareChildProjection struct {
	Target string `json:"target"`
	Status string `json:"status"`
}

type shareGroupProjection struct {
	ID       string                 `json:"id"`
	Status   string                 `json:"status"`
	Children []shareChildProjection `json:"children"`
}

type shareResultsEnvelope struct {
	Done  bool                 `json:"done"`
	Group shareGroupProjection `json:"group"`
}

type shareReceipt struct {
	Status          string `json:"status"`
	Group           string `json:"group"`
	Room            string `json:"room"`
	SubmissionID    string `json:"submission_id"`
	EnvelopeID      string `json:"envelope_id,omitempty"`
	ConfirmedRoutes int    `json:"confirmed_routes"`
	Provider        string `json:"provider,omitempty"`
	Fallback        bool   `json:"fallback,omitempty"`
	Summary         string `json:"summary,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type fanoutResultsCall func(ctx context.Context, groupID string) (json.RawMessage, error)

func shareFanout(ctx context.Context, home, cwd string, raw json.RawMessage, call fanoutResultsCall) (shareReceipt, error) {
	container := spi.NewContainer(
		spi.WithWorkspaceRoot(cwd),
		spi.WithCaller("harness-router/fanout-share"),
	)
	return shareFanoutWithContainer(ctx, home, cwd, raw, call, container)
}

func shareFanoutWithContainer(
	ctx context.Context,
	_ string,
	cwd string,
	raw json.RawMessage,
	call fanoutResultsCall,
	container *spi.Container,
) (shareReceipt, error) {
	var out shareReceipt
	var args shareRequest
	if err := operation.Decode(raw, &args); err != nil {
		return out, err
	}
	if !busRoomName.MatchString(args.Room) || !busGroupID.MatchString(args.ID) {
		return out, errors.New("fanout share requires a group ID and an explicit room name")
	}
	physical, err := filepath.EvalSymlinks(cwd)
	if err != nil || !filepath.IsAbs(cwd) || cwd != physical {
		return out, errors.New("could not verify the physical workspace")
	}
	before, err := os.Stat(cwd)
	if err != nil || !before.IsDir() {
		return out, errors.New("workspace unavailable")
	}

	result, err := call(ctx, args.ID)
	if err != nil {
		return out, err
	}
	// Decode only the status projection so answers, errors, prompts, native IDs,
	// paths, and artifacts cannot leak across the messaging SPI boundary.
	var reply shareResultsEnvelope
	if err = json.Unmarshal(result, &reply); err != nil || reply.Group.ID != args.ID {
		return out, errors.New("fan-out result unavailable in this workspace")
	}
	group := reply.Group
	if !reply.Done || (group.Status != "complete" && group.Status != "partial") || len(group.Children) < 1 || len(group.Children) > 8 {
		return out, errors.New("the group must finish before sharing a completion summary")
	}
	slices.SortStableFunc(group.Children, func(a, b shareChildProjection) int {
		return strings.Compare(a.Target, b.Target)
	})
	lines := []string{"Fan-out " + group.Status + "."}
	for _, child := range group.Children {
		if !busTarget.MatchString(child.Target) || !slices.Contains([]string{"completed", "failed", "canceled", "interrupted"}, child.Status) {
			return out, errors.New("invalid target or terminal status in the fan-out result")
		}
		lines = append(lines, child.Target+" "+child.Status)
	}
	body := strings.Join(lines, "\n")
	key := sha256.Sum256([]byte(args.ID + "\x00" + args.Room + "\x00" + body))
	out = shareReceipt{
		Group:        args.ID,
		Room:         args.Room,
		SubmissionID: "fanout-" + hex.EncodeToString(key[:]),
	}

	now, err := os.Stat(cwd)
	if err != nil || !os.SameFile(before, now) {
		return out, errors.New("workspace changed during the share request")
	}

	if container == nil {
		container = spi.NewContainer(
			spi.WithWorkspaceRoot(cwd),
			spi.WithCaller("harness-router/fanout-share"),
		)
	}
	room := args.Room
	corrID := out.SubmissionID
	outcome := spi.InvokeSingleton[spi.AgentMessagingSendParams, spi.AgentMessagingSendResult](
		ctx,
		container,
		spi.ContractAgentMessaging,
		"send",
		spi.AgentMessagingSendParams{
			To:            args.Room,
			Room:          &room,
			Body:          body,
			CorrelationID: &corrID,
		},
		spi.SingletonOptions[spi.AgentMessagingSendParams, spi.AgentMessagingSendResult]{
			RequiredFeatures: []string{"send"},
			ContractRange:    "^1.0.0",
			FailMode:         spi.FailOpen,
			Timeout:          30 * time.Second,
		},
	)
	if !outcome.OK {
		if outcome.Error != nil && (outcome.Error.Code == spi.ErrPermissionDenied || outcome.Error.Code == spi.ErrInvalidParams) {
			return out, fmt.Errorf("agent-messaging@1 refused the share (%s): %s", outcome.Error.Code, outcome.Error.Message)
		}
		out.Status = "fallback"
		out.Fallback = true
		out.Provider = "builtin-fallback"
		out.ConfirmedRoutes = 0
		out.Summary = body
		if outcome.FallbackReason != "" {
			out.Reason = outcome.FallbackReason
		} else if outcome.Error != nil {
			out.Reason = outcome.Error.Message
		}
		return out, nil
	}
	if !outcome.Result.Delivered {
		return out, errors.New("agent-messaging@1 provider refused the share")
	}
	out.Status = "delivered"
	out.Provider = outcome.ProviderID
	out.ConfirmedRoutes = 1
	if outcome.Result.MessageID != nil && *outcome.Result.MessageID != "" {
		if !busID.MatchString(*outcome.Result.MessageID) {
			return out, errors.New("agent-messaging@1 provider returned an invalid message ID")
		}
		out.EnvelopeID = *outcome.Result.MessageID
	} else {
		out.EnvelopeID = out.SubmissionID
	}
	return out, nil
}
