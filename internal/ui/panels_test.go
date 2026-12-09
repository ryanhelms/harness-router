package ui

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
)

const panelTestToken = "panel-test-daemon-token"

// seen records what a panel handler received.
type seen struct {
	calls  int
	method string
	path   string
	header http.Header
}

func (p *seen) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.calls++
	p.method, p.path, p.header = r.Method, r.URL.Path, r.Header.Clone()
	w.Header().Set("Content-Security-Policy", "default-src *")
	w.Header().Set("Set-Cookie", "stolen=1")
	writeJSON(w, map[string]string{"workspace": r.Header.Get(PanelWorkspaceHeader)})
}

func testPanel(plugin string, receipts bool, h http.Handler) Panel {
	meta := uipanelv1.DescribeReply{
		ID: "main", Title: "Test panel", Element: plugin + "-panel", Module: "panel.js",
		Assets: []uipanelv1.AssetName{"panel.js", "panel.css", "page.html"},
	}
	if receipts {
		meta.ReceiptRead = &receipts
	}
	return Panel{Plugin: plugin, Meta: meta, Handler: h, Assets: fstest.MapFS{
		"panel.js":   {Data: []byte("customElements.define('x-y', class extends HTMLElement {});")},
		"panel.css":  {Data: []byte("x-y{display:block}")},
		"page.html":  {Data: []byte("<!doctype html>")},
		"secret.txt": {Data: []byte("not listed")},
	}}
}

// withSession adds a fresh workspace session to r.
func withSession(t *testing.T, s *Server, r *http.Request, workspace string) {
	t.Helper()
	ticket, err := s.MintTicket(workspace)
	if err != nil {
		t.Fatal(err)
	}
	cookie, view, ok := s.auth.exchange(ticket)
	if !ok {
		t.Fatal("exchange")
	}
	r.Header.Set("X-Harness-Router-View", view)
	r.AddCookie(&http.Cookie{Name: viewCookieName(sha256.Sum256([]byte(view))), Value: cookie})
}

func serve(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func canonical(t *testing.T, dir string) string {
	t.Helper()
	c, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPanelStaticAllowlist(t *testing.T) {
	s := New(nil, nil)
	if err := s.RegisterPanels(testPanel("demo", false, &seen{})); err != nil {
		t.Fatal(err)
	}
	shell := serve(s, httptest.NewRequest(http.MethodGet, "/", nil))
	for path, ct := range map[string]string{
		"/plugins/demo/panel.js":  "text/javascript; charset=utf-8",
		"/plugins/demo/panel.css": "text/css; charset=utf-8",
		"/plugins/demo/page.html": "text/html; charset=utf-8",
	} {
		w := serve(s, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != ct {
			t.Fatalf("%s: %d %q", path, w.Code, w.Header().Get("Content-Type"))
		}
		for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Cache-Control", "Referrer-Policy"} {
			if got, want := w.Header().Values(h), shell.Header().Values(h); len(got) != 1 || got[0] != want[0] {
				t.Fatalf("%s %s: %q, want %q", path, h, got, want)
			}
		}
	}
	if w := serve(s, httptest.NewRequest(http.MethodHead, "/plugins/demo/panel.js", nil)); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD", w.Code, w.Body.Len())
	}
	if w := serve(s, httptest.NewRequest(http.MethodPost, "/plugins/demo/panel.js", nil)); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("POST", w.Code)
	}
	for _, raw := range []string{
		"/plugins/demo/secret.txt", // in the FS, not in assets
		"/plugins/demo/missing.js",
		"/plugins/demo/",
		"/plugins/demo",
		"/plugins/",
		"/plugins/demo/../demo/panel.js",
		"/plugins/demo/..",
		"/plugins/demo/%2e%2e",
		"/plugins/demo/%2e%2e%2fpanel.js",
		"/plugins/demo/a%2Fpanel.js",
		"/plugins/demo/panel.js%00",
		"/plugins/demo//etc/passwd",
		"/plugins/demo/%2Fetc%2Fpasswd",
		"/plugins/demo/sub/panel.js",
		"/plugins/demo/panel.js/",
		"/plugins/other/panel.js",
		"/plugins/DEMO/panel.js",
		"/plugins/demo/PANEL.JS",
		"/plugins/demo/.%2fpanel.js",
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		r.URL = u
		if w := serve(s, r); w.Code != 404 {
			t.Fatalf("%s: %d %s", raw, w.Code, w.Body)
		}
	}
	if !Handles("/plugins/demo/panel.js") || !Handles("/api/plugins") || !Handles("/api/plugins/demo/x") {
		t.Fatal("panel paths are not dashboard paths")
	}
}

