package sdk_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
	"github.com/ryanhelms/harness-router/sdk/go/internal/assets"
)

// recordingWorker counts render calls and returns a set reply or error.
type recordingWorker struct {
	solidWorker
	calls int
	reply imageworkerv1.RenderReply
	err   error
}

func (w *recordingWorker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	w.calls++
	return w.reply, w.err
}

const secretPrompt = "a portrait of the launch plan"

func TestAdapterValidates(t *testing.T) {
	png := "iVBORw0KGgo="
	good := imageworkerv1.RenderRequest{Prompt: secretPrompt, Size: 512, Seed: 7}
	goodJSON, err := json.Marshal(good)
	if err != nil {
		t.Fatal(err)
	}
	bogus := "bogus"
	errBusy := errors.New("worker busy")

	cases := []struct {
		name    string
		env     sdk.Envelope
		reply   imageworkerv1.RenderReply
		implErr error
		want    error // nil: success
		called  bool
	}{
		{name: "go value", env: sdk.Envelope{Method: "render", Value: good}, called: true},
		{name: "pointer value", env: sdk.Envelope{Method: "render", Value: &good}, called: true},
		{name: "json params", env: sdk.Envelope{Method: "render", Params: goodJSON}, called: true},
		{name: "request fails Validate", env: sdk.Envelope{Method: "render", Value: imageworkerv1.RenderRequest{Prompt: secretPrompt, Size: 10}}, want: sdk.ErrInvalidRequest},
		{name: "empty prompt", env: sdk.Envelope{Method: "render", Value: imageworkerv1.RenderRequest{Size: 512}}, want: sdk.ErrInvalidRequest},
		{name: "json unknown key", env: sdk.Envelope{Method: "render", Params: json.RawMessage(`{"prompt":"x","size":512,"seed":1,"extra":true}`)}, want: sdk.ErrInvalidRequest},
		{name: "json missing key", env: sdk.Envelope{Method: "render", Params: json.RawMessage(`{"prompt":"x","size":512}`)}, want: sdk.ErrInvalidRequest},
		{name: "json fails Validate", env: sdk.Envelope{Method: "render", Params: json.RawMessage(`{"prompt":"x","size":9000,"seed":1}`)}, want: sdk.ErrInvalidRequest},
		{name: "json malformed", env: sdk.Envelope{Method: "render", Params: json.RawMessage(`{`)}, want: sdk.ErrInvalidRequest},
		{name: "wrong value type", env: sdk.Envelope{Method: "render", Value: imageworkerv1.DescribeRequest{}}, want: sdk.ErrInvalidRequest},
		{name: "nil pointer value", env: sdk.Envelope{Method: "render", Value: (*imageworkerv1.RenderRequest)(nil)}, want: sdk.ErrInvalidRequest},
		{name: "both params and value", env: sdk.Envelope{Method: "render", Value: good, Params: goodJSON}, want: sdk.ErrInvalidRequest},
		{name: "neither params nor value", env: sdk.Envelope{Method: "render"}, want: sdk.ErrInvalidRequest},
		{name: "unknown method", env: sdk.Envelope{Method: "paint", Value: good}, want: sdk.ErrUnknownMethod},
		{name: "reply fails Validate", env: sdk.Envelope{Method: "render", Value: good}, reply: imageworkerv1.RenderReply{Error: &imageworkerv1.RenderError{Code: imageworkerv1.RenderErrorCode(bogus)}}, want: sdk.ErrInvalidReply, called: true},
		{name: "implementation error passes through", env: sdk.Envelope{Method: "render", Value: good}, implErr: errBusy, want: errBusy, called: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &recordingWorker{reply: tc.reply, err: tc.implErr}
			if tc.reply == (imageworkerv1.RenderReply{}) {
				w.reply = imageworkerv1.RenderReply{PNG: &png}
			}
			h, err := imageworkerv1.Contract.Adapt(w)
			if err != nil {
				t.Fatal(err)
			}
			got, err := h(context.Background(), tc.env)
			if (w.calls > 0) != tc.called {
				t.Errorf("implementation called %d times, want called = %v", w.calls, tc.called)
			}
			if tc.want == nil {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				rep, ok := got.(imageworkerv1.RenderReply)
				if !ok || rep.PNG == nil || *rep.PNG != png {
					t.Fatalf("reply = %#v, want the implementation's RenderReply", got)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got != nil {
				t.Errorf("reply = %#v on error, want nil", got)
			}
			if tc.want == errBusy && err != errBusy {
				t.Errorf("implementation error was wrapped: %v", err)
			}
			if strings.Contains(err.Error(), secretPrompt) {
				t.Errorf("error repeats the prompt: %v", err)
			}
		})
	}
}

// TestAdapterPassesContext: the implementation gets the handler's ctx.
func TestAdapterPassesContext(t *testing.T) {
	type key struct{}
	var seen any
	h, err := uipanelv1.Contract.Adapt(panelFunc(func(ctx context.Context) {
		seen = ctx.Value(key{})
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), key{}, "v")
	if _, err := h(ctx, sdk.Envelope{Method: "describe", Value: uipanelv1.DescribeRequest{}}); !errors.Is(err, errCalled) {
		t.Fatalf("err = %v", err)
	}
	if seen != "v" {
		t.Errorf("implementation saw ctx value %v", seen)
	}
}

type panelFunc func(ctx context.Context)

func (f panelFunc) Describe(ctx context.Context, _ uipanelv1.DescribeRequest) (uipanelv1.DescribeReply, error) {
	f(ctx)
	return uipanelv1.DescribeReply{}, errCalled
}

var errCalled = errors.New("called")

// calledError names the method an implementation ran.
type calledError string

func (e calledError) Error() string { return "called " + string(e) }

// Fakes that report which method ran, so the drift test can check each
// method name is bound to the matching interface method.
type (
	fakeGenerator struct{}
	fakeWorker    struct{}
	fakeOperation struct{}
	fakePanel     struct{}
	fakeVoter     struct{}
)

func (fakeGenerator) Describe(context.Context, generatev1.DescribeRequest) (generatev1.DescribeReply, error) {
	return generatev1.DescribeReply{}, calledError("describe")
}
func (fakeGenerator) Admit(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	return generatev1.AdmitReply{}, calledError("admit")
}
func (fakeGenerator) Run(context.Context, generatev1.RunRequest) (generatev1.RunReply, error) {
	return generatev1.RunReply{}, calledError("run")
}
func (fakeWorker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	return imageworkerv1.DescribeReply{}, calledError("describe")
}
func (fakeWorker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	return imageworkerv1.ReadyReply{}, calledError("ready")
}
func (fakeWorker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	return imageworkerv1.RenderReply{}, calledError("render")
}
func (fakeOperation) Describe(context.Context, operationv1.DescribeRequest) (operationv1.DescribeReply, error) {
	return operationv1.DescribeReply{}, calledError("describe")
}
func (fakeOperation) Call(context.Context, operationv1.CallRequest) (operationv1.CallReply, error) {
	return operationv1.CallReply{}, calledError("call")
}
func (fakePanel) Describe(context.Context, uipanelv1.DescribeRequest) (uipanelv1.DescribeReply, error) {
	return uipanelv1.DescribeReply{}, calledError("describe")
}
func (fakeVoter) Describe(context.Context, voterv1.DescribeRequest) (voterv1.DescribeReply, error) {
	return voterv1.DescribeReply{}, calledError("describe")
}
func (fakeVoter) ConfirmRule(context.Context, voterv1.ConfirmRuleRequest) (voterv1.ConfirmRuleReply, error) {
	return voterv1.ConfirmRuleReply{}, calledError("confirm_rule")
}
func (fakeVoter) ScoreWorkTypes(context.Context, voterv1.ScoreWorkTypesRequest) (voterv1.ScoreWorkTypesReply, error) {
	return voterv1.ScoreWorkTypesReply{}, calledError("score_work_types")
}

// contractUnderTest is one hand-written contract binding.
type contractUnderTest struct {
	iface   reflect.Type
	methods []string
	handler func() (sdk.Handler, error)
}

func bound[I any](c *sdk.Contract[I], impl I) contractUnderTest {
	return contractUnderTest{
		iface:   reflect.TypeOf((*I)(nil)).Elem(),
		methods: c.Methods(),
		handler: func() (sdk.Handler, error) { return c.Adapt(impl) },
	}
}

// TestContractsMatchVectors keeps the hand-written contract interfaces in
// step with the schema, which codegen -check does not cover. Every contract
// has one interface method per <Method>Request/<Method>Reply pair in the
// vectors, with exactly those generated types, and each method name runs the
// matching interface method.
func TestContractsMatchVectors(t *testing.T) {
	byID := map[string]contractUnderTest{
		generatev1.Contract.ID():    bound(generatev1.Contract, generatev1.Generator(fakeGenerator{})),
		imageworkerv1.Contract.ID(): bound(imageworkerv1.Contract, imageworkerv1.Worker(fakeWorker{})),
		operationv1.Contract.ID():   bound(operationv1.Contract, operationv1.Operation(fakeOperation{})),
		uipanelv1.Contract.ID():     bound(uipanelv1.Contract, uipanelv1.Panel(fakePanel{})),
		voterv1.Contract.ID():       bound(voterv1.Contract, voterv1.Voter(fakeVoter{})),
	}

	raw, err := fs.ReadFile(assets.FS, "conformance/v0.1/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file vectorFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("vectors.json: %v", err)
	}
	for id := range byID {
		if _, ok := file.Contracts[id]; !ok {
			t.Errorf("contract %s has no vectors", id)
		}
	}
	for id, defs := range file.Contracts {
		c, ok := byID[id]
		if !ok {
			t.Errorf("contract %s has vectors but no hand-written binding in this test", id)
			continue
		}
		pairs := map[string]map[string]string{} // method -> direction -> type
		for _, d := range defs {
			if pairs[d.Method] == nil {
				pairs[d.Method] = map[string]string{}
			}
			pairs[d.Method][d.Direction] = d.Type
		}
		var want []string
		for m := range pairs {
			want = append(want, m)
		}
		slices.Sort(want)
		if !slices.Equal(c.methods, want) {
			t.Errorf("%s: Contract.Methods() = %v, want %v", id, c.methods, want)
		}
		if c.iface.NumMethod() != len(want) {
			t.Errorf("%s: %v has %d methods, want %d", id, c.iface, c.iface.NumMethod(), len(want))
		}
		pkg := c.iface.PkgPath()
		for m, dir := range pairs {
			// A method name's words, split at "_", each start upper case:
			// confirm_rule is ConfirmRule.
			var goName string
			for _, part := range strings.Split(m, "_") {
				goName += strings.ToUpper(part[:1]) + part[1:]
			}
			if want := goName + "Request"; dir["request"] != want || dir["reply"] != goName+"Reply" {
				t.Errorf("%s %s: vector types %v, want %s and %sReply", id, m, dir, want, goName)
			}
			fn, ok := c.iface.MethodByName(goName)
			if !ok {
				t.Errorf("%s: %v has no method %s", id, c.iface, goName)
				continue
			}
			ft := fn.Type
			if ft.NumIn() != 2 || ft.NumOut() != 2 ||
				ft.In(0) != reflect.TypeOf((*context.Context)(nil)).Elem() ||
				ft.In(1).PkgPath() != pkg || ft.In(1).Name() != dir["request"] ||
				ft.Out(0).PkgPath() != pkg || ft.Out(0).Name() != dir["reply"] ||
				ft.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
				t.Errorf("%s: %s has type %v, want func(context.Context, %s) (%s, error)", id, goName, ft, dir["request"], dir["reply"])
			}
		}

		h, err := c.handler()
		if err != nil {
			t.Fatal(err)
		}
		ran := 0
		for _, d := range defs {
			if d.Direction != "request" {
				continue
			}
			for _, vc := range d.Cases {
				if !vc.Valid {
					continue
				}
				_, err := h(context.Background(), sdk.Envelope{Method: d.Method, Params: vc.Value})
				if err != calledError(d.Method) {
					t.Errorf("%s %s %s: err = %v, want the %s implementation to run", id, d.Method, vc.Name, err, d.Method)
				}
				ran++
			}
		}
		if ran == 0 {
			t.Errorf("%s: no valid request vectors ran", id)
		}
	}
}

// TestNewContractRefuses: a bad contract is a programming error in a
// contract package, so NewContract panics.
func TestNewContractRefuses(t *testing.T) {
	type iface interface {
		Describe(context.Context, uipanelv1.DescribeRequest) (uipanelv1.DescribeReply, error)
	}
	describe := sdk.Bind("describe", iface.Describe)
	for name, f := range map[string]func(){
		"not an interface": func() { sdk.NewContract[fakePanel]("x.v1") },
		"bad ID":           func() { sdk.NewContract[iface]("Bad", describe) },
		"bad method name":  func() { sdk.NewContract[iface]("x.v1", sdk.Bind("Describe", iface.Describe)) },
		"duplicate method": func() { sdk.NewContract[iface]("x.v1", describe, describe) },
		"registered twice": func() { sdk.NewContract[uipanelv1.Panel]("uipanel.v1", sdk.Bind("describe", uipanelv1.Panel.Describe)) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("NewContract did not panic")
				}
			}()
			f()
		})
	}
}

func TestAdaptRefusesNil(t *testing.T) {
	if _, err := imageworkerv1.Contract.Adapt(nil); err == nil {
		t.Error("Adapt(nil) succeeded")
	}
	if _, err := imageworkerv1.Contract.Adapt((*recordingWorker)(nil)); err == nil {
		t.Error("Adapt(typed nil) succeeded")
	}
}
