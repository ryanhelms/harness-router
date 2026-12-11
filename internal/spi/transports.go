package spi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Transport defines the Strategy interface for invoking a single SPI transport mechanism.
type Transport interface {
	Kind() TransportKind
	RequiresStrictPermissions() bool
	CheckHealth(desc ProviderDescriptor, r *PathResolver) error
	InvokeRaw(
		ctx context.Context,
		desc ProviderDescriptor,
		op string,
		params json.RawMessage,
		wireCtx WireRequestContext,
		r *PathResolver,
		timeout time.Duration,
	) (json.RawMessage, bool, error)
}

// TransportRegistry maps transport kinds to their Strategy implementations.
type TransportRegistry struct {
	drivers map[TransportKind]Transport
}

// NewDefaultTransportRegistry registers static, state, exec, and ipc transports.
func NewDefaultTransportRegistry() *TransportRegistry {
	reg := &TransportRegistry{drivers: map[TransportKind]Transport{}}
	reg.Register(&StaticTransport{})
	reg.Register(&StateTransport{})
	reg.Register(&ExecTransport{})
	reg.Register(&IPCTransport{})
	return reg
}

// Register adds or replaces a Transport strategy.
func (tr *TransportRegistry) Register(t Transport) {
	if tr == nil || t == nil {
		return
	}
	tr.drivers[t.Kind()] = t
}

// Get returns the Transport strategy for kind, if registered.
func (tr *TransportRegistry) Get(kind TransportKind) (Transport, bool) {
	if tr == nil {
		return nil, false
	}
	t, ok := tr.drivers[kind]
	return t, ok
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// StaticTransport serves declarative JSON payloads embedded in descriptor.Static or Transports.Static.
type StaticTransport struct{}

func (t *StaticTransport) Kind() TransportKind           { return TransportStatic }
func (t *StaticTransport) RequiresStrictPermissions() bool { return false }

func (t *StaticTransport) CheckHealth(desc ProviderDescriptor, _ *PathResolver) error {
	if staticConfig(desc) == nil {
		return errors.New("static transport not configured")
	}
	return nil
}

func staticConfig(desc ProviderDescriptor) map[string]json.RawMessage {
	if desc.Transport == TransportStatic && desc.Static != nil {
		return desc.Static
	}
	if desc.Transports != nil && desc.Transports.Static != nil {
		return desc.Transports.Static
	}
	return desc.Static
}

func (t *StaticTransport) InvokeRaw(
	_ context.Context,
	desc ProviderDescriptor,
	op string,
	params json.RawMessage,
	_ WireRequestContext,
	r *PathResolver,
	_ time.Duration,
) (json.RawMessage, bool, error) {
	cfg := staticConfig(desc)
	if cfg == nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: "static transport not configured"}
	}
	if raw, ok := cfg[op]; ok {
		return expandTildeJSON(raw, r), false, nil
	}
	if desc.Contract == "harness-discovery@1" {
		if detectRaw, ok := cfg["detect"]; ok {
			var detect HarnessDiscoveryDetectResult
			if json.Unmarshal(expandTildeJSON(detectRaw, r), &detect) == nil {
				switch op {
				case "resolve-homes":
					homes := make(map[string]string, len(detect.Harnesses))
					for id, info := range detect.Harnesses {
						if info.ConfigDir != nil && *info.ConfigDir != "" {
							homes[id] = *info.ConfigDir
						}
					}
					b, err := json.Marshal(HarnessDiscoveryResolveHomesResult{Homes: homes, UpdatedAt: detect.UpdatedAt})
					return b, false, err
				case "get-harness":
					var p HarnessDiscoveryGetHarnessParams
					_ = json.Unmarshal(params, &p)
					var found *HarnessDiscoveryInfo
					if h, exists := detect.Harnesses[p.ID]; exists {
						copyH := h
						found = &copyH
					}
					b, err := json.Marshal(HarnessDiscoveryGetHarnessResult{Harness: found})
					return b, false, err
				}
			}
		}
	}
	return nil, false, &WireError{
		Code:    ErrUnsupportedOp,
		Message: fmt.Sprintf("static provider %q has no entry for op %q", desc.ID, op),
	}
}

