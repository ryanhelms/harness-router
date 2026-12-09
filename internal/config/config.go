package config

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

// DecisionOnly models answer typed System One questions. They do not
// generate assistant messages for a routing tier or work rule.
func (m Model) DecisionOnly() bool { return m.Protocol == "systemone" }

type Config struct {
	WorkTypes               []WorkType                   `yaml:"work_types,omitempty" json:"-"`
	Models                  map[string]Model             `yaml:"models"`
	RoutingMode             string                       `yaml:"routing_mode,omitempty" json:"-"`
	Tiers                   map[string][]string          `yaml:"tiers"`
	Decision                []string                     `yaml:"decision_models"`
	DecisionTimeout         int                          `yaml:"decision_timeout_ms"`
	WorkTypeMargin          float64                      `yaml:"work_type_margin"`
	Confidence              float64                      `yaml:"min_confidence"`
	CacheTokens             int                          `yaml:"cache_stickiness_tokens"`
	LargeTokens             int                          `yaml:"large_context_tokens"`
	Stickiness              string                       `yaml:"stickiness"`
	PrivatePaths            []string                     `yaml:"private_paths"`
	Rules                   []Rule                       `yaml:"rules,omitempty" json:"rules,omitempty"`
	WorkspaceOverrides      map[string]WorkspaceOverride `yaml:"workspace_overrides,omitempty" json:"-"`
	Plugins                 Plugins                      `yaml:"plugins,omitempty" json:"-"`
	workspaceConfigs        map[string]*Config
	publishedRevision       string
	setupVerified           bool
	privatePathDeclarations []string
	DecisionPrompt          string `yaml:"decision_prompt,omitempty"`
	Port80                  bool   `yaml:"port_80"`
	Mirror                  bool   `yaml:"jsonl_mirror"`
}

func Defaults() *Config {
	id := "ollama/qwen2.5:1.5b"
	tiers := map[string][]string{}
	for _, t := range []string{"default", "trivial", "coding", "reasoning", "large_context", "private"} {
		tiers[t] = []string{id}
	}
	return &Config{Models: map[string]Model{id: {URL: "http://127.0.0.1:11434", Model: "qwen2.5:1.5b", Protocol: "ollama", Local: true, Tools: true, MaxContext: 32768, KeepAlive: "30m"}}, Tiers: tiers, Decision: []string{id}, DecisionTimeout: 1500, Confidence: .65, WorkTypeMargin: .05, CacheTokens: 2048, LargeTokens: 16000, Stickiness: "session"}
}

// Unconfigured is the dashboard's initial, locked policy. Choosing a
// decision model and configuring generation are independent operator actions.
func Unconfigured() *Config {
	c := Defaults()
	c.Models = map[string]Model{}
	c.Decision = []string{}
	for tier := range c.Tiers {
		c.Tiers[tier] = []string{}
	}
	return c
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
	return c.validateAndPrepare(false)
}

