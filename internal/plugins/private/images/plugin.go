package images

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// WorkerSlot is images.worker: the image workers the plugin renders with.
// It is Extend with minimum tier third-party, and its calls carry the
// prompt label. Only the plugin calls it; the kernel cannot.
var WorkerSlot = imageworkerv1.Slot.ID()

// GatewayRefusal is the text the gateway answers with HTTP 409 for a local
// image decision: image jobs need a native turn.
const GatewayRefusal = "Image jobs require a native harness submission with a working directory"

// newManager creates the plugin's job queue. Tests count the calls.
var newManager = media.New

// Plugin is the images plugin. It declares images.worker, contributes one
// worker per image model media can run, the image generator to
// kernel.generate and the jobs operation group to kernel.operation. Create
// it with New.
type Plugin struct {
	mu      sync.Mutex
	host    sdk.Host
	manager *media.Manager
	jobLink atomic.Pointer[func(workspace, id string) string]
}

// New returns an unregistered images plugin.
func New() *Plugin { return &Plugin{} }

var _ sdk.Plugin = (*Plugin)(nil)

// Manifest asks for what images needs: the prompt, private turns and the
// workspace, in process. The loader decides what it gets.
func (p *Plugin) Manifest() sdk.Manifest {
	description := "Local image generation"
	local := wire.LocalityLocalVerified
	return sdk.Manifest{
		ID: ID, Version: "0.1.0", Schema: wire.SchemaVersionValue, Description: &description,
		Grants:   []wire.Grant{"prompt.read", "prompt.private", "workspace.read"},
		Locality: &local,
	}
}

// Register declares images.worker and adds the plugin's contributions. It
// starts nothing: the job queue is created on first use.
func (p *Plugin) Register(r sdk.Registrar) error {
	p.mu.Lock()
	p.host = r.Host()
	p.mu.Unlock()
	slot, err := sdk.DeclareSlot(r, sdk.SlotSpec[imageworkerv1.Worker]{
		ID: WorkerSlot, Openness: sdk.Extend, MinTier: sdk.ThirdParty, Labels: []sdk.Label{sdk.Prompt},
	})
	if err != nil {
		return err
	}
	for _, w := range media.Workers() {
		if err := slot.Contribute(r, worker{p: p, w: w}); err != nil {
			return err
		}
	}
	if err := generatev1.Slot.Contribute(r, generator{p: p}); err != nil {
		return err
	}
	return operationv1.Slot.Contribute(r, jobs{p: p})
}

// Manager returns the plugin's job queue, creating it on first use. It is
// the only media.Manager of a daemon, so the GPU lease has one holder. It
// is nil before Register. cmd passes it to the dashboard until the jobs
// panel moves into the plugin (C2 Phase 13).
func (p *Plugin) Manager() *media.Manager {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.manager == nil && p.host != nil {
		// media keeps its files in <home>/media and takes the router home.
		// The loader entry names <home>/media as the plugin's directory,
		// so the home is its parent.
		p.manager = newManager(filepath.Dir(p.host.Dir()))
	}
	return p.manager
}

// Close stops the job queue, if it was created. The composition root calls
// it once, when it closes the plugin's link at shutdown: nothing else
// closes the queue.
func (p *Plugin) Close() {
	p.mu.Lock()
	m := p.manager
	p.mu.Unlock()
	if m != nil {
		m.Close()
	}
}

// SetJobLink sets how run links a queued job: link returns the job's
// dashboard URL, or "" for none. cmd sets it from the dashboard, which
// mints the read-only receipt.
func (p *Plugin) SetJobLink(link func(workspace, id string) string) {
	p.jobLink.Store(&link)
}

func (p *Plugin) link(workspace, id string) string {
	if f := p.jobLink.Load(); f != nil && *f != nil {
		return (*f)(workspace, id)
	}
	return ""
}

func (p *Plugin) broker() sdk.Broker {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.host == nil {
		return nil
	}
	return p.host.Broker()
}

type readyKey struct{}

// WithReady returns ctx carrying ready, the check admit uses to keep only
// workers that can run now. In process only: the closure never crosses a
// process boundary. Without it, or with a nil ready, a non-preview admit
// keeps no candidates.
func WithReady(ctx context.Context, ready func(model string) bool) context.Context {
	return context.WithValue(ctx, readyKey{}, ready)
}

func readyFrom(ctx context.Context) func(string) bool {
	ready, _ := ctx.Value(readyKey{}).(func(string) bool)
	return ready
}

// generator is the image generator: generate.v1 on kernel.generate.
type generator struct{ p *Plugin }

func (g generator) Describe(context.Context, generatev1.DescribeRequest) (generatev1.DescribeReply, error) {
	hint, refusal := VoterHint(), GatewayRefusal
	reply := generatev1.DescribeReply{Capability: Capability, Models: []generatev1.Model{}, VoterHint: &hint, GatewayRefusal: &refusal}
	for _, w := range media.Workers() {
		reply.Models = append(reply.Models, generatev1.Model{ID: generatev1.ModelID(w.ID), Protocol: w.Protocol, WireModel: w.WireModel})
	}
	return reply, nil
}

func (g generator) Admit(ctx context.Context, req generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	return Admitter{Ready: readyFrom(ctx)}.Admit(ctx, req)
}

func (g generator) Run(ctx context.Context, req generatev1.RunRequest) (generatev1.RunReply, error) {
	return g.p.run(ctx, req)
}

// worker is one image model media can run, on images.worker. Jobs render
// through media's own queue and backends, which hold the GPU lease; a
// render call through the slot answers unavailable until workers run as
// processes (Plan D).
type worker struct {
	p *Plugin
	w media.WorkerCapability
}

func (w worker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	reply := imageworkerv1.DescribeReply{ID: imageworkerv1.ModelID(w.w.ID), Protocol: w.w.Protocol, WireModel: w.w.WireModel, SquareSizes: []imageworkerv1.Size{}}
	for _, n := range w.w.SquareSizes {
		reply.SquareSizes = append(reply.SquareSizes, imageworkerv1.Size(n))
	}
	return reply, nil
}

func (w worker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	m := w.p.Manager()
	return imageworkerv1.ReadyReply{Ready: m != nil && m.ReadyFor(w.w.ID)}, nil
}

func (w worker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	message := "images renders through its job queue"
	return imageworkerv1.RenderReply{Error: &imageworkerv1.RenderError{Code: imageworkerv1.RenderErrorCodeUnavailable, Message: &message}}, nil
}