func TestPanelRegistrationFailsClosed(t *testing.T) {
	bad := map[string]func(*Panel){
		"kernel ID":         func(p *Panel) { p.Plugin = "kernel" },
		"invalid ID":        func(p *Panel) { p.Plugin = "../x" },
		"module not listed": func(p *Panel) { p.Meta.Module = "other.js" },
		"missing asset":     func(p *Panel) { p.Meta.Assets = append(p.Meta.Assets, "gone.js") },
		"unknown type":      func(p *Panel) { p.Meta.Assets = append(p.Meta.Assets, "secret.txt") },
		"invalid metadata":  func(p *Panel) { p.Meta.Element = "nohyphen" },
		"no handler":        func(p *Panel) { p.Handler = nil },
		"no assets":         func(p *Panel) { p.Assets = nil },
		"nested asset":      func(p *Panel) { p.Meta.Assets = append(p.Meta.Assets, "a/b.js") },
	}
	for name, edit := range bad {
		p := testPanel("demo", false, &seen{})
		edit(&p)
		if err := New(nil, nil).RegisterPanels(p); err == nil {
			t.Fatal(name, "registered")
		}
	}
	dir := testPanel("demo", false, &seen{})
	dir.Assets.(fstest.MapFS)["sub.js/x"] = &fstest.MapFile{Data: []byte("x")}
	dir.Meta.Assets = append(dir.Meta.Assets, "sub.js")
	if err := New(nil, nil).RegisterPanels(dir); err == nil {
		t.Fatal("directory asset registered")
	}
	a, b := testPanel("demo", false, &seen{}), testPanel("other", false, &seen{})
	b.Meta.Element = a.Meta.Element
	s := New(nil, nil)
	if err := s.RegisterPanels(a, b); err == nil {
		t.Fatal("duplicate element registered")
	}
	if err := s.RegisterPanels(a, testPanel("demo", false, &seen{})); err == nil {
		t.Fatal("duplicate plugin registered")
	}
	if w := serve(s, httptest.NewRequest(http.MethodGet, "/plugins/demo/panel.js", nil)); w.Code != 404 {
		t.Fatal("a refused registration left a panel", w.Code)
	}
}

