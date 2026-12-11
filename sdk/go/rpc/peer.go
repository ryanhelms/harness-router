// Package rpc is the JSON-RPC 2.0 peer of the plugin protocol
// (sdk/schema/v0.1/openrpc.json). The router's process host and a plugin's
// serve runtime both use it.
//
// Framing is one message per line (NDJSON), UTF-8, at most 1 MiB per frame.
// Both sides send requests and match responses by id. Notifications and
// batches are refused. A failed call is a JSON-RPC error whose data is the
// common Error; each ErrorCode has its own JSON-RPC code. The peer never logs
// or returns a frame body: it may hold a prompt.
package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// maxInflight is the most requests from the other side that run at once.
// More are answered unavailable.
const maxInflight = 16

var errClosed = errors.New("rpc: peer closed")

// maxMessage is the longest Error message, in runes (common#/$defs/Error).
const maxMessage = 1024

// Error is a failed call. Call returns it for every failure, local or remote.
// A handler returns it to choose the code its caller sees.
type Error struct {
	Code wire.ErrorCode
	// Message is for logs. It must not repeat the prompt or other labelled
	// data.
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return "rpc: " + string(e.Code)
	}
	return "rpc: " + string(e.Code) + ": " + e.Message
}

func failure(code wire.ErrorCode, msg string) *Error { return &Error{Code: code, Message: msg} }

// codes maps each ErrorCode to its JSON-RPC error code, one to one.
var codes = map[wire.ErrorCode]int{
	wire.ErrorCodeUnknownMethod:  -32601,
	wire.ErrorCodeInvalidRequest: -32602,
	wire.ErrorCodeInternal:       -32603,
	wire.ErrorCodeInvalidReply:   -32001,
	wire.ErrorCodeLabelDenied:    -32002,
	wire.ErrorCodeCaller:         -32003,
	wire.ErrorCodeDepth:          -32004,
	wire.ErrorCodeDeadline:       -32005,
	wire.ErrorCodeUnknownSlot:    -32006,
	wire.ErrorCodeUnavailable:    -32007,
}

func codeNumber(c wire.ErrorCode) (int, bool) {
	n, ok := codes[c]
	return n, ok
}

func codeFromNumber(n int) (wire.ErrorCode, bool) {
	for c, m := range codes {
		if m == n {
			return c, true
		}
	}
	return "", false
}

type reply struct {
	result json.RawMessage
	err    *Error
}

type handlerFunc = func(ctx context.Context, params json.RawMessage) (any, error)

// Peer is one end of a plugin protocol connection.
type Peer struct {
	r      *bufio.Reader
	closer []io.Closer
	w      io.Writer
	out    chan []byte // encoded frames for the writer goroutine

	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	cerr   error

	mu       sync.Mutex
	closed   bool
	nextID   int64
	pending  map[int64]chan reply
	handlers map[string]handlerFunc
	inflight map[string]bool
}

// NewPeer starts a peer that reads frames from r and writes them to w. Close
// closes r and w if they are io.Closers.
func NewPeer(r io.Reader, w io.Writer) *Peer {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Peer{
		r:        bufio.NewReader(r),
		w:        w,
		out:      make(chan []byte),
		ctx:      ctx,
		cancel:   cancel,
		pending:  map[int64]chan reply{},
		handlers: map[string]handlerFunc{},
		inflight: map[string]bool{},
	}
	for _, x := range []any{r, w} {
		if c, ok := x.(io.Closer); ok {
			p.closer = append(p.closer, c)
		}
	}
	go p.readLoop()
	go p.writeLoop()
	return p
}

