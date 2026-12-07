package egress

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

func nextSignificant(r *bufio.Reader) (byte, error) {
	for {
		c, e := r.ReadByte()
		if e != nil {
			return 0, e
		}
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			return c, nil
		}
	}
}

// copyValue traverses a JSON value lexically. It never materializes string
// values; a completed response may contain megabytes of repeated output text.
func copyValue(r *bufio.Reader, first byte, dst io.Writer) error {
	w := bufio.NewWriter(dst)
	if e := w.WriteByte(first); e != nil {
		return e
	}
	depth := 0
	quoted := first == '"'
	if first == '{' || first == '[' {
		depth = 1
	}
	escape := false
	for {
		if depth == 0 && !quoted {
			p, e := r.Peek(1)
			if e != nil && e != io.EOF {
				return e
			}
			if len(p) == 0 || bytes.ContainsRune([]byte(",]} \r\t\n"), rune(p[0])) {
				return w.Flush()
			}
		}
		c, e := r.ReadByte()
		if e != nil {
			return e
		}
		if e = w.WriteByte(c); e != nil {
			return e
		}
		if quoted {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
				if depth == 0 {
					return w.Flush()
				}
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return w.Flush()
			}
		}
	}
}
func extractField(r *bufio.Reader, path []string, out io.Writer) error {
	c, e := nextSignificant(r)
	if e != nil {
		return e
	}
	if c != '{' {
		return errors.New("expected JSON object")
	}
	for {
		c, e = nextSignificant(r)
		if e != nil {
			return e
		}
		if c == ',' {
			continue
		}
		if c != '"' {
			return errors.New("response field missing")
		}
		var k bytes.Buffer
		if e = copyValue(r, c, &k); e != nil {
			return e
		}
		var key string
		if e = json.Unmarshal(k.Bytes(), &key); e != nil {
			return e
		}
		c, e = nextSignificant(r)
		if e != nil || c != ':' {
			return errors.New("invalid JSON field")
		}
		if key == path[0] && len(path) > 1 {
			return extractField(r, path[1:], out)
		}
		c, e = nextSignificant(r)
		if e != nil {
			return e
		}
		if key == path[0] {
			return copyValue(r, c, out)
		}
		if e = copyValue(r, c, io.Discard); e != nil {
			return e
		}
	}
}
