package ingress

import (
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// TestIngressNoMedia: ingress, its tests included, imports no plugin
// package, and the server has no image queue of its own. jobs reaches the
// images plugin only through kernel.operation.
func TestIngressNoMedia(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.Contains(path, "/internal/plugins/") {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	server := reflect.TypeFor[Server]()
	if _, ok := server.FieldByName("Media"); ok {
		t.Error("ingress.Server has a Media field")
	}
	if _, ok := reflect.TypeFor[*Server]().MethodByName("UseMedia"); ok {
		t.Error("ingress.Server has UseMedia")
	}
}

// fakeOperation is an operation.v1 contributor. Its call answers with the
// error code named by the "code" argument, or with a result.
type fakeOperation struct {
	group   operationv1.Name
	actions []operationv1.Name
	// broken makes call answer with neither a result nor an error.
	broken bool

	mu    sync.Mutex
	calls []operationv1.CallRequest
}

func (o *fakeOperation) Describe(context.Context, operationv1.DescribeRequest) (operationv1.DescribeReply, error) {
	return operationv1.DescribeReply{Group: o.group, Actions: o.actions}, nil
}

func (o *fakeOperation) Call(_ context.Context, req operationv1.CallRequest) (operationv1.CallReply, error) {
	o.mu.Lock()
	o.calls = append(o.calls, req)
	o.mu.Unlock()
	if o.broken {
		return operationv1.CallReply{}, nil
	}
	if raw, ok := req.Arguments["code"]; ok {
		var code string
		_ = json.Unmarshal(raw, &code)
		message := "fake " + code
		return operationv1.CallReply{Error: &operationv1.Error{Code: operationv1.ErrorCode(code), Message: &message}}, nil
	}
	result, _ := json.Marshal(map[string]any{"action": req.Action, "cwd": req.Cwd, "arguments": req.Arguments, "html": "<b>"})
	return operationv1.CallReply{Result: result}, nil
}

func (o *fakeOperation) received() []operationv1.CallRequest {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]operationv1.CallRequest(nil), o.calls...)
}

// opPlugin is an SDK plugin that contributes its operations to
// kernel.operation.
type opPlugin struct {
	id  string
	ops []*fakeOperation
}

func (p opPlugin) Manifest() sdk.Manifest {
	return sdk.Manifest{ID: wire.PluginID(p.id), Version: "1.0.0", Schema: wire.SchemaVersionValue}
}

func (p opPlugin) Register(r sdk.Registrar) error {
	for _, o := range p.ops {
		if err := operationv1.Slot.Contribute(r, o); err != nil {
			return err
		}
	}
	return nil
}

func jobsOperation() *fakeOperation {
	return &fakeOperation{group: "jobs", actions: []operationv1.Name{"list", "get", "cancel", "retry"}}
}

