//go:build !no_images

package main

// Characterization tests: they pin today's image behaviour (C2 Phase 1).
// Do not edit the assertions here to make a later phase pass. Change
// images_fixture_test.go instead; any assertion change must name a
// compatibility decision in plans/plugin-architecture/decisions.md.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var jobIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// jobTraces returns the recorded trace events, newest first.
func jobTraces(t *testing.T, s *imageServer) []map[string]any {
	t.Helper()
	status, raw := s.operate(t, "stats", "traces", nil)
	if status != 200 {
		t.Fatalf("stats traces HTTP %d: %s", status, raw)
	}
	var page struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	return page.Events
}

func traceWithJob(t *testing.T, s *imageServer, jobID string) map[string]any {
	t.Helper()
	var found map[string]any
	waitFor(t, "trace with job_id "+jobID, func() bool {
		for _, e := range jobTraces(t, s) {
			if e["job_id"] == jobID {
				found = e
				return true
			}
		}
		return false
	})
	return found
}

func jobStatus(t *testing.T, s *imageServer, id string) string {
	t.Helper()
	status, raw := s.operate(t, "jobs", "get", map[string]any{"id": id})
	if status != 200 {
		t.Fatalf("jobs get HTTP %d: %s", status, raw)
	}
	v, _ := decodeObject(t, raw)["status"].(string)
	return v
}

func waitJobStatus(t *testing.T, s *imageServer, id, want string) {
	t.Helper()
	waitFor(t, "job "+id+" "+want, func() bool { return jobStatus(t, s, id) == want })
}

