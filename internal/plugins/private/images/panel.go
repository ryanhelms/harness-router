package images

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/sdk/go/contract/uipanelv1"
)

// The scope headers the dashboard's panel host sets on every request it
// forwards to the panel handler. The host removes any the client sent.
const (
	workspaceHeader = "X-Harness-Router-Workspace"
	accessHeader    = "X-Harness-Router-Access"
	resourceHeader  = "X-Harness-Router-Resource"
)

// JobLinkLifetime is how long a job link's receipt opens its job.
const JobLinkLifetime = 24 * time.Hour

//go:embed panel/jobs.js panel/job.html
var panelFiles embed.FS

// PanelAssets returns the panel's files: jobs.js, which defines
// <images-jobs> and the receipt view, and job.html, the receipt page.
func PanelAssets() fs.FS {
	sub, err := fs.Sub(panelFiles, "panel")
	if err != nil {
		panic(err)
	}
	return sub
}

// panel is the image jobs panel: uipanel.v1 on kernel.ui.panel. It accepts
// kernel-minted receipts, so a job link opens its one job read-only.
type panel struct{}

func (panel) Describe(context.Context, uipanelv1.DescribeRequest) (uipanelv1.DescribeReply, error) {
	receipts := true
	return uipanelv1.DescribeReply{
		ID: "jobs", Title: "Image jobs", Element: "images-jobs", Module: "jobs.js",
		Assets: []uipanelv1.AssetName{"jobs.js", "job.html"}, ReceiptRead: &receipts,
	}, nil
}

// MintReceipt seals a read-only receipt for one resource of a workspace.
// The dashboard holds the key; the plugin never sees it.
type MintReceipt func(workspace, resource string, ttl time.Duration) (string, error)

type jobLinks struct {
	base func() string
	mint MintReceipt
}

// SetJobLinks sets how run links a queued job: base returns the
// dashboard's URL, and mint seals the job's receipt. cmd sets both from
// the dashboard once it registers the panel.
func (p *Plugin) SetJobLinks(base func() string, mint MintReceipt) {
	p.jobLinks.Store(&jobLinks{base, mint})
}

// JobLink returns the dashboard URL of a queued job, with a receipt that
// opens only that job, read-only, for JobLinkLifetime. The page can open in
// a tab with no dashboard session. It returns "" with no dashboard.
func (p *Plugin) JobLink(workspace, id string) string {
	l := p.jobLinks.Load()
	if l == nil || l.base == nil || l.mint == nil {
		return ""
	}
	base := l.base()
	if base == "" {
		return ""
	}
	receipt, err := l.mint(workspace, id, JobLinkLifetime)
	if err != nil || receipt == "" {
		return ""
	}
	return base + "/job.html#job=" + url.QueryEscape(id) + "&receipt=" + receipt
}

// PanelHandler returns the panel's job API, served at
// /api/plugins/images/jobs[/<id>[/preview|cancel|retry]]. It trusts only
// the scope headers the panel host sets: a workspace session may list and
// change its own jobs, and a receipt may read only its one job.
func (p *Plugin) PanelHandler() http.Handler { return jobsPanel{p} }

type jobsPanel struct{ p *Plugin }