func TestPanelAPIRequiresSessionAndHidesCredentials(t *testing.T) {
	s, _, host, _ := testDashboard(t)
	s.WithExecution(nil, nil, panelTestToken)
	h := &seen{}
	if err := s.RegisterPanels(testPanel("demo", false, h)); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/plugins/demo/items", nil)
	w := serve(s, r)
	routing := serve(s, httptest.NewRequest(http.MethodGet, "/api/routing", nil))
	if w.Code != 401 || w.Body.String() != routing.Body.String() || w.Header().Get("Content-Type") != routing.Header().Get("Content-Type") || h.calls != 0 {
		t.Fatalf("no session: %d %s", w.Code, w.Body)
	}
	workspace := canonical(t, t.TempDir())
	r = httptest.NewRequest(http.MethodGet, "/api/plugins/demo/items?page=2", nil)
	withSession(t, s, r, workspace)
	r.Header.Set("Authorization", "Bearer "+panelTestToken)
	r.Header.Set("Proxy-Authorization", "Bearer "+panelTestToken)
	r.Header.Set(PanelWorkspaceHeader, "/forged")
	r.Header.Set(PanelResourceHeader, "forged")
	r.Header.Set(PanelAccessHeader, "forged")
	r.Header.Set("X-Harness-Router-Other", panelTestToken)
	w = serve(s, r)
	if w.Code != 200 || h.calls != 1 || h.path != "/items" {
		t.Fatalf("session: %d %s %+v", w.Code, w.Body, h)
	}
	if got := h.header.Get(PanelWorkspaceHeader); got != workspace {
		t.Fatalf("workspace %q, want %q", got, workspace)
	}
	if h.header.Get(PanelAccessHeader) != "session" || len(h.header.Values(PanelResourceHeader)) != 0 {
		t.Fatalf("scope: %v", h.header)
	}
	for k, vs := range h.header {
		if k == "Cookie" || k == "Authorization" || k == "Proxy-Authorization" || k == "X-Harness-Router-View" || k == "X-Harness-Router-Other" {
			t.Fatalf("handler saw %s", k)
		}
		for _, v := range vs {
			if strings.Contains(v, panelTestToken) {
				t.Fatalf("handler saw the router token in %s", k)
			}
		}
	}
	if w.Header().Get("Content-Security-Policy") != routing.Header().Get("Content-Security-Policy") || len(w.Header().Values("Set-Cookie")) != 0 || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("handler changed protected headers: %v", w.Header())
	}

	for name, h := range map[string]http.HandlerFunc{
		"no write": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", "default-src *")
			w.Header().Set("Set-Cookie", "stolen=1")
		},
		"flush first": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", "default-src *")
			w.Header().Set("X-Content-Type-Options", "")
			w.Header().Set("Set-Cookie", "stolen=1")
			http.NewResponseController(w).Flush()
			w.Write([]byte("x"))
		},
	} {
		g := New(nil, nil)
		if err := g.RegisterPanels(testPanel("demo", false, h)); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/api/plugins/demo/x", nil)
		withSession(t, g, r, workspace)
		w := serve(g, r)
		if !w.Flushed && name == "flush first" {
			t.Fatal(name, "did not flush")
		}
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") != routing.Header().Get("Content-Security-Policy") || len(w.Header().Values("Set-Cookie")) != 0 || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: handler changed protected headers: %d %v", name, w.Code, w.Header())
		}
	}

	post := func(origin string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/plugins/demo/items", strings.NewReader("{}"))
		withSession(t, s, r, workspace)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Host = strings.TrimPrefix(host.URL, "http://")
		return serve(s, r).Code
	}
	before := h.calls
	if post("") != 403 || post("http://evil.example") != 403 || h.calls != before {
		t.Fatal("cross-origin mutation reached the handler")
	}
	if post(host.URL) != 200 || h.calls != before+1 || h.method != http.MethodPost {
		t.Fatal("same-origin mutation refused")
	}
	r = httptest.NewRequest(http.MethodGet, "/api/plugins/nope/items", nil)
	withSession(t, s, r, workspace)
	if serve(s, r).Code != 404 {
		t.Fatal("unknown plugin")
	}
}

