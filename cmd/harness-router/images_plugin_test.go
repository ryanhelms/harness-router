//go:build !no_images

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/router"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// thirdWorker is a third-party images.worker contributor. It counts every
// call that reaches it.
type thirdWorker struct{ calls atomic.Int32 }

func (w *thirdWorker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	w.calls.Add(1)
	return imageworkerv1.DescribeReply{ID: "third/worker", Protocol: "third", WireModel: "third/worker"}, nil
}

func (w *thirdWorker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	w.calls.Add(1)
	return imageworkerv1.ReadyReply{Ready: true}, nil
}

func (w *thirdWorker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	w.calls.Add(1)
	return imageworkerv1.RenderReply{Error: &imageworkerv1.RenderError{Code: imageworkerv1.RenderErrorCodeUnavailable}}, nil
}

type thirdPlugin struct{ w *thirdWorker }

func (thirdPlugin) Manifest() sdk.Manifest {
	return sdk.Manifest{ID: "third", Version: "1.0.0", Schema: wire.SchemaVersionValue, Requires: []wire.PluginID{images.ID}}
}

func (p thirdPlugin) Register(r sdk.Registrar) error { return imageworkerv1.Slot.Contribute(r, p.w) }

// spans keeps the broker's spans.
type spans struct {
	mu  sync.Mutex
	all []broker.Span
}

func (s *spans) add(sp broker.Span) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, sp)
}

func (s *spans) has(ok func(broker.Span) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range s.all {
		if ok(sp) {
			return true
		}
	}
	return false
}

// loadImages loads the kernel, the images plugin and a third-party
// images.worker contributor holding prompt.read and workspace.read.
func loadImages(t *testing.T) (*loader.Loaded, *thirdWorker, *spans) {
	t.Helper()
	registerFakeImageWorkers(t)
	home := t.TempDir()
	p := images.New()
	t.Cleanup(p.Close)
	third := &thirdWorker{}
	seen := &spans{}
	l, err := loader.Load([]loader.Entry{
		{ID: slots.Kernel, Tier: slots.Internal, Register: kernelslots.Declare},
		imagesEntry(home, p),
		host.Entry(loader.Entry{ID: "third", Tier: slots.ThirdParty, Grants: []slots.Grant{broker.PromptRead, broker.WorkspaceRead}, Requires: []string{images.ID}},
			thirdPlugin{w: third}, host.Env{Home: home}),
	}, config.Plugins{}, loader.WithSpans(seen.add))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l, third, seen
}

func TestThirdPartyWorkerDeniedPrivate(t *testing.T) {
	l, third, seen := loadImages(t)
	kernel, _ := l.Client(slots.Kernel)
	for i, private := range []bool{false, true} {
		workspace, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		d := router.Decision{Destination: router.Local, Tier: "art", Capability: config.ImageGeneration, SelectedCandidate: fakeImageID, Chain: []string{fakeImageID}, Private: private,
			Extensions: map[string]json.RawMessage{images.ID: json.RawMessage(`{"size":1024}`)}}
		env, labels, err := host.RunEnvelope(&ir.Request{Harness: "codex", Prompt: "Draw a fox.", Cwd: workspace}, host.Turn{RequestID: "third-party"}, d)
		if err != nil {
			t.Fatal(err)
		}
		before := third.calls.Load()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		r, err := kernel.CallPlugin(ctx, kernelslots.Generate, images.ID, labels, env)
		cancel()
		if err == nil {
			err = r.Err
		}
		if err != nil {
			t.Fatalf("private=%v: %v", private, err)
		}
		if reply, ok := r.Value.(generatev1.RunReply); !ok || reply.Action != generatev1.ActionLocal || reply.Status != http.StatusAccepted {
			t.Fatalf("private=%v: run reply %#v", private, r.Value)
		}
		if reached := third.calls.Load() != before; reached == private {
			t.Fatalf("private=%v: the third-party worker was reached = %v", private, reached)
		}
		if i == 0 {
			continue
		}
		// The broker refused the third party with ErrLabelDenied.
		waitFor(t, "the third party's label-denied span", func() bool {
			return seen.has(func(sp broker.Span) bool {
				return sp.Plugin == "third" && sp.Slot == images.WorkerSlot && sp.Outcome == broker.OutcomeLabelDenied
			})
		})
	}
}

func TestKernelCannotCallWorker(t *testing.T) {
	l, third, _ := loadImages(t)
	kernel, _ := l.Client(slots.Kernel)
	env := sdk.Envelope{Method: "describe", Value: imageworkerv1.DescribeRequest{}}
	if _, err := kernel.Call(context.Background(), images.WorkerSlot, nil, env); !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("Call: err = %v, want ErrCaller", err)
	}
	if _, err := kernel.CallPlugin(context.Background(), images.WorkerSlot, "third", nil, env); !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("CallPlugin: err = %v, want ErrCaller", err)
	}
	if n := third.calls.Load(); n != 0 {
		t.Fatalf("the worker received %d calls", n)
	}
}

