package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// pair connects two peers with in-memory pipes.
func pair(t *testing.T) (a, b *Peer) {
	t.Helper()
	ar, bw := io.Pipe()
	br, aw := io.Pipe()
	a, b = NewPeer(ar, aw), NewPeer(br, bw)
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

// raw is the far end of a peer, driven one line at a time.
type raw struct {
	t *testing.T
	r *bufio.Reader
	w io.WriteCloser
}

func newRaw(t *testing.T) (*Peer, *raw) {
	t.Helper()
	pr, rw := io.Pipe()
	rr, pw := io.Pipe()
	p := NewPeer(pr, pw)
	t.Cleanup(func() { p.Close(); rw.Close(); rr.Close() })
	return p, &raw{t: t, r: bufio.NewReader(rr), w: rw}
}

func (r *raw) send(line string) {
	r.t.Helper()
	if _, err := io.WriteString(r.w, line+"\n"); err != nil {
		r.t.Fatalf("raw send: %v", err)
	}
}

func (r *raw) recv() map[string]json.RawMessage {
	r.t.Helper()
	line, err := r.r.ReadBytes('\n')
	if err != nil {
		r.t.Fatalf("raw recv: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(line, &m); err != nil {
		r.t.Fatalf("raw recv %s: %v", line, err)
	}
	return m
}

// recvErr reads one response and returns its id and the common Error code.
func (r *raw) recvErr() (string, wire.ErrorCode) {
	r.t.Helper()
	m := r.recv()
	var e struct {
		Data wire.Error `json:"data"`
	}
	if err := json.Unmarshal(m["error"], &e); err != nil {
		r.t.Fatalf("not an error response: %v", err)
	}
	return string(m["id"]), e.Data.Code
}

// echoCheck proves the peer still serves: a fresh request gets its answer next.
func (r *raw) echoCheck(id int) {
	r.t.Helper()
	r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"echo","params":{"v":%d}}`, id, id))
	m := r.recv()
	if string(m["id"]) != fmt.Sprint(id) || string(m["result"]) != fmt.Sprintf(`{"v":%d}`, id) {
		r.t.Fatalf("echo %d: got id=%s result=%s error=%s", id, m["id"], m["result"], m["error"])
	}
}

func echo(_ context.Context, params json.RawMessage) (any, error) { return params, nil }

func codeOf(t *testing.T, err error) wire.ErrorCode {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v is not *rpc.Error", err)
	}
	return e.Code
}

// callAsync starts a call and returns its result channel.
func callAsync(p *Peer, ctx context.Context, method string, params any) <-chan error {
	ch := make(chan error, 1)
	go func() {
		var out json.RawMessage
		ch <- p.Call(ctx, method, params, &out)
	}()
	return ch
}

func TestPeerCall(t *testing.T) {
	a, b := pair(t)
	b.Handle("echo", echo)
	var out struct{ V string }
	if err := a.Call(context.Background(), "echo", map[string]string{"v": "hi"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.V != "hi" {
		t.Fatalf("got %q", out.V)
	}
	if err := a.Call(context.Background(), "nope", nil, nil); codeOf(t, err) != wire.ErrorCodeUnknownMethod {
		t.Fatalf("unknown method: %v", err)
	}
}

func TestPeerBidirectional(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	// a calls b.outer; b.outer calls a.inner while a's call is pending,
	// and a.inner calls b.leaf while b's call is pending.
	b.Handle("leaf", func(context.Context, json.RawMessage) (any, error) { return "leaf", nil })
	a.Handle("inner", func(ctx context.Context, _ json.RawMessage) (any, error) {
		var s string
		if err := a.Call(ctx, "leaf", nil, &s); err != nil {
			return nil, err
		}
		return "inner+" + s, nil
	})
	b.Handle("outer", func(ctx context.Context, _ json.RawMessage) (any, error) {
		var s string
		if err := b.Call(ctx, "inner", nil, &s); err != nil {
			return nil, err
		}
		return "outer+" + s, nil
	})
	var got string
	if err := a.Call(ctx, "outer", nil, &got); err != nil {
		t.Fatal(err)
	}
	if got != "outer+inner+leaf" {
		t.Fatalf("got %q", got)
	}
	// As many concurrent calls as the far side runs at once, both ways.
	a.Handle("echo", echo)
	b.Handle("echo", echo)
	errs := make(chan error, 2*maxInflight)
	for i := 0; i < maxInflight; i++ {
		for _, p := range []*Peer{a, b} {
			go func(p *Peer, i int) {
				var out struct{ N int }
				err := p.Call(ctx, "echo", map[string]int{"N": i}, &out)
				if err == nil && out.N != i {
					err = fmt.Errorf("echo %d got %d", i, out.N)
				}
				errs <- err
			}(p, i)
		}
	}
	for i := 0; i < 2*maxInflight; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestPeerRefusesNotificationAndBatch(t *testing.T) {
	p, r := newRaw(t)
	called := make(chan string, 4)
	p.Handle("echo", echo)
	p.Handle("m", func(context.Context, json.RawMessage) (any, error) { called <- "m"; return nil, nil })

	// A notification gets no reply and never reaches the handler.
	r.send(`{"jsonrpc":"2.0","method":"m","params":{}}`)
	r.echoCheck(1)

	// A batch gets one invalid_request error with a null id.
	r.send(`[{"jsonrpc":"2.0","id":7,"method":"m","params":{}}]`)
	if id, code := r.recvErr(); id != "null" || code != wire.ErrorCodeInvalidRequest {
		t.Fatalf("batch: id=%s code=%s", id, code)
	}
	r.echoCheck(2)
	select {
	case <-called:
		t.Fatal("a refused frame reached the handler")
	default:
	}
}

func TestPeerMalformedRequests(t *testing.T) {
	p, r := newRaw(t)
	called := make(chan struct{}, 16)
	p.Handle("echo", echo)
	p.Handle("m", func(context.Context, json.RawMessage) (any, error) { called <- struct{}{}; return nil, nil })
	cases := []struct {
		name, line string
		replyID    string // "" means no reply
	}{
		{"unknown member", `{"jsonrpc":"2.0","id":5,"method":"m","x":1}`, "5"},
		{"wrong version", `{"jsonrpc":"1.0","id":"s","method":"m"}`, `"s"`},
		{"params array", `{"jsonrpc":"2.0","id":6,"method":"m","params":[]}`, "6"},
		{"capitalised", `{"jsonrpc":"2.0","id":8,"Method":"m"}`, "8"},
		{"duplicate id key", `{"jsonrpc":"2.0","id":9,"id":10,"method":"m"}`, ""},
		{"bad id", `{"jsonrpc":"2.0","id":1.5,"method":"m"}`, ""},
		{"garbage", `}{`, ""},
		{"blank", ``, ""},
		{"invalid utf8", "{\"jsonrpc\":\"2.0\",\"id\":11,\"method\":\"m\",\"params\":{\"s\":\"\xff\"}}", ""},
		{"oversized", `{"jsonrpc":"2.0","id":12,"method":"m","params":{"s":"` + strings.Repeat("a", maxFrame) + `"}}`, ""},
		{"stray response", `{"jsonrpc":"2.0","id":99,"result":1}`, ""},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.send(c.line)
			if c.replyID != "" {
				id, code := r.recvErr()
				if id != c.replyID || code != wire.ErrorCodeInvalidRequest {
					t.Fatalf("reply id=%s code=%s, want id=%s invalid_request", id, code, c.replyID)
				}
			}
			r.echoCheck(1000 + i)
		})
	}
	select {
	case <-called:
		t.Fatal("a malformed request reached the handler")
	default:
	}
}

func TestPeerDuplicateInflightID(t *testing.T) {
	p, r := newRaw(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 2)
	p.Handle("echo", echo)
	p.Handle("slow", func(context.Context, json.RawMessage) (any, error) {
		entered <- struct{}{}
		<-release
		return "done", nil
	})
	r.send(`{"jsonrpc":"2.0","id":3,"method":"slow"}`)
	<-entered
	r.send(`{"jsonrpc":"2.0","id":3,"method":"slow"}`)
	r.echoCheck(4) // the duplicate got no reply and did not run
	close(release)
	m := r.recv()
	if string(m["id"]) != "3" || string(m["result"]) != `"done"` {
		t.Fatalf("got %v", m)
	}
	if len(entered) != 0 {
		t.Fatal("the duplicate request ran")
	}
}

func TestPeerMalformedResponses(t *testing.T) {
	cases := []struct {
		name string
		resp string // %s is the pending call's id
	}{
		{"unknown member", `{"jsonrpc":"2.0","id":%s,"result":1,"x":1}`},
		{"wrong version", `{"jsonrpc":"2.1","id":%s,"result":1}`},
		{"result and error", `{"jsonrpc":"2.0","id":%s,"result":1,"error":{"code":-32603,"message":"m","data":{"code":"internal"}}}`},
		{"error without data", `{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"m"}}`},
		{"error code mismatch", `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"m","data":{"code":"internal"}}}`},
		{"error code float", `{"jsonrpc":"2.0","id":%s,"error":{"code":-32603.0,"message":"m","data":{"code":"internal"}}}`},
		{"error data duplicate", `{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"m","data":{"code":"internal","code":"caller"}}}`},
		{"error data unknown", `{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"m","data":{"code":"internal","extra":1}}}`},
		{"result wrong type", `{"jsonrpc":"2.0","id":%s,"result":"not a number"}`},
		{"oversized", `{"jsonrpc":"2.0","id":%s,"result":"` + strings.Repeat("a", maxFrame) + `"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, r := newRaw(t)
			p.Handle("echo", echo)
			done := make(chan error, 1)
			go func() {
				var n int
				done <- p.Call(context.Background(), "m", nil, &n)
			}()
			req := r.recv()
			r.send(fmt.Sprintf(c.resp, req["id"]))
			if code := codeOf(t, <-done); code != wire.ErrorCodeInvalidReply {
				t.Fatalf("code %s, want invalid_reply", code)
			}
			r.echoCheck(1) // the peer keeps serving
		})
	}
	t.Run("unmatched id is ignored", func(t *testing.T) {
		p, r := newRaw(t)
		done := callAsync(p, context.Background(), "m", nil)
		req := r.recv()
		r.send(`{"jsonrpc":"2.0","id":"` + string(req["id"]) + `","result":1}`) // string, not the integer
		r.send(`{"jsonrpc":"2.0","id":123456,"result":1}`)
		r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":2}`, req["id"]))
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestPeerOversizedFailsAllPending(t *testing.T) {
	p, r := newRaw(t)
	p.Handle("echo", echo)
	ctx := context.Background()
	d1 := callAsync(p, ctx, "m", nil)
	r.recv()
	d2 := callAsync(p, ctx, "m", nil)
	r.recv()
	r.send(strings.Repeat("x", maxFrame+1))
	for _, d := range []<-chan error{d1, d2} {
		if code := codeOf(t, <-d); code != wire.ErrorCodeInvalidReply {
			t.Fatalf("code %s, want invalid_reply", code)
		}
	}
	r.echoCheck(1)
}

func TestPeerCallRefusesOversizedRequest(t *testing.T) {
	p, r := newRaw(t)
	p.Handle("echo", echo)
	err := p.Call(context.Background(), "m", map[string]string{"s": strings.Repeat("a", maxFrame)}, nil)
	if code := codeOf(t, err); code != wire.ErrorCodeInvalidRequest {
		t.Fatalf("code %s, want invalid_request", code)
	}
	// Nothing was written: the next line the far end sees is the echo reply.
	r.echoCheck(1)
}

func TestPeerCallParamsMustBeObject(t *testing.T) {
	p, _ := newRaw(t)
	for _, params := range []any{[]int{1}, "s", 3, json.RawMessage(`null`), func() {}} {
		if code := codeOf(t, p.Call(context.Background(), "m", params, nil)); code != wire.ErrorCodeInvalidRequest {
			t.Fatalf("params %T: code %s", params, code)
		}
	}
}

func TestPeerOversizedReply(t *testing.T) {
	a, b := pair(t)
	b.Handle("big", func(context.Context, json.RawMessage) (any, error) { return strings.Repeat("a", maxFrame), nil })
	if code := codeOf(t, a.Call(context.Background(), "big", nil, nil)); code != wire.ErrorCodeInvalidReply {
		t.Fatalf("code %s, want invalid_reply", code)
	}
}

func TestErrorMapping(t *testing.T) {
	codes := []wire.ErrorCode{
		wire.ErrorCodeInvalidRequest, wire.ErrorCodeInvalidReply, wire.ErrorCodeLabelDenied,
		wire.ErrorCodeCaller, wire.ErrorCodeDepth, wire.ErrorCodeDeadline, wire.ErrorCodeUnknownSlot,
		wire.ErrorCodeUnknownMethod, wire.ErrorCodeUnavailable, wire.ErrorCodeInternal,
	}
	seen := map[int]wire.ErrorCode{}
	for _, c := range codes {
		n, ok := codeNumber(c)
		if !ok {
			t.Fatalf("%s has no JSON-RPC code", c)
		}
		if prev, dup := seen[n]; dup {
			t.Fatalf("%s and %s share %d", c, prev, n)
		}
		seen[n] = c
		if back, ok := codeFromNumber(n); !ok || back != c {
			t.Fatalf("%d maps back to %s", n, back)
		}
	}
	a, b := pair(t)
	for _, c := range codes {
		c := c
		b.Handle("fail."+string(c), func(context.Context, json.RawMessage) (any, error) {
			return nil, &Error{Code: c, Message: "because " + string(c)}
		})
		err := a.Call(context.Background(), "fail."+string(c), nil, nil)
		var e *Error
		if !errors.As(err, &e) || e.Code != c || e.Message != "because "+string(c) {
			t.Fatalf("%s: got %#v", c, err)
		}
	}
	// A plain Go error becomes internal and its text is not sent.
	b.Handle("plain", func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("secret prompt") })
	err := a.Call(context.Background(), "plain", nil, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != wire.ErrorCodeInternal || strings.Contains(e.Message, "secret") {
		t.Fatalf("plain error: %#v", err)
	}
	// An unknown code or an overlong message from a handler is not sent as is.
	b.Handle("bogus", func(context.Context, json.RawMessage) (any, error) { return nil, &Error{Code: "bogus"} })
	if code := codeOf(t, a.Call(context.Background(), "bogus", nil, nil)); code != wire.ErrorCodeInternal {
		t.Fatalf("bogus code: %s", code)
	}
	b.Handle("long", func(context.Context, json.RawMessage) (any, error) {
		return nil, &Error{Code: wire.ErrorCodeCaller, Message: strings.Repeat("é", 2000)}
	})
	err = a.Call(context.Background(), "long", nil, nil)
	if !errors.As(err, &e) || e.Code != wire.ErrorCodeCaller || len([]rune(e.Message)) > 1024 {
		t.Fatalf("long message: code=%s runes=%d", e.Code, len([]rune(e.Message)))
	}
	// A panicking handler answers internal.
	b.Handle("panic", func(context.Context, json.RawMessage) (any, error) { panic("boom") })
	if code := codeOf(t, a.Call(context.Background(), "panic", nil, nil)); code != wire.ErrorCodeInternal {
		t.Fatalf("panic: %s", code)
	}
}

func TestPeerCloseFailsPending(t *testing.T) {
	p, r := newRaw(t)
	d1 := callAsync(p, context.Background(), "m", nil)
	r.recv()
	d2 := callAsync(p, context.Background(), "m", nil)
	r.recv()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []<-chan error{d1, d2} {
		if code := codeOf(t, <-d); code != wire.ErrorCodeUnavailable {
			t.Fatalf("code %s, want unavailable", code)
		}
	}
	if code := codeOf(t, p.Call(context.Background(), "m", nil, nil)); code != wire.ErrorCodeUnavailable {
		t.Fatalf("after close: %s", code)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestPeerEOFFailsPending(t *testing.T) {
	p, r := newRaw(t)
	d := callAsync(p, context.Background(), "m", nil)
	r.recv()
	r.w.Close()
	if code := codeOf(t, <-d); code != wire.ErrorCodeUnavailable {
		t.Fatalf("code %s, want unavailable", code)
	}
}

func TestPeerCallContext(t *testing.T) {
	p, r := newRaw(t)
	p.Handle("echo", echo)
	expire := &expiringCtx{Context: context.Background(), done: make(chan struct{})}
	d := callAsync(p, expire, "m", nil)
	req := r.recv()
	close(expire.done)
	if code := codeOf(t, <-d); code != wire.ErrorCodeDeadline {
		t.Fatalf("code %s, want deadline", code)
	}
	// A late answer is ignored and the peer keeps serving.
	r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":1}`, req["id"]))
	r.echoCheck(1)

	ctx, cancel := context.WithCancel(context.Background())
	d = callAsync(p, ctx, "m", nil)
	r.recv()
	cancel()
	if code := codeOf(t, <-d); code != wire.ErrorCodeUnavailable {
		t.Fatalf("cancelled: code %s, want unavailable", code)
	}
}

// expiringCtx reaches its deadline when the test closes done, so the test
// does not depend on timing.
type expiringCtx struct {
	context.Context
	done chan struct{}
}

func (c *expiringCtx) Done() <-chan struct{} { return c.done }

func (c *expiringCtx) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestPeerInflightLimit(t *testing.T) {
	p, r := newRaw(t)
	release := make(chan struct{})
	entered := make(chan struct{}, maxInflight)
	p.Handle("echo", echo)
	p.Handle("slow", func(context.Context, json.RawMessage) (any, error) {
		entered <- struct{}{}
		<-release
		return nil, nil
	})
	for i := 0; i < maxInflight; i++ {
		r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"slow"}`, i))
		<-entered
	}
	r.send(`{"jsonrpc":"2.0","id":"over","method":"slow"}`)
	if id, code := r.recvErr(); id != `"over"` || code != wire.ErrorCodeUnavailable {
		t.Fatalf("over the limit: id=%s code=%s", id, code)
	}
	close(release)
	for i := 0; i < maxInflight; i++ {
		r.recv()
	}
	r.echoCheck(1)
}

func pendingCount(p *Peer) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pending)
}

// signalWriter reports each Write as it starts.
type signalWriter struct {
	io.WriteCloser
	entered chan string
}

func (w signalWriter) Write(b []byte) (int, error) {
	w.entered <- string(b)
	return w.WriteCloser.Write(b)
}

// TestPeerCallDeadlineWhileWriteBlocked: when the far end stops reading, a
// call still ends at its deadline, and a call that never got to write sends
// nothing later.
func TestPeerCallDeadlineWhileWriteBlocked(t *testing.T) {
	pr, rw := io.Pipe()
	rr, pw := io.Pipe()
	entered := make(chan string, 16)
	p := NewPeer(pr, signalWriter{pw, entered})
	t.Cleanup(func() { p.Close(); rw.Close(); rr.Close() })
	r := &raw{t: t, r: bufio.NewReader(rr), w: rw}
	p.Handle("echo", echo)

	// The first call's frame is stuck in Write: nobody reads.
	d1 := callAsync(p, context.Background(), "first", nil)
	if f := <-entered; !strings.Contains(f, `"first"`) {
		t.Fatalf("first write was %s", f)
	}
	ctx := &expiringCtx{Context: context.Background(), done: make(chan struct{})}
	d2 := callAsync(p, ctx, "second", nil)
	for pendingCount(p) < 2 { // the second call is past its ctx check
		runtime.Gosched()
	}
	close(ctx.done)
	if code := codeOf(t, <-d2); code != wire.ErrorCodeDeadline {
		t.Fatalf("second: code %s, want deadline", code)
	}
	if m := r.recv(); string(m["method"]) != `"first"` {
		t.Fatalf("got %v, want the first call", m)
	}
	r.echoCheck(1) // the second call's frame was never written
	p.Close()
	if code := codeOf(t, <-d1); code != wire.ErrorCodeUnavailable {
		t.Fatalf("first: code %s, want unavailable", code)
	}
}
