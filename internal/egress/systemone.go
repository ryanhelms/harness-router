package egress

import (
	"bytes"
	"encoding/json"
	"io"
)

// A noul is the probability of yes. Confidence is the probability assigned
// to the returned branch. An exact tie leaves the request with its provider.
func systemOneVote(raw []byte) (DecisionVerdict, error) {
	decline := DecisionVerdict{Decision: DecisionProvider}
	envelope, err := uniqueFields(raw)
	if err != nil || envelope["error"] != nil || envelope["detail"] != nil {
		return decline, errRuleVerdict
	}
	answers, err := uniqueFields(envelope["answers"])
	if err != nil || len(answers) != 1 {
		return decline, errRuleVerdict
	}
	p, ok := workProbability(answers[gateName])
	if !ok {
		return decline, errRuleVerdict
	}
	if p > .5 {
		return DecisionVerdict{Decision: DecisionLocal, Confidence: p}, nil
	}
	return DecisionVerdict{Decision: DecisionProvider, Confidence: 1 - p}, nil
}

// Ordinary map/struct decoding silently replaces duplicate fields. Read one
// level at a time so that neither a repeated gate nor a repeated score wins.
func uniqueFields(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, errRuleVerdict
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil, errRuleVerdict
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errRuleVerdict
		}
		fields[key] = value
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return nil, errRuleVerdict
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errRuleVerdict
	}
	return fields, nil
}
