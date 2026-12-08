package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func liveTarget(_ context.Context, _ string, name string) (Target, error) {
	bin, kind, model := name, name, ""
	if name == "gemini-neon" {
		kind = "antigravity"
		bin = os.Getenv("HARNESS_ROUTER_LIVE_AGY")
		if bin == "" {
			bin = "agy"
		}
		model = os.Getenv("HARNESS_ROUTER_LIVE_NEON_MODEL")
		if model == "" {
			model = "gemini-4-neon-medium"
		}
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return Target{}, ErrUnavailable
	}
	p, err = filepath.Abs(p)
	return Target{Kind: kind, Executable: p, Model: model}, err
}

// Opt-in because the selected native accounts receive one synthetic prompt per
// target. No workspace or repository contents are sent in the verification input.
func TestLiveNativeFanout(t *testing.T) {
	names := os.Getenv("HARNESS_ROUTER_LIVE_SESSION_TARGETS")
	if names == "" {
		t.Skip("set HARNESS_ROUTER_LIVE_SESSION_TARGETS to use signed-in native harnesses")
	}
	targets := strings.Split(names, ",")
	cwd := realDir(t)
	m := openTest(t, realDir(t), Options{Authorize: func(context.Context, string, string, string) error { return nil }, Resolve: liveTarget})
	prompt := "For this native streaming test, respond with exactly ROUTER_STREAM_OK. Do not invoke tools."
	g := do(t, m, cwd, Request{Op: "fanout", Targets: targets, Prompt: prompt, Key: "live-probe"}).Group
	var cursor uint64
	deltas := map[string]int{}
	deadline := time.Now().Add(165 * time.Second)
	for time.Now().Before(deadline) {
		page := do(t, m, cwd, Request{Op: "events", ID: g.ID, After: cursor, WaitMS: 1000})
		if page.Gap {
			t.Fatal("unexpected gap in live stream")
		}
		for _, e := range page.Events {
			if e.Seq <= cursor {
				t.Fatal("duplicate replay")
			}
			cursor = e.Seq
			if e.Type == "delta" {
				deltas[e.Target]++
			}
		}
		if page.Done {
			break
		}
	}
	g = do(t, m, cwd, Request{Op: "results", ID: g.ID}).Group
	for _, turn := range g.Children {
		if turn.Status != "completed" || !strings.Contains(turn.Final, "ROUTER_STREAM_OK") || deltas[turn.Target] == 0 {
			t.Errorf("target %s, status %s, observed deltas %d, returned marker %t, error %s", turn.Target, turn.Status, deltas[turn.Target], strings.Contains(turn.Final, "ROUTER_STREAM_OK"), turn.Error)
		} else {
			t.Logf("%s returned the marker via %d streamed deltas on %s in %d ms", turn.Target, deltas[turn.Target], turn.Model, turn.ElapsedMS)
		}
	}
}

