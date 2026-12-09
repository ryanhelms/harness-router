package images

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/testkit"
)

// jobsHandler returns the plugin's kernel.operation handler.
func jobsHandler(t *testing.T, h *testkit.Host) sdk.Handler {
	t.Helper()
	var found sdk.Handler
	for _, c := range h.Contributions() {
		if string(c.Slot) == operationv1.Slot.ID() {
			if found != nil {
				t.Fatal("two kernel.operation contributions")
			}
			found = c.Handler
		}
	}
	if found == nil {
		t.Fatal("no kernel.operation contribution")
	}
	return found
}

func callJobs(t *testing.T, h sdk.Handler, cwd, action, args string) operationv1.CallReply {
	t.Helper()
	req := operationv1.CallRequest{Action: operationv1.Name(action), Cwd: cwd}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &req.Arguments); err != nil {
			t.Fatal(err)
		}
	}
	v, err := h(context.Background(), sdk.Envelope{Method: "call", Value: req})
	if err != nil {
		t.Fatalf("%s %s: %v", action, args, err)
	}
	r := v.(operationv1.CallReply)
	if (len(r.Result) > 0) == (r.Error != nil) {
		t.Fatalf("%s %s: reply %+v has not exactly one of result and error", action, args, r)
	}
	return r
}

func wantCode(t *testing.T, r operationv1.CallReply, code operationv1.ErrorCode, message string) {
	t.Helper()
	if r.Error == nil || r.Error.Code != code || r.Error.Message == nil || *r.Error.Message != message {
		t.Fatalf("reply %+v, want %s %q", r, code, message)
	}
}

// images serves the jobs group with its four actions.
func TestJobsDescribe(t *testing.T) {
	_, h := registered(t)
	v, err := jobsHandler(t, h)(context.Background(), sdk.Envelope{Method: "describe", Value: operationv1.DescribeRequest{}})
	if err != nil {
		t.Fatal(err)
	}
	d := v.(operationv1.DescribeReply)
	if d.Group != "jobs" || !slices.Equal(d.Actions, []operationv1.Name{"list", "get", "cancel", "retry"}) {
		t.Fatalf("describe %+v", d)
	}
}

// The jobs operation answers with the job queue's results, and maps each
// media error to its operation error code with media's message, as the
// kernel showed them before jobs moved into the plugin.
func TestJobsCall(t *testing.T) {
	p, h := registered(t)
	handle := jobsHandler(t, h)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"", "{}", `{"After":"","LIMIT":50}`} {
		r := callJobs(t, handle, cwd, "list", args)
		want, err := p.Manager().Page(cwd, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(want)
		if string(r.Result) != string(raw) {
			t.Fatalf("list %q: %s, want %s", args, r.Result, raw)
		}
	}
	missing := strings.Repeat("a", 32)
	wantCode(t, callJobs(t, handle, cwd, "get", `{"id":"`+missing+`"}`), operationv1.ErrorCodeNotFound, media.ErrNotFound.Error())
	wantCode(t, callJobs(t, handle, cwd, "cancel", `{"id":"`+missing+`"}`), operationv1.ErrorCodeNotFound, media.ErrNotFound.Error())
	wantCode(t, callJobs(t, handle, cwd, "retry", `{"id":"`+missing+`","key":"k1"}`), operationv1.ErrorCodeInvalid, media.ErrInvalid.Error())
	wantCode(t, callJobs(t, handle, cwd, "list", `{"limit":0}`), operationv1.ErrorCodeInvalid, media.ErrInvalid.Error())
	for _, args := range []string{`{"unknown":1}`, `{"limit":"x"}`, `{"id":3}`} {
		wantCode(t, callJobs(t, handle, cwd, "get", args), operationv1.ErrorCodeInvalid, "invalid command arguments")
	}
}

// Each media error has its operation error code.
func TestJobsErrorCodes(t *testing.T) {
	for err, code := range map[error]operationv1.ErrorCode{
		media.ErrNotFound: operationv1.ErrorCodeNotFound, media.ErrConflict: operationv1.ErrorCodeConflict,
		media.ErrQueueFull: operationv1.ErrorCodeQueueFull, media.ErrUnavailable: operationv1.ErrorCodeUnavailable,
		media.ErrInvalid: operationv1.ErrorCodeInvalid,
	} {
		r := jobsError(err)
		wantCode(t, r, code, err.Error())
	}
	long := jobsError(errorString(strings.Repeat("é", 2000)))
	if long.Error == nil || long.Error.Validate() != nil {
		t.Fatalf("a long message gives an invalid reply: %+v", long)
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

// An unregistered plugin has no queue: jobs is unavailable.
func TestJobsWithoutQueue(t *testing.T) {
	r, err := jobs{p: New()}.Call(context.Background(), operationv1.CallRequest{Action: "list", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, r, operationv1.ErrorCodeUnavailable, media.ErrUnavailable.Error())
}

func TestJobsConformance(t *testing.T) {
	testWorkers(t)
	p := New()
	t.Cleanup(p.Close)
	testkit.RunConformance(t, p, operationv1.Contract.ID())
}
