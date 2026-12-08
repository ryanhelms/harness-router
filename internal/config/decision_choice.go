package config

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const SubQDecisionModel = "subq-snap-1.3"

var (
	decisionModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@:-]{0,255}$`)
	decisionKeyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)
)

// DecisionChoice contains no credential reference. The dashboard can select
// an existing trusted binding or create a new endpoint with a private key.
type DecisionChoice struct {
	Provider string `json:"provider"`
	ID       string `json:"id,omitempty"`
	Model    string `json:"model,omitempty"`
	URL      string `json:"url,omitempty"`
}

func (s DecisionChoice) Resolve(c *Config) (string, Model, error) {
	return s.resolve(c, "")
}

// ResolveForCLI accepts the local operator's explicit environment binding.
func (s DecisionChoice) ResolveForCLI(c *Config, keyEnv string) (string, Model, error) {
	if keyEnv != "" && (s.Provider != "systemone" || !decisionKeyName.MatchString(keyEnv)) {
		return "", Model{}, errors.New("--key-env requires a System One provider and an environment variable name")
	}
	return s.resolve(c, keyEnv)
}

func (s DecisionChoice) resolve(c *Config, keyEnv string) (string, Model, error) {
	var m Model
	if s.ID != "" && !decisionModelID.MatchString(s.ID) {
		return "", m, errors.New("invalid configuration model ID")
	}
	id := s.ID
	m.Protocol = "systemone"
	switch s.Provider {
	case "saved":
		if id == "" || s.URL != "" || s.Model != "" {
			return "", Model{}, errors.New("select a saved model by configuration ID only")
		}
		return id, Model{}, nil
	case "subq":
		if s.URL != "" || s.Model != "" && s.Model != SubQDecisionModel {
			return "", m, errors.New("the SubQ preset uses its fixed System One endpoint and subq-snap-1.3")
		}
		m.Model, m.URL, m.KeyEnv = SubQDecisionModel, "https://api.subq.ai/v1", "SUBQ_API_KEY"
		if id == "" {
			id = "subq/" + m.Model
		}
	case "local":
		m.Model = strings.TrimPrefix(s.Model, "ollama/")
		if !decisionModelID.MatchString(m.Model) {
			return "", m, errors.New("select an installed Ollama decision model")
		}
		if id == "" {
			id = "ollama/" + m.Model
		}
		m.Local = true
		m.URL = s.URL
		if m.URL == "" && c != nil {
			known := c.Models[id]
			if known.Local && (known.Protocol == "ollama" || known.DecisionOnly()) {
				m.URL = known.URL
			}
		}
		if m.URL == "" {
			m.URL = "http://127.0.0.1:11434"
			if directOllama("http://127.0.0.1:11435") {
				m.URL = "http://127.0.0.1:11435"
			}
		}
	case "systemone":
		if !decisionModelID.MatchString(s.Model) {
			return "", m, errors.New("select a System One model ID")
		}
		m.Model, m.URL, m.KeyEnv = s.Model, s.URL, keyEnv
		if id == "" {
			id = "systemone/" + m.Model
		}
	default:
		return "", m, errors.New("select a saved model, local Ollama, SubQ, or a System One service")
	}
	u, err := url.Parse(m.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !(u.Scheme == "https" || u.Scheme == "http" && IsLoopback(m.URL)) {
		return "", m, errors.New("the base URL must use HTTPS or literal loopback HTTP without credentials, query or fragment")
	}
	if m.Local && !IsLoopback(m.URL) {
		return "", m, errors.New("local Ollama requires a loopback IP")
	}
	m.URL = strings.TrimRight(u.String(), "/")
	// An existing binding is reusable only for its original protocol, endpoint,
	// model and locality. Browsers cannot attach it to a different destination.
	if c != nil && keyEnv == "" {
		known := c.Models[id]
		if sameDecisionEndpoint(known, m) {
			m.URL = known.URL
			if m.KeyEnv == "" || IsDecisionSecret(known.KeyEnv) {
				m.KeyEnv = known.KeyEnv
			}
		}
	}
	return id, m, nil
}

func sameDecisionEndpoint(a, b Model) bool {
	return a.Protocol == b.Protocol && a.Model == b.Model && strings.TrimRight(a.URL, "/") == strings.TrimRight(b.URL, "/") && a.Local == b.Local
}

func directOllama(base string) bool {
	c := http.Client{Timeout: 350 * time.Millisecond, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	res, e := c.Get(base + "/api/version")
	if e != nil {
		return false
	}
	defer res.Body.Close()
	var v struct{ Version string }
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&v) == nil && v.Version != ""
}
