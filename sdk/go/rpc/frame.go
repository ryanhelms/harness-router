package rpc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// maxFrame is the largest frame, newline excluded, that either side reads or
// writes. A larger frame is refused before it is parsed or written.
const maxFrame = 1 << 20

// maxID is the largest integer id magnitude: integers on the wire stay within
// ±(2^53 − 1) so every language reads them exactly.
const maxID = 1<<53 - 1

var (
	errFrameTooLarge = errors.New("rpc: frame exceeds the size limit")
	errBatch         = errors.New("rpc: batches are not supported")
	errNotification  = errors.New("rpc: notifications are not supported")
)

// integerRE matches a JSON integer with no fraction or exponent.
var integerRE = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,15})$`)

// readFrame reads one newline-terminated frame of at most limit bytes. A
// longer line is discarded up to its newline and reported as
// errFrameTooLarge, so the next call reads the following line. A partial line
// at the end of the stream is dropped. The reader never holds more than limit
// bytes plus one buffer of a line.
func readFrame(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	tooLarge := false
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLarge {
			line = append(line, chunk...)
			n := len(line)
			if n > 0 && line[n-1] == '\n' {
				n--
			}
			if n > limit {
				tooLarge, line = true, nil
			}
		}
		switch {
		case err == nil:
			if tooLarge {
				return nil, errFrameTooLarge
			}
			return line[:len(line)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case tooLarge:
			return nil, errFrameTooLarge
		default:
			return nil, err
		}
	}
}

// encodeFrame encodes v as one frame, newline included, or refuses it if the
// encoding is over limit.
func encodeFrame(v any, limit int) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, errFrameTooLarge
	}
	return append(b, '\n'), nil
}

// writeFrame writes v as one frame. Nothing is written if v is refused.
func writeFrame(w io.Writer, v any, limit int) error {
	b, err := encodeFrame(v, limit)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

type kind int

const (
	kindNone kind = iota
	kindRequest
	kindResponse
)

// message is one JSON-RPC 2.0 request or response.
type message struct {
	kind   kind
	ID     json.RawMessage // canonical; nil is null (only in a refusal reply)
	Method string
	Params json.RawMessage // nil when absent
	Result json.RawMessage
	Err    *rpcError
}

// rpcError is a JSON-RPC error object whose data is the common Error.
type rpcError struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    wire.Error `json:"data"`
}

// MarshalJSON writes the members the message's kind allows, in a fixed order.
func (m message) MarshalJSON() ([]byte, error) {
	id := m.ID
	if id == nil {
		id = json.RawMessage("null")
	}
	switch {
	case m.kind == kindRequest:
		return json.Marshal(struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params,omitempty"`
		}{"2.0", id, m.Method, m.Params})
	case m.Err != nil:
		return json.Marshal(struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Error   *rpcError       `json:"error"`
		}{"2.0", id, m.Err})
	default:
		result := m.Result
		if result == nil {
			result = json.RawMessage("null")
		}
		return json.Marshal(struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Result  json.RawMessage `json:"result"`
		}{"2.0", id, result})
	}
}