// loadOperations loads the kernel and SDK plugins that contribute ops, as
// cmd loads them, with settings.
func loadOperations(t *testing.T, settings config.Plugins, plugins ...opPlugin) *loader.Loaded {
	t.Helper()
	entries := []loader.Entry{{ID: slots.Kernel, Tier: slots.Internal, Register: kernelslots.Declare}}
	for _, p := range plugins {
		entries = append(entries, host.Entry(loader.Entry{ID: p.id, Tier: slots.Private, Grants: trusted, Locality: slots.LocalVerified}, p, host.Env{Home: t.TempDir()}))
	}
	l, err := loader.Load(entries, settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

// A group has one server. A contribution to a group the kernel serves, to
// a group another plugin already serves, to a group that no plugin may
// serve, or to a group reserved for another plugin fails at load, and so
// does a plugin with two operation groups or an action the group lacks.
func TestSelectOperationsRefuses(t *testing.T) {
	for name, plugins := range map[string][]opPlugin{
		"second contribution to jobs": {{id: "images", ops: []*fakeOperation{jobsOperation()}}, {id: "other", ops: []*fakeOperation{jobsOperation()}}},
		"kernel group":                {{id: "images", ops: []*fakeOperation{{group: "session", actions: []operationv1.Name{"list"}}}}},
		"unknown group":               {{id: "images", ops: []*fakeOperation{{group: "pictures", actions: []operationv1.Name{"list"}}}}},
		"reserved for images":         {{id: "other", ops: []*fakeOperation{jobsOperation()}}},
		"two groups":                  {{id: "images", ops: []*fakeOperation{jobsOperation(), jobsOperation()}}},
		"unknown action":              {{id: "images", ops: []*fakeOperation{{group: "jobs", actions: []operationv1.Name{"list", "delete"}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			if o, err := SelectOperations(loadOperations(t, config.Plugins{}, plugins...)); err == nil {
				t.Fatalf("SelectOperations = %+v, want an error", o)
			}
		})
	}
	// A disabled plugin's contribution is not a second server.
	l := loadOperations(t, config.Plugins{Disabled: []string{"other"}},
		opPlugin{id: "images", ops: []*fakeOperation{jobsOperation()}}, opPlugin{id: "other", ops: []*fakeOperation{jobsOperation()}})
	if _, err := SelectOperations(l); err != nil {
		t.Fatalf("with other disabled: %v", err)
	}
}

// operate posts one operation to s and returns the status and body.
func operate(t *testing.T, s *Server, body string) (int, []byte) {
	t.Helper()
	w := httptest.NewRecorder()
	s.managedOperation(w, httptest.NewRequest(http.MethodPost, "/_router/operate", strings.NewReader(body)))
	return w.Code, w.Body.Bytes()
}

func operateJobs(t *testing.T, s *Server, cwd, action, args string) (int, []byte) {
	t.Helper()
	cwdJSON, _ := json.Marshal(cwd)
	return operate(t, s, `{"cwd":`+string(cwdJSON)+`,"command":"jobs","action":"`+action+`","arguments":`+args+`}`)
}

func problemMessage(t *testing.T, raw []byte) string {
	t.Helper()
	var p struct{ Error struct{ Message string } }
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("problem %q: %v", raw, err)
	}
	return p.Error.Message
}

// jobs dispatches through kernel.operation to the plugin that serves it:
// the result is the plugin's, byte for byte as ingress encodes it, and
// each error code gives its status with the plugin's message verbatim.
func TestOperationsDispatch(t *testing.T) {
	jobs := jobsOperation()
	o, err := SelectOperations(loadOperations(t, config.Plugins{}, opPlugin{id: "images", ops: []*fakeOperation{jobs}}))
	if err != nil {
		t.Fatal(err)
	}
	s := New(&config.Store{}, t.TempDir(), "token", capabilityLog(t))
	defer s.Close()
	s.UseOperations(o)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	status, raw := operateJobs(t, s, cwd, "get", `{"ID":"a1","limit":3}`)
	var want bytes.Buffer
	_ = json.NewEncoder(&want).Encode(map[string]any{"action": "get", "cwd": cwd, "arguments": map[string]any{"ID": "a1", "limit": 3}, "html": "<b>"})
	if status != 200 || !bytes.Equal(raw, want.Bytes()) {
		t.Fatalf("get: HTTP %d %s, want %s", status, raw, want.Bytes())
	}
	for _, args := range []string{`null`, `{}`} {
		if status, raw = operateJobs(t, s, cwd, "list", args); status != 200 {
			t.Fatalf("list %s: HTTP %d %s", args, status, raw)
		}
	}
	for code, wantStatus := range map[string]int{"not_found": 404, "conflict": 409, "queue_full": 429, "unavailable": 503, "invalid": 400} {
		status, raw = operateJobs(t, s, cwd, "retry", `{"code":"`+code+`"}`)
		if status != wantStatus || problemMessage(t, raw) != "fake "+code {
			t.Fatalf("%s: HTTP %d %s, want %d", code, status, raw, wantStatus)
		}
	}

	// Arguments that are not an object never reach the plugin.
	before := len(jobs.received())
	for _, args := range []string{`[1]`, `"id"`, `3`} {
		status, raw = operateJobs(t, s, cwd, "get", args)
		if status != 400 || problemMessage(t, raw) != "invalid command arguments" {
			t.Fatalf("arguments %s: HTTP %d %s", args, status, raw)
		}
	}
	if status, _ = operateJobs(t, s, cwd, "delete", `{}`); status != 400 {
		t.Fatalf("unknown action: HTTP %d", status)
	}
	if n := len(jobs.received()); n != before {
		t.Fatalf("the plugin received %d refused calls", n-before)
	}
}

// A reply with neither a result nor an error is refused by the kernel
// host: the call answers 503, never 200.
func TestOperationsBrokenReply(t *testing.T) {
	jobs := jobsOperation()
	jobs.broken = true
	o, err := SelectOperations(loadOperations(t, config.Plugins{}, opPlugin{id: "images", ops: []*fakeOperation{jobs}}))
	if err != nil {
		t.Fatal(err)
	}
	s := New(&config.Store{}, t.TempDir(), "token", capabilityLog(t))
	defer s.Close()
	s.UseOperations(o)
	if status, raw := operateJobs(t, s, os.TempDir(), "list", `{}`); status != 503 {
		t.Fatalf("HTTP %d %s", status, raw)
	}
}

// With no plugin serving jobs, every jobs action answers 503 "images is
// disabled", before its arguments are read; the kernel's own groups still
// work.
func TestJobsWithoutPlugin503(t *testing.T) {
	disabled, err := SelectOperations(loadOperations(t, config.Plugins{Disabled: []string{"images"}}, opPlugin{id: "images", ops: []*fakeOperation{jobsOperation()}}))
	if err != nil {
		t.Fatal(err)
	}
	for name, use := range map[string]*Operations{"New": nil, "disabled": disabled} {
		s := New(&config.Store{}, t.TempDir(), "token", capabilityLog(t))
		if use != nil {
			s.UseOperations(use)
		}
		for _, action := range []string{"list", "get", "cancel", "retry"} {
			for _, args := range []string{`{}`, `[1]`} {
				status, raw := operateJobs(t, s, os.TempDir(), action, args)
				if status != 503 || problemMessage(t, raw) != "images is disabled" {
					t.Fatalf("%s: jobs %s %s: HTTP %d %s", name, action, args, status, raw)
				}
			}
		}
		if status, raw := operate(t, s, `{"cwd":"`+os.TempDir()+`","command":"stats","action":"get","arguments":{}}`); status == 503 {
			t.Fatalf("%s: stats: HTTP %d %s", name, status, raw)
		}
		s.Close()
	}
}
