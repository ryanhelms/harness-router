package rpc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	msgs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "a.b", "params": map[string]any{"text": "line\nbreak   ünï"}},
		{"jsonrpc": "2.0", "id": "x", "result": nil},
	}
	for _, m := range msgs {
		if err := writeFrame(&buf, m, maxFrame); err != nil {
			t.Fatalf("writeFrame: %v", err)
		}
	}
	if n := strings.Count(buf.String(), "\n"); n != len(msgs) {
		t.Fatalf("got %d newlines, want %d (one frame per line)", n, len(msgs))
	}
	r := bufio.NewReader(&buf)
	for i, m := range msgs {
		line, err := readFrame(r, maxFrame)
		if err != nil {
			t.Fatalf("readFrame %d: %v", i, err)
		}
		want, _ := json.Marshal(m)
		if !bytes.Equal(line, want) {
			t.Fatalf("frame %d = %s, want %s", i, line, want)
		}
	}
	if _, err := readFrame(r, maxFrame); !errors.Is(err, io.EOF) {
		t.Fatalf("after last frame: %v, want EOF", err)
	}
}

func TestFrameLimit(t *testing.T) {
	const limit = 64
	t.Run("read", func(t *testing.T) {
		big := strings.Repeat("x", limit+1)
		exact := strings.Repeat("y", limit)
		in := big + "\n" + exact + "\n" + strings.Repeat("z", 10*limit) + "\n" + "next\n"
		r := bufio.NewReaderSize(strings.NewReader(in), 16)
		if _, err := readFrame(r, limit); !errors.Is(err, errFrameTooLarge) {
			t.Fatalf("oversized line: %v, want errFrameTooLarge", err)
		}
		line, err := readFrame(r, limit)
		if err != nil || string(line) != exact {
			t.Fatalf("line at the limit = %q, %v", line, err)
		}
		if _, err := readFrame(r, limit); !errors.Is(err, errFrameTooLarge) {
			t.Fatalf("much larger line: %v, want errFrameTooLarge", err)
		}
		line, err = readFrame(r, limit)
		if err != nil || string(line) != "next" {
			t.Fatalf("line after oversized = %q, %v; want next", line, err)
		}
	})
	t.Run("oversized at EOF", func(t *testing.T) {
		r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", limit+1)), 16)
		if _, err := readFrame(r, limit); !errors.Is(err, errFrameTooLarge) {
			t.Fatalf("got %v, want errFrameTooLarge", err)
		}
		if _, err := readFrame(r, limit); !errors.Is(err, io.EOF) {
			t.Fatalf("got %v, want EOF", err)
		}
	})
	t.Run("partial line at EOF is dropped", func(t *testing.T) {
		r := bufio.NewReader(strings.NewReader(`{"jsonrpc":"2.0"`))
		if _, err := readFrame(r, limit); !errors.Is(err, io.EOF) {
			t.Fatalf("got %v, want EOF", err)
		}
	})
	t.Run("write refuses before writing", func(t *testing.T) {
		var buf bytes.Buffer
		err := writeFrame(&buf, map[string]string{"k": strings.Repeat("v", limit)}, limit)
		if !errors.Is(err, errFrameTooLarge) {
			t.Fatalf("got %v, want errFrameTooLarge", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("wrote %d bytes for a refused frame", buf.Len())
		}
	})
}

func TestDecodeMessage(t *testing.T) {
	cases := []struct {
		name, in string
		ok       bool
	}{
		{"request", `{"jsonrpc":"2.0","id":1,"method":"m","params":{}}`, true},
		{"request no params", `{"jsonrpc":"2.0","id":"a","method":"m"}`, true},
		{"result", `{"jsonrpc":"2.0","id":1,"result":null}`, true},
		{"error", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"internal"}}}`, true},
		{"max id", `{"jsonrpc":"2.0","id":9007199254740991,"result":1}`, true},
		{"min id", `{"jsonrpc":"2.0","id":-9007199254740991,"result":1}`, true},
		{"id too big", `{"jsonrpc":"2.0","id":9007199254740992,"result":1}`, false},
		{"id fraction", `{"jsonrpc":"2.0","id":1.0,"result":1}`, false},
		{"id exponent", `{"jsonrpc":"2.0","id":1e2,"result":1}`, false},
		{"id bool", `{"jsonrpc":"2.0","id":true,"result":1}`, false},
		{"id null", `{"jsonrpc":"2.0","id":null,"result":1}`, false},
		{"id object", `{"jsonrpc":"2.0","id":{},"result":1}`, false},
		{"duplicate id", `{"jsonrpc":"2.0","id":1,"id":2,"result":1}`, false},
		{"duplicate method", `{"jsonrpc":"2.0","id":1,"method":"a","method":"b"}`, false},
		{"unknown member", `{"jsonrpc":"2.0","id":1,"result":1,"extra":0}`, false},
		{"capitalised member", `{"jsonrpc":"2.0","ID":1,"result":1}`, false},
		{"capitalised jsonrpc", `{"JSONRPC":"2.0","id":1,"result":1}`, false},
		{"wrong version", `{"jsonrpc":"1.0","id":1,"result":1}`, false},
		{"version number", `{"jsonrpc":2.0,"id":1,"result":1}`, false},
		{"no version", `{"id":1,"result":1}`, false},
		{"notification", `{"jsonrpc":"2.0","method":"m"}`, false},
		{"batch", `[{"jsonrpc":"2.0","id":1,"method":"m"}]`, false},
		{"result and error", `{"jsonrpc":"2.0","id":1,"result":1,"error":{"code":-32603,"message":"x","data":{"code":"internal"}}}`, false},
		{"method and result", `{"jsonrpc":"2.0","id":1,"method":"m","result":1}`, false},
		{"neither", `{"jsonrpc":"2.0","id":1}`, false},
		{"params array", `{"jsonrpc":"2.0","id":1,"method":"m","params":[1]}`, false},
		{"params null", `{"jsonrpc":"2.0","id":1,"method":"m","params":null}`, false},
		{"method empty", `{"jsonrpc":"2.0","id":1,"method":""}`, false},
		{"method number", `{"jsonrpc":"2.0","id":1,"method":1}`, false},
		{"trailing data", `{"jsonrpc":"2.0","id":1,"result":1} {}`, false},
		{"not json", `hello`, false},
		{"empty", ``, false},
		{"string", `"x"`, false},
		{"invalid utf8", "{\"jsonrpc\":\"2.0\",\"id\":\"\xff\",\"result\":1}", false},
		{"error unknown member", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"internal"},"x":1}}`, false},
		{"error duplicate code", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"code":-32603,"message":"x","data":{"code":"internal"}}}`, false},
		{"error code float", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603.0,"message":"x","data":{"code":"internal"}}}`, false},
		{"error no message", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"data":{"code":"internal"}}}`, false},
		{"error no data", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x"}}`, false},
		{"error null", `{"jsonrpc":"2.0","id":1,"error":null}`, false},
		{"error data duplicate code", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"internal","code":"caller"}}}`, false},
		{"error data unknown code", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"nope"}}}`, false},
		{"error data capitalised", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"Code":"internal"}}}`, false},
		{"error code mismatch", `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"x","data":{"code":"internal"}}}`, false},
		{"error message too long", `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"internal","message":"` + strings.Repeat("m", 1025) + `"}}}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := decodeMessage([]byte(c.in))
			if (err == nil) != c.ok {
				t.Fatalf("decodeMessage(%s) err = %v, want ok=%v", c.in, err, c.ok)
			}
		})
	}
}

