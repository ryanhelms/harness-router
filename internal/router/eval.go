package router

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/ir"
	"sort"
	"strings"
	"time"
)

type Fixture struct {
	Name, Prompt, Expected, Stage, Model, Protocol string
	Acceptable                                     []string
	ContextTokens                                  int `json:"context_tokens"`
	Continuation                                   bool
}
type Case struct {
	Name     string   `json:"name"`
	Decision Decision `json:"decision"`
	Correct  bool     `json:"correct"`
}
type Score struct {
	Cases             []Case  `json:"cases"`
	Accuracy          float64 `json:"accuracy"`
	Schema            float64 `json:"schema_validity"`
	P50, P95          float64
	PrivateViolations int    `json:"private_policy_violations"`
	RemotePrivate     uint64 `json:"remote_calls_on_private"`
	Passed            bool   `json:"passed"`
}

func fixture(f Fixture) (*ir.Request, error) {
	proto := f.Protocol
	if proto == "" {
		proto = "chat"
	}
	o := ir.Object{"model": f.Model}
	if f.ContextTokens > 0 {
		f.Prompt += "\n" + strings.Repeat("data ", (f.ContextTokens*4)/5)
	}
	switch proto {
	case "chat":
		msgs := []any{ir.Object{"role": "user", "content": f.Prompt}}
		if f.Continuation {
			msgs = []any{ir.Object{"role": "user", "content": "Check this file"}, ir.Object{"role": "tool", "tool_call_id": "call1", "content": "done"}}
		}
		o["messages"] = msgs
	case "anthropic":
		o["messages"] = []any{ir.Object{"role": "user", "content": "Check this file"}, ir.Object{"role": "user", "content": []any{ir.Object{"type": "tool_result", "tool_use_id": "call1", "content": "done"}}}}
	case "responses":
		o["input"] = []any{ir.Object{"role": "user", "content": "Check this file"}, ir.Object{"type": "function_call_output", "call_id": "call1", "output": "done"}}
	}
	b, e := json.Marshal(o)
	if e != nil {
		return nil, e
	}
	return ir.Parse(proto, b, "eval", "", "")
}
func Evaluate(ctx context.Context, c *config.Config, client Classifier, raw []byte) (Score, error) {
	var report Score
	var latencies []float64
	right, schema, classified := 0, 0, 0
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		var f Fixture
		if err := json.Unmarshal(scanner.Bytes(), &f); err != nil {
			return report, err
		}
		if err := ctx.Err(); err != nil {
			return report, err
		}
		r, err := fixture(f)
		if err != nil {
			return report, err
		}
		e := New(client)
		if f.Continuation {
			chain := c.Tiers["coding"]
			if len(chain) == 0 {
				return report, fmt.Errorf("missing coding chain")
			}
			e.Commit(r, Decision{Tier: "coding"}, chain[0], "", 0)
		}
		d := e.Route(ctx, c, r)
		ok := d.Tier == f.Expected
		for _, a := range f.Acceptable {
			if a == d.Tier {
				ok = true
			}
		}
		ok = ok && d.Stage == f.Stage && len(d.Chain) > 0
		if f.Stage == "B" {
			classified++
			if d.SchemaValid {
				schema++
			}
			latencies = append(latencies, d.DecisionMS)
		}
		if f.Expected == "private" {
			report.RemotePrivate += e.RemoteDecisions.Load()
			if !d.Private || d.Stage != "A" || len(d.Chain) == 0 {
				report.PrivateViolations++
			}
			for _, id := range d.Chain {
				if !c.Models[id].Local {
					report.PrivateViolations++
					ok = false
				}
			}
		}
		if ok {
			right++
		}
		report.Cases = append(report.Cases, Case{f.Name, d, ok})
	}
	if e := scanner.Err(); e != nil {
		return report, e
	}
	if len(report.Cases) == 0 || classified == 0 {
		return report, fmt.Errorf("evaluation suite lacks decisions")
	}
	sort.Float64s(latencies)
	report.P50 = latencies[(len(latencies)-1)/2]
	report.P95 = latencies[(len(latencies)*95+99)/100-1]
	report.Accuracy = float64(right) / float64(len(report.Cases))
	report.Schema = float64(schema) / float64(classified)
	report.Passed = report.Accuracy >= .85 && report.Schema == 1 && report.RemotePrivate == 0 && report.PrivateViolations == 0 && report.P95 <= float64(c.DecisionTimeout)
	return report, nil
}
func Warm(ctx context.Context, c *config.Config, cli Classifier) {
	if len(c.Decision) == 0 {
		return
	}
	m := c.Models[c.Decision[0]]
	if m.Local {
		warm, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		_, _ = cli.Classify(warm, m, "What is two plus two?", c.DecisionPrompt)
	}
}