func (h jobsPanel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var id, action string
	switch {
	case r.URL.Path == "/jobs":
	case strings.HasPrefix(r.URL.Path, "/jobs/"):
		p := strings.Split(strings.TrimPrefix(r.URL.Path, "/jobs/"), "/")
		if len(p) > 2 || len(p[0]) != 32 {
			http.NotFound(w, r)
			return
		}
		id = p[0]
		if len(p) == 2 {
			action = p[1]
			if action != "preview" && action != "cancel" && action != "retry" {
				http.NotFound(w, r)
				return
			}
		}
	default:
		http.NotFound(w, r)
		return
	}
	mutate := action == "cancel" || action == "retry"
	if mutate {
		if !method(w, r, http.MethodPost) {
			return
		}
	} else if !method(w, r, http.MethodGet) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || id != "" && len(query) > 0 {
		apiError(w, 400, "Invalid image job query")
		return
	}
	limit, after := 50, ""
	for k, v := range query {
		if len(v) != 1 {
			apiError(w, 400, "Invalid image job query")
			return
		}
		switch k {
		case "after":
			after = v[0]
		case "limit":
			n, e := strconv.Atoi(v[0])
			if e != nil || n < 1 || n > 250 {
				apiError(w, 400, "Choose a page size between 1 and 250")
				return
			}
			limit = n
		default:
			apiError(w, 400, "Jobs are scoped to the authenticated workspace")
			return
		}
	}
	workspace := r.Header.Get(workspaceHeader)
	switch r.Header.Get(accessHeader) {
	case "session":
	case "receipt-read":
		if mutate {
			apiError(w, 403, "Job changes require the owning workspace dashboard")
			return
		}
		// A receipt opens only the one job it names.
		if id == "" || r.Header.Get(resourceHeader) != id {
			workspace = ""
		}
	default:
		workspace = ""
	}
	if workspace == "" || !filepath.IsAbs(workspace) {
		apiError(w, 401, "Open this job from the harness or a workspace dashboard")
		return
	}
	m := h.p.Manager()
	if m == nil {
		apiError(w, 503, "Image jobs unavailable")
		return
	}
	if id == "" {
		page, err := m.Page(workspace, after, limit)
		if err != nil {
			jobError(w, err)
			return
		}
		writeJSON(w, page)
		return
	}
	if mutate {
		var job media.Job
		if action == "cancel" {
			var req struct{}
			if !readJSON(w, r, &req) {
				return
			}
			job, err = m.Cancel(workspace, id)
		} else {
			var req struct {
				Key    string `json:"idempotency_key"`
				Prompt string `json:"prompt"`
			}
			if !readJSON(w, r, &req) {
				return
			}
			job, err = m.Retry(workspace, id, req.Key, req.Prompt)
		}
		if err != nil {
			jobError(w, err)
			return
		}
		writeJSON(w, job)
		return
	}
	job, err := m.Get(workspace, id)
	if err != nil {
		if errors.Is(err, media.ErrNotFound) || errors.Is(err, media.ErrInvalid) {
			http.NotFound(w, r)
		} else {
			apiError(w, 503, "Could not open image job")
		}
		return
	}
	if action != "preview" {
		writeJSON(w, job)
		return
	}
	if job.Status != "succeeded" {
		apiError(w, 409, "The image is not available yet")
		return
	}
	file, err := m.OpenArtifact(workspace, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", `inline; filename="image.png"`)
	io.Copy(w, file)
}

func jobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, media.ErrNotFound):
		apiError(w, 404, "Job unavailable in this workspace")
	case errors.Is(err, media.ErrInvalid):
		apiError(w, 400, "Invalid image job request")
	case errors.Is(err, media.ErrConflict):
		apiError(w, 409, "Job state or retry inputs conflict")
	case errors.Is(err, media.ErrQueueFull):
		apiError(w, 429, "Image queue is full")
	default:
		apiError(w, 503, "Image jobs unavailable")
	}
}

// The helpers below answer exactly as the dashboard's own API does.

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

func apiError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// jobBodyLimit is the dashboard's request body limit.
const jobBodyLimit = 1 << 20

// readJSON decodes one JSON object with no unknown fields.
func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		apiError(w, 415, "Expected application/json")
		return false
	}
	reader := http.MaxBytesReader(w, r.Body, jobBodyLimit)
	defer reader.Close()
	d := json.NewDecoder(reader)
	d.DisallowUnknownFields()
	err = d.Decode(value)
	if err == nil {
		err = d.Decode(new(any))
		if err == io.EOF {
			return true
		}
	}
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		apiError(w, 413, "Routing request exceeds the size limit")
	} else {
		apiError(w, 400, "Invalid routing request JSON")
	}
	return false
}