// Handle serves method with h. The params are nil when the request has none,
// and otherwise a JSON object. The result is encoded as the reply; an error
// that is an *Error is sent with its code and message, any other error as
// internal without its text. A nil h removes the method.
func (p *Peer) Handle(method string, h func(ctx context.Context, params json.RawMessage) (any, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if h == nil {
		delete(p.handlers, method)
		return
	}
	p.handlers[method] = h
}

// Call sends method with params, which must encode to a JSON object or be
// nil, and decodes the reply into result unless result is nil. Every failure
// is an *Error: invalid_request for params that cannot be sent, invalid_reply
// for a reply that cannot be read, deadline when ctx expires, unavailable when
// ctx is cancelled or the peer is closed, and otherwise the remote error.
func (p *Peer) Call(ctx context.Context, method string, params, result any) error {
	if method == "" {
		return failure(wire.ErrorCodeInvalidRequest, "empty method")
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil || len(b) == 0 || b[0] != '{' {
			return failure(wire.ErrorCodeInvalidRequest, "params must encode to a JSON object")
		}
		raw = b
	}
	if err := ctx.Err(); err != nil {
		return ctxFailure(err)
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return failure(wire.ErrorCodeUnavailable, "peer closed")
	}
	if p.nextID >= maxID {
		p.mu.Unlock()
		return failure(wire.ErrorCodeUnavailable, "ids exhausted")
	}
	p.nextID++
	id := p.nextID
	ch := make(chan reply, 1)
	p.pending[id] = ch
	p.mu.Unlock()

	b, err := encodeFrame(message{kind: kindRequest, ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: raw}, maxFrame)
	if err != nil {
		p.forget(id)
		return failure(wire.ErrorCodeInvalidRequest, "request exceeds the frame limit")
	}
	select {
	case p.out <- b:
	case <-ctx.Done():
		p.forget(id)
		return ctxFailure(ctx.Err())
	case <-p.ctx.Done():
		p.forget(id)
		return failure(wire.ErrorCodeUnavailable, "peer closed")
	}
	select {
	case rep := <-ch:
		if rep.err != nil {
			return rep.err
		}
		if result != nil {
			if err := json.Unmarshal(rep.result, result); err != nil {
				return failure(wire.ErrorCodeInvalidReply, "reply does not decode")
			}
		}
		return nil
	case <-ctx.Done():
		p.forget(id)
		return ctxFailure(ctx.Err())
	}
}

// Close stops the peer, closes its reader and writer, cancels running
// handlers and fails every pending call with unavailable. It is safe to call
// more than once.
func (p *Peer) Close() error {
	p.shutdown()
	return p.cerr
}

func ctxFailure(err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) {
		return failure(wire.ErrorCodeDeadline, "deadline passed")
	}
	return failure(wire.ErrorCodeUnavailable, "call cancelled")
}

func (p *Peer) shutdown() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		pending := p.pending
		p.pending = map[int64]chan reply{}
		p.mu.Unlock()
		p.cancel()
		for _, c := range p.closer {
			if err := c.Close(); err != nil && p.cerr == nil {
				p.cerr = err
			}
		}
		for _, ch := range pending {
			ch <- reply{err: failure(wire.ErrorCodeUnavailable, "peer closed")}
		}
	})
}

func (p *Peer) forget(id int64) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

// writeLoop writes queued frames in order. A write error closes the peer.
func (p *Peer) writeLoop() {
	for {
		select {
		case b := <-p.out:
			if _, err := p.w.Write(b); err != nil {
				p.shutdown()
				return
			}
		case <-p.ctx.Done():
			return
		}
	}
}

// send queues one frame for the writer. It refuses a frame over the limit
// and gives up when the peer closes.
func (p *Peer) send(m message) error {
	b, err := encodeFrame(m, maxFrame)
	if err != nil {
		return err
	}
	select {
	case p.out <- b:
		return nil
	case <-p.ctx.Done():
		return errClosed
	}
}

func (p *Peer) sendError(id json.RawMessage, code wire.ErrorCode, msg string) {
	n, _ := codeNumber(code)
	text := string(code)
	e := wire.Error{Code: code}
	if msg != "" {
		e.Message = &msg
		text = msg
	}
	_ = p.send(message{kind: kindResponse, ID: id, Err: &rpcError{Code: n, Message: text, Data: e}})
}

// deliver completes the pending call with this id, if there is one.
func (p *Peer) deliver(id json.RawMessage, rep reply) {
	n, err := strconv.ParseInt(string(id), 10, 64)
	if err != nil {
		return
	}
	p.mu.Lock()
	ch, ok := p.pending[n]
	delete(p.pending, n)
	p.mu.Unlock()
	if ok {
		ch <- rep
	}
}

