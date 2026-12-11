package images

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
)

// The scope headers the dashboard's panel host sets. images may not import
// the dashboard, so the test spells them out as the handler does.
const (
	testWorkspaceHeader = "X-Harness-Router-Workspace"
	testAccessHeader    = "X-Harness-Router-Access"
	testResourceHeader  = "X-Harness-Router-Resource"
)

// panelRequest is a request as the panel host forwards it: the path with
// /api/plugins/images removed and only the scope headers it sets.
func panelRequest(method, path, workspace, access, resource string) *http.Request {
	body := ""
	if method == http.MethodPost {
		body = "{}"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range map[string]string{testWorkspaceHeader: workspace, testAccessHeader: access, testResourceHeader: resource} {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
	return r
}

func TestPanelDescribe(t *testing.T) {
	_, h := registered(t)
	var handler sdk.Handler
	for _, c := range h.Contributions() {
		if string(c.Slot) == uipanelv1.Slot.ID() {
			if handler != nil {
				t.Fatal("two kernel.ui.panel contributions")
			}
			handler = c.Handler
		}
	}
	if handler == nil {
		t.Fatal("no kernel.ui.panel contribution")
	}
	v, err := handler(context.Background(), sdk.Envelope{Method: "describe", Value: uipanelv1.DescribeRequest{}})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := v.(uipanelv1.DescribeReply)
	if !ok || d.Validate() != nil || d.Element != "images-jobs" || d.Module != "jobs.js" || d.Title != "Image jobs" ||
		d.ReceiptRead == nil || !*d.ReceiptRead || !slices.Equal(d.Assets, []uipanelv1.AssetName{"jobs.js", "job.html"}) {
		t.Fatalf("panel %#v", v)
	}
	for _, name := range d.Assets {
		if fi, err := fs.Stat(PanelAssets(), string(name)); err != nil || !fi.Mode().IsRegular() {
			t.Fatalf("asset %s: %v", name, err)
		}
	}
	js, err := fs.ReadFile(PanelAssets(), "jobs.js")
	if err != nil || !strings.Contains(string(js), "customElements.define('images-jobs'") || strings.Contains(string(js), "window.RouterOps") {
		t.Fatal("jobs.js does not define <images-jobs> alone", err)
	}
}

// Moved from internal/ui/job_receipt_test.go. The kernel checks the receipt
// itself (internal/ui TestReceiptReadOnly, TestLegacyReceiptKey); the
// panel serves a receipt scope only its one job, read-only.
func TestImageReceiptsAreIsolatedFromWorkspaceAndEditorSessions(t *testing.T) {
	p, _ := registered(t)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := strings.Repeat("a", 32)

	var minted struct {
		workspace, resource string
		ttl                 time.Duration
	}
	if p.JobLink(workspace, job) != "" {
		t.Fatal("a link without a dashboard")
	}
	base := ""
	p.SetJobLinks(func() string { return base }, func(workspace, resource string, ttl time.Duration) (string, error) {
		minted.workspace, minted.resource, minted.ttl = workspace, resource, ttl
		return "sealed-receipt", nil
	})
	if p.JobLink(workspace, job) != "" {
		t.Fatal("a link with no dashboard URL")
	}
	base = "http://127.0.0.1:1"
	link, err := url.Parse(p.JobLink(workspace, job))
	if err != nil || link.Path != "/job.html" || strings.Contains(link.String(), workspace) {
		t.Fatal("invalid receipt link", link, err)
	}
	hash, err := url.ParseQuery(link.Fragment)
	if err != nil || hash.Get("job") != job || hash.Get("receipt") != "sealed-receipt" {
		t.Fatal("receipt link fragment", link.Fragment, err)
	}
	if minted.workspace != workspace || minted.resource != job || minted.ttl != 24*time.Hour {
		t.Fatalf("minted %+v", minted)
	}

	h := p.PanelHandler()
	serve := func(r *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", r.Method, r.URL, w.Code, want, w.Body)
		}
		return w
	}
	receipt := func(method, path, resource string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return serve(panelRequest(method, path, workspace, "receipt-read", resource), want)
	}
	receipt(http.MethodGet, "/jobs/"+job, job, 404) // valid receipt, nonexistent job
	receipt(http.MethodGet, "/jobs/"+job+"/preview", job, 404)
	receipt(http.MethodGet, "/jobs/"+strings.Repeat("b", 32), job, 401)
	receipt(http.MethodGet, "/jobs", job, 401)
	receipt(http.MethodGet, "/jobs/"+job, "", 401)
	for _, action := range []string{"cancel", "retry"} {
		w := receipt(http.MethodPost, "/jobs/"+job+"/"+action, job, 403)
		var body map[string]string
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || body["error"] != "Job changes require the owning workspace dashboard" {
			t.Fatalf("receipt %s: %s", action, w.Body)
		}
	}
	// No scope, an unknown scope or a relative workspace opens nothing.
	serve(panelRequest(http.MethodGet, "/jobs", "", "session", ""), 401)
	serve(panelRequest(http.MethodGet, "/jobs", workspace, "", ""), 401)
	serve(panelRequest(http.MethodGet, "/jobs", workspace, "admin", ""), 401)
	serve(panelRequest(http.MethodGet, "/jobs", "relative", "session", ""), 401)

	// The workspace session lists its jobs and cannot widen the scope.
	session := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return serve(panelRequest(method, path, workspace, "session", ""), want)
	}
	if w := session(http.MethodGet, "/jobs", 200); !strings.Contains(w.Body.String(), `"jobs"`) {
		t.Fatalf("job page %s", w.Body)
	}
	session(http.MethodGet, "/jobs?cwd=/other", 400)
	session(http.MethodGet, "/jobs?limit=0", 400)
	session(http.MethodGet, "/jobs/"+job+"?limit=1", 400)
	session(http.MethodGet, "/jobs/"+job, 404)
	session(http.MethodPost, "/jobs/"+job+"/cancel", 404)
	session(http.MethodGet, "/jobs/"+job+"/cancel", 405)
	session(http.MethodPost, "/jobs", 405)
	session(http.MethodGet, "/jobs/short", 404)
	session(http.MethodGet, "/jobs/"+job+"/delete", 404)
	session(http.MethodGet, "/other", 404)
}
