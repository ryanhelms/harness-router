package ingress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/egress"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/ir"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/router"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/telemetry"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/ui"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Workspace struct {
	ID   string `json:"id"`
	Cwd  string `json:"cwd"`
	Repo string `json:"repo_root"`
}
type Server struct {
	history     *responseHistory
	debug       chan payload
	Config      *config.Store
	Engine      *router.Engine
	Client      *egress.Client
	Log         *telemetry.Store
	UI          *ui.Server
	Token, Home string
	Health      http.HandlerFunc
	OnStop      func()
	mu          sync.RWMutex
	contexts    map[string]Workspace
}

func New(c *config.Store, home, token string, log *telemetry.Store) *Server {
	cli := egress.New()
	return &Server{history: newHistory(), Config: c, Engine: router.New(cli), Client: cli, Log: log, UI: ui.New(log, func() int { return c.Load().DecisionTimeout }), Token: token, Home: home, contexts: map[string]Workspace{}}
}
func (s *Server) Close() { s.history.close() }

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, message string) {
	reply(w, status, ir.Object{"error": ir.Object{"message": message, "type": "router_error"}})
}
func validHost(raw string) bool {
	host := raw
	if strings.Contains(raw, ":") {
		h, port, e := net.SplitHostPort(raw)
		n, parseErr := strconv.ParseUint(port, 10, 16)
		if e != nil || parseErr != nil || n == 0 {
			return false
		}
		host = h
	}
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "harness-router.localhost":
		return true
	}
	return false
}
func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	got := ""
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		got = strings.TrimPrefix(a, "Bearer ")
	} else if a = r.Header.Get("x-api-key"); a != "" {
		got = a
	} else {
		got = r.Header.Get("x-goog-api-key")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}
