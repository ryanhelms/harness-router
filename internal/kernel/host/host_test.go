package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/capability"
	"github.com/ryanhelms/harness-router/internal/kernel/host"
	"github.com/ryanhelms/harness-router/internal/kernel/kernelslots"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// plugin is a test SDK plugin whose Register runs register.
type plugin struct {
	id       string
	grants   []wire.Grant
	locality *wire.Locality
	register func(sdk.Registrar) error
}

func (p *plugin) Manifest() sdk.Manifest {
	return sdk.Manifest{ID: wire.PluginID(p.id), Version: "1.0.0", Schema: "0.1", Grants: p.grants, Locality: p.locality}
}

func (p *plugin) Register(r sdk.Registrar) error {
	if p.register == nil {
		return nil
	}
	return p.register(r)
}

// generator is a generate.v1 implementation.
type generator struct {
	capability string
	runs       chan generatev1.RunRequest
	reply      generatev1.RunReply
}

func (g *generator) Describe(context.Context, generatev1.DescribeRequest) (generatev1.DescribeReply, error) {
	return generatev1.DescribeReply{Capability: generatev1.Capability(g.capability), Models: []generatev1.Model{}}, nil
}

func (g *generator) Admit(_ context.Context, req generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	return generatev1.AdmitReply{Candidates: req.Candidates}, nil
}

func (g *generator) Run(_ context.Context, req generatev1.RunRequest) (generatev1.RunReply, error) {
	if g.runs != nil {
		g.runs <- req
	}
	return g.reply, nil
}

func kernelEntry() loader.Entry {
	return loader.Entry{ID: slots.Kernel, Tier: slots.Internal, Register: kernelslots.Declare}
}

