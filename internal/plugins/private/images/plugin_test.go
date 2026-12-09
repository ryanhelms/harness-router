package images

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
	"github.com/ryanhelms/harness-router/sdk/go/testkit"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// countManagers counts the managers the plugin creates while the test runs.
func countManagers(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	prev := newManager
	newManager = func(home string) *media.Manager {
		n.Add(1)
		return prev(home)
	}
	t.Cleanup(func() { newManager = prev })
	return &n
}

// registered returns the plugin registered in a fake host with the grants
// the loader gives images.
func registered(t *testing.T) (*Plugin, *testkit.Host) {
	t.Helper()
	testWorkers(t)
	h := testkit.NewHost(t,
		testkit.Grants(wire.Grant("prompt.read"), wire.Grant("prompt.private"), wire.Grant("workspace.read")),
		testkit.Locality(wire.LocalityLocalVerified))
	p := New()
	t.Cleanup(p.Close)
	if err := h.Register(p); err != nil {
		t.Fatal(err)
	}
	return p, h
}

// generatorHandler returns the plugin's kernel.generate handler.
func generatorHandler(t *testing.T, h *testkit.Host) sdk.Handler {
	t.Helper()
	for _, c := range h.Contributions() {
		if string(c.Slot) == generatev1.Slot.ID() {
			return c.Handler
		}
	}
	t.Fatal("no kernel.generate contribution")
	return nil
}

func TestImagesRegisterStartsNothing(t *testing.T) {
	created := countManagers(t)
	_, h := registered(t)
	if h.ID() != ID {
		t.Fatalf("plugin ID %q", h.ID())
	}
	decls := h.Declarations()
	if len(decls) != 1 {
		t.Fatalf("declarations %+v", decls)
	}
	d := decls[0]
	if string(d.ID) != WorkerSlot || d.Openness != sdk.Extend || d.MinTier == nil || *d.MinTier != sdk.ThirdParty || !slices.Equal(d.Labels, []sdk.Label{sdk.Prompt}) {
		t.Fatalf("images.worker declared as %+v", d)
	}
	var generators, workers int
	for _, c := range h.Contributions() {
		switch string(c.Slot) {
		case generatev1.Slot.ID():
			generators++
		case WorkerSlot:
			workers++
		}
	}
	if generators != 1 || workers != len(media.Workers()) {
		t.Fatalf("%d generators and %d workers, want 1 and %d", generators, workers, len(media.Workers()))
	}
	if n := created.Load(); n != 0 {
		t.Fatalf("Register created %d media managers", n)
	}
}

func TestImagesOneManager(t *testing.T) {
	created := countManagers(t)
	p, _ := registered(t)
	m := p.Manager()
	if m == nil || p.Manager() != m || created.Load() != 1 {
		t.Fatalf("managers created %d", created.Load())
	}
	if unregistered := New(); unregistered.Manager() != nil {
		t.Fatal("an unregistered plugin created a manager")
	}
}

func TestImagesDescribe(t *testing.T) {
	_, h := registered(t)
	v, err := generatorHandler(t, h)(context.Background(), sdk.Envelope{Method: "describe", Value: generatev1.DescribeRequest{}})
	if err != nil {
		t.Fatal(err)
	}
	d := v.(generatev1.DescribeReply)
	if d.Capability != Capability || d.GatewayRefusal == nil || *d.GatewayRefusal != GatewayRefusal || d.VoterHint == nil || *d.VoterHint != VoterHint() {
		t.Fatalf("describe %+v", d)
	}
	for _, w := range media.LocalWorkers() {
		want := generatev1.Model{ID: generatev1.ModelID(w.ID), Protocol: w.Protocol, WireModel: w.WireModel}
		if !slices.Contains(d.Models, want) {
			t.Fatalf("describe lacks %+v: %+v", want, d.Models)
		}
	}
}

func runRequest(t *testing.T, private bool, chain ...string) generatev1.RunRequest {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "deadline-test"
	return generatev1.RunRequest{
		Request: datav1.Request{Prompt: "Draw a fox.", Harness: "codex", Cwd: workspace, RequestID: &id},
		Decision: datav1.Decision{
			Capability: string(Capability), SelectedCandidate: chain[0], Chain: chain, Private: private,
			Extensions: datav1.Extensions{ID: json.RawMessage(`{"size":1024}`)},
		},
	}
}

func TestRunHonoursDeadline(t *testing.T) {
	p, h := registered(t)
	run := generatorHandler(t, h)
	req := runRequest(t, false, bigID)
	m := p.Manager()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := run(ctx, sdk.Envelope{Method: "run", Value: req}); !errors.Is(err, context.Canceled) {
		t.Fatalf("run with an expired ctx: err = %v", err)
	}
	if jobs, err := m.List(req.Request.Cwd); err != nil || len(jobs) != 0 {
		t.Fatalf("run with an expired ctx submitted %v (%v)", jobs, err)
	}

	// The same request with a live ctx queues a job, so the check above
	// is what kept it out.
	v, err := run(context.Background(), sdk.Envelope{Method: "run", Value: req})
	if err != nil {
		t.Fatal(err)
	}
	reply := v.(generatev1.RunReply)
	if reply.Action != generatev1.ActionLocal || reply.Status != 202 || reply.Job == nil || string(reply.Extension) != `{"job_id":"`+reply.Job.ID+`"}` {
		t.Fatalf("run reply %+v %s", reply, reply.Extension)
	}
	if jobs, err := m.List(req.Request.Cwd); err != nil || len(jobs) != 1 || jobs[0].ID != reply.Job.ID {
		t.Fatalf("jobs %v (%v)", jobs, err)
	}
}

// run passes the turn's labels to images.worker itself: a contributor
// without prompt.private and LocalVerified never hears of a private turn.
func TestRunWorkerLabels(t *testing.T) {
	p, h := registered(t)
	p.Manager()
	var calls atomic.Int32
	worker := imageworkerv1.Contract
	third, err := worker.Adapt(fakeWorker{calls: &calls})
	if err != nil {
		t.Fatal(err)
	}
	h.AddContributor(WorkerSlot, testkit.Contributor{
		Plugin: "third", Grants: []wire.Grant{"prompt.read", "workspace.read"}, Locality: wire.LocalityNetwork, Handler: third,
	})
	run := generatorHandler(t, h)
	for _, private := range []bool{false, true} {
		before := calls.Load()
		v, err := run(context.Background(), sdk.Envelope{Method: "run", Value: runRequest(t, private, bigID)})
		if err != nil {
			t.Fatal(err)
		}
		if r := v.(generatev1.RunReply); r.Action != generatev1.ActionLocal {
			t.Fatalf("private=%v: %+v", private, r)
		}
		if reached := calls.Load() != before; reached == private {
			t.Fatalf("private=%v: third-party worker reached = %v", private, reached)
		}
	}
}

// fakeWorker is a third-party images.worker contributor.
type fakeWorker struct{ calls *atomic.Int32 }

func (f fakeWorker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	f.calls.Add(1)
	return imageworkerv1.DescribeReply{ID: "third/worker", Protocol: "third", WireModel: "third/worker"}, nil
}

func (f fakeWorker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	f.calls.Add(1)
	return imageworkerv1.ReadyReply{Ready: true}, nil
}

func (f fakeWorker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	f.calls.Add(1)
	return imageworkerv1.RenderReply{Error: &imageworkerv1.RenderError{Code: imageworkerv1.RenderErrorCodeUnavailable}}, nil
}