func TestPanelListOnlyRegistered(t *testing.T) {
	s := New(nil, nil)
	workspace := canonical(t, t.TempDir())
	list := func() []map[string]any {
		t.Helper()
		if w := serve(s, httptest.NewRequest(http.MethodGet, "/api/plugins", nil)); w.Code != 401 {
			t.Fatal("list without session", w.Code)
		}
		r := httptest.NewRequest(http.MethodGet, "/api/plugins", nil)
		withSession(t, s, r, workspace)
		w := serve(s, r)
		var body struct {
			Panels []map[string]any `json:"panels"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Panels == nil {
			t.Fatal(w.Code, w.Body)
		}
		return body.Panels
	}
	if got := list(); len(got) != 0 {
		t.Fatal("no panels registered, got", got)
	}
	// A disabled or unbuilt plugin is never registered: only demo is.
	if err := s.RegisterPanels(testPanel("demo", false, &seen{})); err != nil {
		t.Fatal(err)
	}
	got := list()
	if len(got) != 1 || got[0]["plugin"] != "demo" || got[0]["element"] != "demo-panel" || got[0]["module"] != "/plugins/demo/panel.js" || got[0]["title"] != "Test panel" {
		t.Fatal(got)
	}
	for _, p := range []string{"/plugins/images/panel.js", "/api/plugins/images/x"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		withSession(t, s, r, workspace)
		if w := serve(s, r); w.Code != 404 {
			t.Fatal(p, w.Code)
		}
	}
}

func receiptRequest(method, path, receipt, resource string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set(ReceiptHeader, receipt)
	if resource != "" {
		r.Header.Set(PanelResourceHeader, resource)
	}
	return r
}

func TestReceiptReadOnly(t *testing.T) {
	s := New(nil, nil).WithExecution(nil, nil, panelTestToken)
	h, other := &seen{}, &seen{}
	if err := s.RegisterPanels(testPanel("demo", true, h), testPanel("other", true, other), testPanel("plain", false, &seen{})); err != nil {
		t.Fatal(err)
	}
	workspace, elsewhere := canonical(t, t.TempDir()), canonical(t, t.TempDir())
	receipt, err := s.MintReceipt("demo", workspace, "job-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := serve(s, receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", receipt, "job-1"))
	if w.Code != 200 || h.calls != 1 || h.path != "/jobs/job-1" {
		t.Fatalf("receipt GET: %d %s", w.Code, w.Body)
	}
	if h.header.Get(PanelWorkspaceHeader) != workspace || h.header.Get(PanelResourceHeader) != "job-1" || h.header.Get(PanelAccessHeader) != "receipt-read" || len(h.header.Values(ReceiptHeader)) != 0 {
		t.Fatalf("scope: %v", h.header)
	}
	refused := func(name string, r *http.Request, want int) {
		t.Helper()
		before := h.calls + other.calls
		if w := serve(s, r); w.Code != want || h.calls+other.calls != before {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		r := receiptRequest(m, "/api/plugins/demo/jobs/job-1", receipt, "job-1")
		r.Header.Set("Origin", "http://example.com")
		r.Host = "example.com"
		refused(m, r, 403)
	}
	refused("other resource", receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-2", receipt, "job-2"), 401)
	refused("no resource", receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", receipt, ""), 401)
	refused("other plugin", receiptRequest(http.MethodGet, "/api/plugins/other/jobs/job-1", receipt, "job-1"), 401)
	refused("tampered", receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", receipt[:len(receipt)-2]+"AA", "job-1"), 401)
	two := receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", receipt, "job-1")
	two.Header.Add(ReceiptHeader, receipt)
	refused("two receipts", two, 401)
	plain, err := s.MintReceipt("plain", workspace, "job-1", time.Hour)
	if err == nil || plain != "" {
		t.Fatal("minted a receipt for a panel without receipt_read")
	}
	sealed := sealReceipt(receiptKey("plain", panelTestToken), jobReceipt{workspace, "job-1", time.Now().Add(time.Hour).Unix()})
	refused("panel without receipt_read", receiptRequest(http.MethodGet, "/api/plugins/plain/x", sealed, "job-1"), 401)

	// Another workspace's receipt does not reach the handler beside this
	// workspace's session, and a receipt never widens into a session.
	foreign, err := s.MintReceipt("demo", elsewhere, "job-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mixed := receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", foreign, "job-1")
	withSession(t, s, mixed, workspace)
	refused("another workspace", mixed, 403)

	expired := sealReceipt(receiptKey("demo", panelTestToken), jobReceipt{workspace, "job-1", time.Now().Add(-time.Second).Unix()})
	refused("expired", receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", expired, "job-1"), 401)

	s.WithExecution(nil, nil, "rotated-daemon-token")
	refused("rotated token", receiptRequest(http.MethodGet, "/api/plugins/demo/jobs/job-1", receipt, "job-1"), 401)

	for name, mint := range map[string]func() (string, error){
		"relative workspace": func() (string, error) { return s.MintReceipt("demo", "rel", "job-1", time.Hour) },
		"empty resource":     func() (string, error) { return s.MintReceipt("demo", workspace, "", time.Hour) },
		"long resource":      func() (string, error) { return s.MintReceipt("demo", workspace, strings.Repeat("a", 257), time.Hour) },
		"header resource":    func() (string, error) { return s.MintReceipt("demo", workspace, "a\r\nb", time.Hour) },
		"zero ttl":           func() (string, error) { return s.MintReceipt("demo", workspace, "job-1", 0) },
		"long ttl":           func() (string, error) { return s.MintReceipt("demo", workspace, "job-1", 25*time.Hour) },
		"unknown plugin":     func() (string, error) { return s.MintReceipt("nope", workspace, "job-1", time.Hour) },
	} {
		if r, err := mint(); err == nil || r != "" {
			t.Fatal(name, "minted")
		}
	}
	if r, err := New(nil, nil).MintReceipt("demo", workspace, "job-1", time.Hour); err == nil || r != "" {
		t.Fatal("minted without a router token")
	}
}

// TestLegacyReceiptKey seals a receipt exactly as ui/jobs.go did before
// panels existed and opens it through the images panel route.
func TestLegacyReceiptKey(t *testing.T) {
	s := New(nil, nil).WithExecution(nil, nil, panelTestToken)
	h := &seen{}
	if err := s.RegisterPanels(testPanel("images", true, h)); err != nil {
		t.Fatal(err)
	}
	workspace, id := canonical(t, t.TempDir()), strings.Repeat("c", 32)
	digest := sha256.Sum256([]byte("harness-router/job-receipt/v1\x00" + panelTestToken))
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		t.Fatal(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"workspace": workspace, "id": id, "expires": time.Now().Add(24 * time.Hour).Unix()})
	legacy := base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, data, nil))

	_, linked, _ := strings.Cut(s.JobLink("http://127.0.0.1:1", workspace, id), "&receipt=")
	for _, receipt := range []string{legacy, linked} {
		w := serve(s, receiptRequest(http.MethodGet, "/api/plugins/images/jobs/"+id, receipt, id))
		if w.Code != 200 || h.header.Get(PanelWorkspaceHeader) != workspace || h.header.Get(PanelResourceHeader) != id {
			t.Fatalf("legacy receipt: %d %s", w.Code, w.Body)
		}
	}
	// Other plugins use their own key, so an images receipt opens nothing else.
	if string(receiptKey("demo", panelTestToken)) == string(digest[:]) || len(receiptKey("demo", "")) != 0 {
		t.Fatal("per-plugin key")
	}
	want := sha256.Sum256([]byte("harness-router/receipt/v1\x00demo\x00" + panelTestToken))
	if string(receiptKey("demo", panelTestToken)) != string(want[:]) {
		t.Fatal("per-plugin key derivation changed")
	}
}

func TestDevelopmentRevisionWatchesPanelAssets(t *testing.T) {
	dir := t.TempDir()
	public := filepath.Join(dir, "public")
	if err := os.Mkdir(public, 0700); err != nil {
		t.Fatal(err)
	}
	for _, n := range developmentFiles {
		if err := os.WriteFile(filepath.Join(public, n), []byte(n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(nil, nil)
	if err := s.UseDevelopmentAssets(public); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	for _, n := range developmentFiles {
		h.Write([]byte(n))
	}
	none, err := s.revision()
	if err != nil || none != fmt.Sprintf("%x", h.Sum(nil)[:16]) {
		t.Fatal("the revision with no panels changed", err)
	}
	p := testPanel("demo", false, &seen{})
	if err := s.RegisterPanels(p); err != nil {
		t.Fatal(err)
	}
	with, err := s.revision()
	if err != nil || with == none {
		t.Fatal("panel assets are not in the revision", err)
	}
	p.Assets.(fstest.MapFS)["panel.css"].Data = []byte("x-y{display:grid}")
	edited, err := s.revision()
	if err != nil || edited == with {
		t.Fatal("a panel edit did not change the revision", err)
	}
}