// FuzzDecodeMessage checks that no input panics the decoder and that any
// accepted message encodes back to a frame that decodes the same way.
func FuzzDecodeMessage(f *testing.F) {
	for _, s := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"m","params":{}}`,
		`{"jsonrpc":"2.0","id":"a","result":[1,2]}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"x","data":{"code":"internal"}}}`,
		`[{}]`, `{"id":1,"id":1}`, "\xff", `{"jsonrpc":"2.0","id":1e400,"result":1}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		m, err := decodeMessage(in)
		if err != nil {
			return
		}
		var buf bytes.Buffer
		if err := writeFrame(&buf, m, maxFrame); err != nil {
			t.Fatalf("re-encode accepted message: %v", err)
		}
		line, err := readFrame(bufio.NewReader(&buf), maxFrame)
		if err != nil {
			t.Fatalf("re-read: %v", err)
		}
		if _, err := decodeMessage(line); err != nil {
			t.Fatalf("re-decode %s: %v", line, err)
		}
	})
}

// FuzzReadFrame checks that the reader never returns a frame over the limit or
// one holding a newline, whatever bytes arrive.
func FuzzReadFrame(f *testing.F) {
	f.Add([]byte("a\nbb\n"), uint8(1))
	f.Add([]byte(strings.Repeat("x", 100)+"\nok\n"), uint8(8))
	f.Fuzz(func(t *testing.T, in []byte, limit uint8) {
		lim := int(limit) + 1
		r := bufio.NewReaderSize(bytes.NewReader(in), 16)
		for i := 0; i <= len(in); i++ {
			line, err := readFrame(r, lim)
			if errors.Is(err, io.EOF) {
				return
			}
			if errors.Is(err, errFrameTooLarge) {
				continue
			}
			if err != nil {
				t.Fatalf("readFrame: %v", err)
			}
			if len(line) > lim || bytes.IndexByte(line, '\n') >= 0 {
				t.Fatalf("frame %q breaks the limit %d", line, lim)
			}
		}
		t.Fatalf("reader did not reach EOF")
	})
}
