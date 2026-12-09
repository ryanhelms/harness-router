package ui

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
)

// The hook may be opened in a new browser tab with no dashboard session.
// Its link can reveal only the one submitted job, including after a restart.
// The receipt is sealed with the images key from panels.go.
func (s *Server) JobLink(base, workspace, id string) string {
	if base == "" {
		return ""
	}
	sealed := sealReceipt(receiptKey(imagesPlugin, s.token()), jobReceipt{workspace, id, time.Now().Add(24 * time.Hour).Unix()})
	if sealed == "" {
		return ""
	}
	return base + "/job.html#job=" + url.QueryEscape(id) + "&receipt=" + sealed
}

func (s *Server) receiptWorkspace(token, id string) string {
	if id == "" {
		return ""
	}
	receipt, ok := openReceipt(receiptKey(imagesPlugin, s.token()), token)
	if !ok || receipt.ID != id {
		return ""
	}
	return receipt.Workspace
}

func (s *Server) serveJobs(w http.ResponseWriter, r *http.Request) {
	var id, action string
	if r.URL.Path != "/api/jobs" {
		p := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/jobs/"), "/")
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
	var workspace string
	if tokens := r.Header.Values("X-Harness-Router-Receipt"); len(tokens) == 1 {
		if mutate {
			apiError(w, 403, "Job changes require the owning workspace dashboard")
			return
		}
		workspace = s.receiptWorkspace(tokens[0], id)
	} else if len(tokens) == 0 {
		if session, ok := s.auth.session(r); ok {
			workspace = session.Workspace
		}
	}
	if workspace == "" {
		apiError(w, 401, "Open this job from the harness or a workspace dashboard")
		return
	}
	if mutate && !sameOrigin(r) {
		apiError(w, 403, "Origin denied")
		return
	}
	if s.media == nil {
		apiError(w, 503, "Image jobs unavailable")
		return
	}
	if id == "" {
		page, err := s.media.Page(workspace, after, limit)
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
			if !readRoutingJSON(w, r, &req) {
				return
			}
			job, err = s.media.Cancel(workspace, id)
		} else {
			var req struct {
				Key    string `json:"idempotency_key"`
				Prompt string `json:"prompt"`
			}
			if !readRoutingJSON(w, r, &req) {
				return
			}
			job, err = s.media.Retry(workspace, id, req.Key, req.Prompt)
		}
		if err != nil {
			jobError(w, err)
			return
		}
		writeJSON(w, job)
		return
	}
	job, err := s.media.Get(workspace, id)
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
	file, err := s.media.OpenArtifact(workspace, id)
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
