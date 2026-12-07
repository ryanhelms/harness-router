package ui

import (
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/telemetry"
)

//go:embed public
var assets embed.FS

const (
	cookieName      = "harness_router_ui"
	ticketLifetime  = time.Minute
	sessionLifetime = 8 * time.Hour
)

type credentials struct {
	mu       sync.Mutex
	tickets  map[[32]byte]time.Time
	sessions map[[32]byte]time.Time
}

func token() (string, error) {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}
func prune(entries map[[32]byte]time.Time, now time.Time) {
	for key, expiry := range entries {
		if !expiry.After(now) {
			delete(entries, key)
		}
	}
}
func (c *credentials) mint() (string, error) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	prune(c.tickets, now)
	if len(c.tickets) >= 256 {
		return "", errors.New("too many pending UI tickets")
	}
	t, err := token()
	if err == nil {
		c.tickets[sha256.Sum256([]byte(t))] = now.Add(ticketLifetime)
	}
	return t, err
}
func (c *credentials) exchange(ticket string) (string, bool) {
	if len(ticket) != 64 {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	k := sha256.Sum256([]byte(ticket))
	expiry, ok := c.tickets[k]
	delete(c.tickets, k)
	if !ok || !expiry.After(now) {
		return "", false
	}
	prune(c.sessions, now)
	if len(c.sessions) >= 256 {
		return "", false
	}
	s, err := token()
	if err != nil {
		return "", false
	}
	c.sessions[sha256.Sum256([]byte(s))] = now.Add(sessionLifetime)
	return s, true
}
func (c *credentials) session(r *http.Request) (time.Time, bool) {
	s, err := r.Cookie(cookieName)
	if err != nil || len(s.Value) != 64 {
		return time.Time{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k := sha256.Sum256([]byte(s.Value))
	expiry, ok := c.sessions[k]
	if ok && !expiry.After(time.Now()) {
		delete(c.sessions, k)
		ok = false
	}
	return expiry, ok
}

type Server struct {
	routing   *config.Store
	home      string
	devRoot   string
	store     *telemetry.Store
	timeoutMS func() int
	auth      credentials
}

func New(store *telemetry.Store, timeoutMS func() int) *Server {
	return &Server{store: store, timeoutMS: timeoutMS, auth: credentials{tickets: make(map[[32]byte]time.Time), sessions: make(map[[32]byte]time.Time)}}
}

// WithRouting connects the dashboard editor to the live ingress configuration.
func (s *Server) WithRouting(store *config.Store, home string) *Server {
	s.routing, s.home = store, home
	return s
}

// Handles identifies dashboard endpoints before the proxy's bearer-token check.
func Handles(p string) bool {
	switch p {
	case "/", "/index.html", "/app.js", "/style.css", "/routing.html", "/routing.js", "/routing.css", "/_router/ui/exchange", "/_router/dev/revision":
		return true
	}
	return strings.HasPrefix(p, "/api/")
}

func (s *Server) MintTicket() (string, error) { return s.auth.mint() }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
	switch r.URL.Path {
	case "/", "/index.html", "/app.js", "/style.css", "/routing.html", "/routing.js", "/routing.css":
		// This public login shell exchanges the fragment ticket before loading
		// any directory, backend name or decision. It contains no user data.
		if !method(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		file := strings.TrimPrefix(r.URL.Path, "/")
		if file == "" {
			file = "index.html"
		}
		b, err := s.asset(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ct := map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8"}
		w.Header().Set("Content-Type", ct[path.Ext(file)])
		if r.Method != http.MethodHead {
			w.Write(b)
		}
	case "/_router/dev/revision":
		if s.devRoot == "" {
			http.NotFound(w, r)
			return
		}
		if !method(w, r, http.MethodGet) {
			return
		}
		if _, ok := s.auth.session(r); !ok {
			http.Error(w, "UI session required", 401)
			return
		}
		rev, err := s.revision()
		if err != nil {
			http.Error(w, "Could not read development assets", 503)
			return
		}
		writeJSON(w, map[string]string{"revision": rev})
	case "/_router/ui/exchange":
		if !method(w, r, http.MethodPost) {
			return
		}
		s.exchange(w, r)
	case "/api/routing", "/api/routing/preview":
		s.serveRouting(w, r)
	case "/api/paths", "/api/metrics", "/api/events/stream":
		if !method(w, r, http.MethodGet) {
			return
		}
		expiry, ok := s.auth.session(r)
		if !ok {
			http.Error(w, "Open the dashboard with harness-router ui", http.StatusUnauthorized)
			return
		}
		f, err := telemetry.ParseFilter(r.URL.Query())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/paths":
			paths, err := s.store.Paths(r.Context(), f)
			if err != nil {
				http.Error(w, "Could not read paths", http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, map[string]any{"paths": paths})
		case "/api/metrics":
			s.metrics(w, r, f)
		case "/api/events/stream":
			s.stream(w, r, f, expiry)
		}
	default:
		http.NotFound(w, r)
	}
}
func (s *Server) metrics(w http.ResponseWriter, r *http.Request, f telemetry.Filter) {
	timeout := 1500
	if s.timeoutMS != nil {
		timeout = s.timeoutMS()
	}
	w.Header().Set("Content-Type", "application/json")
	first := true
	begin := func() error {
		_, err := fmt.Fprintf(w, `{"decision_timeout_ms":%d,"dropped":%d,"events":[`, timeout, s.store.Dropped())
		return err
	}
	err := s.store.Walk(r.Context(), f, func(row json.RawMessage) error {
		if first {
			first = false
			if err := begin(); err != nil {
				return err
			}
		} else if _, err := io.WriteString(w, ","); err != nil {
			return err
		}
		_, err := w.Write(row)
		return err
	})
	if err != nil {
		if first {
			http.Error(w, "Could not read metrics", http.StatusServiceUnavailable)
			return
		}
		// The headers have been sent; let fetch reject the incomplete snapshot.
		panic(http.ErrAbortHandler)
	}
	if first {
		if err := begin(); err != nil {
			return
		}
	}
	io.WriteString(w, "]}")
}
func method(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	return false
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	// Browsers send Origin on POST. Reject cross-origin redemption independent
	// of SameSite, including another service on the same localhost hostname.
	if len(r.Header.Values("Origin")) > 0 && !sameOrigin(r) {
		http.Error(w, "Origin denied", http.StatusForbidden)
		return
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "application/json" {
		http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var req struct {
		Ticket string `json:"ticket"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid ticket request", http.StatusBadRequest)
		return
	}
	session, ok := s.auth.exchange(req.Ticket)
	if !ok {
		http.Error(w, "Ticket expired or unavailable", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: session, HttpOnly: true, Secure: r.TLS != nil, Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: int(sessionLifetime.Seconds())})
	writeJSON(w, map[string]bool{"ok": true})
}
func (s *Server) stream(w http.ResponseWriter, r *http.Request, f telemetry.Filter, expires time.Time) {
	ch, unsubscribe := s.store.Subscribe(f)
	defer unsubscribe()
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	deadline := time.NewTimer(time.Until(expires))
	defer deadline.Stop()
	// Flush before waiting so clients can switch from initial loading to live.
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	if err := controller.Flush(); err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			return
		case <-heartbeat.C:
			controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil {
				return
			}
		case e, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(e)
			if err != nil {
				return
			}
			controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err = fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
		}
		if err := controller.Flush(); err != nil {
			return
		}
		controller.SetWriteDeadline(time.Time{})
	}
}
