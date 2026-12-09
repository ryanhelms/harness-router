package images

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
)

// jobs is the jobs operation group on kernel.operation: list, get, cancel
// and retry the workspace's image jobs. The kernel keeps jobs as a reserved
// group name, so the CLI and MCP tools keep it.
type jobs struct{ p *Plugin }

var jobsActions = []operationv1.Name{"list", "get", "cancel", "retry"}

func (jobs) Describe(context.Context, operationv1.DescribeRequest) (operationv1.DescribeReply, error) {
	return operationv1.DescribeReply{Group: "jobs", Actions: jobsActions}, nil
}

// errArguments is the text the kernel answered bad jobs arguments with
// before jobs moved into the plugin.
var errArguments = errors.New("invalid command arguments")

// Call runs one jobs action in the workspace req.Cwd. Every failure is a
// reply error whose code gives the HTTP status, with media's message.
func (j jobs) Call(_ context.Context, req operationv1.CallRequest) (operationv1.CallReply, error) {
	var a struct {
		ID, Key, Prompt, After string
		Limit                  int
	}
	// The CLI and MCP allow the page size to be omitted, as the dashboard does.
	a.Limit = 50
	if err := decodeArguments(req.Arguments, &a); err != nil {
		return jobsError(err), nil
	}
	m := j.p.Manager()
	if m == nil {
		return jobsError(media.ErrUnavailable), nil
	}
	var (
		v   any
		err error
	)
	switch req.Action {
	case "list":
		v, err = m.Page(req.Cwd, a.After, a.Limit)
	case "get":
		v, err = m.Get(req.Cwd, a.ID)
	case "cancel":
		v, err = m.Cancel(req.Cwd, a.ID)
	case "retry":
		v, err = m.Retry(req.Cwd, a.ID, a.Key, a.Prompt)
	default:
		err = media.ErrInvalid
	}
	if err != nil {
		return jobsError(err), nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return operationv1.CallReply{}, err
	}
	return operationv1.CallReply{Result: raw}, nil
}

// decodeArguments decodes args into dest strictly, as the kernel decoded
// jobs arguments: unknown fields and wrong types are refused, and keys
// match field names in any case.
func decodeArguments(args map[string]json.RawMessage, dest any) error {
	raw := []byte("{}")
	if args != nil {
		var err error
		if raw, err = json.Marshal(args); err != nil {
			return errArguments
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dest); err != nil || d.Decode(new(any)) != io.EOF {
		return errArguments
	}
	return nil
}

// maxMessage is operation.v1's limit on an error message, in runes.
const maxMessage = 1024

// jobsError is the reply for err: media's sentinels keep their codes, and
// anything else is invalid, as the kernel's 400 was.
func jobsError(err error) operationv1.CallReply {
	code := operationv1.ErrorCodeInvalid
	switch {
	case errors.Is(err, media.ErrNotFound):
		code = operationv1.ErrorCodeNotFound
	case errors.Is(err, media.ErrConflict):
		code = operationv1.ErrorCodeConflict
	case errors.Is(err, media.ErrQueueFull):
		code = operationv1.ErrorCodeQueueFull
	case errors.Is(err, media.ErrUnavailable):
		code = operationv1.ErrorCodeUnavailable
	}
	message := err.Error()
	if r := []rune(message); len(r) > maxMessage {
		message = string(r[:maxMessage])
	}
	return operationv1.CallReply{Error: &operationv1.Error{Code: code, Message: &message}}
}
