package ui

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
	"github.com/ryanhelms/harness-router/sdk/go/wire"
)

// Panel is one kernel.ui.panel contribution: its uipanel.v1 metadata, the
// files it may serve and its HTTP handler. The dashboard serves Assets at
// /plugins/<Plugin>/<name>, only for names Meta.Assets lists, and Handler at
// /api/plugins/<Plugin>/*.
//
// Handler sees the request path with /api/plugins/<Plugin> removed. It never
// sees the dashboard cookie, view key, receipt, Authorization or any other
// X-Harness-Router-* header the client sent. The kernel sets the scope
// headers instead:
//   - PanelWorkspaceHeader: the workspace the request may read or change.
//   - PanelAccessHeader: "session" for a workspace dashboard session, or
//     "receipt-read" for a receipt. Receipt requests are GET or HEAD only.
//   - PanelResourceHeader: with a receipt only, the one resource it opens.
//     The handler must serve nothing else.
type Panel struct {
	Plugin  string
	Meta    uipanelv1.DescribeReply
	Assets  fs.FS
	Handler http.Handler
}

// Scope headers the kernel sets on requests to a panel handler, and the
// receipt header clients send.
const (
	PanelWorkspaceHeader = "X-Harness-Router-Workspace"
	PanelAccessHeader    = "X-Harness-Router-Access"
	// PanelResourceHeader is also the header a receipt request names its
	// resource with; the kernel refuses a request whose resource is not the
	// receipt's before the handler runs.
	PanelResourceHeader = "X-Harness-Router-Resource"
	ReceiptHeader       = "X-Harness-Router-Receipt"
)

// MaxReceiptLifetime caps MintReceipt's ttl. Job links have always lasted 24 hours.
const MaxReceiptLifetime = 24 * time.Hour

// imagesPlugin keeps the receipt key job links used before panels, so links
// minted before the upgrade keep opening.
const imagesPlugin = "images"

// Panel assets get a fixed content type by extension. Registration refuses
// any other extension, so nothing is served as a guess.
var assetTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".html":  "text/html; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".woff2": "font/woff2",
}

