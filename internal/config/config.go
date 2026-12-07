package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

type Model struct {
	URL        string `yaml:"url"`
	Model      string `yaml:"model"`
	Protocol   string `yaml:"protocol"`
	KeyEnv     string `yaml:"key_env,omitempty"`
	Local      bool   `yaml:"local,omitempty"`
	Tools      bool   `yaml:"tools"`
	Vision     bool   `yaml:"vision"`
	Reasoning  bool   `yaml:"reasoning"`
	MaxContext int    `yaml:"max_context"`
	KeepAlive  string `yaml:"keep_alive,omitempty"`
}
type Config struct {
	Models          map[string]Model    `yaml:"models"`
	Tiers           map[string][]string `yaml:"tiers"`
	Decision        []string            `yaml:"decision_models"`
	DecisionTimeout int                 `yaml:"decision_timeout_ms"`
	Confidence      float64             `yaml:"min_confidence"`
	CacheTokens     int                 `yaml:"cache_stickiness_tokens"`
	LargeTokens     int                 `yaml:"large_context_tokens"`
	Stickiness      string              `yaml:"stickiness"`
	PrivatePaths    []string            `yaml:"private_paths"`
	Rules           []Rule              `yaml:"rules,omitempty" json:"rules,omitempty"`
	DecisionPrompt  string              `yaml:"decision_prompt,omitempty"`
	Port80          bool                `yaml:"port_80"`
	Mirror          bool                `yaml:"jsonl_mirror"`
}

func Defaults() *Config {
	id := "ollama/qwen2.5:1.5b"
	tiers := map[string][]string{}
	for _, t := range []string{"default", "trivial", "coding", "reasoning", "large_context", "private"} {
		tiers[t] = []string{id}
	}
	return &Config{Models: map[string]Model{id: {URL: "http://127.0.0.1:11434", Model: "qwen2.5:1.5b", Protocol: "ollama", Local: true, Tools: true, MaxContext: 32768, KeepAlive: "30m"}}, Tiers: tiers, Decision: []string{id}, DecisionTimeout: 1500, Confidence: .65, CacheTokens: 2048, LargeTokens: 16000, Stickiness: "session"}
}
func Home() string {
	if v := os.Getenv("HARNESS_ROUTER_HOME"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".harness-router")
}
func Token() string { return os.Getenv("HARNESS_ROUTER_TOKEN") }
func Random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func SecretFile(path string) error {
	s, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !s.Mode().IsRegular() || (runtime.GOOS != "windows" && s.Mode().Perm()&0077 != 0) {
		return fmt.Errorf("%s must be a private regular file (0600)", path)
	}
	return nil
}
func LoadEnv(home string) error {
	p := filepath.Join(home, ".env")
	if e := SecretFile(p); os.IsNotExist(e) {
		return nil
	} else if e != nil {
		return e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return errors.New("invalid .env assignment")
		}
		if _, set := os.LookupEnv(k); !set {
			if e = os.Setenv(k, strings.Trim(v, "\"'")); e != nil {
				return e
			}
		}
	}
	return nil
}
func Atomic(path string, b []byte, mode os.FileMode) error {
	return atomicChecked(path, b, mode, nil)
}

func atomicChecked(path string, b []byte, mode os.FileMode, check func() error) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".router-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if check != nil {
		if e := check(); e != nil {
			return e
		}
	}
	return os.Rename(f.Name(), path)
}
func IsLoopback(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
func (c *Config) Validate() error {
	if len(c.Models) == 0 || len(c.Tiers["default"]) == 0 {
		return errors.New("models and default tier are required")
	}
	for id, m := range c.Models {
		u, e := url.Parse(m.URL)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || m.Model == "" || m.MaxContext <= 0 {
			return fmt.Errorf("invalid endpoint or capabilities for %s", id)
		}
		switch m.Protocol {
		case "chat", "anthropic", "responses", "gemini", "ollama":
		default:
			return fmt.Errorf("unknown protocol for %s", id)
		}
		if m.Local && m.Protocol == "ollama" && (strings.HasSuffix(strings.ToLower(m.Model), ":cloud") || strings.HasSuffix(strings.ToLower(m.Model), "-cloud")) {
			return fmt.Errorf("local backend %s references a cloud model", id)
		}
		if m.Local && !IsLoopback(m.URL) {
			return fmt.Errorf("local backend %s requires a literal loopback address", id)
		}
	}
	for tier, chain := range c.Tiers {
		for _, id := range chain {
			m, ok := c.Models[id]
			if !ok {
				return fmt.Errorf("unknown backend %s", id)
			}
			if tier == "private" && !m.Local {
				return fmt.Errorf("private tier references remote backend %s", id)
			}
		}
	}
	for _, id := range c.Decision {
		if _, ok := c.Models[id]; !ok {
			return fmt.Errorf("unknown decision backend %s", id)
		}
	}
	if c.DecisionTimeout <= 0 || c.Confidence < 0 || c.Confidence > 1 || c.CacheTokens < 0 || c.LargeTokens <= 0 || (c.Stickiness != "session" && c.Stickiness != "turn") {
		return errors.New("invalid routing thresholds or stickiness")
	}
	return c.validateRules()
}

type Store struct {
	atomic.Pointer[Config]
	mu sync.Mutex // Serialize configuration publication with disk reloads and editor saves.
}

func (s *Store) Reload(home string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, e := os.ReadFile(filepath.Join(home, "config.yaml"))
	if e != nil {
		return e
	}
	c, e := decodeConfig(b)
	if e != nil {
		return e
	}
	s.Store(c)
	return nil
}

func decodeConfig(b []byte) (*Config, error) {
	c := Defaults()
	c.Models = nil
	c.Tiers = nil
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if e := d.Decode(c); e != nil {
		return nil, e
	}
	for i, p := range c.PrivatePaths {
		if p == "~" || strings.HasPrefix(p, "~/") {
			h, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			p = filepath.Join(h, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
		if !filepath.IsAbs(p) {
			return nil, errors.New("private_paths must use absolute paths")
		}
		clean, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, fmt.Errorf("resolve private path %q: %w", p, err)
		}
		c.PrivatePaths[i] = clean
	}
	if e := c.Validate(); e != nil {
		return nil, e
	}
	c.PrepareRules()
	return c, nil
}
func Within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	r, e := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