func errorMessage(t *testing.T, raw []byte) string {
	t.Helper()
	var v struct {
		Error any `json:"error"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("invalid error body %q", raw)
	}
	switch e := v.Error.(type) {
	case string:
		return e
	case map[string]any:
		m, _ := e["message"].(string)
		return m
	}
	return ""
}

func TestCharacterizationImageJob(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	result := s.nativeTurn(t, "Draw a blue fox.", "image-job-1")
	id, _ := result["job_id"].(string)
	link, _ := result["job_url"].(string)
	if result["schema_version"] != float64(1) || result["action"] != "local" || !jobIDPattern.MatchString(id) {
		t.Fatalf("image prompt did not queue a local job: %v", result)
	}
	if !strings.HasPrefix(link, s.URL+"/job.html#job="+id+"&receipt=") {
		t.Fatalf("job URL %q", link)
	}
	text, _ := result["text"].(string)
	if !strings.HasPrefix(text, "Local image job "+id+" (queued). Open the job to see its progress and PNG.\n") || !strings.HasSuffix(text, link) {
		t.Fatalf("job text %q", text)
	}
	if s.voter.count("/v1/systemone") != 1 {
		t.Fatal("the image prompt did not reach the voter once")
	}
	event := traceWithJob(t, s, id)
	if event["work_type"] != fakeImageType || event["selected_model"] != fakeImageID || event["backend"] != fakeImageID ||
		event["destination"] != "local" || event["status"] != float64(202) || event["stage"] != "B" || event["tier"] != fakeImageType {
		t.Fatalf("job event %v", event)
	}
	waitJobStatus(t, s, id, "succeeded")
	status, raw := s.operate(t, "jobs", "get", map[string]any{"id": id})
	job := decodeObject(t, raw)
	if status != 200 || job["id"] != id || job["size"] != float64(1024) || job["model"] != fakeImageID || job["work_type"] != fakeImageType ||
		job["harness"] != "codex" || job["artifact"] != "harness-image-"+id+".png" {
		t.Fatalf("job record %d %v", status, job)
	}
	// The same request ID replays the accepted job without a second render.
	again := s.nativeTurn(t, "Draw a blue fox.", "image-job-1")
	if again["action"] != "local" || again["job_id"] != id || fakeImageRenders() != 1 {
		t.Fatalf("replay %v, renders %d", again, fakeImageRenders())
	}
}

// Today a private image turn with a local voter queues the job, and the
// trace records its job_id at the top level.
func TestCharacterizationPrivateImageLocalVoter(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	result := s.nativeTurn(t, "@private Draw a blue fox.", "private-local-1")
	id, _ := result["job_id"].(string)
	if result["action"] != "local" || !jobIDPattern.MatchString(id) || result["job_url"] == nil {
		t.Fatalf("private image turn with a local voter: %v", result)
	}
	// The local voter is verified before it scores the private prompt.
	if s.voter.count("/api/show") != 1 || s.voter.count("/v1/systemone") != 1 {
		t.Fatalf("voter calls %v", s.voter.snapshot())
	}
	event := traceWithJob(t, s, id)
	if event["work_type"] != fakeImageType || event["selected_model"] != fakeImageID || event["status"] != float64(202) || event["privacy_blocked"] != false {
		t.Fatalf("private job event %v", event)
	}
	waitJobStatus(t, s, id, "succeeded")
}

// eligibleVoters drops a remote voter on a private turn. The image turn then
// falls back to the private block; no prompt reaches the remote voter. This
// pins the voter gate, not image privacy.
func TestCharacterizationPrivateImageRemoteVoter(t *testing.T) {
	s := newImageServer(t, imageServerOptions{remoteVoter: true})
	result := s.nativeTurn(t, "@private Draw a blue fox.", "private-remote-1")
	if result["action"] != "block" || result["text"] != "Work type decision unavailable" || result["job_id"] != nil || result["job_url"] != nil {
		t.Fatalf("private image turn with a remote voter: %v", result)
	}
	if s.voter.total() != 0 {
		t.Fatalf("the remote voter received a private prompt: %v", s.voter.snapshot())
	}
	if status, raw := s.operate(t, "jobs", "list", nil); status != 200 || strings.Contains(string(raw), `"id"`) {
		t.Fatalf("a job was queued: %d %s", status, raw)
	}
	var event map[string]any
	waitFor(t, "private block trace", func() bool {
		for _, e := range jobTraces(t, s) {
			if e["destination"] == "block" {
				event = e
				return true
			}
		}
		return false
	})
	if event["status"] != float64(403) || event["privacy_blocked"] != true || event["reason"] != "Work type decision unavailable" ||
		event["decision_fallback"] != true || event["tier"] != "private" || event["job_id"] != nil || event["decision_backend"] != "" {
		t.Fatalf("private block event %v", event)
	}
	// The same remote voter still decides a public image turn.
	public := s.nativeTurn(t, "Draw a blue fox.", "public-remote-1")
	if public["action"] != "local" || s.voter.count("/v1/systemone") != 1 || s.voter.count("/api/show") != 0 {
		t.Fatalf("public turn %v, voter %v", public, s.voter.snapshot())
	}
}

func TestCharacterizationImageSize(t *testing.T) {
	both := newImageServer(t, imageServerOptions{candidates: []string{fakeImageSmallID, fakeImageID}})
	d := both.testRoute(t, "Draw a 2048 px fox.")
	if d["destination"] != "local" || d["image_size"] != float64(2048) || d["selected_candidate"] != fakeImageID {
		t.Fatalf("2048 px decision %v", d)
	}
	if chain, _ := json.Marshal(d["chain"]); string(chain) != `["`+fakeImageID+`"]` {
		t.Fatalf("2048 px chain %s", chain)
	}
	if models, _ := json.Marshal(d["eligible_models"]); string(models) != `["`+fakeImageID+`"]` {
		t.Fatalf("2048 px eligible models %s", models)
	}
	d = both.testRoute(t, "Draw a fox.")
	if d["destination"] != "local" || d["image_size"] != float64(1024) || d["selected_candidate"] != fakeImageSmallID || d["capability"] != "image.generate" || d["work_type"] != fakeImageType {
		t.Fatalf("default size decision %v", d)
	}
	if chain, _ := json.Marshal(d["chain"]); string(chain) != `["`+fakeImageSmallID+`","`+fakeImageID+`"]` {
		t.Fatalf("default chain %s", chain)
	}
	// The only candidate cannot render 2048 px: it is dropped, and the turn
	// stays with the provider without asking the voter.
	small := newImageServer(t, imageServerOptions{candidates: []string{fakeImageSmallID}})
	d = small.testRoute(t, "Draw a 2048 px fox.")
	if d["destination"] != "provider" || d["image_size"] != nil || d["stage"] != "A" || small.voter.total() != 0 {
		t.Fatalf("unsupported size decision %v, voter %v", d, small.voter.snapshot())
	}
	// A size picks the worker on the native path too.
	result := both.nativeTurn(t, "Draw a 2048 px fox.", "size-1")
	id, _ := result["job_id"].(string)
	waitJobStatus(t, both, id, "succeeded")
	status, raw := both.operate(t, "jobs", "get", map[string]any{"id": id})
	if job := decodeObject(t, raw); status != 200 || job["size"] != float64(2048) || job["model"] != fakeImageID {
		t.Fatalf("2048 px job %v", job)
	}
}

func TestCharacterizationImageWorkerNotReady(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	setFakeImageReady(false)
	d := s.testRoute(t, "Draw a blue fox.")
	if d["destination"] != "provider" || d["image_size"] != nil || d["worker_readiness"] != nil || s.voter.total() != 0 {
		t.Fatalf("unready worker decision %v", d)
	}
}

func TestCharacterizationCodingPromptSkipsVoter(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	for _, prompt := range []string{"Write code to generate thumbnails.", "Explain how image generation works.", "Refactor the parser in main.go."} {
		result := s.nativeTurn(t, prompt, "coding-"+prompt)
		if result["action"] != "provider" || result["job_id"] != nil {
			t.Fatalf("%q: %v", prompt, result)
		}
		if d := s.testRoute(t, prompt); d["destination"] != "provider" || d["stage"] != "A" {
			t.Fatalf("%q decision %v", prompt, d)
		}
	}
	if s.voter.total() != 0 {
		t.Fatalf("a coding prompt reached the voter: %v", s.voter.snapshot())
	}
}

func TestCharacterizationGatewayRefusal(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	status, raw := s.gateway(t, "Draw a blue fox.")
	if status != http.StatusConflict || errorMessage(t, raw) != "Image jobs require a native harness submission with a working directory" {
		t.Fatalf("gateway image decision: %d %s", status, raw)
	}
	var v struct {
		Error struct{ Type string } `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Error.Type != "router_error" {
		t.Fatalf("gateway error type %s", raw)
	}
	if status, raw = s.operate(t, "jobs", "list", nil); status != 200 || strings.Contains(string(raw), `"id"`) {
		t.Fatalf("the gateway queued a job: %d %s", status, raw)
	}
	var event map[string]any
	waitFor(t, "gateway trace", func() bool {
		for _, e := range jobTraces(t, s) {
			if e["protocol"] == "chat" && e["status"] == float64(409) {
				event = e
				return true
			}
		}
		return false
	})
	if event["destination"] != "local" || event["work_type"] != fakeImageType || event["selected_model"] != fakeImageID || event["job_id"] != nil {
		t.Fatalf("gateway event %v", event)
	}
}

func TestCharacterizationJobsOperation(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	const failedPrompt = "Draw a red fox."
	setFakeImageFail(true)
	failed, _ := s.nativeTurn(t, failedPrompt, "jobs-failed")["job_id"].(string)
	waitJobStatus(t, s, failed, "failed")
	setFakeImageFail(false)
	status, raw := s.operate(t, "jobs", "get", map[string]any{"id": failed})
	if job := decodeObject(t, raw); status != 200 || job["error"] != "Local image generation failed." || job["artifact"] != nil {
		t.Fatalf("failed job %d %v", status, job)
	}

	check := func(name string, wantStatus int, wantMessage string, status int, raw []byte) {
		t.Helper()
		if status != wantStatus || wantMessage != "" && errorMessage(t, raw) != wantMessage {
			t.Fatalf("%s: HTTP %d %s, want %d %q", name, status, raw, wantStatus, wantMessage)
		}
	}
	missing := strings.Repeat("a", 32)
	status, raw = s.operate(t, "jobs", "get", map[string]any{"id": missing})
	check("get missing", 404, "image job or artifact not found", status, raw)
	status, raw = s.operate(t, "jobs", "cancel", map[string]any{"id": missing})
	check("cancel missing", 404, "image job or artifact not found", status, raw)
	status, raw = s.operate(t, "jobs", "cancel", map[string]any{"id": failed})
	check("cancel failed", 409, "idempotency key already used for a different image request", status, raw)
	status, raw = s.operate(t, "jobs", "retry", map[string]any{"id": failed, "key": "k1", "prompt": "Draw a green fox."})
	check("retry with another prompt", 409, "idempotency key already used for a different image request", status, raw)
	status, raw = s.operate(t, "jobs", "retry", map[string]any{"id": failed, "key": "k1"})
	check("retry without prompt", 400, "invalid image job", status, raw)
	status, raw = s.operate(t, "jobs", "list", map[string]any{"limit": 0})
	check("list limit 0", 400, "", status, raw)

	// Four live jobs fill the queue: one renders, three wait.
	release := holdFakeImageRenders(t)
	var held []string
	for i, prompt := range []string{"Draw a cat.", "Draw a dog.", "Draw an owl.", "Draw a bee."} {
		id, _ := s.nativeTurn(t, prompt, "jobs-held-"+string(rune('a'+i)))["job_id"].(string)
		held = append(held, id)
	}
	status, raw = s.operate(t, "jobs", "retry", map[string]any{"id": failed, "key": "k1", "prompt": failedPrompt})
	check("retry with a full queue", 429, "local image queue is full", status, raw)
	full := s.nativeTurn(t, "Draw a fish.", "jobs-full")
	if full["action"] != "block" || full["text"] != "The local image queue is full. Try again after a job finishes." {
		t.Fatalf("native turn with a full queue %v", full)
	}
	waitJobStatus(t, s, held[0], "running")
	status, raw = s.operate(t, "jobs", "cancel", map[string]any{"id": held[1]})
	if job := decodeObject(t, raw); status != 200 || job["status"] != "cancelled" {
		t.Fatalf("cancel queued %d %s", status, raw)
	}
	status, raw = s.operate(t, "jobs", "cancel", map[string]any{"id": held[0]})
	if job := decodeObject(t, raw); status != 200 || job["status"] != "cancelling" {
		t.Fatalf("cancel running %d %s", status, raw)
	}
	waitJobStatus(t, s, held[0], "cancelled")
	release()
	waitJobStatus(t, s, held[3], "succeeded")

	setFakeImageReady(false)
	status, raw = s.operate(t, "jobs", "retry", map[string]any{"id": failed, "key": "k2", "prompt": failedPrompt})
	check("retry with no ready worker", 503, "local image worker unavailable", status, raw)
	setFakeImageReady(true)
	status, raw = s.operate(t, "jobs", "retry", map[string]any{"id": failed, "key": "k3", "prompt": failedPrompt})
	retried := decodeObject(t, raw)
	if status != 200 || retried["retry_of"] != failed || retried["status"] != "queued" || retried["id"] == failed {
		t.Fatalf("retry %d %s", status, raw)
	}

	status, raw = s.operate(t, "jobs", "list", nil)
	var page struct {
		Jobs []map[string]any `json:"jobs"`
		Next string           `json:"next"`
	}
	if status != 200 || json.Unmarshal(raw, &page) != nil || len(page.Jobs) != 6 {
		t.Fatalf("jobs list %d %s", status, raw)
	}
	// stats traces carries job_id at the top level of each job event.
	if event := traceWithJob(t, s, held[2]); event["work_type"] != fakeImageType {
		t.Fatalf("trace %v", event)
	}
}

// todayReceipt seals a job receipt exactly as today's router does, so links
// minted before an upgrade keep opening after it.
func todayReceipt(t *testing.T, token, workspace, id string, expires time.Time) string {
	t.Helper()
	key := sha256.Sum256([]byte("harness-router/job-receipt/v1\x00" + token))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, g.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"workspace": workspace, "id": id, "expires": expires.Unix()})
	return base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, data, nil))
}