func TestLiveNativeCancellationApprovalAndDedup(t *testing.T) {
	if os.Getenv("HARNESS_ROUTER_LIVE_SESSION_CONTROLS") != "1" {
		t.Skip("set HARNESS_ROUTER_LIVE_SESSION_CONTROLS=1 to verify real native cancellation and tool approval")
	}
	cwd, other := realDir(t), realDir(t)
	file := filepath.Join(cwd, "marker.txt")
	// A usable answer requires the approved native Read to actually finish.
	marker := identifier("synthetic")
	if err := os.WriteFile(file, []byte(marker+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var probes atomic.Int32
	m := openTest(t, realDir(t), Options{
		Authorize: func(_ context.Context, actual, target, prompt string) error {
			if actual != cwd || strings.Contains(prompt, "@private") {
				return ErrDenied
			}
			return nil
		},
		Resolve: func(ctx context.Context, cwd, target string) (Target, error) {
			probes.Add(1)
			return liveTarget(ctx, cwd, target)
		},
	})
	deny := Request{Op: "fanout", Targets: []string{"codex", "claude"}, Prompt: "@private synthetic gate", Key: "private"}
	if _, err := m.Do(context.Background(), cwd, deny); !errors.Is(err, ErrDenied) || probes.Load() != 0 {
		t.Fatal("private native probe reached resolution", err, probes.Load())
	}
	req := Request{Op: "fanout", Targets: []string{"codex", "claude", "missing-native-fixture-executable"}, Prompt: "Use the Read tool on " + file + " in this synthetic test workspace. Reply with the exact file contents. Read only this file.", Key: "live-controls"}
	group := do(t, m, cwd, req).Group
	if _, err := m.Do(context.Background(), other, Request{Op: "events", ID: group.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign observer read a native group", err)
	}
	duplicate := do(t, m, cwd, req).Group
	if duplicate.ID != group.ID || len(duplicate.Children) != 3 {
		t.Fatal("duplicate changed group identity")
	}
	for i, c := range group.Children {
		if duplicate.Children[i].ID != c.ID || duplicate.Children[i].SessionID != c.SessionID {
			t.Fatal("duplicate changed child identity")
		}
	}
	codex, claude := group.Children[0].SessionID, group.Children[1].SessionID
	lease := do(t, m, cwd, Request{Op: "claim", ID: claude}).Controller
	var cursor uint64
	var canceled, approved bool
	for until := time.Now().Add(80 * time.Second); time.Now().Before(until); {
		p := do(t, m, cwd, Request{Op: "events", ID: group.ID, After: cursor, WaitMS: 750})
		for _, e := range p.Events {
			cursor = e.Seq
			if e.Target == "codex" && e.Type == "running" && !canceled {
				do(t, m, cwd, Request{Op: "interrupt", ID: codex})
				canceled = true
			}
			if e.Target == "claude" && e.Type == "approval" {
				permitted := e.Text == "Read "+file
				if _, err := m.Do(context.Background(), cwd, Request{Op: "approve", ID: claude, Controller: "foreign-fixture", Approval: e.Approval, Allow: permitted}); !errors.Is(err, ErrControl) {
					t.Fatal("unauthorized controller answered native approval", err)
				}
				do(t, m, cwd, Request{Op: "approve", ID: claude, Controller: lease, Approval: e.Approval, Allow: permitted})
				approved = approved || permitted
			}
		}
		if p.Done {
			break
		}
	}
	g := do(t, m, cwd, Request{Op: "results", ID: group.ID}).Group
	if g.Status != "partial" || !canceled || g.Children[0].Status != "canceled" || g.Children[1].Status != "completed" || !strings.Contains(g.Children[1].Final, marker) || !approved || g.Children[2].Status != "failed" || probes.Load() != 3 {
		t.Fatalf("statuses %s/%s/%s, cancel %v, approval %v, read marker %v, executable lookups %d", g.Children[0].Status, g.Children[1].Status, g.Children[2].Status, canceled, approved, strings.Contains(g.Children[1].Final, marker), probes.Load())
	}
	t.Log("A live Codex turn canceled independently, Claude completed after controller-authorized native Read, and the missing executable failed independently. The duplicate reused all three session/turn IDs. Private admission made zero executable probes, and a sibling workspace could not subscribe.")
}

func TestInstalledAntigravityHandshake(t *testing.T) {
	path := os.Getenv("HARNESS_ROUTER_LIVE_AGY")
	if path == "" {
		t.Skip("set HARNESS_ROUTER_LIVE_AGY to probe the installed ACP endpoint")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	cwd := realDir(t)
	spec := Spec{Target: Target{Kind: "antigravity", Executable: path}, Workspace: cwd, Directory: cwd, Mode: "read-only", SessionID: "probe"}
	p, err := launch(spec, "acp", "--sandbox", "--disable-telemetry")
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r := rpc{p: p, jsonrpc: true}
	out, err := r.call(ctx, "initialize", object{"protocolVersion": 1, "clientCapabilities": object{}, "clientInfo": object{"name": "harness-router", "version": "1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out["protocolVersion"]) != "1" {
		t.Fatal("unsupported ACP version")
	}
	t.Logf("Antigravity ACP v1 initialized with native session load capability %v", at(out, "agentCapabilities", "loadSession"))
}

func TestLiveCodexReconnectAndResume(t *testing.T) {
	if os.Getenv("HARNESS_ROUTER_LIVE_CODEX_RESUME") != "1" {
		t.Skip("set HARNESS_ROUTER_LIVE_CODEX_RESUME=1 to exercise authenticated native resume")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	cwd, home := realDir(t), realDir(t)
	opts := Options{RetainReplay: time.Hour, Authorize: func(context.Context, string, string, string) error { return nil }, Resolve: func(context.Context, string, string) (Target, error) {
		return Target{Kind: "codex", Executable: exe}, nil
	}}
	m := openTest(t, home, opts)
	s := do(t, m, cwd, Request{Op: "start", Target: "codex"}).Session
	first := do(t, m, cwd, Request{Op: "send", ID: s.ID, Prompt: "Remember the token NATIVE_RIVER_KESTREL for the next turn. Reply with exactly NATIVE_RIVER_KESTREL. Do not use tools.", Key: "first"}).Turn
	var cursor uint64
	var sawPartial bool
	for until := time.Now().Add(90 * time.Second); time.Now().Before(until); {
		page := do(t, m, cwd, Request{Op: "events", ID: first.ID, After: cursor, Limit: 1, WaitMS: 500})
		for _, e := range page.Events {
			if e.Seq <= cursor {
				t.Fatal("duplicate event")
			}
			cursor = e.Seq
			if e.Type == "delta" {
				sawPartial = true
			}
		}
		if sawPartial {
			break
		}
		if page.Done && len(page.Events) == 0 {
			break
		}
	}
	if !sawPartial {
		t.Fatal("Codex produced no partial native output")
	}
	// Closing an observer's request leaves the native turn running. A second
	// observer resumes from the last acknowledged sequence even after completion.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = m.Do(ctx, cwd, Request{Op: "events", ID: first.ID, After: cursor, WaitMS: 100})
	var final bool
	for until := time.Now().Add(90 * time.Second); time.Now().Before(until); {
		page := do(t, m, cwd, Request{Op: "events", ID: first.ID, After: cursor, WaitMS: 500})
		if page.Gap {
			t.Fatal("unexpected replay gap")
		}
		for _, e := range page.Events {
			if e.Seq <= cursor {
				t.Fatal("duplicate reconnect event")
			}
			cursor = e.Seq
			final = final || e.Type == "final"
		}
		if page.Done {
			break
		}
	}
	if !final {
		t.Fatal("native stream did not finish after observer detached")
	}
	identity := do(t, m, cwd, Request{Op: "get", ID: s.ID}).Session.NativeID
	m.Close()
	m = openTest(t, home, opts)
	if snap := do(t, m, cwd, Request{Op: "get", ID: first.ID}).Turn; !strings.Contains(snap.Final, "NATIVE_RIVER_KESTREL") {
		t.Fatal("encrypted transcript was not recovered")
	}
	second := do(t, m, cwd, Request{Op: "send", ID: s.ID, Prompt: "What exact token did I ask you to remember in the previous turn? Return only that token. Do not use tools.", Key: "follow-up"}).Turn
	for until := time.Now().Add(100 * time.Second); time.Now().Before(until); {
		page := do(t, m, cwd, Request{Op: "events", ID: second.ID, After: cursor, WaitMS: 500})
		cursor = page.Next
		if page.Done {
			break
		}
	}
	res := do(t, m, cwd, Request{Op: "get", ID: second.ID}).Turn
	if res.Status != "completed" || !strings.Contains(res.Final, "NATIVE_RIVER_KESTREL") {
		t.Fatalf("Codex native resume failed (status %s, marker present %t, error %s)", res.Status, strings.Contains(res.Final, "NATIVE_RIVER_KESTREL"), res.Error)
	}
	if now := do(t, m, cwd, Request{Op: "get", ID: s.ID}).Session.NativeID; now != identity {
		t.Fatal("native thread identity changed")
	}
	t.Log("Second observer replayed exactly after its cursor; the reopened native thread recalled a token absent from its follow-up prompt")
}