// StateTransport reads atomic JSON state projections (e.g. harness-detection registry.json).
type StateTransport struct{}

func (t *StateTransport) Kind() TransportKind           { return TransportState }
func (t *StateTransport) RequiresStrictPermissions() bool { return false }

func stateConfig(desc ProviderDescriptor) *StateTransportConfig {
	if desc.Transport == TransportState && desc.State != nil {
		return desc.State
	}
	if desc.Transports != nil && desc.Transports.State != nil {
		return desc.Transports.State
	}
	return desc.State
}

func (t *StateTransport) CheckHealth(desc ProviderDescriptor, r *PathResolver) error {
	cfg := stateConfig(desc)
	if cfg == nil {
		return errors.New("state transport not configured")
	}
	if cfg.RegistryFile != "" {
		p := r.ExpandTilde(cfg.RegistryFile)
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("state file missing: %s", p)
		}
	}
	return nil
}

func (t *StateTransport) InvokeRaw(
	_ context.Context,
	desc ProviderDescriptor,
	op string,
	params json.RawMessage,
	_ WireRequestContext,
	r *PathResolver,
	_ time.Duration,
) (json.RawMessage, bool, error) {
	cfg := stateConfig(desc)
	if cfg == nil || cfg.RegistryFile == "" {
		return nil, false, &WireError{Code: ErrUnavailable, Message: "state transport not configured", Retryable: true}
	}
	regFile := r.ExpandTilde(cfg.RegistryFile)
	st, err := os.Stat(regFile)
	if err != nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: fmt.Sprintf("state file missing: %s", regFile), Retryable: true}
	}
	stale := false
	if cfg.MaxStalenessMs > 0 && time.Since(st.ModTime()) > time.Duration(cfg.MaxStalenessMs)*time.Millisecond {
		stale = true
	}
	raw, err := os.ReadFile(regFile)
	if err != nil {
		return nil, stale, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	if desc.Contract == "harness-discovery@1" {
		return invokeDiscoveryState(op, params, raw, cfg, r, stale)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, stale, &WireError{Code: ErrInternal, Message: fmt.Sprintf("unreadable JSON state file %s", regFile)}
	}
	val, ok := fields[op]
	if !ok {
		return nil, stale, &WireError{Code: ErrUnsupportedOp, Message: fmt.Sprintf("state transport cannot satisfy op %q", op)}
	}
	return expandTildeJSON(val, r), stale, nil
}

func workspaceHash(repoRoot string) string {
	abs, err := filepath.Abs(repoRoot)
	if err != nil {
		abs = repoRoot
	}
	sum := sha256.Sum256([]byte(abs))
	return hex.EncodeToString(sum[:])[:12]
}