func (p *Peer) failPending(code wire.ErrorCode, msg string) {
	p.mu.Lock()
	pending := p.pending
	p.pending = map[int64]chan reply{}
	p.mu.Unlock()
	for _, ch := range pending {
		ch <- reply{err: failure(code, msg)}
	}
}

func (p *Peer) readLoop() {
	defer p.shutdown()
	for {
		line, err := readFrame(p.r, maxFrame)
		if errors.Is(err, errFrameTooLarge) {
			// The frame cannot be matched to a call, and it may answer any
			// of them: fail them all.
			p.failPending(wire.ErrorCodeInvalidReply, "frame exceeds the size limit")
			continue
		}
		if err != nil {
			return
		}
		p.dispatch(line)
	}
}

func (p *Peer) dispatch(line []byte) {
	m, err := decodeMessage(line)
	if err != nil {
		switch {
		case errors.Is(err, errBatch):
			p.sendError(nil, wire.ErrorCodeInvalidRequest, "batches are not supported")
		case m.ID == nil:
			// No usable id, or a notification: nothing to answer.
		case m.kind == kindResponse:
			p.deliver(m.ID, reply{err: failure(wire.ErrorCodeInvalidReply, "malformed response")})
		default:
			p.sendError(m.ID, wire.ErrorCodeInvalidRequest, "malformed request")
		}
		return
	}
	if m.kind == kindResponse {
		rep := reply{result: m.Result}
		if m.Err != nil {
			rep = reply{err: &Error{Code: m.Err.Data.Code}}
			if m.Err.Data.Message != nil {
				rep.err.Message = *m.Err.Data.Message
			}
		}
		p.deliver(m.ID, rep)
		return
	}
	p.serve(m)
}

func (p *Peer) serve(m message) {
	key := string(m.ID)
	p.mu.Lock()
	if p.closed || p.inflight[key] {
		// A duplicate of a running request cannot be answered without
		// confusing the two: drop it.
		p.mu.Unlock()
		return
	}
	h := p.handlers[m.Method]
	full := len(p.inflight) >= maxInflight
	if h != nil && !full {
		p.inflight[key] = true
	}
	p.mu.Unlock()
	switch {
	case h == nil:
		p.sendError(m.ID, wire.ErrorCodeUnknownMethod, "")
		return
	case full:
		p.sendError(m.ID, wire.ErrorCodeUnavailable, "too many calls in flight")
		return
	}
	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.inflight, key)
			p.mu.Unlock()
		}()
		res, err := run(p.ctx, h, m.Params)
		if err != nil {
			e := toError(err)
			p.sendError(m.ID, e.Code, e.Message)
			return
		}
		b, err := json.Marshal(res)
		if err != nil {
			p.sendError(m.ID, wire.ErrorCodeInternal, "result does not encode")
			return
		}
		err = p.send(message{kind: kindResponse, ID: m.ID, Result: b})
		if errors.Is(err, errFrameTooLarge) {
			p.sendError(m.ID, wire.ErrorCodeInvalidReply, "reply exceeds the frame limit")
		}
	}()
}

// run calls h and turns a panic into an internal error.
func run(ctx context.Context, h handlerFunc, params json.RawMessage) (res any, err error) {
	defer func() {
		if recover() != nil {
			res, err = nil, failure(wire.ErrorCodeInternal, "handler panicked")
		}
	}()
	return h(ctx, params)
}

// toError keeps a handler's *Error, bounded to the schema, and hides the text
// of any other error.
func toError(err error) *Error {
	var e *Error
	if !errors.As(err, &e) || e.Code.Validate() != nil {
		return failure(wire.ErrorCodeInternal, "")
	}
	msg := strings.ToValidUTF8(e.Message, "�")
	if r := []rune(msg); len(r) > maxMessage {
		msg = string(r[:maxMessage])
	}
	return failure(e.Code, msg)
}