func (c *Config) validateBaseline() error {
	if len(c.Models) == 0 && (c.Models == nil || c.Tiers == nil || c.TierFirst() || len(c.Decision) != 0 || len(c.Rules) != 0) {
		return errors.New("an unconfigured router requires an empty models mapping, tiers and no selected decisions or rules")
	}
	if c.TierFirst() && len(c.Tiers["default"]) == 0 {
		return errors.New("tier_first needs a nonempty default tier")
	}
	for id, m := range c.Models {
		switch m.Capability() {
		case Unavailable:
			// A reserved first-party generator whose plugin is not linked is
			// kept but never eligible. Any other shape falls through to the
			// endpoint and protocol checks below, which reject it.
			if reservedUnavailable(id, m) {
				continue
			}
		case ImageGeneration:
			if g, ok := RegisteredGeneratorModel(id); !ok || g.Capability != ImageGeneration || m != g.Model() {
				return errors.New("image models use only their registered local worker definition")
			}
			continue
		}
		u, e := url.Parse(m.URL)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || m.Model == "" || m.MaxContext < 0 || !m.DecisionOnly() && m.MaxContext == 0 {
			return fmt.Errorf("invalid endpoint or capabilities for %s", id)
		}
		if m.DecisionOnly() && !IsLoopback(m.URL) && u.Scheme != "https" {
			return fmt.Errorf("remote System One backend %q requires HTTPS", id)
		}
		switch m.Protocol {
		case "chat", "anthropic", "responses", "gemini", "ollama", "systemone":
		default:
			return fmt.Errorf("unknown protocol for %s", id)
		}
		if m.Local && (m.Protocol == "ollama" || m.DecisionOnly()) && (strings.HasSuffix(strings.ToLower(m.Model), ":cloud") || strings.HasSuffix(strings.ToLower(m.Model), "-cloud")) {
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
			if m.Capability() != TextGeneration {
				return fmt.Errorf("tier %q requires a text generation backend; %q cannot handle text", tier, id)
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
	if math.IsNaN(c.WorkTypeMargin) || c.WorkTypeMargin < 0 || c.WorkTypeMargin > 1 || c.DecisionTimeout <= 0 || math.IsNaN(c.Confidence) || c.Confidence < 0 || c.Confidence > 1 || c.CacheTokens < 0 || c.LargeTokens <= 0 || (c.Stickiness != "session" && c.Stickiness != "turn") {
		return errors.New("invalid routing thresholds or stickiness")
	}
	switch c.RoutingMode {
	case "", "provider_first", "tier_first":
	default:
		return errors.New("routing_mode must be provider_first or tier_first")
	}
	if err := c.validateWorkTypes(); err != nil {
		return err
	}
	if err := c.Plugins.Validate(); err != nil {
		return err
	}
	return c.validateRules()
}

// TierFirst opts into the gateway's tier-first routing policy. Omitted
// routing_mode and explicit provider_first both preserve native execution.
func (c *Config) TierFirst() bool {
	return c.RoutingMode == "tier_first"
}

// ValidateDecisionSelection is deliberately separate from YAML validation.
// An existing provider-first configuration with a chat classifier must still
// load so the operator can inspect it and select a System One replacement.
func (c *Config) ValidateDecisionSelection() error {
	if c == nil || len(c.Decision) == 0 {
		return errors.New("select at least one decision model")
	}
	for _, id := range c.Decision {
		m, ok := c.Models[id]
		if !ok {
			return fmt.Errorf("unknown decision backend %q", id)
		}
		if c.TierFirst() && m.Capability() != TextGeneration {
			return errors.New("tier_first uses a legacy tier classifier; select a generation-capable classifier in decision_models and run setup --current, or select provider_first for System One")
		}
		if !c.TierFirst() && !m.DecisionOnly() {
			return fmt.Errorf("provider_first needs a System One decision model; backend %q uses %q; select a local System One model or SubQ Snap with harness-router setup", id, m.Protocol)
		}
	}
	return nil
}

type Store struct {
	atomic.Pointer[Config]
	mu      sync.Mutex // Serialize configuration publication with disk reloads and editor saves.
	backend Backend    // nil uses FileBackend(home)
}

// Backend returns the store's policy backend. A zero-value Store, as the CLI
// and adapters build it, uses FileBackend(home).
func (s *Store) Backend(home string) Backend {
	if s != nil && s.backend != nil {
		return s.backend
	}
	return FileBackend(home)
}

// Revision identifies the immutable snapshot serving the current request.
func (c *Config) Revision() string {
	if c == nil {
		return ""
	}
	return c.publishedRevision
}
func (s *Store) publish(c *Config, raw []byte) {
	c.publishedRevision = revision(raw)
	for _, scope := range c.workspaceConfigs {
		scope.publishedRevision = c.publishedRevision
	}
	s.Store(c)
}
func (s *Store) Reload(home string) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		// Keep the last valid settings for diagnostics, but stop accepting
		// traffic when the on-disk policy cannot be validated.
		if err != nil {
			s.revokeActiveSetup()
		}
	}()
	doc, e := s.Backend(home).Read(context.Background(), PolicyKey)
	if e != nil {
		return e
	}
	b := doc.Raw
	c, e := decodeConfig(b)
	if e != nil {
		return e
	}
	c.setSetupVerified(CheckSetup(home, c) == nil)
	s.publish(c, b)
	return nil
}

func decodeConfig(b []byte) (*Config, error) {
	return decodeConfigWithRoots(b, nil, false)
}

// Editor endpoints only read the daemon's config file. The active daemon
// resolved privacy roots on startup or reload; new declarations must go
// through that same fail-closed reload before the editor can publish them.
func (s *Store) decodeEditorConfig(b []byte) (*Config, error) {
	c, err := decodeConfigWithRoots(b, s.Load(), true)
	if err != nil {
		return nil, errors.New("routing configuration unavailable until successful reload")
	}
	active := s.Load()
	c.setSetupVerified(active != nil && active.setupVerified && setupFingerprint(active) == setupFingerprint(c))
	return c, nil
}

func decodeConfigWithRoots(b []byte, active *Config, editor bool) (*Config, error) {
	c := Defaults()
	c.Models = nil
	c.Tiers = nil
	c.Decision = nil
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if e := d.Decode(c); e != nil {
		return nil, e
	}
	c.privatePathDeclarations = slices.Clone(c.PrivatePaths)
	if editor {
		if active == nil {
			if len(c.PrivatePaths) != 0 {
				return nil, errors.New("privacy configuration has not been loaded")
			}
		} else if !slices.Equal(c.PrivatePaths, active.privatePathDeclarations) {
			return nil, errors.New("privacy declarations require reload")
		} else {
			c.PrivatePaths = slices.Clone(active.PrivatePaths)
		}
	} else if err := c.resolvePrivatePaths(); err != nil {
		return nil, err
	}
	if e := c.validateAndPrepare(true); e != nil {
		return nil, e
	}
	return c, nil
}

func (c *Config) resolvePrivatePaths() error {
	for i, p := range c.PrivatePaths {
		if p == "~" || strings.HasPrefix(p, "~/") {
			h, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			p = filepath.Join(h, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
		if !filepath.IsAbs(p) {
			return errors.New("private_paths must use absolute paths")
		}
		clean, err := filepath.EvalSymlinks(p)
		if err != nil {
			return fmt.Errorf("resolve private path %q: %w", p, err)
		}
		c.PrivatePaths[i] = clean
	}
	return nil
}
func Within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	r, e := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
