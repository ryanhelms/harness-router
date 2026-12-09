package ingress

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/egress"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/capability"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/router"
)

type NativeTurn struct {
	Version        int    `json:"schema_version"`
	Harness        string `json:"harness"`
	Cwd            string `json:"cwd"`
	Prompt         string `json:"prompt"`
	RequestID      string `json:"request_id,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	DispatchTicket string `json:"dispatch_ticket,omitempty"`
	HasAttachments bool   `json:"has_attachments,omitempty"`
}
type NativeResult struct {
	Version int    `json:"schema_version"`
	Action  string `json:"action"`
	Text    string `json:"text,omitempty"`
	TraceID string `json:"trace_id,omitempty"`
	JobID   string `json:"job_id,omitempty"`
	JobURL  string `json:"job_url,omitempty"`
}

// The native integration consumes a complete, nonstreaming chat reply. Reuse
// the gateway's execution path for locality checks, wire conversion and metrics.
type nativeResponse struct {
	bytes.Buffer
	headers http.Header
	status  int
}

func (w *nativeResponse) Header() http.Header    { return w.headers }
func (w *nativeResponse) WriteHeader(status int) { w.status = status }

var nativeHarness = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)

func (s *Server) nativeTurn(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	var turn NativeTurn
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&turn) != nil || dec.Decode(new(any)) != io.EOF || turn.Version != 1 || !nativeHarness.MatchString(turn.Harness) || (strings.TrimSpace(turn.Prompt) == "" && !turn.HasAttachments) || len(turn.RequestID) > 256 {
		problem(w, 400, "Invalid native turn")
		return
	}
	workspace, err := canonical(turn.Cwd)
	if err != nil {
		problem(w, 400, "Invalid native working directory")
		return
	}
	c := s.Config.Load().ForWorkspace(workspace.Cwd)
	if !c.SetupVerified() {
		problem(w, http.StatusPreconditionFailed, "Run harness-router setup before routing")
		return
	}
	body, _ := json.Marshal(ir.Object{"model": "auto", "messages": []ir.Object{{"role": "user", "content": turn.Prompt}}})
	req, err := ir.Parse("chat", body, turn.Harness, workspace.Cwd, workspace.Repo)
	if err != nil {
		problem(w, 400, "Invalid prompt")
		return
	}
	// Prompt submission hooks have no complete image payload or tool loop.
	// Never execute only the text portion of an attached request.
	req.External = turn.HasAttachments
	if turn.DispatchTicket != "" {
		m, err := s.sessionManager()
		if err != nil || s.authorizeNative(r.Context(), workspace.Cwd, turn.Harness, turn.Prompt) != nil || !m.ConsumeDispatch(workspace.Cwd, turn.Harness, turn.Prompt, turn.DispatchTicket) {
			reply(w, 200, NativeResult{Version: 1, Action: router.Block, Text: "Managed turn authorization expired. Return to the parent session."})
			return
		}
		reply(w, 200, NativeResult{Version: 1, Action: router.Provider})
		return
	}
	if !turn.HasAttachments && s.handleNativeIntent(w, r, turn, req, c, workspace.Cwd) {
		return
	}
	if c.TierFirst() {
		reply(w, 200, NativeResult{Version: 1, Action: router.Provider})
		return
	}
	var d router.Decision
	if turn.HasAttachments {
		d = router.PreviewRules(c, req)
		d.Stage, d.Destination, d.Tier, d.Chain, d.Reason = "A", router.Provider, router.Provider, nil, "Attachments require the native harness"
		if d.Private {
			d.Destination, d.Tier, d.Reason = router.Block, "private", "Private attachments require a capable local integration"
		}
	} else {
		d = s.Engine.Route(r.Context(), c, req)
	}
	if d.Destination != router.Local {
		event := decisionEvent(req, d, started)
		result := NativeResult{Version: 1, Action: d.Destination}
		if d.Destination == router.Provider {
			event.ID = s.rememberHandoff(workspace.Cwd, turn, started)
			result.TraceID = event.ID
		}
		if d.Destination == router.Block {
			event.Status, event.PrivacyBlocked = http.StatusForbidden, true
			result.Text = d.Reason
		}
		s.Log.Record(event)
		reply(w, 200, result)
		return
	}
	s.dispatchNative(w, r, turn, req, c, d, started)
}

// Built-in generators. They are internal plugins that contribute to
// kernel.generate, so they hold every grant. ImageGenerator is the kernel's
// image executor until the images plugin replaces it (Plan C2).
const (
	TextGenerator  = "text"
	ImageGenerator = "image"
)

// kernel.generate methods.
const (
	generateDescribe = "describe"
	generateRun      = "run"
)

// generateRequest is the request of a kernel.generate call. describe uses
// only Method. A run carries the turn: the call carries the prompt label,
// and the private label for a private decision. Handlers run in process and
// share the request: they must not keep or change it after they return.
type generateRequest struct {
	Method   string
	Turn     NativeTurn
	Req      *ir.Request
	Config   *config.Config
	Decision router.Decision
	Started  time.Time
}

// generateDescription is a describe reply: the capability the generator
// serves and, when the gateway cannot execute that capability, the text of
// its HTTP 409 answer for a local decision.
type generateDescription struct {
	Capability     string
	GatewayRefusal string
}

// A run reply is a NativeResult. The kernel writes it to the harness.

// Texts the kernel answers when the selected generator gives no result.
const (
	generatorRefused = "The local generator may not receive this turn. The prompt stayed with the local route."
	generatorFailed  = "The local generator failed. The prompt stayed with the local route."
)

// generateMargin is how much longer than the text path's own budgets a run
// may take before the kernel stops waiting for it.
var generateMargin = time.Minute

var errGenerateRequest = errors.New("ingress: not a generate request")

type serverKey struct{}

// serverFrom returns the Server a built-in generator runs for. The kernel
// puts it in the run's context; only this package can read it.
func serverFrom(ctx context.Context) (*Server, error) {
	if s, ok := ctx.Value(serverKey{}).(*Server); ok && s != nil {
		return s, nil
	}
	return nil, errors.New("ingress: generator run without a server")
}

// serveGenerate answers a built-in generator's call: describe with what,
// and run by calling run on the Server the kernel passed in ctx.
func serveGenerate(ctx context.Context, req any, what generateDescription, run func(context.Context, *Server, generateRequest) NativeResult) (any, error) {
	g, ok := req.(generateRequest)
	if !ok {
		return nil, errGenerateRequest
	}
	switch g.Method {
	case generateDescribe:
		return what, nil
	case generateRun:
		s, err := serverFrom(ctx)
		if err != nil {
			return nil, err
		}
		return run(ctx, s, g), nil
	}
	return nil, fmt.Errorf("ingress: unknown generate method %q", g.Method)
}

// generateText runs a local text decision through the gateway path.
func generateText(ctx context.Context, req any) (any, error) {
	what := generateDescription{Capability: config.TextGeneration}
	return serveGenerate(ctx, req, what, func(ctx context.Context, s *Server, g generateRequest) NativeResult {
		return s.nativeText(ctx, g.Req, g.Config, g.Decision, g.Started)
	})
}

// generateImage queues a local image job.
func generateImage(ctx context.Context, req any) (any, error) {
	what := generateDescription{
		Capability:     config.ImageGeneration,
		GatewayRefusal: "Image jobs require a native harness submission with a working directory",
	}
	return serveGenerate(ctx, req, what, func(_ context.Context, s *Server, g generateRequest) NativeResult {
		return s.queueImage(g.Turn, g.Req, g.Decision, g.Started)
	})
}

// GeneratorEntries returns the loader entries of the built-in text and
// image generators. Their Register contributes one handler each and starts
// nothing.
func GeneratorEntries() []loader.Entry {
	entry := func(id string, h broker.Handler) loader.Entry {
		return loader.Entry{ID: id, Tier: slots.Internal, Register: func(r *loader.Registrar) error {
			return r.Contribute(kernelslots.Generate, h)
		}}
	}
	return []loader.Entry{entry(TextGenerator, generateText), entry(ImageGenerator, generateImage)}
}

// executor is the generator selected for one capability: the plugin the
// kernel calls through client, as the kernel.
type executor struct {
	plugin string
	client *broker.Client
	// refuseGateway, when set, is the HTTP 409 message the gateway answers
	// for a local decision with this capability.
	refuseGateway string
}

// Generators maps each capability to the one kernel.generate contributor
// that serves it.
type Generators struct {
	reg *capability.Registry[executor]
}

// SelectGenerators asks every kernel.generate contributor of a loaded
// registry what it serves, as the kernel, and selects one generator per
// capability. Two generators for one capability, a describe that fails and
// a plugin with two generators fail: the kernel could call only one of them.
func SelectGenerators(l *loader.Loaded) (*Generators, error) {
	reg, err := selectGenerators(l)
	if err != nil {
		return nil, err
	}
	return &Generators{reg: reg}, nil
}

// describeTimeout bounds each describe call at startup.
const describeTimeout = 5 * time.Second

func selectGenerators(l *loader.Loaded) (*capability.Registry[executor], error) {
	kernel, ok := l.Client(slots.Kernel)
	if !ok {
		return nil, errors.New("ingress: no kernel client")
	}
	reg := capability.New[executor](config.TextGeneration)
	seen := map[string]bool{}
	for _, c := range l.Registry.Contributions(kernelslots.Generate) {
		if seen[c.Plugin] {
			return nil, fmt.Errorf("ingress: %s contributes more than one generator", c.Plugin)
		}
		seen[c.Plugin] = true
		ctx, cancel := context.WithTimeout(context.Background(), describeTimeout)
		r, err := kernel.CallPlugin(ctx, kernelslots.Generate, c.Plugin, nil, generateRequest{Method: generateDescribe})
		cancel()
		if err == nil {
			err = r.Err
		}
		if err != nil {
			return nil, fmt.Errorf("ingress: describe %s: %w", c.Plugin, err)
		}
		what, ok := r.Value.(generateDescription)
		if !ok {
			return nil, fmt.Errorf("ingress: describe %s returned %T", c.Plugin, r.Value)
		}
		if err := reg.Register(what.Capability, executor{plugin: c.Plugin, client: kernel, refuseGateway: what.GatewayRefusal}); err != nil {
			return nil, fmt.Errorf("ingress: %s: %w", c.Plugin, err)
		}
	}
	return reg, nil
}

// UseGenerators makes s call the generators g selected. Call it before s
// serves requests.
func (s *Server) UseGenerators(g *Generators) { s.capabilities = g.reg }

// builtin is the kernel slot table with the built-in generators. It serves
// every Server that the composition root did not give generators: New and
// Server literals. It is loaded once and never closed: without a span
// consumer its broker runs nothing in the background. It is not a
// package-level initializer because the generators refer back to it
// through Server.execute.
var builtin struct {
	load, capabilities sync.Once
	loaded             *loader.Loaded
	registry           *capability.Registry[executor]
}

func builtinLoad() *loader.Loaded {
	builtin.load.Do(func() {
		entries := append([]loader.Entry{{ID: slots.Kernel, Tier: slots.Internal, Register: kernelslots.Declare}}, GeneratorEntries()...)
		l, err := loader.Load(entries, config.Plugins{})
		if err != nil {
			panic(err)
		}
		builtin.loaded = l
	})
	return builtin.loaded
}

// newCapabilities selects the built-in text and image generators.
func newCapabilities() *capability.Registry[executor] {
	reg, err := selectGenerators(builtinLoad())
	if err != nil {
		panic(err)
	}
	return reg
}

// builtinCapabilities serves a Server built without New.
func builtinCapabilities() *capability.Registry[executor] {
	builtin.capabilities.Do(func() { builtin.registry = newCapabilities() })
	return builtin.registry
}

// executor finds the executor for a capability; "" means text. A Server
// without a registry uses the built-in generators.
func (s *Server) executor(name string) (executor, bool) {
	if s.capabilities == nil {
		return builtinCapabilities().Lookup(name)
	}
	return s.capabilities.Lookup(name)
}

// generateTimeout is how long the kernel waits for a run: longer than the
// text path's own first-output and idle budgets, so the deadline never cuts
// off a turn the text path would still finish.
func (s *Server) generateTimeout() time.Duration {
	first, idle := s.FirstOutputBudget, s.StreamIdleTimeout
	if first <= 0 {
		first = 120 * time.Second
	}
	if idle <= 0 {
		idle = 90 * time.Second
	}
	return first + idle + generateMargin
}

// dispatchNative runs a local native decision on the generator selected
// for its capability. The kernel calls only that generator, with the
// prompt label and, for a private decision, the private label, and writes
// the generator's result to the harness.
func (s *Server) dispatchNative(w http.ResponseWriter, r *http.Request, turn NativeTurn, req *ir.Request, c *config.Config, d router.Decision, started time.Time) {
	x, ok := s.executor(d.Capability)
	if !ok {
		event := decisionEvent(req, d, started)
		event.Status = http.StatusNotImplemented
		s.Log.Record(event)
		reply(w, 200, NativeResult{Version: 1, Action: router.Block, Text: "No executor for capability " + d.Capability})
		return
	}
	labels := []broker.Label{broker.Prompt}
	private := d.Private || d.Tier == "private"
	if private {
		labels = append(labels, broker.Private)
	}
	// The deadline lets the broker stop waiting for a generator that
	// ignores ctx; without one it would run the handler inline.
	ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), serverKey{}, s), s.generateTimeout())
	defer cancel()
	got, err := x.client.CallPlugin(ctx, kernelslots.Generate, x.plugin, labels,
		generateRequest{Method: generateRun, Turn: turn, Req: req, Config: c, Decision: d, Started: started})
	if err == nil {
		err = got.Err
	}
	result, ok := got.Value.(NativeResult)
	switch {
	case errors.Is(err, broker.ErrLabelDenied) || errors.Is(err, broker.ErrNoContributor):
		// The generator never saw the turn, so the kernel records it.
		event := decisionEvent(req, d, started)
		event.Status, event.PrivacyBlocked = http.StatusForbidden, private
		s.Log.Record(event)
		reply(w, 200, NativeResult{Version: 1, Action: router.Block, Text: generatorRefused})
	case err != nil || !ok:
		reply(w, 200, NativeResult{Version: 1, Action: router.Block, Text: generatorFailed})
	default:
		reply(w, 200, result)
	}
}

func (s *Server) nativeText(ctx context.Context, req *ir.Request, c *config.Config, d router.Decision, started time.Time) NativeResult {
	response := &nativeResponse{headers: make(http.Header)}
	s.execute(response, ctx, req, c, d, nil, started)
	var data ir.Object
	if response.status != 200 || json.NewDecoder(&response.Buffer).Decode(&data) != nil {
		return NativeResult{Version: 1, Action: router.Block, Text: "Local generation failed. The prompt stayed with the local route."}
	}
	answer := egress.Decode("chat", data)
	if strings.TrimSpace(answer.Text) == "" || len(answer.Calls) > 0 {
		return NativeResult{Version: 1, Action: router.Block, Text: "The local model did not return a standalone text answer."}
	}
	return NativeResult{Version: 1, Action: router.Local, Text: answer.Text}
}

func (s *Server) queueImage(turn NativeTurn, req *ir.Request, d router.Decision, started time.Time) NativeResult {
	if turn.RequestID == "" {
		turn.RequestID = config.Random()
	}
	key := sha256.Sum256([]byte(turn.Harness + "\x00" + turn.RequestID))
	job, err := s.Media.Submit(req.Cwd, media.Request{
		Prompt: turn.Prompt, Size: d.ImageSize(), Seed: int64(binary.BigEndian.Uint32(key[:4])), IdempotencyKey: hex.EncodeToString(key[:]),
		WorkType: d.WorkType, Model: d.SelectedCandidate, Candidates: d.Chain, Harness: turn.Harness, Reason: d.MetadataReason(),
	})
	if err != nil {
		event := decisionEvent(req, d, started)
		event.Backend = d.SelectedCandidate
		event.Status = http.StatusServiceUnavailable
		reason := "The local image worker could not accept the request."
		switch {
		case errors.Is(err, media.ErrQueueFull):
			reason = "The local image queue is full. Try again after a job finishes."
		case errors.Is(err, media.ErrConflict):
			event.Status = 409
			reason = "This request ID belongs to a different image submission."
		case errors.Is(err, media.ErrInvalid):
			event.Status = 400
			reason = "The local image worker cannot accept these image settings."
		}
		s.Log.Record(event)
		return NativeResult{Version: 1, Action: router.Block, Text: reason}
	}
	// The job ID reaches the trace only through decisionEvent, so a private
	// turn keeps it by the private allowlist (images.job_id). Merging fails
	// only when Extensions["images"] is not a JSON object; the trace then
	// lacks the ID, as it lacks the malformed value.
	_ = d.MergeImagesExtension(map[string]any{"job_id": job.ID})
	event := decisionEvent(req, d, started)
	event.Backend = d.SelectedCandidate
	event.Status = http.StatusAccepted
	s.Log.Record(event)
	link := s.UI.JobLink(s.DashboardURL, req.Cwd, job.ID)
	msg := fmt.Sprintf("Local image job %s (%s). Open the job to see its progress and PNG.", job.ID, job.Status)
	if link != "" {
		msg += "\n" + link
	}
	return NativeResult{Version: 1, Action: router.Local, Text: msg, JobID: job.ID, JobURL: link}
}