// decodeMessage parses one frame strictly. On failure the returned message
// still carries its kind and a valid id when those could be read, so the
// peer can answer a bad request or fail the call a bad response matches.
func decodeMessage(b []byte) (message, error) {
	var m message
	if !utf8.Valid(b) {
		return m, errors.New("rpc: frame is not UTF-8")
	}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) > 0 && t[0] == '[' {
		return m, errBatch
	}
	fields, err := strictObject(b)
	if err != nil {
		return m, err
	}
	_, hasMethod := fields["method"]
	_, hasResult := fields["result"]
	_, hasError := fields["error"]
	m.kind = kindRequest
	if !hasMethod && (hasResult || hasError) {
		m.kind = kindResponse
	}
	rawID, hasID := fields["id"]
	if hasID {
		if m.ID, err = canonicalID(rawID); err != nil {
			return m, err
		}
	}
	allowed := map[string]bool{"jsonrpc": true, "id": true, "method": true, "params": true}
	if m.kind == kindResponse {
		allowed = map[string]bool{"jsonrpc": true, "id": true, "result": true, "error": true}
	}
	for k := range fields {
		if !allowed[k] {
			return m, fmt.Errorf("rpc: unknown member %q", k)
		}
	}
	var version string
	if v, ok := fields["jsonrpc"]; !ok || v[0] != '"' || json.Unmarshal(v, &version) != nil || version != "2.0" {
		return m, errors.New(`rpc: jsonrpc must be "2.0"`)
	}
	if m.kind == kindRequest {
		if !hasID {
			return m, errNotification
		}
		raw := fields["method"]
		if !hasMethod || raw[0] != '"' || json.Unmarshal(raw, &m.Method) != nil || m.Method == "" {
			return m, errors.New("rpc: method must be a non-empty string")
		}
		if p, ok := fields["params"]; ok {
			if p[0] != '{' {
				return m, errors.New("rpc: params must be an object")
			}
			m.Params = p
		}
		return m, nil
	}
	if !hasID {
		return m, errors.New("rpc: response has no id")
	}
	if hasResult && hasError {
		return m, errors.New("rpc: response has both result and error")
	}
	if hasResult {
		m.Result = fields["result"]
		return m, nil
	}
	e, err := decodeError(fields["error"])
	if err != nil {
		return m, err
	}
	m.Err = e
	return m, nil
}

// decodeError parses a JSON-RPC error object whose data is a valid common
// Error with the matching number.
func decodeError(b []byte) (*rpcError, error) {
	fields, err := strictObject(b)
	if err != nil {
		return nil, fmt.Errorf("rpc: error: %w", err)
	}
	for k := range fields {
		if k != "code" && k != "message" && k != "data" {
			return nil, fmt.Errorf("rpc: error: unknown member %q", k)
		}
	}
	code, msg, data := fields["code"], fields["message"], fields["data"]
	if code == nil || msg == nil || data == nil {
		return nil, errors.New("rpc: error needs code, message and data")
	}
	var e rpcError
	if !integerRE.Match(code) {
		return nil, errors.New("rpc: error code must be an integer")
	}
	if e.Code, err = strconv.Atoi(string(code)); err != nil {
		return nil, errors.New("rpc: error code must be an integer")
	}
	if msg[0] != '"' || json.Unmarshal(msg, &e.Message) != nil {
		return nil, errors.New("rpc: error message must be a string")
	}
	if _, err := strictObject(data); err != nil {
		return nil, fmt.Errorf("rpc: error data: %w", err)
	}
	if err := json.Unmarshal(data, &e.Data); err != nil {
		return nil, fmt.Errorf("rpc: error data: %w", err)
	}
	if err := e.Data.Validate(); err != nil {
		return nil, fmt.Errorf("rpc: error data: %w", err)
	}
	if n, _ := codeNumber(e.Data.Code); n != e.Code {
		return nil, errors.New("rpc: error code does not match its data")
	}
	return &e, nil
}

// strictObject splits a JSON object into its members by exact name. It
// refuses anything that is not a single object and any duplicate member.
func strictObject(b []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("rpc: not a JSON object")
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, ok := t.(string)
		if !ok {
			return nil, errors.New("rpc: bad member name")
		}
		if _, dup := fields[k]; dup {
			return nil, fmt.Errorf("rpc: duplicate member %q", k)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		fields[k] = v
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, errors.New("rpc: not a JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("rpc: data after the object")
	}
	return fields, nil
}

// canonicalID accepts a string or an integer within ±(2^53 − 1) and returns
// its canonical encoding.
func canonicalID(b json.RawMessage) (json.RawMessage, error) {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, err
		}
		return json.Marshal(s)
	}
	if !integerRE.Match(b) || string(b) == "-0" {
		return nil, errors.New("rpc: id must be a string or an integer")
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || n > maxID || n < -maxID {
		return nil, errors.New("rpc: id is out of range")
	}
	return b, nil
}
