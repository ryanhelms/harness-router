//go:build !no_images

package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestJobAliases: the job page and job API URLs of every job link, including
// links minted before the jobs panel moved, work through the images panel.
// With images disabled they return 404 and the dashboard has no Image jobs
// section.
func TestJobAliases(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	result := s.nativeTurn(t, "Draw a blue fox.", "aliases-1")
	id, _ := result["job_id"].(string)
	link, err := url.Parse(result["job_url"].(string))
	if err != nil || link.Path != "/job.html" {
		t.Fatalf("job URL %v", result["job_url"])
	}
	fragment, err := url.ParseQuery(link.Fragment)
	if err != nil || fragment.Get("job") != id {
		t.Fatalf("job URL fragment %q", link.Fragment)
	}
	waitJobStatus(t, s, id, "succeeded")

	// /job.html is the panel's page.
	_, page := s.do(t, http.MethodGet, "/job.html", nil, nil)
	status, panelPage := s.do(t, http.MethodGet, "/plugins/images/job.html", nil, nil)
	if status != 200 || !bytes.Equal(page, panelPage) || !strings.Contains(string(page), `src="/plugins/images/jobs.js"`) {
		t.Fatalf("job page %d %s", status, page)
	}
	// /jobs.js is no longer a dashboard path: the gateway's bearer check answers.
	if status, _ := s.do(t, http.MethodGet, "/jobs.js", nil, nil); status == 200 {
		t.Fatalf("the kernel still serves jobs.js: %d", status)
	}

	// Today's link and one minted before the change open the job and its
	// PNG through the alias and through the panel route.
	legacy := todayReceipt(t, s.Token, s.Workspace, id, time.Now().Add(time.Hour))
	for name, receipt := range map[string]string{"link": fragment.Get("receipt"), "legacy": legacy} {
		for _, path := range []string{"/api/jobs/" + id, "/api/plugins/images/jobs/" + id} {
			h := http.Header{"X-Harness-Router-Receipt": {receipt}, "X-Harness-Router-Resource": {id}}
			if status, raw := s.do(t, http.MethodGet, path, h, nil); status != 200 || decodeObject(t, raw)["id"] != id {
				t.Fatalf("%s receipt %s: %d %s", name, path, status, raw)
			}
			if status, raw := s.do(t, http.MethodGet, path+"/preview", h, nil); status != 200 || !strings.HasPrefix(string(raw), "\x89PNG") {
				t.Fatalf("%s receipt preview %s: %d", name, path, status)
			}
		}
		// The alias names the job from its path, never from the client.
		h := http.Header{"X-Harness-Router-Receipt": {receipt}, "X-Harness-Router-Resource": {id}}
		if status, _ := s.do(t, http.MethodGet, "/api/jobs", h, nil); status != 401 {
			t.Fatalf("%s receipt listed jobs: %d", name, status)
		}
	}

	// The workspace dashboard lists the job through the alias and shows the
	// images panel.
	if status, raw := s.dashboardGet(t, "/api/jobs"); status != 200 || !strings.Contains(string(raw), id) {
		t.Fatalf("dashboard job list %d %s", status, raw)
	}
	if status, raw := s.dashboardGet(t, "/api/plugins"); status != 200 || !strings.Contains(string(raw), `"element":"images-jobs"`) || !strings.Contains(string(raw), `"module":"/plugins/images/jobs.js"`) {
		t.Fatalf("panel list %d %s", status, raw)
	}

	// routing.html hosts the panel from that module (internal/ui TestRoutingHostsImagesJobs).
	if status, raw := s.do(t, http.MethodGet, "/plugins/images/jobs.js", nil, nil); status != 200 || !strings.Contains(string(raw), "customElements.define('images-jobs'") {
		t.Fatalf("panel module %d", status)
	}

	// With images disabled, nothing serves jobs.
	registerFakeImageWorkers(t)
	home := writeVerifiedHome(t, reservedImageConfig+"plugins:\n  disabled: [images]\n")
	c, err := compose(context.Background(), home, linkedPlugins(home))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	api := c.server(home, s.Token, nil)
	defer api.Close()
	daemon := httptest.NewServer(api)
	defer daemon.Close()
	api.DashboardURL = daemon.URL
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	off := &imageServer{URL: daemon.URL, Token: api.Token, Workspace: workspace, Home: home, client: daemon.Client(), api: api}
	receipt := http.Header{"X-Harness-Router-Receipt": {legacy}}
	for _, path := range []string{"/job.html", "/api/jobs", "/api/jobs/" + id, "/api/jobs/" + id + "/preview", "/plugins/images/jobs.js", "/plugins/images/job.html"} {
		if status, raw := off.do(t, http.MethodGet, path, receipt, nil); status != 404 {
			t.Fatalf("images disabled: %s returned %d %s", path, status, raw)
		}
	}
	if status, raw := off.dashboardGet(t, "/api/jobs"); status != 404 {
		t.Fatalf("images disabled: dashboard job list %d %s", status, raw)
	}
	if status, raw := off.dashboardGet(t, "/api/plugins"); status != 200 || strings.Contains(string(raw), "images") {
		t.Fatalf("images disabled: panel list %d %s", status, raw)
	}
	if status, raw := off.do(t, http.MethodGet, "/", nil, nil); status != 200 || strings.Contains(string(raw), "Image jobs") {
		t.Fatalf("images disabled: the dashboard has an Image jobs section: %d", status)
	}
}