func invokeDiscoveryState(
	op string,
	params json.RawMessage,
	raw []byte,
	cfg *StateTransportConfig,
	r *PathResolver,
	stale bool,
) (json.RawMessage, bool, error) {
	var reg HarnessDiscoveryDetectResult
	if err := json.Unmarshal(expandTildeJSON(raw, r), &reg); err != nil {
		return nil, stale, &WireError{Code: ErrInternal, Message: "invalid harness-discovery state registry"}
	}
	if reg.Harnesses == nil {
		reg.Harnesses = map[string]HarnessDiscoveryInfo{}
	}
	switch op {
	case "detect":
		var p HarnessDiscoveryDetectParams
		if len(params) > 0 {
			_ = json.Unmarshal(params, &p)
		}
		if p.Scope == "project" && p.RepoRoot != nil && *p.RepoRoot != "" && cfg.WorkspacesDir != "" {
			wsPath := filepath.Join(r.ExpandTilde(cfg.WorkspacesDir), workspaceHash(*p.RepoRoot)+".json")
			if wsRaw, err := os.ReadFile(wsPath); err == nil {
				var ws HarnessDiscoveryDetectResult
				if json.Unmarshal(expandTildeJSON(wsRaw, r), &ws) == nil {
					for _, id := range ws.DetectedIDs {
						if !slices.Contains(reg.DetectedIDs, id) {
							reg.DetectedIDs = append(reg.DetectedIDs, id)
						}
					}
					for id, info := range ws.Harnesses {
						reg.Harnesses[id] = info
					}
				}
			}
		}
		b, err := json.Marshal(reg)
		return b, stale, err
	case "resolve-homes":
		homes := make(map[string]string, len(reg.Harnesses))
		for id, h := range reg.Harnesses {
			if h.ConfigDir != nil && *h.ConfigDir != "" {
				homes[id] = *h.ConfigDir
			}
		}
		b, err := json.Marshal(HarnessDiscoveryResolveHomesResult{Homes: homes, UpdatedAt: reg.UpdatedAt})
		return b, stale, err
	case "get-harness":
		var p HarnessDiscoveryGetHarnessParams
		if len(params) > 0 {
			_ = json.Unmarshal(params, &p)
		}
		var detail *HarnessDiscoveryInfo
		if cfg.HarnessesDir != "" && p.ID != "" && IsValidProviderID(p.ID) {
			detailPath := filepath.Join(r.ExpandTilde(cfg.HarnessesDir), p.ID+".json")
			if dRaw, err := os.ReadFile(detailPath); err == nil {
				var dInfo HarnessDiscoveryInfo
				if json.Unmarshal(expandTildeJSON(dRaw, r), &dInfo) == nil {
					detail = &dInfo
				}
			}
		}
		if detail == nil {
			if h, ok := reg.Harnesses[p.ID]; ok {
				copyH := h
				detail = &copyH
			}
		}
		b, err := json.Marshal(HarnessDiscoveryGetHarnessResult{Harness: detail})
		return b, stale, err
	default:
		return nil, stale, &WireError{Code: ErrUnsupportedOp, Message: fmt.Sprintf("state transport cannot satisfy op %q", op)}
	}
}

// ExecTransport executes an NDJSON wire-envelope subprocess provider.
type ExecTransport struct{}

func (t *ExecTransport) Kind() TransportKind           { return TransportExec }
func (t *ExecTransport) RequiresStrictPermissions() bool { return true }

func execConfig(desc ProviderDescriptor) *ExecTransportConfig {
	if desc.Transport == TransportExec && desc.Exec != nil {
		return desc.Exec
	}
	if desc.Transports != nil && desc.Transports.Exec != nil {
		return desc.Transports.Exec
	}
	return desc.Exec
}

func (t *ExecTransport) CheckHealth(desc ProviderDescriptor, r *PathResolver) error {
	cfg := execConfig(desc)
	if cfg == nil || cfg.Command == "" {
		return errors.New("exec command not configured")
	}
	cmdPath := r.ExpandTilde(cfg.Command)
	if filepath.IsAbs(cmdPath) {
		if _, err := os.Stat(cmdPath); err != nil {
			return fmt.Errorf("executable missing: %s", cmdPath)
		}
	}
	if len(cfg.Args) > 0 && filepath.IsAbs(cfg.Args[0]) {
		if _, err := os.Stat(cfg.Args[0]); err != nil {
			return fmt.Errorf("script missing: %s", cfg.Args[0])
		}
	}
	return nil
}

