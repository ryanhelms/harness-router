package sdk_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/operationv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/voterv1"
	"github.com/ryanhelms/harness-router/sdk/go/internal/assets"
)

// decodeFunc decodes raw into a fresh value of one generated type and
// validates it. A decode error is a rejection: the generated UnmarshalJSON
// refuses unknown keys, missing required keys and null.
type decodeFunc func(raw []byte) error

func decode[T interface{ Validate() error }](raw []byte) error {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	return v.Validate()
}

// vectorTypes maps each contract ID and $defs type name to its generated
// Go type.
var vectorTypes = map[string]map[string]decodeFunc{
	"generate.v1": {
		"DescribeRequest": decode[generatev1.DescribeRequest],
		"DescribeReply":   decode[generatev1.DescribeReply],
		"AdmitRequest":    decode[generatev1.AdmitRequest],
		"AdmitReply":      decode[generatev1.AdmitReply],
		"RunRequest":      decode[generatev1.RunRequest],
		"RunReply":        decode[generatev1.RunReply],
	},
	"imageworker.v1": {
		"DescribeRequest": decode[imageworkerv1.DescribeRequest],
		"DescribeReply":   decode[imageworkerv1.DescribeReply],
		"ReadyRequest":    decode[imageworkerv1.ReadyRequest],
		"ReadyReply":      decode[imageworkerv1.ReadyReply],
		"RenderRequest":   decode[imageworkerv1.RenderRequest],
		"RenderReply":     decode[imageworkerv1.RenderReply],
	},
	"operation.v1": {
		"DescribeRequest": decode[operationv1.DescribeRequest],
		"DescribeReply":   decode[operationv1.DescribeReply],
		"CallRequest":     decode[operationv1.CallRequest],
		"CallReply":       decode[operationv1.CallReply],
	},
	"uipanel.v1": {
		"DescribeRequest": decode[uipanelv1.DescribeRequest],
		"DescribeReply":   decode[uipanelv1.DescribeReply],
	},
	"voter.v1": {
		"DescribeRequest":       decode[voterv1.DescribeRequest],
		"DescribeReply":         decode[voterv1.DescribeReply],
		"ConfirmRuleRequest":    decode[voterv1.ConfirmRuleRequest],
		"ConfirmRuleReply":      decode[voterv1.ConfirmRuleReply],
		"ScoreWorkTypesRequest": decode[voterv1.ScoreWorkTypesRequest],
		"ScoreWorkTypesReply":   decode[voterv1.ScoreWorkTypesReply],
	},
}

type vectorFile struct {
	Schema      string                        `json:"schema"`
	Description string                        `json:"description"`
	Contracts   map[string][]vectorDefinition `json:"contracts"`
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

// TestVectors checks every generated contract type against the shared
// conformance vectors: it accepts each valid value and rejects each invalid
// one, whether by decode error or by Validate.
func TestVectors(t *testing.T) {
	raw, err := fs.ReadFile(assets.FS, "conformance/v0.1/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file vectorFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("vectors.json: %v", err)
	}
	if file.Schema != "0.1" {
		t.Fatalf("vectors.json: schema = %q, want 0.1", file.Schema)
	}

	var contracts []string
	for c := range file.Contracts {
		contracts = append(contracts, c)
	}
	for c := range vectorTypes {
		if _, ok := file.Contracts[c]; !ok {
			t.Errorf("no vectors for contract %s", c)
		}
	}
	slices.Sort(contracts)

	cases := 0
	for _, contract := range contracts {
		types, ok := vectorTypes[contract]
		if !ok {
			t.Errorf("contract %s has vectors but no generated package in this test", contract)
			continue
		}
		for _, def := range file.Contracts[contract] {
			fn, ok := types[def.Type]
			if !ok {
				t.Errorf("%s: type %s has vectors but no generated type in this test", contract, def.Type)
				continue
			}
			if len(def.Cases) == 0 {
				t.Errorf("%s %s: no cases", contract, def.Type)
			}
			for _, c := range def.Cases {
				cases++
				t.Run(contract+"/"+def.Type+"/"+c.Name, func(t *testing.T) {
					err := fn(c.Value)
					switch {
					case c.Valid && err != nil:
						t.Errorf("valid value rejected: %v\nvalue: %s", err, c.Value)
					case !c.Valid && err == nil:
						t.Errorf("invalid value accepted\nvalue: %s", c.Value)
					}
				})
			}
		}
	}
	if cases == 0 {
		t.Fatal("no vector cases ran")
	}
}

// TestModuleHasNoRequirements keeps the SDK module free of dependencies.
func TestModuleHasNoRequirements(t *testing.T) {
	f, err := os.Open("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "require" || strings.HasPrefix(line, "require ") || strings.HasPrefix(line, "require(") {
			t.Errorf("sdk/go/go.mod must have no requirements, found %q", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
}
