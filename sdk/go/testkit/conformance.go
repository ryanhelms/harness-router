package testkit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"sync"
	"testing"
	"time"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/internal/assets"
)

// vectorsPath is the conformance vectors file in assets.FS.
const vectorsPath = "conformance/v0.1/vectors.json"

// callTimeout bounds one conformance call, for handlers that honour ctx.
const callTimeout = 10 * time.Second

// maxPNG is the largest decoded PNG a RenderReply may carry.
const maxPNG = 32 << 20

type vectorFile struct {
	Schema    string                        `json:"schema"`
	Contracts map[string][]vectorDefinition `json:"contracts"`
}

type vectorDefinition struct {
	Method    string       `json:"method"`
	Direction string       `json:"direction"`
	Type      string       `json:"type"`
	Cases     []vectorCase `json:"cases"`
}

type vectorCase struct {
	Name  string          `json:"name"`
	Valid bool            `json:"valid"`
	Value json.RawMessage `json:"value"`
}

var (
	vectorsOnce sync.Once
	vectors     vectorFile
	vectorsErr  error
)

func loadVectors() (vectorFile, error) {
	vectorsOnce.Do(func() {
		raw, err := fs.ReadFile(assets.FS, vectorsPath)
		if err != nil {
			vectorsErr = err
			return
		}
		vectorsErr = json.Unmarshal(raw, &vectors)
	})
	return vectors, vectorsErr
}

// RunConformance registers p with a fake host and runs every conformance
// vector of contract against each of p's contributions to it.
//
// A valid request must get a reply, not an error, and the reply must be
// the method's reply type and pass its Validate and the rules Validate
// cannot check, such as "exactly one of png and error". An invalid request
// must be refused with sdk.ErrInvalidRequest, which the SDK adapter returns
// only before the implementation runs.
//
// Each failure is one t.Errorf that names the vector.
func RunConformance(t testing.TB, p sdk.Plugin, contract string) {
	t.Helper()
	for _, f := range conformance(t, p, contract) {
		t.Errorf("%s", f)
	}
}

// conformance runs the vectors and returns one message per failure.
func conformance(t testing.TB, p sdk.Plugin, contract string) []string {
	file, err := loadVectors()
	if err != nil {
		return []string{fmt.Sprintf("conformance vectors: %v", err)}
	}
	defs, ok := file.Contracts[contract]
	if !ok {
		return []string{fmt.Sprintf("no conformance vectors for %s", contract)}
	}

	h := NewHost(t)
	if err := h.Register(p); err != nil {
		return []string{fmt.Sprintf("Register: %v", err)}
	}
	var cs []sdk.Contribution
	for _, c := range h.Contributions() {
		if string(c.Contract) == contract {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return []string{fmt.Sprintf("plugin %s contributes nothing to %s", h.ID(), contract)}
	}

	replyType := map[string]string{}
	for _, d := range defs {
		if d.Direction == "reply" {
			replyType[d.Method] = d.Type
		}
	}

	var fails []string
	for i, c := range cs {
		prefix := contract
		if len(cs) > 1 {
			prefix = fmt.Sprintf("%s (contribution %d to %s)", contract, i+1, c.Slot)
		}
		for _, d := range defs {
			if d.Direction != "request" {
				continue
			}
			for _, vc := range d.Cases {
				name := fmt.Sprintf("%s %s request/%s", prefix, d.Method, vc.Name)
				if msg := runCase(c.Handler, d.Method, replyType[d.Method], vc); msg != "" {
					fails = append(fails, name+": "+msg)
				}
			}
		}
	}
	return fails
}

// runCase sends one request vector and returns a failure, or "".
func runCase(h sdk.Handler, method, replyType string, vc vectorCase) string {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	v, err := invoke(ctx, h, sdk.Envelope{Method: method, Params: vc.Value})
	if !vc.Valid {
		switch {
		case err == nil:
			return fmt.Sprintf("accepted an invalid request (reply %T)", v)
		case !errors.Is(err, sdk.ErrInvalidRequest):
			return fmt.Sprintf("refused an invalid request with %v, not sdk.ErrInvalidRequest", err)
		}
		return ""
	}
	if err != nil {
		return fmt.Sprintf("valid request failed: %v", err)
	}
	if got := typeName(v); replyType != "" && got != replyType {
		return fmt.Sprintf("reply is %T, want %s", v, replyType)
	}
	if err := checkReply(v); err != nil {
		return fmt.Sprintf("reply: %v", err)
	}
	return ""
}

// typeName returns the name of v's type, through one pointer.
func typeName(v any) string {
	t := reflect.TypeOf(v)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

// checkReply checks a reply value: a generated type, or a non-nil pointer
// to one, that passes Validate and the rules the schema states only in
// words.
func checkReply(v any) error {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return errors.New("nil reply")
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return fmt.Errorf("nil %T reply", v)
		}
		v = rv.Elem().Interface()
	}
	val, ok := v.(interface{ Validate() error })
	if !ok {
		return fmt.Errorf("reply of type %T is not a generated type", v)
	}
	if err := val.Validate(); err != nil {
		return err
	}
	switch r := v.(type) {
	case imageworkerv1.RenderReply:
		if (r.PNG != nil) == (r.Error != nil) {
			return errors.New("RenderReply must set exactly one of png and error")
		}
		if r.PNG != nil {
			png, err := base64.StdEncoding.DecodeString(*r.PNG)
			if err != nil {
				return fmt.Errorf("png is not standard base64: %v", err)
			}
			if len(png) > maxPNG {
				return fmt.Errorf("png is %d bytes, limit %d", len(png), maxPNG)
			}
		}
	case operationv1.CallReply:
		// A present result may be JSON null, which is a value.
		if (len(r.Result) > 0) == (r.Error != nil) {
			return errors.New("CallReply must set exactly one of result and error")
		}
		if len(r.Result) > 0 && !json.Valid(r.Result) {
			return errors.New("result is not valid JSON")
		}
	}
	return nil
}