var receiptResource = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/~-]{0,255}$`)

// RegisterPanels replaces the dashboard's panels. It refuses the whole set,
// keeping the panels it had, if any panel is invalid, names an asset its
// files lack or a type the dashboard does not serve, or repeats a plugin
// or custom element. Only enabled, linked plugins' panels are passed in.
func (s *Server) RegisterPanels(panels ...Panel) error {
	byPlugin := make(map[string]*Panel, len(panels))
	elements := make(map[string]bool, len(panels))
	for i := range panels {
		p := new(Panel)
		*p = panels[i]
		p.Meta.Assets = slices.Clone(p.Meta.Assets)
		if err := checkPanel(p); err != nil {
			return fmt.Errorf("ui: panel of plugin %q: %w", p.Plugin, err)
		}
		if byPlugin[p.Plugin] != nil {
			return fmt.Errorf("ui: plugin %q has more than one panel", p.Plugin)
		}
		if elements[p.Meta.Element] {
			return fmt.Errorf("ui: custom element %q is used by more than one panel", p.Meta.Element)
		}
		byPlugin[p.Plugin], elements[p.Meta.Element] = p, true
	}
	s.mu.Lock()
	s.panels = byPlugin
	s.mu.Unlock()
	return nil
}

func checkPanel(p *Panel) error {
	if err := wire.PluginID(p.Plugin).Validate(); err != nil || p.Plugin == "kernel" {
		return errors.New("invalid plugin ID")
	}
	if err := p.Meta.Validate(); err != nil {
		return err
	}
	if p.Assets == nil || p.Handler == nil {
		return errors.New("a panel needs asset files and a handler")
	}
	if !slices.Contains(p.Meta.Assets, p.Meta.Module) {
		return fmt.Errorf("module %s is not in assets", p.Meta.Module)
	}
	for _, name := range p.Meta.Assets {
		if _, ok := assetTypes[path.Ext(string(name))]; !ok {
			return fmt.Errorf("asset %s has a type the dashboard does not serve", name)
		}
		fi, err := fs.Stat(p.Assets, string(name))
		if err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("asset %s is not a file", name)
		}
	}
	return nil
}

func (s *Server) panel(plugin string) *Panel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.panels[plugin]
}

func (s *Server) sortedPanels() []*Panel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Panel, 0, len(s.panels))
	for _, p := range s.panels {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b *Panel) int { return strings.Compare(a.Plugin, b.Plugin) })
	return out
}

// servePanelAsset serves /plugins/<id>/<name>. The name must be one the panel
// listed, compared exactly; it is never joined to a path.
func (s *Server) servePanelAsset(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "plugins" {
		http.NotFound(w, r)
		return
	}
	p := s.panel(parts[2])
	if p == nil || !slices.Contains(p.Meta.Assets, uipanelv1.AssetName(parts[3])) {
		http.NotFound(w, r)
		return
	}
	if !method(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	b, err := fs.ReadFile(p.Assets, parts[3])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", assetTypes[path.Ext(parts[3])])
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}

// servePanelList answers /api/plugins with the registered panels.
func (s *Server) servePanelList(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	if _, ok := s.auth.session(r); !ok {
		apiError(w, 401, "Open the dashboard with harness-router ui")
		return
	}
	type entry struct {
		Plugin  string `json:"plugin"`
		ID      string `json:"id"`
		Title   string `json:"title"`
		Element string `json:"element"`
		Module  string `json:"module"`
	}
	list := []entry{}
	for _, p := range s.sortedPanels() {
		list = append(list, entry{p.Plugin, p.Meta.ID, p.Meta.Title, p.Meta.Element, "/plugins/" + p.Plugin + "/" + string(p.Meta.Module)})
	}
	writeJSON(w, map[string]any{"panels": list})
}

// servePanelAPI forwards /api/plugins/<id>/* to the panel's handler, scoped
// to a workspace session or to one receipt's resource.
func (s *Server) servePanelAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	plugin, sub, _ := strings.Cut(rest, "/")
	sub = "/" + sub
	var workspace, access, resource string
	p := s.panel(plugin)
	if receipts := r.Header.Values(ReceiptHeader); len(receipts) > 0 {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			apiError(w, 403, "Changes require the owning workspace dashboard")
			return
		}
		resources := r.Header.Values(PanelResourceHeader)
		if len(receipts) != 1 || len(resources) != 1 || p == nil || p.Meta.ReceiptRead == nil || !*p.Meta.ReceiptRead {
			apiError(w, 401, "Open this from the harness or a workspace dashboard")
			return
		}
		receipt, ok := openReceipt(receiptKey(plugin, s.token()), receipts[0])
		if !ok || receipt.ID != resources[0] || !receiptResource.MatchString(receipt.ID) {
			apiError(w, 401, "Open this from the harness or a workspace dashboard")
			return
		}
		if session, ok := s.auth.session(r); ok && session.Workspace != receipt.Workspace {
			apiError(w, 403, "This receipt is for another workspace")
			return
		}
		workspace, access, resource = receipt.Workspace, "receipt-read", receipt.ID
	} else {
		session, ok := s.auth.session(r)
		if !ok {
			apiError(w, 401, "Open the dashboard with harness-router ui")
			return
		}
		if p == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			apiError(w, 403, "Origin denied")
			return
		}
		workspace, access = session.Workspace, "session"
	}

	fwd := r.Clone(r.Context())
	for k := range fwd.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-harness-router-") {
			delete(fwd.Header, k)
		}
	}
	for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization"} {
		fwd.Header.Del(k)
	}
	fwd.Header.Set(PanelWorkspaceHeader, workspace)
	fwd.Header.Set(PanelAccessHeader, access)
	if resource != "" {
		fwd.Header.Set(PanelResourceHeader, resource)
	}
	fwd.URL.Path, fwd.URL.RawPath, fwd.RequestURI = sub, "", ""
	pw := &panelWriter{ResponseWriter: w, protected: protectedHeaders(w.Header())}
	p.Handler.ServeHTTP(pw, fwd)
	if !pw.wrote {
		// A handler that returns without writing still gets the protected headers.
		pw.WriteHeader(http.StatusOK)
	}
}

func protectedHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, k := range []string{"Cache-Control", "X-Content-Type-Options", "Referrer-Policy", "Content-Security-Policy"} {
		out[k] = slices.Clone(h.Values(k))
	}
	return out
}

// panelWriter keeps the dashboard's security headers on a panel handler's
// response and drops any cookie it sets.
type panelWriter struct {
	http.ResponseWriter
	protected http.Header
	wrote     bool
}

func (w *panelWriter) WriteHeader(code int) {
	if !w.wrote {
		w.wrote = true
		h := w.ResponseWriter.Header()
		for k, v := range w.protected {
			h[k] = slices.Clone(v)
		}
		h.Del("Set-Cookie")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *panelWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Flush writes the protected headers first; ResponseController finds this
// method before it would unwrap past the guard.
func (w *panelWriter) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *panelWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// MintReceipt seals a read-only receipt for one resource of a workspace,
// for a panel that declared receipt_read. A GET to /api/plugins/<plugin>/*
// that carries it in ReceiptHeader, and names resource in
// PanelResourceHeader, reaches the panel's handler without a session until
// ttl passes or the router token changes. The plugin never sees the key.
func (s *Server) MintReceipt(plugin, workspace, resource string, ttl time.Duration) (string, error) {
	p := s.panel(plugin)
	switch {
	case p == nil || p.Meta.ReceiptRead == nil || !*p.Meta.ReceiptRead:
		return "", fmt.Errorf("ui: plugin %q has no panel that accepts receipts", plugin)
	case !filepath.IsAbs(workspace):
		return "", ErrInvalidWorkspace
	case !receiptResource.MatchString(resource):
		return "", errors.New("ui: invalid receipt resource")
	case ttl <= 0 || ttl > MaxReceiptLifetime:
		return "", fmt.Errorf("ui: receipt lifetime must be more than 0 and at most %s", MaxReceiptLifetime)
	}
	sealed := sealReceipt(receiptKey(plugin, s.token()), jobReceipt{workspace, resource, time.Now().Add(ttl).Unix()})
	if sealed == "" {
		return "", errors.New("ui: receipts are unavailable")
	}
	return sealed, nil
}

func (s *Server) token() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.receiptToken
}

// receiptKey derives a plugin's receipt key from the router token. Images
// keeps the key job links have always used; every other plugin gets its
// own. With no token there is no key, and receipts neither seal nor open.
func receiptKey(plugin, token string) []byte {
	if token == "" {
		return nil
	}
	var digest [sha256.Size]byte
	if plugin == imagesPlugin {
		digest = sha256.Sum256([]byte("harness-router/job-receipt/v1\x00" + token))
	} else {
		digest = sha256.Sum256([]byte("harness-router/receipt/v1\x00" + plugin + "\x00" + token))
	}
	return digest[:]
}

// jobReceipt is the sealed receipt. ID is the one resource it opens; the
// field keeps its name so links minted before panels still decode.
type jobReceipt struct {
	Workspace string `json:"workspace"`
	ID        string `json:"id"`
	Expires   int64  `json:"expires"`
}

func receiptCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealReceipt returns the receipt sealed with key, or "" if it cannot.
func sealReceipt(key []byte, receipt jobReceipt) string {
	g, err := receiptCipher(key)
	if err != nil {
		return ""
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return ""
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, data, nil))
}

// openReceipt opens a sealed receipt and refuses it once expired or if its
// workspace is not an absolute path.
func openReceipt(key []byte, token string) (jobReceipt, bool) {
	if len(token) > 16384 || token == "" {
		return jobReceipt{}, false
	}
	g, err := receiptCipher(key)
	if err != nil {
		return jobReceipt{}, false
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(data) < g.NonceSize()+g.Overhead() {
		return jobReceipt{}, false
	}
	raw, err := g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], nil)
	if err != nil {
		return jobReceipt{}, false
	}
	var receipt jobReceipt
	if json.Unmarshal(raw, &receipt) != nil || time.Now().Unix() >= receipt.Expires || !filepath.IsAbs(receipt.Workspace) {
		return jobReceipt{}, false
	}
	return receipt, true
}