func (t *ExecTransport) InvokeRaw(
	ctx context.Context,
	desc ProviderDescriptor,
	op string,
	params json.RawMessage,
	wireCtx WireRequestContext,
	r *PathResolver,
	defaultTimeout time.Duration,
) (json.RawMessage, bool, error) {
	cfg := execConfig(desc)
	if cfg == nil || cfg.Command == "" {
		return nil, false, &WireError{Code: ErrUnavailable, Message: "exec transport not configured", Retryable: true}
	}
	timeout := defaultTimeout
	if cfg.TimeoutMs > 0 {
		timeout = time.Duration(cfg.TimeoutMs) * time.Millisecond
	}
	if timeout < 100*time.Millisecond {
		timeout = 100 * time.Millisecond
	}
	wireCtx.DeadlineMs = timeout.Milliseconds()
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	reqEnv := WireRequestEnvelope[json.RawMessage]{
		SPI:             Version,
		ID:              "req_" + randomHex(6),
		Contract:        desc.Contract,
		ContractVersion: desc.ContractVersion,
		Op:              op,
		Params:          params,
		Context:         wireCtx,
	}
	reqBytes, err := json.Marshal(reqEnv)
	if err != nil {
		return nil, false, &WireError{Code: ErrInternal, Message: err.Error()}
	}
	reqBytes = append(reqBytes, '\n')

	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(callCtx, r.ExpandTilde(cfg.Command), cfg.Args...)
	cmd.Stdin = bytes.NewReader(reqBytes)
	env := os.Environ()
	env = append(env, "HARNESS_SPI_VERSION="+Version)
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	cmd.WaitDelay = time.Second

	var stdout, stderr limitedBuffer
	stdout.max = 2 << 20
	stderr.max = 64 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return nil, false, &WireError{
			Code:      ErrTimeout,
			Message:   fmt.Sprintf("provider %q timed out after %s", desc.ID, timeout),
			Retryable: true,
		}
	}
	rawOut := strings.TrimSpace(stdout.String())
	if rawOut == "" {
		msg := fmt.Sprintf("provider %q exited (%v) with empty stdout", desc.ID, runErr)
		if s := strings.TrimSpace(stderr.String()); s != "" {
			msg += ": " + s
		}
		return nil, false, &WireError{Code: ErrUnavailable, Message: msg, Retryable: true}
	}
	return parseWireResponseLine(desc.ID, rawOut)
}

// IPCTransport invokes Unix domain socket or loopback HTTP/HTTPS SPI providers.
type IPCTransport struct{}

func (t *IPCTransport) Kind() TransportKind           { return TransportIPC }
func (t *IPCTransport) RequiresStrictPermissions() bool { return true }

func ipcConfig(desc ProviderDescriptor) *IPCTransportConfig {
	if desc.Transport == TransportIPC && desc.IPC != nil {
		return desc.IPC
	}
	if desc.Transports != nil && desc.Transports.IPC != nil {
		return desc.Transports.IPC
	}
	return desc.IPC
}

func (t *IPCTransport) CheckHealth(desc ProviderDescriptor, r *PathResolver) error {
	cfg := ipcConfig(desc)
	if cfg == nil {
		return errors.New("ipc transport not configured")
	}
	if cfg.Protocol == "unix" && cfg.SocketPath != "" {
		sp := r.ExpandTilde(cfg.SocketPath)
		if _, err := os.Stat(sp); err != nil {
			return fmt.Errorf("unix socket missing: %s", sp)
		}
	}
	return nil
}

func (t *IPCTransport) InvokeRaw(
	ctx context.Context,
	desc ProviderDescriptor,
	op string,
	params json.RawMessage,
	wireCtx WireRequestContext,
	r *PathResolver,
	defaultTimeout time.Duration,
) (json.RawMessage, bool, error) {
	cfg := ipcConfig(desc)
	if cfg == nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: "ipc transport not configured", Retryable: true}
	}
	timeout := defaultTimeout
	if cfg.TimeoutMs > 0 {
		timeout = time.Duration(cfg.TimeoutMs) * time.Millisecond
	}
	if timeout < 100*time.Millisecond {
		timeout = 100 * time.Millisecond
	}
	wireCtx.DeadlineMs = timeout.Milliseconds()
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	reqEnv := WireRequestEnvelope[json.RawMessage]{
		SPI:             Version,
		ID:              "req_" + randomHex(6),
		Contract:        desc.Contract,
		ContractVersion: desc.ContractVersion,
		Op:              op,
		Params:          params,
		Context:         wireCtx,
	}
	switch cfg.Protocol {
	case "unix":
		return invokeUnixSocket(ctx, desc.ID, r.ExpandTilde(cfg.SocketPath), reqEnv, timeout)
	case "http", "https":
		return invokeHTTP(ctx, desc.ID, cfg, reqEnv, r, timeout)
	default:
		return nil, false, &WireError{
			Code:    ErrInvalidRequest,
			Message: fmt.Sprintf("unsupported IPC protocol %q", cfg.Protocol),
		}
	}
}