func load(t *testing.T, entries ...loader.Entry) *loader.Loaded {
	t.Helper()
	l, err := loader.Load(entries, config.Plugins{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func envelope(method string, v any) sdk.Envelope { return sdk.Envelope{Method: method, Value: v} }

func ctxTimeout(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// declaring returns a plugin that declares one generate.v1 slot.
func declaring(id string, spec sdk.SlotSpec[generatev1.Generator], got *error) *plugin {
	return &plugin{id: id, register: func(r sdk.Registrar) error {
		_, err := sdk.DeclareSlot(r, spec)
		if got != nil {
			*got = err
		}
		return err
	}}
}

func TestDeclareSlotBecomesKernelSlot(t *testing.T) {
	p := declaring("acme", sdk.SlotSpec[generatev1.Generator]{ID: "acme.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty, Labels: []sdk.Label{sdk.Prompt}}, nil)
	l := load(t, host.Entry(loader.Entry{ID: "acme", Tier: slots.Private}, p, host.Env{Home: t.TempDir()}))
	spec, ok := l.Registry.Spec("acme.gen")
	if !ok {
		t.Fatal("slot acme.gen not declared")
	}
	if slots.Owner(spec.ID) != "acme" || spec.Openness != slots.Extend || spec.MinTier != slots.ThirdParty {
		t.Fatalf("spec = %+v", spec)
	}
	if !slices.Equal(spec.Labels, []slots.Label{broker.Prompt}) {
		t.Fatalf("labels = %v", spec.Labels)
	}
	if spec.Validator == nil {
		t.Fatal("slot has no validator")
	}
}

func TestDeclareSlotWithoutPrefixIsRefused(t *testing.T) {
	for _, id := range []string{"other.gen", "kernel.gen"} {
		var declErr error
		p := declaring("acme", sdk.SlotSpec[generatev1.Generator]{ID: id, Openness: sdk.Extend}, &declErr)
		_, err := loader.Load([]loader.Entry{host.Entry(loader.Entry{ID: "acme", Tier: slots.Private}, p, host.Env{Home: t.TempDir()})}, config.Plugins{})
		if !errors.Is(declErr, slots.ErrSlotID) || !errors.Is(err, slots.ErrSlotID) {
			t.Fatalf("%s: DeclareSlot = %v, Load = %v; want ErrSlotID", id, declErr, err)
		}
	}
}

// A slot that names no MinTier takes only internal contributions.
func TestMissingMinTierFailsClosed(t *testing.T) {
	owner := declaring("acme", sdk.SlotSpec[generatev1.Generator]{ID: "acme.gen", Openness: sdk.Extend}, nil)
	contrib := func(id string) *plugin {
		return &plugin{id: id, register: func(r sdk.Registrar) error {
			return sdk.SlotOf[generatev1.Generator]("acme.gen").Contribute(r, &generator{capability: "text.generate"})
		}}
	}
	home := t.TempDir()
	for _, tier := range []slots.Tier{slots.Private, slots.ThirdParty} {
		_, err := loader.Load([]loader.Entry{
			host.Entry(loader.Entry{ID: "acme", Tier: slots.Internal}, owner, host.Env{Home: home}),
			host.Entry(loader.Entry{ID: "b", Tier: tier, Requires: []string{"acme"}}, contrib("b"), host.Env{Home: home}),
		}, config.Plugins{})
		if !errors.Is(err, slots.ErrTier) {
			t.Fatalf("%s contributor: Load = %v, want ErrTier", tier, err)
		}
	}
	l := load(t,
		host.Entry(loader.Entry{ID: "acme", Tier: slots.Internal}, owner, host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "b", Tier: slots.Internal, Requires: []string{"acme"}}, contrib("b"), host.Env{Home: home}),
	)
	if spec, _ := l.Registry.Spec("acme.gen"); spec.MinTier != slots.Internal {
		t.Fatalf("MinTier = %v, want internal", spec.MinTier)
	}
}

func TestSDKGeneratorInKernelSlot(t *testing.T) {
	const capName = "audio.generate"
	g := &generator{
		capability: capName,
		runs:       make(chan generatev1.RunRequest, 1),
		reply:      generatev1.RunReply{Action: generatev1.ActionLocal, Status: 202},
	}
	p := &plugin{id: "audio", register: func(r sdk.Registrar) error { return generatev1.Slot.Contribute(r, g) }}
	entries := append([]loader.Entry{kernelEntry()}, ingress.GeneratorEntries()...)
	entries = append(entries, host.Entry(loader.Entry{ID: "audio", Tier: slots.ThirdParty, Grants: []slots.Grant{broker.PromptRead, broker.WorkspaceRead}}, p, host.Env{Home: t.TempDir()}))
	l := load(t, entries...)

	cs := l.Registry.Contributions(kernelslots.Generate)
	var plugins []string
	for _, c := range cs {
		plugins = append(plugins, c.Plugin)
		if _, ok := c.Value.(broker.Handler); !ok {
			t.Fatalf("%s contributes %T, want broker.Handler", c.Plugin, c.Value)
		}
	}
	if !slices.Equal(plugins, []string{ingress.TextGenerator, "audio"}) {
		t.Fatalf("kernel.generate contributors = %v", plugins)
	}

	kernel, _ := l.Client(slots.Kernel)
	ctx := ctxTimeout(t)
	r, err := kernel.CallPlugin(ctx, kernelslots.Generate, "audio", nil, envelope("describe", generatev1.DescribeRequest{}))
	if err == nil {
		err = r.Err
	}
	if err != nil {
		t.Fatal(err)
	}
	what, ok := r.Value.(generatev1.DescribeReply)
	if !ok {
		t.Fatalf("describe returned %T", r.Value)
	}
	type executor struct{ plugin string }
	reg := capability.New[executor](config.TextGeneration)
	if err := reg.Register(string(what.Capability), executor{plugin: r.Plugin}); err != nil {
		t.Fatal(err)
	}
	x, ok := reg.Lookup(capName)
	if !ok || x.plugin != "audio" {
		t.Fatalf("Lookup(%s) = %+v, %v", capName, x, ok)
	}

	env, labels, err := host.RunEnvelope(&ir.Request{Harness: "codex", Prompt: "a song", Cwd: "/w"}, host.Turn{}, router.Decision{Capability: capName, SelectedCandidate: "m"})
	if err != nil {
		t.Fatal(err)
	}
	r, err = kernel.CallPlugin(ctx, kernelslots.Generate, x.plugin, labels, env)
	if err == nil {
		err = r.Err
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Value.(generatev1.RunReply); !ok || got.Status != 202 {
		t.Fatalf("run reply = %#v", r.Value)
	}
	if req := <-g.runs; req.Request.Prompt != "a song" || string(req.Decision.Capability) != capName {
		t.Fatalf("run request = %+v", req)
	}
}

// A generate.v1 contribution goes to kernel.generate only.
func TestContributionContractMustMatchKernelSlot(t *testing.T) {
	p := &plugin{id: "x", register: func(r sdk.Registrar) error {
		return sdk.SlotOf[generatev1.Generator](kernelslots.Operation).Contribute(r, &generator{capability: "text.generate"})
	}}
	_, err := loader.Load([]loader.Entry{kernelEntry(), host.Entry(loader.Entry{ID: "x", Tier: slots.Internal}, p, host.Env{Home: t.TempDir()})}, config.Plugins{})
	if err == nil {
		t.Fatal("generate.v1 contribution to kernel.operation loaded")
	}
}

// ownerAndContributor loads plugin "owner" with slot owner.gen and plugin
// "c" contributing to it.
func ownerAndContributor(t *testing.T, contribute func(*loader.Registrar) error) (sdk.Broker, *loader.Loaded) {
	t.Helper()
	var hb sdk.Broker
	owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
		hb = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[generatev1.Generator]{ID: "owner.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	l := load(t,
		host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: t.TempDir()}),
		loader.Entry{ID: "c", Tier: slots.Internal, Requires: []string{"owner"}, Register: contribute},
	)
	return hb, l
}

func TestReplyInvalidReachesOwner(t *testing.T) {
	ctx := ctxTimeout(t)
	t.Run("slot validator", func(t *testing.T) {
		// A raw handler skips the SDK adapter; the slot's validator, the
		// contract's ValidateReply, still rejects its reply.
		hb, _ := ownerAndContributor(t, func(r *loader.Registrar) error {
			return r.Contribute("owner.gen", broker.Handler(func(context.Context, any) (any, error) {
				return generatev1.DescribeReply{Capability: "NOT VALID"}, nil
			}))
		})
		rs, err := hb.Call(ctx, "owner.gen", nil, envelope("describe", generatev1.DescribeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 1 || !errors.Is(rs[0].Err, broker.ErrReplyInvalid) || !errors.Is(rs[0].Err, sdk.ErrInvalidReply) || rs[0].Value != nil {
			t.Fatalf("replies = %+v, want ErrReplyInvalid", rs)
		}
	})
	t.Run("sdk adapter", func(t *testing.T) {
		bad := &generator{capability: "NOT VALID"}
		var hb sdk.Broker
		owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
			hb = r.Host().Broker()
			_, err := sdk.DeclareSlot(r, sdk.SlotSpec[generatev1.Generator]{ID: "owner.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
			return err
		}}
		c := &plugin{id: "c", register: func(r sdk.Registrar) error {
			return sdk.SlotOf[generatev1.Generator]("owner.gen").Contribute(r, bad)
		}}
		home := t.TempDir()
		load(t,
			host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: home}),
			host.Entry(loader.Entry{ID: "c", Tier: slots.ThirdParty, Requires: []string{"owner"}}, c, host.Env{Home: home}),
		)
		rs, err := hb.Call(ctx, "owner.gen", nil, envelope("describe", generatev1.DescribeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 1 || !errors.Is(rs[0].Err, broker.ErrReplyInvalid) || !errors.Is(rs[0].Err, sdk.ErrInvalidReply) {
			t.Fatalf("replies = %+v, want ErrReplyInvalid", rs)
		}
	})
}

func TestHostBrokerCallsOnlyAsPlugin(t *testing.T) {
	ctx := ctxTimeout(t)
	var aBroker sdk.Broker
	a := &plugin{id: "a", register: func(r sdk.Registrar) error {
		aBroker = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[generatev1.Generator]{ID: "a.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	// b's generator, while it runs, tries to call a's slot through a's
	// broker: the broker sees b's handler frame and refuses.
	nested := make(chan error, 1)
	b := &plugin{id: "b", register: func(r sdk.Registrar) error {
		return sdk.SlotOf[generatev1.Generator]("a.gen").Contribute(r, nestedCaller{call: func(ctx context.Context) {
			_, err := aBroker.Call(ctx, "a.gen", nil, envelope("describe", generatev1.DescribeRequest{}))
			nested <- err
		}})
	}}
	home := t.TempDir()
	load(t,
		kernelEntry(),
		host.Entry(loader.Entry{ID: "a", Tier: slots.Internal}, a, host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "b", Tier: slots.Internal, Requires: []string{"a"}}, b, host.Env{Home: home}),
	)

	if _, err := aBroker.Call(ctx, kernelslots.Generate, nil, envelope("describe", generatev1.DescribeRequest{})); !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("call to kernel.generate = %v, want ErrCaller", err)
	}
	if _, err := aBroker.CallPlugin(ctx, kernelslots.Generate, "b", nil, envelope("describe", generatev1.DescribeRequest{})); !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("CallPlugin to kernel.generate = %v, want ErrCaller", err)
	}
	rs, err := aBroker.Call(ctx, "a.gen", nil, envelope("describe", generatev1.DescribeRequest{}))
	if err != nil || len(rs) != 1 || rs[0].Plugin != "b" || rs[0].Err != nil {
		t.Fatalf("own slot call = %+v, %v", rs, err)
	}
	if err := <-nested; !errors.Is(err, broker.ErrCaller) {
		t.Fatalf("nested call as a from b's handler = %v, want ErrCaller", err)
	}
}

// nestedCaller is a generator whose Describe runs call first.
type nestedCaller struct{ call func(context.Context) }

func (n nestedCaller) Describe(ctx context.Context, _ generatev1.DescribeRequest) (generatev1.DescribeReply, error) {
	n.call(ctx)
	return generatev1.DescribeReply{Capability: "text.generate", Models: []generatev1.Model{}}, nil
}
func (nestedCaller) Admit(context.Context, generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	return generatev1.AdmitReply{}, errors.New("unused")
}
func (nestedCaller) Run(context.Context, generatev1.RunRequest) (generatev1.RunReply, error) {
	return generatev1.RunReply{}, errors.New("unused")
}

func TestManifestIDMustMatchEntry(t *testing.T) {
	p := &plugin{id: "other"}
	if _, err := loader.Load([]loader.Entry{host.Entry(loader.Entry{ID: "acme", Tier: slots.Private}, p, host.Env{Home: t.TempDir()})}, config.Plugins{}); err == nil {
		t.Fatal("plugin with manifest ID other loaded as acme")
	}
	k := &plugin{id: slots.Kernel}
	if _, err := loader.Load([]loader.Entry{host.Entry(loader.Entry{ID: slots.Kernel, Tier: slots.Internal}, k, host.Env{Home: t.TempDir()})}, config.Plugins{}); err == nil {
		t.Fatal("SDK plugin loaded as the kernel")
	}
}

// Grants and locality come from the entry; the manifest only asks.
func TestManifestCannotRaiseGrants(t *testing.T) {
	local := wire.LocalityLocalVerified
	c := &plugin{id: "c", grants: []wire.Grant{"prompt.read", "prompt.private", "workspace.read"}, locality: &local, register: func(r sdk.Registrar) error {
		return sdk.SlotOf[generatev1.Generator]("owner.gen").Contribute(r, &generator{capability: "text.generate"})
	}}
	var hb sdk.Broker
	owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
		hb = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[generatev1.Generator]{ID: "owner.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	home := t.TempDir()
	var ws error
	c2 := &plugin{id: "c", grants: c.grants, locality: c.locality, register: func(r sdk.Registrar) error {
		_, ws = r.Host().Workspace("/w")
		return c.register(r)
	}}
	load(t,
		host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "c", Tier: slots.ThirdParty, Requires: []string{"owner"}}, c2, host.Env{Home: home, Workspace: func(cwd string) (sdk.Workspace, error) {
			return sdk.Workspace{ID: "w", Cwd: cwd}, nil
		}}),
	)
	if ws == nil {
		t.Fatal("Workspace without the workspace.read grant succeeded")
	}
	for _, labels := range [][]sdk.Label{{sdk.Prompt}, {sdk.Private}, {sdk.WorkspacePath}} {
		rs, err := hb.Call(ctxTimeout(t), "owner.gen", labels, envelope("describe", generatev1.DescribeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 1 || !errors.Is(rs[0].Err, broker.ErrLabelDenied) {
			t.Fatalf("%v: replies = %+v, want ErrLabelDenied", labels, rs)
		}
	}
}

func TestWorkspaceWithGrant(t *testing.T) {
	var got sdk.Workspace
	var gotErr error
	p := &plugin{id: "w", register: func(r sdk.Registrar) error {
		got, gotErr = r.Host().Workspace("/repo/sub")
		return nil
	}}
	load(t, host.Entry(loader.Entry{ID: "w", Tier: slots.ThirdParty, Grants: []slots.Grant{broker.WorkspaceRead}}, p, host.Env{
		Home:      t.TempDir(),
		Workspace: func(cwd string) (sdk.Workspace, error) { return sdk.Workspace{ID: "ws1", Cwd: cwd, Repo: "/repo"}, nil },
	}))
	if gotErr != nil || got != (sdk.Workspace{ID: "ws1", Cwd: "/repo/sub", Repo: "/repo"}) {
		t.Fatalf("Workspace = %+v, %v", got, gotErr)
	}
}

func TestDir(t *testing.T) {
	home := t.TempDir()
	var dirs = map[string]string{}
	reg := func(id string) *plugin {
		return &plugin{id: id, register: func(r sdk.Registrar) error {
			dirs[id] = r.Host().Dir()
			return nil
		}}
	}
	legacy := filepath.Join(home, "media")
	load(t,
		host.Entry(loader.Entry{ID: "plain", Tier: slots.Private}, reg("plain"), host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "images", Tier: slots.Private, Dir: legacy}, reg("images"), host.Env{Home: home}),
	)
	if want := filepath.Join(home, "plugins", "plain"); dirs["plain"] != want {
		t.Fatalf("Dir = %q, want %q", dirs["plain"], want)
	}
	if dirs["images"] != legacy {
		t.Fatalf("legacy Dir = %q, want %q", dirs["images"], legacy)
	}
	if _, err := loader.Load([]loader.Entry{host.Entry(loader.Entry{ID: "rel", Tier: slots.Private, Dir: "media"}, reg("rel"), host.Env{Home: home})}, config.Plugins{}); err == nil {
		t.Fatal("relative legacy Dir accepted")
	}
	if _, err := loader.Load([]loader.Entry{host.Entry(loader.Entry{ID: "nohome", Tier: slots.Private}, reg("nohome"), host.Env{})}, config.Plugins{}); err == nil {
		t.Fatal("entry without a home accepted")
	}
}

// Register must do no I/O: getting the host and its State creates nothing.
func TestRegisterCreatesNothing(t *testing.T) {
	home := t.TempDir()
	p := &plugin{id: "quiet", register: func(r sdk.Registrar) error {
		h := r.Host()
		_ = h.State()
		_ = h.Dir()
		_ = h.Broker()
		return nil
	}}
	load(t, host.Entry(loader.Entry{ID: "quiet", Tier: slots.Private}, p, host.Env{Home: home}))
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("home after Register = %v, %v; want empty", entries, err)
	}
}

func TestStateThroughHost(t *testing.T) {
	home := t.TempDir()
	var h sdk.Host
	p := &plugin{id: "st", register: func(r sdk.Registrar) error { h = r.Host(); return nil }}
	load(t, host.Entry(loader.Entry{ID: "st", Tier: slots.Private}, p, host.Env{Home: home}))
	ctx := context.Background()
	if err := h.State().Put(ctx, "k", []byte("v")); err != nil {
		t.Fatal(err)
	}
	v, found, err := h.State().Get(ctx, "k")
	if err != nil || !found || string(v) != "v" {
		t.Fatalf("Get = %q, %v, %v", v, found, err)
	}
	if fi, err := os.Stat(filepath.Join(home, "plugins", "st", "state")); err != nil || !fi.IsDir() {
		t.Fatalf("state dir: %v", err)
	}
}

func TestRecord(t *testing.T) {
	var got []telemetry.Event
	var h sdk.Host
	p := &plugin{id: "rec", register: func(r sdk.Registrar) error { h = r.Host(); return nil }}
	load(t, host.Entry(loader.Entry{ID: "rec", Tier: slots.Private}, p, host.Env{Home: t.TempDir(), Record: func(_ context.Context, e telemetry.Event) error {
		got = append(got, e)
		return nil
	}}))
	wt, model, ms := "poster", "m/1", 12.5
	ev := datav1.Event{Status: 202, WorkType: &wt, SelectedModel: &model, DurationMS: &ms, Extensions: datav1.Extensions{"rec": json.RawMessage(`{"job_id":"j"}`)}}
	if err := h.Record(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != 202 || got[0].WorkType != wt || got[0].SelectedModel != model || got[0].DurationMS != ms || string(got[0].Extensions["rec"]) != `{"job_id":"j"}` {
		t.Fatalf("recorded %+v", got)
	}
	// A plugin writes only its own extension namespace.
	if err := h.Record(context.Background(), datav1.Event{Status: 200, Extensions: datav1.Extensions{"images": json.RawMessage(`{}`)}}); err == nil {
		t.Fatal("event with another plugin's extension namespace recorded")
	}
	if err := h.Record(context.Background(), datav1.Event{Status: 42}); err == nil {
		t.Fatal("invalid event recorded")
	}
	if len(got) != 1 {
		t.Fatalf("recorded %d events, want 1", len(got))
	}
}

func TestConvertPrivateRequest(t *testing.T) {
	const secret = "raw-body-secret"
	req := &ir.Request{
		Harness: "claude-code", Cwd: "/work", Prompt: "draw a cat", Protocol: "anthropic",
		Raw:           ir.Object{"messages": secret},
		Messages:      []ir.Message{{Role: "user", Blocks: []ir.Block{{Kind: "text", Text: secret}}}},
		SensitiveText: secret,
	}
	for _, d := range []router.Decision{
		{Capability: config.ImageGeneration, SelectedCandidate: "m", Private: true},
		{Capability: config.ImageGeneration, SelectedCandidate: "m", Tier: "private"},
	} {
		env, labels, err := host.RunEnvelope(req, host.Turn{RequestID: "r1", HasAttachments: true}, d)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(labels, broker.Private) || !slices.Contains(labels, broker.Prompt) || !slices.Contains(labels, broker.WorkspacePath) {
			t.Fatalf("labels = %v, want prompt, private and workspace-path", labels)
		}
		run, ok := env.Value.(generatev1.RunRequest)
		if !ok || env.Method != "run" || env.Params != nil {
			t.Fatalf("envelope = %+v", env)
		}
		if !run.Decision.Private || run.Request.Prompt != "draw a cat" || run.Request.Harness != "claude-code" || run.Request.Cwd != "/work" || *run.Request.RequestID != "r1" || !*run.Request.HasAttachments {
			t.Fatalf("run request = %+v", run)
		}
		b, err := json.Marshal(run)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("converted request holds the raw body: %s", b)
		}
	}
	_, labels, err := host.RunEnvelope(&ir.Request{Harness: "codex", Prompt: "hi"}, host.Turn{}, router.Decision{SelectedCandidate: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(labels, []broker.Label{broker.Prompt}) {
		t.Fatalf("public request labels = %v, want [prompt]", labels)
	}
}

func TestConvertDecisionAndWorkType(t *testing.T) {
	d := router.Decision{
		WorkType: "poster", SelectedCandidate: "m/1", Chain: []string{"m/1", "m/2"}, Reason: strings.Repeat("é", 2000),
		Extensions: map[string]json.RawMessage{"images": json.RawMessage(`{"size":512}`)},
		Stage:      "B", DecisionBackend: "x", LeadingScores: []router.WorkScore{{}},
	}
	got := host.ConvertDecision(d)
	if err := got.Validate(); err != nil {
		t.Fatal(err)
	}
	if got.Capability != config.TextGeneration || *got.WorkType != "poster" || got.SelectedCandidate != "m/1" || !slices.Equal(got.Chain, d.Chain) || string(got.Extensions["images"]) != `{"size":512}` {
		t.Fatalf("decision = %+v", got)
	}
	if n := len([]rune(*got.Reason)); n != 1024 {
		t.Fatalf("reason has %d runes, want 1024", n)
	}

	wt := host.ConvertWorkType(config.WorkType{ID: "poster", Name: "Poster", Capability: config.ImageGeneration, PositiveExamples: []string{"a", "b"}, NegativeExamples: []string{"n"}})
	if err := wt.Validate(); err != nil {
		t.Fatal(err)
	}
	if wt.ID != "poster" || wt.Capability != config.ImageGeneration || !slices.Equal(wt.PositiveExamples, []string{"a", "b"}) {
		t.Fatalf("work type = %+v", wt)
	}
}

// labelRow is one case of the label table: a contributor with grants and
// locality, called with labels.
type labelRow struct {
	name      string
	grants    []string
	locality  wire.Locality
	labels    []sdk.Label
	delivered bool
}

// labelTable is the label rule in SDK terms. Plan C1 Phase 10's testkit
// broker must give the same answers.
var labelTable = []labelRow{
	{"no labels", nil, wire.LocalityNetwork, nil, true},
	{"prompt without grant", nil, wire.LocalityNetwork, []sdk.Label{sdk.Prompt}, false},
	{"prompt with grant", []string{"prompt.read"}, wire.LocalityNetwork, []sdk.Label{sdk.Prompt}, true},
	{"private on network", []string{"prompt.read", "prompt.private"}, wire.LocalityNetwork, []sdk.Label{sdk.Prompt, sdk.Private}, false},
	{"private local verified", []string{"prompt.read", "prompt.private"}, wire.LocalityLocalVerified, []sdk.Label{sdk.Prompt, sdk.Private}, true},
	{"private without grant", []string{"prompt.read"}, wire.LocalityLocalVerified, []sdk.Label{sdk.Private}, false},
	{"workspace path without grant", []string{"prompt.read"}, wire.LocalityNetwork, []sdk.Label{sdk.WorkspacePath}, false},
	{"workspace path with grant", []string{"workspace.read"}, wire.LocalityNetwork, []sdk.Label{sdk.WorkspacePath}, true},
	{"unknown label", []string{"prompt.read", "prompt.private", "workspace.read"}, wire.LocalityLocalVerified, []sdk.Label{"secret"}, false},
}

// newLabelBroker returns the broker of an owner plugin whose slot has one
// contributor with the row's grants and locality.
type newLabelBroker func(t *testing.T, row labelRow) sdk.Broker

// runLabelTable runs the table against one broker implementation.
func runLabelTable(t *testing.T, newBroker newLabelBroker) {
	for _, row := range labelTable {
		t.Run(row.name, func(t *testing.T) {
			b := newBroker(t, row)
			// A label no grant covers refuses the whole call: only the
			// kernel may carry it.
			rs, err := b.Call(ctxTimeout(t), "owner.gen", row.labels, envelope("describe", generatev1.DescribeRequest{}))
			if err == nil && len(rs) != 1 {
				t.Fatalf("got %d replies", len(rs))
			}
			if err == nil {
				err = rs[0].Err
			}
			if row.delivered != (err == nil) {
				t.Fatalf("delivered = %v (err %v), want %v", err == nil, err, row.delivered)
			}
		})
	}
}

// kernelLabelBroker builds the row on the kernel broker through the host.
// The contributor is private: an internal plugin always holds every grant.
func kernelLabelBroker(t *testing.T, row labelRow) sdk.Broker {
	var hb sdk.Broker
	owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
		hb = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[generatev1.Generator]{ID: "owner.gen", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	c := &plugin{id: "c", register: func(r sdk.Registrar) error {
		return sdk.SlotOf[generatev1.Generator]("owner.gen").Contribute(r, &generator{capability: "text.generate"})
	}}
	var grants []slots.Grant
	for _, g := range row.grants {
		grants = append(grants, slots.Grant(g))
	}
	loc := slots.Network
	if row.locality == wire.LocalityLocalVerified {
		loc = slots.LocalVerified
	}
	home := t.TempDir()
	load(t,
		host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "c", Tier: slots.Private, Grants: grants, Locality: loc, Requires: []string{"owner"}}, c, host.Env{Home: home}),
	)
	return hb
}

// TestLabelTableParity runs the label table, in SDK terms, against the
// kernel broker through the host. The testkit broker (Plan C1 Phase 10) is
// not on develop yet; it joins this test, with the same table, once it is.
func TestLabelTableParity(t *testing.T) {
	t.Run("kernel", func(t *testing.T) { runLabelTable(t, kernelLabelBroker) })
}

// replyCase is a raw SDK handler's reply to one method of a contract.
type replyCase struct {
	name     string
	contract string
	method   string
	reply    any
	valid    bool
}

// TestReplyMatchesCalledMethod checks what Contract.ValidateReply cannot:
// the reply is the called method's type, and exactly-one replies set one
// field.
func TestReplyMatchesCalledMethod(t *testing.T) {
	png, msg := "iVBORw0KGgo=", "busy"
	renderErr := &imageworkerv1.RenderError{Code: imageworkerv1.RenderErrorCodeUnavailable, Message: &msg}
	cases := []replyCase{
		{"describe gets describe reply", "imageworker.v1", "describe", imageworkerv1.DescribeReply{ID: "solid/1", Protocol: "solid", WireModel: "solid", SquareSizes: []imageworkerv1.Size{512}}, true},
		{"describe gets ready reply", "imageworker.v1", "describe", imageworkerv1.ReadyReply{}, false},
		{"describe gets other contract's reply", "imageworker.v1", "describe", generatev1.DescribeReply{}, false},
		{"render with png", "imageworker.v1", "render", imageworkerv1.RenderReply{PNG: &png}, true},
		{"render with error", "imageworker.v1", "render", &imageworkerv1.RenderReply{Error: renderErr}, true},
		{"render with both", "imageworker.v1", "render", imageworkerv1.RenderReply{PNG: &png, Error: renderErr}, false},
		{"render with neither", "imageworker.v1", "render", imageworkerv1.RenderReply{}, false},
		{"render nil pointer", "imageworker.v1", "render", (*imageworkerv1.RenderReply)(nil), false},
		{"call with result", "operation.v1", "call", operationv1.CallReply{Result: json.RawMessage(`{"ok":true}`)}, true},
		{"call with error", "operation.v1", "call", operationv1.CallReply{Error: &operationv1.Error{Code: operationv1.ErrorCodeNotFound}}, true},
		{"call with both", "operation.v1", "call", operationv1.CallReply{Result: json.RawMessage(`1`), Error: &operationv1.Error{Code: operationv1.ErrorCodeNotFound}}, false},
		{"call with neither", "operation.v1", "call", operationv1.CallReply{}, false},
		{"call gets describe reply", "operation.v1", "call", operationv1.DescribeReply{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hb sdk.Broker
			owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
				hb = r.Host().Broker()
				var err error
				if tc.contract == "operation.v1" {
					_, err = sdk.DeclareSlot(r, sdk.SlotSpec[operationv1.Operation]{ID: "owner.slot", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
				} else {
					_, err = sdk.DeclareSlot(r, sdk.SlotSpec[imageworkerv1.Worker]{ID: "owner.slot", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
				}
				return err
			}}
			// A raw handler, as a plugin can pass straight to the
			// Registrar, skips the typed adapter.
			c := &plugin{id: "c", register: func(r sdk.Registrar) error {
				return r.Contribute(sdk.Contribution{
					Contribution: wire.Contribution{Slot: "owner.slot", Contract: wire.ContractID(tc.contract)},
					Handler:      func(context.Context, sdk.Envelope) (any, error) { return tc.reply, nil },
				})
			}}
			home := t.TempDir()
			load(t,
				host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: home}),
				host.Entry(loader.Entry{ID: "c", Tier: slots.ThirdParty, Requires: []string{"owner"}}, c, host.Env{Home: home}),
			)
			r, err := hb.CallPlugin(ctxTimeout(t), "owner.slot", "c", nil, sdk.Envelope{Method: tc.method, Params: json.RawMessage(`{}`)})
			if err != nil {
				t.Fatal(err)
			}
			if tc.valid {
				if r.Err != nil {
					t.Fatalf("valid reply refused: %v", r.Err)
				}
				return
			}
			if !errors.Is(r.Err, broker.ErrReplyInvalid) || !errors.Is(r.Err, sdk.ErrInvalidReply) || r.Value != nil {
				t.Fatalf("reply = %+v, want ErrReplyInvalid", r)
			}
		})
	}
}

// worker is an imageworker.v1 implementation whose Render returns reply.
type worker struct{ reply imageworkerv1.RenderReply }

func (worker) Describe(context.Context, imageworkerv1.DescribeRequest) (imageworkerv1.DescribeReply, error) {
	return imageworkerv1.DescribeReply{}, errors.New("unused")
}
func (worker) Ready(context.Context, imageworkerv1.ReadyRequest) (imageworkerv1.ReadyReply, error) {
	return imageworkerv1.ReadyReply{}, errors.New("unused")
}
func (w worker) Render(context.Context, imageworkerv1.RenderRequest) (imageworkerv1.RenderReply, error) {
	return w.reply, nil
}

// A typed worker whose render sets neither png nor error passes Validate
// but not the host.
func TestRenderReplyExactlyOneThroughAdapter(t *testing.T) {
	var hb sdk.Broker
	owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
		hb = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[imageworkerv1.Worker]{ID: "owner.worker", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	c := &plugin{id: "c", register: func(r sdk.Registrar) error {
		return sdk.SlotOf[imageworkerv1.Worker]("owner.worker").Contribute(r, worker{})
	}}
	home := t.TempDir()
	load(t,
		host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: home}),
		host.Entry(loader.Entry{ID: "c", Tier: slots.ThirdParty, Requires: []string{"owner"}}, c, host.Env{Home: home}),
	)
	if err := (imageworkerv1.RenderReply{}).Validate(); err != nil {
		t.Skipf("Validate now refuses an empty RenderReply: %v", err)
	}
	r, err := hb.CallPlugin(ctxTimeout(t), "owner.worker", "c", nil, sdk.Envelope{Method: "render", Value: imageworkerv1.RenderRequest{Prompt: "a cat", Size: 512, Seed: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(r.Err, broker.ErrReplyInvalid) {
		t.Fatalf("reply = %+v, want ErrReplyInvalid", r)
	}
}

// A plain broker.Handler from a loader entry skips the host's handler
// wrapper; the owner's broker still checks the reply's type per method.
func TestRawHandlerReplyMatchesCalledMethod(t *testing.T) {
	var hb sdk.Broker
	owner := &plugin{id: "owner", register: func(r sdk.Registrar) error {
		hb = r.Host().Broker()
		_, err := sdk.DeclareSlot(r, sdk.SlotSpec[imageworkerv1.Worker]{ID: "owner.worker", Openness: sdk.Extend, MinTier: sdk.ThirdParty})
		return err
	}}
	var ready any = imageworkerv1.ReadyReply{}
	if err := imageworkerv1.Contract.ValidateReply(ready); err != nil {
		t.Fatalf("ReadyReply fails ValidateReply: %v", err)
	}
	load(t,
		host.Entry(loader.Entry{ID: "owner", Tier: slots.Internal}, owner, host.Env{Home: t.TempDir()}),
		loader.Entry{ID: "raw", Tier: slots.Internal, Requires: []string{"owner"}, Register: func(r *loader.Registrar) error {
			return r.Contribute("owner.worker", broker.Handler(func(context.Context, any) (any, error) { return ready, nil }))
		}},
	)
	ctx := ctxTimeout(t)
	describe := envelope("describe", imageworkerv1.DescribeRequest{})
	rs, err := hb.Call(ctx, "owner.worker", nil, describe)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || !errors.Is(rs[0].Err, broker.ErrReplyInvalid) || !errors.Is(rs[0].Err, sdk.ErrInvalidReply) || rs[0].Value != nil {
		t.Fatalf("Call replies = %+v, want ErrReplyInvalid", rs)
	}
	r, err := hb.CallPlugin(ctx, "owner.worker", "raw", nil, describe)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(r.Err, broker.ErrReplyInvalid) || r.Value != nil {
		t.Fatalf("CallPlugin reply = %+v, want ErrReplyInvalid", r)
	}
	r, err = hb.CallPlugin(ctx, "owner.worker", "raw", nil, envelope("ready", imageworkerv1.ReadyRequest{}))
	if err != nil || r.Err != nil {
		t.Fatalf("ready reply = %+v, %v; want accepted", r, err)
	}
}

func TestConfigDecode(t *testing.T) {
	type settings struct {
		Size int `json:"size"`
	}
	decode := func(raw string, v *settings) error {
		var h sdk.Host
		p := &plugin{id: "cfg", register: func(r sdk.Registrar) error { h = r.Host(); return nil }}
		env := host.Env{Home: t.TempDir()}
		if raw != "" {
			env.Settings = json.RawMessage(raw)
		}
		load(t, host.Entry(loader.Entry{ID: "cfg", Tier: slots.Private}, p, env))
		return h.Config().Decode(v)
	}
	v := settings{Size: 7}
	if err := decode("", &v); err != nil || v.Size != 7 {
		t.Fatalf("no settings: %+v, %v; want unchanged", v, err)
	}
	if err := decode(`{"size":512}`, &v); err != nil || v.Size != 512 {
		t.Fatalf("settings: %+v, %v", v, err)
	}
	if err := decode(`{"size":1,"other":2}`, &v); err == nil {
		t.Fatal("unknown field accepted")
	}
	if err := decode(`{"size":1} {}`, &v); err == nil {
		t.Fatal("trailing data accepted")
	}
}

// voter is a voter.v1 implementation.
type voter struct{}

func (voter) Describe(context.Context, voterv1.DescribeRequest) (voterv1.DescribeReply, error) {
	return voterv1.DescribeReply{Name: "Test voter", Questions: []voterv1.Question{voterv1.QuestionConfirmRule, voterv1.QuestionScoreWorkTypes}}, nil
}

func (voter) ConfirmRule(context.Context, voterv1.ConfirmRuleRequest) (voterv1.ConfirmRuleReply, error) {
	return voterv1.ConfirmRuleReply{Decision: voterv1.DecisionProvider, Confidence: 0.75}, nil
}

func (voter) ScoreWorkTypes(_ context.Context, req voterv1.ScoreWorkTypesRequest) (voterv1.ScoreWorkTypesReply, error) {
	matches := []voterv1.Match{}
	for _, w := range req.WorkTypes {
		matches = append(matches, voterv1.Match{WorkType: w.ID, Probability: 0.5})
	}
	return voterv1.ScoreWorkTypesReply{Matches: matches}, nil
}

// The kernel host accepts a voter.v1 contribution to kernel.decision.voter
// and refuses one to kernel.generate.
func TestVoterContributionAccepted(t *testing.T) {
	entry := loader.Entry{ID: "votes", Tier: slots.ThirdParty, Grants: []slots.Grant{broker.PromptRead}}
	p := &plugin{id: "votes", register: func(r sdk.Registrar) error { return voterv1.Slot.Contribute(r, voter{}) }}
	l := load(t, kernelEntry(), host.Entry(entry, p, host.Env{Home: t.TempDir()}))

	cs := l.Registry.Contributions(kernelslots.DecisionVoter)
	if len(cs) != 1 || cs[0].Plugin != "votes" {
		t.Fatalf("kernel.decision.voter contributions = %+v", cs)
	}
	kernel, _ := l.Client(slots.Kernel)
	ctx := ctxTimeout(t)
	for _, tc := range []struct {
		method string
		req    any
		check  func(any) bool
	}{
		{"describe", voterv1.DescribeRequest{}, func(v any) bool {
			r, ok := v.(voterv1.DescribeReply)
			return ok && len(r.Questions) == 2
		}},
		{"confirm_rule", voterv1.ConfirmRuleRequest{Rule: voterv1.Rule{Name: "r", Keywords: []string{}, Target: "local"}, LatestHuman: "hi"}, func(v any) bool {
			r, ok := v.(voterv1.ConfirmRuleReply)
			return ok && r.Decision == voterv1.DecisionProvider && r.Confidence == 0.75
		}},
		{"score_work_types", voterv1.ScoreWorkTypesRequest{WorkTypes: []voterv1.WorkType{{ID: "docs", Name: "Docs", Description: "Docs."}}, Prompt: "hi"}, func(v any) bool {
			r, ok := v.(voterv1.ScoreWorkTypesReply)
			return ok && len(r.Matches) == 1 && r.Matches[0].WorkType == "docs"
		}},
	} {
		r, err := kernel.CallPlugin(ctx, kernelslots.DecisionVoter, "votes", []broker.Label{broker.Prompt}, envelope(tc.method, tc.req))
		if err == nil {
			err = r.Err
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.method, err)
		}
		if !tc.check(r.Value) {
			t.Errorf("%s reply = %#v", tc.method, r.Value)
		}
	}

	wrong := &plugin{id: "votes", register: func(r sdk.Registrar) error {
		return sdk.SlotOf[voterv1.Voter](kernelslots.Generate).Contribute(r, voter{})
	}}
	if _, err := loader.Load([]loader.Entry{kernelEntry(), host.Entry(entry, wrong, host.Env{Home: t.TempDir()})}, config.Plugins{}); err == nil {
		t.Fatal("voter.v1 contribution to kernel.generate loaded")
	}
}

// No voter.v1 request, at any depth, has a field that could carry a
// workspace path.
func TestVoterContractHasNoPathField(t *testing.T) {
	requests := []any{voterv1.DescribeRequest{}, voterv1.ConfirmRuleRequest{}, voterv1.ScoreWorkTypesRequest{}}
	if methods := voterv1.Contract.Methods(); len(methods) != len(requests) {
		t.Fatalf("voter.v1 methods = %v; add each request type to this test", methods)
	}
	forbidden := []string{"cwd", "workspace", "path"}
	fields := 0
	seen := map[reflect.Type]bool{}
	var walk func(t reflect.Type, at string)
	walk = func(rt reflect.Type, at string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array || rt.Kind() == reflect.Map {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for i := range rt.NumField() {
			f := rt.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" {
				name = f.Name
			}
			fields++
			if slices.Contains(forbidden, strings.ToLower(name)) {
				t.Errorf("%s.%s has JSON name %q", at, f.Name, name)
			}
			walk(f.Type, at+"."+f.Name)
		}
	}
	for _, r := range requests {
		rt := reflect.TypeOf(r)
		walk(rt, rt.Name())
	}
	if fields == 0 {
		t.Fatal("no request fields checked")
	}
}