func TestCharacterizationJobReceipt(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	const prompt = "Draw a blue fox."
	result := s.nativeTurn(t, prompt, "receipt-1")
	id, _ := result["job_id"].(string)
	link, err := url.Parse(result["job_url"].(string))
	if err != nil || link.Path != "/job.html" {
		t.Fatalf("job URL %v", result["job_url"])
	}
	fragment, err := url.ParseQuery(link.Fragment)
	if err != nil || fragment.Get("job") != id || fragment.Get("receipt") == "" {
		t.Fatalf("job URL fragment %q", link.Fragment)
	}
	receipt := fragment.Get("receipt")
	waitJobStatus(t, s, id, "succeeded")

	// The job page itself is public; the receipt opens its one job.
	if status, raw := s.do(t, http.MethodGet, "/job.html", nil, nil); status != 200 || !strings.Contains(string(raw), "<html") {
		t.Fatalf("job page %d", status)
	}
	status, raw := s.receiptRequest(t, http.MethodGet, "/api/jobs/"+id, receipt)
	if job := decodeObject(t, raw); status != 200 || job["id"] != id || job["status"] != "succeeded" || strings.Contains(string(raw), prompt) {
		t.Fatalf("receipt read %d %s", status, raw)
	}
	status, raw = s.receiptRequest(t, http.MethodGet, "/api/jobs/"+id+"/preview", receipt)
	if status != 200 || !strings.HasPrefix(string(raw), "\x89PNG") {
		t.Fatalf("receipt preview %d", status)
	}
	for _, path := range []string{"/api/jobs/" + strings.Repeat("a", 32), "/api/jobs", "/api/work-types"} {
		if status, raw := s.receiptRequest(t, http.MethodGet, path, receipt); status != 401 {
			t.Fatalf("receipt opened %s: %d %s", path, status, raw)
		}
	}
	for _, action := range []string{"cancel", "retry"} {
		status, raw := s.receiptRequest(t, http.MethodPost, "/api/jobs/"+id+"/"+action, receipt)
		if status != 403 || errorMessage(t, raw) != "Job changes require the owning workspace dashboard" {
			t.Fatalf("receipt %s: %d %s", action, status, raw)
		}
	}
	if status, _ := s.do(t, http.MethodGet, "/api/jobs/"+id, nil, nil); status != 401 {
		t.Fatalf("job read with no credential: %d", status)
	}

	// A receipt sealed with today's key derivation opens the job.
	minted := todayReceipt(t, s.Token, s.Workspace, id, time.Now().Add(time.Hour))
	if status, raw := s.receiptRequest(t, http.MethodGet, "/api/jobs/"+id, minted); status != 200 || decodeObject(t, raw)["id"] != id {
		t.Fatalf("receipt minted with today's key: %d %s", status, raw)
	}
	expired := todayReceipt(t, s.Token, s.Workspace, id, time.Now().Add(-time.Minute))
	other := todayReceipt(t, "another-token", s.Workspace, id, time.Now().Add(time.Hour))
	for name, r := range map[string]string{"expired": expired, "another key": other} {
		if status, _ := s.receiptRequest(t, http.MethodGet, "/api/jobs/"+id, r); status != 401 {
			t.Fatalf("%s receipt: %d", name, status)
		}
	}
}

func TestCharacterizationTestRouteDecision(t *testing.T) {
	s := newImageServer(t, imageServerOptions{})
	d := s.testRoute(t, "Draw a blue fox.")
	for k, want := range map[string]any{
		"destination": "local", "stage": "B", "tier": fakeImageType, "work_type": fakeImageType, "capability": "image.generate",
		"selected_candidate": fakeImageID, "image_size": float64(1024), "private": false, "decision_backend": "voter",
		"reason": "Work type matched; ordered candidate selected", "decision_fallback": false, "schema_valid": true,
	} {
		if d[k] != want {
			t.Fatalf("test-route %s = %v, want %v (%v)", k, d[k], want, d)
		}
	}
	if fakeImageRenders() != 0 {
		t.Fatal("test-route queued a job")
	}
}
