package egress

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
)

// The Responses wire protocol repeats completed content in item.done and in
// response.completed. Keep the replay encrypted on temporary storage so these
// final SSE frames can be written incrementally with bounded heap usage.
const maxReplayBytes = 256 << 20

var activeReplayBytes atomic.Int64

type replay struct {
	size    int64
	file    *os.File
	remove  string
	block   cipher.Block
	iv      [aes.BlockSize]byte
	encoder cipher.Stream
}

func (r *replay) append(fragment string) error {
	if fragment == "" {
		return nil
	}
	escaped, e := json.Marshal(fragment)
	if e != nil {
		return e
	}
	return r.appendRaw(escaped[1 : len(escaped)-1])
}

// appendRaw encrypts the supplied scratch slice in place.
func (r *replay) appendRaw(escaped []byte) error {
	if int64(len(escaped)) > maxReplayBytes-r.size {
		return errors.New("response replay exceeds limit")
	}
	if r.file == nil {
		var key [32]byte
		if _, e := rand.Read(key[:]); e != nil {
			return e
		}
		var e error
		r.block, e = aes.NewCipher(key[:])
		clear(key[:])
		if e != nil {
			return e
		}
		if _, e = rand.Read(r.iv[:]); e != nil {
			return e
		}
		r.file, e = os.CreateTemp("", "harness-router-wire-*")
		if e != nil {
			return e
		}
		// Unix permits unlink while open. Windows cleanup also runs in close.
		if e := os.Remove(r.file.Name()); e != nil {
			r.remove = r.file.Name()
		}
		r.encoder = cipher.NewCTR(r.block, r.iv[:])
	}
	size := int64(len(escaped))
	if activeReplayBytes.Add(size) > 512<<20 {
		activeReplayBytes.Add(-size)
		return errors.New("concurrent response replay limit reached")
	}
	r.encoder.XORKeyStream(escaped, escaped)
	n, e := r.file.Write(escaped)
	r.size += int64(n)
	activeReplayBytes.Add(int64(n) - size)
	return e
}
func (r *replay) close() {
	if r.file != nil {
		r.file.Close()
		if r.remove != "" {
			os.Remove(r.remove)
		}
		r.file = nil
	}
	activeReplayBytes.Add(-r.size)
	r.size = 0
	r.block = nil
	r.encoder = nil
}
func (r *replay) quoted(w io.Writer) error {
	if _, e := io.WriteString(w, "\""); e != nil {
		return e
	}
	if r.file != nil {
		reader, e := r.reader()
		if e != nil {
			return e
		}
		buf := buffers.Get().(*[]byte)
		_, e = io.CopyBuffer(w, reader, *buf)
		buffers.Put(buf)
		if e != nil {
			return e
		}
	}
	_, e := io.WriteString(w, "\"")
	return e
}

func (r *replay) reader() (io.Reader, error) {
	end, e := r.file.Seek(0, io.SeekCurrent)
	if e != nil {
		return nil, e
	}
	return cipher.StreamReader{S: cipher.NewCTR(r.block, r.iv[:]), R: io.NewSectionReader(r.file, 0, end)}, nil
}

// The replay nodes represent JSON strings. Everything else is ordinary JSON
// metadata. Recursion here is limited to our internally constructed envelope.
func writeJSON(w io.Writer, v any) error {
	switch x := v.(type) {
	case *replay:
		return x.quoted(w)
	case O:
		if _, e := io.WriteString(w, "{"); e != nil {
			return e
		}
		i := 0
		for k, val := range x {
			if i > 0 {
				if _, e := io.WriteString(w, ","); e != nil {
					return e
				}
			}
			i++
			b, _ := json.Marshal(k)
			if _, e := fmt.Fprintf(w, "%s:", b); e != nil {
				return e
			}
			if e := writeJSON(w, val); e != nil {
				return e
			}
		}
		_, e := io.WriteString(w, "}")
		return e
	case []any:
		if _, e := io.WriteString(w, "["); e != nil {
			return e
		}
		for i, v := range x {
			if i > 0 {
				if _, e := io.WriteString(w, ","); e != nil {
					return e
				}
			}
			if e := writeJSON(w, v); e != nil {
				return e
			}
		}
		_, e := io.WriteString(w, "]")
		return e
	default:
		b, e := json.Marshal(x)
		if e != nil {
			return e
		}
		_, e = w.Write(b)
		return e
	}
}
