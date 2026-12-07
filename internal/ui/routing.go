package ui

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/ir"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/router"
)

const routingBodyLimit = 1 << 20

func sameOrigin(r *http.Request) bool {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && strings.EqualFold(origins[0], scheme+"://"+r.Host)
}

func apiError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func readRoutingJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		apiError(w, 415, "Expected application/json")
		return false
	}
	reader := http.MaxBytesReader(w, r.Body, routingBodyLimit)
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

func routingResult(w http.ResponseWriter, result any, err error) {
	switch {
	case err == nil:
		writeJSON(w, result)
	case errors.Is(err, config.ErrRoutingConflict):
		apiError(w, 409, err.Error())
	case errors.Is(err, config.ErrInvalidRouting):
		apiError(w, 400, err.Error())
	default:
		// YAML parse errors and file paths can contain private configuration.
		apiError(w, 503, "Could not access the routing configuration")
	}
}

func (s *Server) serveRouting(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.auth.session(r); !ok {
		apiError(w, 401, "Open the dashboard with harness-router ui")
		return
	}
	preview := r.URL.Path == "/api/routing/preview"
	if (preview && r.Method != http.MethodPost) || (!preview && r.Method != http.MethodGet && r.Method != http.MethodPut) {
		allow := "GET, PUT"
		if preview {
			allow = "POST"
		}
		w.Header().Set("Allow", allow)
		apiError(w, 405, "Method not allowed")
		return
	}
	if r.Method != http.MethodGet && !sameOrigin(r) {
		apiError(w, 403, "Origin denied")
		return
	}
	if s.routing == nil {
		apiError(w, 503, "Routing configuration unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		snapshot, err := s.routing.Routing(s.home)
		routingResult(w, snapshot, err)
	case http.MethodPut:
		var req struct {
			Revision string `json:"revision"`
			config.RoutingSettings
		}
		if !readRoutingJSON(w, r, &req) {
			return
		}
		if revision, err := hex.DecodeString(req.Revision); err != nil || len(revision) != 32 {
			apiError(w, 400, "A config revision from the editor is required")
			return
		}
		snapshot, err := s.routing.SaveRouting(s.home, req.Revision, req.RoutingSettings)
		routingResult(w, snapshot, err)
	case http.MethodPost:
		var req struct {
			config.RoutingSettings
			Prompt  string `json:"prompt"`
			Harness string `json:"harness"`
			Cwd     string `json:"cwd"`
		}
		if !readRoutingJSON(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Prompt) == "" {
			apiError(w, 400, "Enter a prompt to preview")
			return
		}
		if req.Cwd != "" {
			if len(req.Cwd) > 4096 || strings.IndexByte(req.Cwd, 0) >= 0 || !filepath.IsAbs(req.Cwd) {
				apiError(w, 400, "Workspace path must be absolute and at most 4096 bytes")
				return
			}
			req.Cwd = config.CanonicalRuleWorkspace(req.Cwd)
		}
		candidate, err := s.routing.PreviewRouting(s.home, req.RoutingSettings)
		if err != nil {
			routingResult(w, nil, err)
			return
		}
		if len(req.Harness) > 96 {
			apiError(w, 400, "Harness ID must be at most 96 bytes")
			return
		}
		if req.Harness == "" {
			req.Harness = "unknown"
		}
		// Parse a synthetic human turn through the same representation used by
		// ingress, including its private-content and inline-route detection.
		raw, _ := json.Marshal(ir.Object{"model": "auto", "messages": []ir.Object{{"role": "user", "content": req.Prompt}}})
		turn, err := ir.Parse("chat", raw, req.Harness, req.Cwd, "")
		if err != nil {
			apiError(w, 400, "Invalid preview input")
			return
		}
		writeJSON(w, router.PreviewRules(candidate, turn))
	}
}