// The daemon has one image queue: the plugin's, which the jobs operation
// reads through kernel.operation. ingress.New creates none
// (TestNewRegistersText, TestIngressNoMedia).
func TestComposeOneImageQueue(t *testing.T) {
	registerFakeImageWorkers(t)
	home := writeVerifiedHome(t, reservedImageConfig)
	p, plugins := linkedWithImages(home)
	c, err := compose(context.Background(), home, plugins)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	api := c.server(home, "token", nil)
	defer api.Close()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := p.Manager().Submit(workspace, media.Request{Model: fakeImageID, Size: 1024, Harness: "codex", WorkType: fakeImageType, Reason: "Image was requested", Prompt: "Draw a blue fox.", IdempotencyKey: "one-queue"})
	if err != nil {
		t.Fatal(err)
	}
	if status, raw := operateAt(t, api, workspace, "get", map[string]any{"id": job.ID}); status != 200 || decodeObject(t, raw)["id"] != job.ID {
		t.Fatalf("the jobs operation does not read the images plugin's queue: HTTP %d %s", status, raw)
	}
}

// A job the plugin queued is in the server's queue.
func TestComposeImageQueueSharesJobs(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	if s.images.Manager() == nil {
		t.Fatal("the server has no image queue")
	}
	// A queued job is visible through the server's queue: the plugin
	// queued it there.
	out := s.nativeTurn(t, "Draw a blue fox.", "one-queue")
	id, _ := out["job_id"].(string)
	if id == "" {
		t.Fatalf("no job: %v", out)
	}
	if _, err := s.images.Manager().Get(s.Workspace, id); err != nil {
		t.Fatalf("job %s is not in the server's queue: %v", id, err)
	}
}

// plugins.disabled: [images] turns off the admitter and the describer the
// images plugin set, and the server has no image queue: jobs answers 503.
// Close restores them.
func TestImagesDisabledClearsLinks(t *testing.T) {
	registerFakeImageWorkers(t)
	home := writeVerifiedHome(t, reservedImageConfig+"plugins:\n  disabled: [images]\n")
	c, err := compose(context.Background(), home, linkedPlugins(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := router.Admitters(nil)[config.ImageGeneration]; ok {
		t.Fatal("images is disabled but its admitter is set")
	}
	if _, ok := config.DescribeImage(config.MingModelID); ok {
		t.Fatal("images is disabled but its describer is set")
	}
	if _, _, _, ok := c.generators.Generator(config.ImageGeneration); ok {
		t.Fatal("images is disabled but generates images")
	}
	api := c.server(home, "token", nil)
	if status, raw := operateAt(t, api, t.TempDir(), "list", nil); status != 503 || errorMessage(t, raw) != "images is disabled" {
		t.Fatalf("images is disabled but the server has an image queue: HTTP %d %s", status, raw)
	}
	api.Close()
	c.Close()
	if _, ok := router.Admitters(nil)[config.ImageGeneration]; !ok {
		t.Fatal("Close did not restore the admitter")
	}
	if _, ok := config.DescribeImage(config.MingModelID); !ok {
		t.Fatal("Close did not restore the describer")
	}
}

// The images plugin's descriptors equal the kernel catalog's entries for
// ming and flux3, sizes included, so routing and job validation agree.
func TestImagesDescriptorsMatchKernelCatalog(t *testing.T) {
	for _, w := range media.LocalWorkers() {
		if g, ok := config.RegisteredGeneratorModel(w.ID); !ok || g != imageGeneratorModel(w) {
			t.Fatalf("%s: catalog has %v %+v, images has %+v", w.ID, ok, g, imageGeneratorModel(w))
		}
		if c, ok := config.DescribeImage(w.ID); !ok || !reflect.DeepEqual(*c, imageDescription(w)) {
			t.Fatalf("%s: catalog worker %v %+v, images worker %+v", w.ID, ok, c, w)
		}
	}
}

// The native hook accepts harness names up to 96 characters, and the
// images plugin queues jobs for all of them; a 97-character name is an
// invalid turn, as before the plugin.
func TestNativeImageHarnessLength(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	turn := func(harness string) (int, map[string]any) {
		status, raw := s.do(t, http.MethodPost, "/_router/native-turn", s.bearer(), map[string]any{
			"schema_version": 1, "harness": harness, "cwd": s.Workspace, "prompt": "Draw a blue fox.", "request_id": "harness-length",
		})
		return status, decodeObject(t, raw)
	}
	status, out := turn(strings.Repeat("h", 96))
	if id, _ := out["job_id"].(string); status != 200 || out["action"] != "local" || id == "" {
		t.Fatalf("96-character harness: HTTP %d %v", status, out)
	}
	status, out = turn(strings.Repeat("h", 97))
	if errObj, _ := out["error"].(map[string]any); status != 400 || errObj["message"] != "Invalid native turn" {
		t.Fatalf("97-character harness: HTTP %d %v", status, out)
	}
}