func canonical(cwd string) (Workspace, error) {
	if !filepath.IsAbs(cwd) {
		return Workspace{}, errors.New("cwd must be absolute")
	}
	p, e := filepath.EvalSymlinks(filepath.Clean(cwd))
	if e != nil {
		return Workspace{}, errors.New("cwd cannot be resolved")
	}
	fi, e := os.Stat(p)
	if e != nil || !fi.IsDir() {
		return Workspace{}, errors.New("cwd must be a directory")
	}
	w := Workspace{Cwd: p}
	for d := p; ; d = filepath.Dir(d) {
		if _, e = os.Stat(filepath.Join(d, ".git")); e == nil {
			w.Repo = d
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return w, nil
}
func (s *Server) Register(cwd string) (Workspace, error) {
	v, e := canonical(cwd)
	if e != nil {
		return v, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, old := range s.contexts {
		if old.Cwd == v.Cwd {
			return old, nil
		}
	}
	if len(s.contexts) >= 16384 {
		return v, errors.New("workspace registry full")
	}
	v.ID = config.Random()[:20]
	s.contexts[v.ID] = v
	return v, nil
}
func (s *Server) location(r *http.Request) (string, string, Workspace, error) {
	p := r.URL.Path
	h := r.Header.Get("X-Harness-Id")
	w := Workspace{}
	if strings.HasPrefix(p, "/h/") {
		var ok bool
		h, p, ok = strings.Cut(p[3:], "/")
		if !ok || h == "" {
			return "", "", w, errors.New("invalid harness path")
		}
		p = "/" + p
		if strings.HasPrefix(p, "/w/") {
			id, rest, ok := strings.Cut(p[3:], "/")
			s.mu.RLock()
			v, exists := s.contexts[id]
			s.mu.RUnlock()
			if !ok || !exists {
				return "", "", w, errors.New("unknown workspace context")
			}
			p = "/" + rest
			w = v
		}
	}
	if h == "" {
		h = "unknown"
	}
	if len(h) > 96 {
		return "", "", w, errors.New("invalid harness id")
	}
	if path := r.Header.Get("X-Harness-Cwd"); path != "" {
		v, e := canonical(path)
		if e != nil {
			return "", "", w, e
		}
		if w.Cwd != "" && w.Cwd != v.Cwd {
			return "", "", w, errors.New("workspace context mismatch")
		}
		w = v
	}
	return p, h, w, nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !validHost(r.Host) {
		problem(w, 403, "unrecognized Host")
		return
	}
	p := r.URL.Path
	if p == "/health" && r.Method == "GET" {
		if s.Health != nil {
			s.Health(w, r)
		} else {
			reply(w, 200, ir.Object{"ok": true})
		}
		return
	}
	if p == "/" || strings.HasPrefix(p, "/api/") || p == "/app.js" || p == "/style.css" || (p == "/_router/ui/exchange" || p == "/_router/dev/revision") {
		s.UI.ServeHTTP(w, r)
		return
	}
	if !s.authorized(r) {
		problem(w, 401, "router token required")
		return
	}
	if strings.HasPrefix(p, "/_router/") {
		s.control(w, r)
		return
	}
	p, h, workspace, e := s.location(r)
	if e != nil {
		problem(w, 400, e.Error())
		return
	}
	cfg := s.Config.Load()
	if p == "/v1/models" && r.Method == "GET" {
		ids := map[string]bool{"auto": true}
		for k := range cfg.Tiers {
			ids[k] = true
		}
		for k := range cfg.Models {
			ids[k] = true
		}
		keys := make([]string, 0, len(ids))
		for k := range ids {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		data := []any{}
		for _, k := range keys {
			data = append(data, ir.Object{"id": k, "object": "model", "owned_by": "harness-router"})
		}
		reply(w, 200, ir.Object{"object": "list", "data": data})
		return
	}
	if r.Method != "POST" {
		problem(w, 405, "POST required")
		return
	}
	proto := ""
	model := ""
	count := false
	gemStream := false
	switch p {
	case "/v1/messages":
		proto = "anthropic"
	case "/v1/messages/count_tokens":
		proto = "anthropic"
		count = true
	case "/v1/chat/completions":
		proto = "chat"
	case "/v1/responses":
		proto = "responses"
	default:
		if strings.HasPrefix(p, "/v1beta/models/") {
			suffix := strings.TrimPrefix(p, "/v1beta/models/")
			index := strings.LastIndexByte(suffix, ':')
			m, op, ok := "", "", index > 0
			if ok {
				m, op = suffix[:index], suffix[index+1:]
			}
			if ok && (op == "streamGenerateContent" || op == "generateContent") {
				proto = "gemini"
				model = m
				gemStream = op == "streamGenerateContent"
			}
		}
	}
	if proto == "" {
		problem(w, 404, "unknown API route")
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if e != nil {
		problem(w, 413, "request exceeds 32 MiB")
		return
	}
	s.capture(proto, body)
	req, e := ir.Parse(proto, body, h, workspace.Cwd, workspace.Repo)
	if e != nil {
		problem(w, 400, e.Error())
		return
	}
	if proto == "gemini" {
		req.Model = model
		req.Stream = gemStream
	}
	s.proxy(w, r, req, cfg, count)
}
func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		problem(w, 405, "POST required")
		return
	}
	switch r.URL.Path {
	case "/_router/context":
		var q struct{ Cwd string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
			problem(w, 400, "invalid workspace")
			return
		}
		v, e := s.Register(q.Cwd)
		if e != nil {
			problem(w, 400, e.Error())
			return
		}
		reply(w, 200, v)
	case "/_router/ui/ticket":
		t, e := s.UI.MintTicket()
		if e != nil {
			problem(w, 500, "ticket creation failed")
			return
		}
		reply(w, 200, ir.Object{"ticket": t})
	case "/_router/reload":
		if e := s.Config.Reload(s.Home); e != nil {
			problem(w, 400, e.Error())
			return
		}
		reply(w, 200, ir.Object{"reloaded": true})
	case "/_router/stop":
		reply(w, 200, ir.Object{"stopping": true})
		if s.OnStop != nil {
			go s.OnStop()
		}
	case "/_router/test-route":
		var q struct{ Prompt, Cwd, Harness string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil {
			problem(w, 400, "invalid test prompt")
			return
		}
		wk := Workspace{}
		if q.Cwd != "" {
			var e error
			wk, e = canonical(q.Cwd)
			if e != nil {
				problem(w, 400, e.Error())
				return
			}
		}
		raw, _ := json.Marshal(ir.Object{"input": q.Prompt})
		req, _ := ir.Parse("responses", raw, q.Harness, wk.Cwd, wk.Repo)
		d := s.Engine.Route(r.Context(), s.Config.Load(), req)
		reply(w, 200, d)
	default:
		problem(w, 404, "unknown control route")
	}
}
func retryStatus(n int) bool { return n == 429 || n >= 500 }
func ms(t time.Time) float64 { return float64(time.Since(t).Nanoseconds()) / 1e6 }
func (s *Server) proxy(w http.ResponseWriter, httpReq *http.Request, r *ir.Request, c *config.Config, count bool) {
	started := time.Now()
	ctx := httpReq.Context()
	if count {
		s.count(w, ctx, c, r)
		return
	}
	var prior *priorTurn
	var err error
	r, prior, err = s.restorePrevious(ctx, r)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	finishHistory := s.history.begin(r)
	defer finishHistory()
	d := s.Engine.Route(ctx, c, r)
	upstreamStart := time.Now()
	ev := telemetry.Event{Timestamp: started.UTC(), Cwd: r.Cwd, RepoRoot: r.Repo, Harness: r.Harness, Stage: d.Stage, Tier: d.Tier, Confidence: d.Confidence, Reason: d.MetadataReason(), DecisionBackend: d.DecisionBackend, DecisionMS: d.DecisionMS, DecisionFallback: d.Fallback, Protocol: r.Protocol, Status: 503}
	defer func() { ev.DurationMS = ms(upstreamStart); s.Log.Record(ev) }()
	if len(d.Chain) == 0 {
		ev.PrivacyBlocked = d.Private
		problem(w, 503, "no compatible backend for "+d.Tier)
		return
	}
	for i, id := range d.Chain {
		if ctx.Err() != nil {
			return
		}
		if i > 0 {
			ev.Failovers++
		}
		ev.Backend = id
		m := c.Models[id]
		if d.Private {
			if err := s.Client.VerifyLocal(ctx, m); err != nil {
				ev.PrivacyBlocked = true
				continue
			}
		}
		attempt, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(120*time.Second, cancel)
		request, handoff := prior.wire(r, id, m)
		if prior == nil {
			handoff = i > 0 || s.Engine.Handoff(r, id)
		}
		resp, e := s.Client.Send(attempt, request, m, handoff, false)
		if e != nil {
			ev.Attempts = append(ev.Attempts, telemetry.Attempt{Backend: id, Reason: "Upstream connection or setup failed"})
			timer.Stop()
			cancel()
			continue
		}
		if retryStatus(resp.StatusCode) && i+1 < len(d.Chain) {
			ev.Attempts = append(ev.Attempts, telemetry.Attempt{Backend: id, Status: resp.StatusCode, Reason: "Retryable upstream status"})
			resp.Body.Close()
			timer.Stop()
			cancel()
			continue
		}
		if resp.StatusCode/100 != 2 {
			timer.Stop()
			resp.Body.Close()
			cancel()
			ev.Status = resp.StatusCode
			problem(w, resp.StatusCode, "upstream rejected request")
			return
		}
		reader := bufio.NewReaderSize(resp.Body, 8192)
		_, e = reader.Peek(1)
		timer.Stop()
		if e != nil {
			ev.Attempts = append(ev.Attempts, telemetry.Attempt{Backend: id, Reason: "Connection closed before first byte"})
			resp.Body.Close()
			cancel()
			continue
		}
		if !r.Stream {
			ev.TTFTMS = ms(upstreamStart)
		}
		ev.Status = resp.StatusCode
		source := egress.Wire(m)
		var u egress.Usage
		var responseID string
		var save func(string, func(io.Writer) error)
		if retained(r) {
			save = func(outputID string, write func(io.Writer) error) {
				if err := s.history.save(ctx, r, outputID, d, id, m, write); err != nil {
					w.Header().Set("X-Router-History", "unavailable")
				}
			}
		}
		saveJSON := func(outputID string, obj ir.Object) {
			if save != nil {
				save(outputID, func(dst io.Writer) error { return json.NewEncoder(dst).Encode(obj) })
			}
		}
		ct := resp.Header.Get("Content-Type")
		if r.Stream && strings.HasPrefix(ct, "text/event-stream") {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(resp.StatusCode)
			u, responseID, e = egress.RelayObserved(w, reader, source, r.Protocol, m.Model, save, func() { ev.TTFTMS = ms(upstreamStart) })
		} else {
			var data ir.Object
			e = json.NewDecoder(io.LimitReader(reader, 64<<20)).Decode(&data)
			if e == nil {
				a := egress.Decode(source, data)
				u = a.Usage
				responseID = a.ID
				if r.Stream {
					e = errors.New("upstream did not stream")
					problem(w, 502, e.Error())
				} else if source == r.Protocol {
					saveJSON(responseID, data)
					reply(w, resp.StatusCode, data)
				} else {
					var rendered ir.Object
					rendered, e = a.RenderChecked(r.Protocol, m.Model)
					if e != nil {
						problem(w, 502, "incompatible upstream response")
					} else {
						if id := ir.Str(rendered["id"]); id != "" {
							responseID = id
						} else if id := ir.Str(rendered["responseId"]); id != "" {
							responseID = id
						}
						if r.Protocol == "responses" {
							responseID = "resp_hr_" + config.Random()[:24]
							rendered["id"] = responseID
						}
						saveJSON(responseID, rendered)
						reply(w, resp.StatusCode, rendered)
					}
				}
			} else {
				problem(w, 502, "malformed upstream response")
			}
		}
		resp.Body.Close()
		cancel()
		ev.InputTokens = u.Input
		ev.CacheReadTokens = u.Cache
		ev.OutputTokens = u.Output
		if e != nil {
			ev.Status = 502
		} else {
			s.Engine.Commit(r, d, id, responseID, u.Cache)
		}
		return
	}
	ev.Status = 502
	problem(w, 502, "upstream unavailable before first byte")
}
func (s *Server) count(w http.ResponseWriter, ctx context.Context, c *config.Config, r *ir.Request) {
	// A native count must include the tool schema and chat template. Skip inference classification.
	copy := *r
	if c.Models[copy.Model].Model == "" && c.Tiers[copy.Model] == nil {
		copy.Model = "default"
	}
	d := s.Engine.Route(ctx, c, &copy)
	for _, id := range d.Chain {
		m := c.Models[id]
		var resp *http.Response
		var err error
		var value int
		if d.Private {
			if err := s.Client.VerifyLocal(ctx, m); err != nil {
				continue
			}
		}
		switch m.Protocol {
		case "anthropic":
			resp, err = s.Client.Send(ctx, r, m, false, true)
		case "responses":
			o, e := egress.Encode(r, m, false)
			if e != nil {
				continue
			}
			delete(o, "stream")
			resp, err = s.Client.Post(ctx, m, "/v1/responses/input_tokens", o)
		case "ollama", "chat":
			o, e := egress.Encode(r, m, false)
			if e != nil {
				continue
			}
			o["stream"] = false
			o["max_tokens"] = 1
			resp, err = s.Client.Post(ctx, m, "/v1/chat/completions", o)
		case "gemini":
			o, e := egress.Encode(r, m, false)
			if e != nil {
				continue
			}
			o["model"] = "models/" + m.Model
			resp, err = s.Client.Post(ctx, m, "/v1beta/models/"+m.Model+":countTokens", ir.Object{"generateContentRequest": o})
		default:
			continue
		}
		if err != nil {
			continue
		}
		var data ir.Object
		e := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data)
		resp.Body.Close()
		if e != nil || resp.StatusCode/100 != 2 {
			continue
		}
		switch m.Protocol {
		case "ollama", "chat":
			value = ir.Num(ir.Obj(data["usage"])["prompt_tokens"])
		case "gemini":
			value = ir.Num(data["totalTokens"])
		default:
			value = ir.Num(data["input_tokens"])
		}
		if value > 0 {
			reply(w, 200, ir.Object{"input_tokens": value})
			return
		}
	}
	problem(w, 503, "no compatible provider token counter")
}
func Control(ctx context.Context, base, token, path string, v any, dest any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+path, bytes.NewReader(raw))
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	cl := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := cl.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("router control API returned %s", resp.Status)
	}
	if dest != nil {
		return json.NewDecoder(resp.Body).Decode(dest)
	}
	return nil
}
