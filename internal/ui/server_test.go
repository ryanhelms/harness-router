package ui

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/telemetry"
)

func testDashboard(t *testing.T) (*Server, *telemetry.Store, *httptest.Server, *http.Client) {
	t.Helper()
	store, err := telemetry.Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	ui := New(store, func() int { return 1350 })
	host := httptest.NewServer(ui)
	t.Cleanup(host.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return ui, store, host, &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func exchange(t *testing.T, client *http.Client, host, ticket, origin string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("POST", host+"/_router/ui/exchange", strings.NewReader(`{"ticket":"`+ticket+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func login(t *testing.T, s *Server, host *httptest.Server, client *http.Client) {
	t.Helper()
	ticket, err := s.MintTicket()
	if err != nil {
		t.Fatal(err)
	}
	if resp := exchange(t, client, host.URL, ticket, host.URL); resp.StatusCode != 200 {
		t.Fatalf("UI session exchange returned %d", resp.StatusCode)
	}
}

func TestUISessionRequiresSingleUseTicket(t *testing.T) {
	s, _, host, client := testDashboard(t)
	for _, path := range []string{"/api/metrics", "/api/paths", "/api/events/stream"} {
		resp, err := client.Get(host.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("unauthenticated %s returned %d", path, resp.StatusCode)
		}
	}
	ticket, err := s.MintTicket()
	if err != nil {
		t.Fatal(err)
	}
	if resp := exchange(t, client, host.URL, ticket, "http://localhost:2"); resp.StatusCode != 403 {
		t.Fatal("cross-origin exchange accepted")
	}
	resp := exchange(t, client, host.URL, ticket, host.URL)
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	if cookies := resp.Cookies(); len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/" || cookies[0].Value == ticket {
		t.Fatalf("unsafe cookie: count=%d", len(cookies))
	}
	if replay := exchange(t, client, host.URL, ticket, host.URL); replay.StatusCode != 401 {
		t.Fatal("ticket replay succeeded")
	}
	for _, q := range []string{"since=yesterday", "status=0", "exact=garbage"} {
		r, e := client.Get(host.URL + "/api/metrics?" + q)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 400 {
			t.Fatalf("query %s returned %d", q, r.StatusCode)
		}
	}
}

func TestDirectoryFilterHistoricalMetricsAndLiveStream(t *testing.T) {
	s, store, host, client := testDashboard(t)
	login(t, s, host, client)
	base := time.Now().UTC()
	params := url.Values{"root": {"/tmp/org"}, "exact": {"0"}, "harness": {"pi"}, "tier": {"coding"}, "stage": {"B"}, "status": {"200"}, "since": {base.Add(-time.Hour).Format(time.RFC3339Nano)}, "until": {base.Add(time.Hour).Format(time.RFC3339Nano)}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", host.URL+"/api/events/stream?"+params.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(resp.Status)
	}
	makeEvent := func(id, cwd string) telemetry.Event {
		return telemetry.Event{ID: id, Timestamp: base, Cwd: cwd, RepoRoot: cwd, Harness: "pi", Tier: "coding", Stage: "B", Status: 200, InputTokens: 500, CacheReadTokens: 200, OutputTokens: 50, DecisionMS: 21.3, Confidence: .9}
	}
	wrongStage := makeEvent("rule", "/tmp/org/repo-b")
	wrongStage.Stage = "A"
	wrongTime := makeEvent("old", "/tmp/org/repo-a")
	wrongTime.Timestamp = base.Add(-2 * time.Hour)
	events := []telemetry.Event{
		makeEvent("other", "/tmp/other/repo-c"), makeEvent("repo-a", "/tmp/org/repo-a"),
		wrongStage, makeEvent("prefix", "/tmp/org-extra/repo-d"), wrongTime, makeEvent("repo-b", "/tmp/org/repo-b"),
	}
	for _, e := range events {
		if !store.Record(e) {
			t.Fatal("failed to enqueue event")
		}
	}
	sc := bufio.NewScanner(resp.Body)
	var live []string
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var e telemetry.Event
		if err = json.Unmarshal([]byte(line[6:]), &e); err != nil {
			t.Fatal(err)
		}
		live = append(live, e.ID)
		if e.ID == "repo-b" {
			break
		}
	}
	if !slices.Equal(live, []string{"repo-a", "repo-b"}) {
		t.Fatalf("live SSE IDs %v, err %v", live, sc.Err())
	}
	getMetrics := func(q url.Values) []telemetry.Event {
		t.Helper()
		r, e := client.Get(host.URL + "/api/metrics?" + q.Encode())
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		var m struct {
			Events  []telemetry.Event `json:"events"`
			Timeout int               `json:"decision_timeout_ms"`
			Dropped int               `json:"dropped"`
		}
		if r.StatusCode != 200 {
			t.Fatal(r.Status)
		}
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		if m.Timeout != 1350 || m.Dropped != 0 {
			t.Fatalf("unexpected metrics %+v", m)
		}
		return m.Events
	}
	history := getMetrics(params)
	if len(history) != 2 || history[0].ID != "repo-b" || history[1].ID != "repo-a" {
		t.Fatalf("historical rows %+v", history)
	}
	params.Set("exact", "1")
	if rows := getMetrics(params); len(rows) != 0 {
		t.Fatal("exact root included descendants")
	}
	params.Set("root", "/tmp/org/repo-a")
	if rows := getMetrics(params); len(rows) != 1 || rows[0].ID != "repo-a" {
		t.Fatalf("exact workspace returned %+v", rows)
	}
	r, err := client.Get(host.URL + "/api/paths")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var paths struct {
		Paths []telemetry.Path `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&paths); err != nil {
		t.Fatal(err)
	}
	if len(paths.Paths) != 4 {
		t.Fatalf("deduplicated path inventory %+v", paths.Paths)
	}
}