func invokeUnixSocket(
	ctx context.Context,
	providerID, socketPath string,
	reqEnv WireRequestEnvelope[json.RawMessage],
	timeout time.Duration,
) (json.RawMessage, bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(callCtx, "unix", socketPath)
	if err != nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	defer conn.Close()
	if deadline, ok := callCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	reqBytes, err := json.Marshal(reqEnv)
	if err != nil {
		return nil, false, &WireError{Code: ErrInternal, Message: err.Error()}
	}
	reqBytes = append(reqBytes, '\n')
	if _, err := conn.Write(reqBytes); err != nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	reader := bufio.NewReader(io.LimitReader(conn, 2<<20))
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return nil, false, &WireError{Code: ErrTimeout, Message: "IPC socket timed out", Retryable: true}
		}
		return nil, false, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	return parseWireResponseLine(providerID, line)
}

func invokeHTTP(
	ctx context.Context,
	providerID string,
	cfg *IPCTransportConfig,
	reqEnv WireRequestEnvelope[json.RawMessage],
	r *PathResolver,
	timeout time.Duration,
) (json.RawMessage, bool, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false, &WireError{Code: ErrInvalidRequest, Message: "invalid IPC endpoint URL"}
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "127.0.0.1" || host == "::1" || host == "localhost"
	if u.Scheme == "http" && !loopback {
		return nil, false, &WireError{Code: ErrPermissionDenied, Message: "plaintext HTTP IPC only permitted on loopback"}
	}
	if u.Scheme == "https" && !loopback && !cfg.AllowRemoteHTTP {
		return nil, false, &WireError{Code: ErrPermissionDenied, Message: "remote HTTPS IPC requires allowRemoteHttps"}
	}
	body, err := json.Marshal(reqEnv)
	if err != nil {
		return nil, false, &WireError{Code: ErrInternal, Message: err.Error()}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, false, &WireError{Code: ErrInvalidRequest, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.TokenEnv != "" {
		if tok, ok := r.env(cfg.TokenEnv); ok && tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	} else if cfg.TokenFile != "" {
		if b, readErr := os.ReadFile(r.ExpandTilde(cfg.TokenFile)); readErr == nil {
			if tok := strings.TrimSpace(string(b)); tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
		}
	}
	client := http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, false, &WireError{Code: ErrUnavailable, Message: err.Error(), Retryable: true}
	}
	return parseWireResponseLine(providerID, string(data))
}

func parseWireResponseLine(providerID, rawOut string) (json.RawMessage, bool, error) {
	lines := strings.Split(strings.TrimSpace(rawOut), "\n")
	var last string
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			last = s
			break
		}
	}
	if last == "" {
		return nil, false, &WireError{Code: ErrSchemaMismatch, Message: fmt.Sprintf("empty wire response from %q", providerID)}
	}
	var env WireResponseEnvelope[json.RawMessage]
	if err := json.Unmarshal([]byte(last), &env); err != nil {
		return nil, false, &WireError{Code: ErrSchemaMismatch, Message: fmt.Sprintf("invalid JSON response from %q: %v", providerID, err)}
	}
	if !env.OK {
		if env.Error != nil {
			return nil, false, env.Error
		}
		return nil, false, &WireError{Code: ErrInternal, Message: fmt.Sprintf("provider %q returned ok=false", providerID)}
	}
	if env.Result == nil {
		return json.RawMessage("{}"), false, nil
	}
	return *env.Result, false, nil
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if rem := w.max - w.buf.Len(); rem > 0 {
		w.buf.Write(p[:min(len(p), rem)])
	}
	return len(p), nil
}

func (w *limitedBuffer) String() string { return w.buf.String() }

// expandTildeJSON expands string values starting with "~/" or "~\" recursively inside JSON.
func expandTildeJSON(raw json.RawMessage, r *PathResolver) json.RawMessage {
	if len(raw) == 0 || !bytes.ContainsRune(raw, '~') {
		return raw
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	expanded := expandAnyTilde(v, r)
	out, err := json.Marshal(expanded)
	if err != nil {
		return raw
	}
	return out
}

func expandAnyTilde(v any, r *PathResolver) any {
	switch x := v.(type) {
	case string:
		return r.ExpandTilde(x)
	case []any:
		for i, item := range x {
			x[i] = expandAnyTilde(item, r)
		}
		return x
	case map[string]any:
		for k, item := range x {
			x[k] = expandAnyTilde(item, r)
		}
		return x
	default:
		return v
	}
}
