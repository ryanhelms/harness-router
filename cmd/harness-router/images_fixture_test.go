//go:build !no_images

package main

// This is the one file the image characterization tests let later phases
// edit (C2 Phases 6, 10 and 13). It holds every call into today's Go API:
// server construction, the fake image worker and the CLI entry points. The
// assertion files images_characterization_test.go and
// images_cli_characterization_test.go use only HTTP, JSON, config.yaml bytes
// and the helpers below, and stay unchanged.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	"gopkg.in/yaml.v3"
)

// The fakes have their own IDs: media.RegisterWorker refuses the Ming and
// FLUX3 IDs. The small fake supports only 1024 px.
const (
	fakeImageID      = "test/fake-image"
	fakeImageSmallID = "test/fake-image-small"
	fakeImageType    = "image-generation"
)

// fakeImageWorker renders a gray PNG of the requested size. Its controls are
// process-wide because worker registration is.
type fakeImageWorker struct {
	ready   atomic.Bool
	fail    atomic.Bool
	renders atomic.Int32
	mu      sync.Mutex
	gate    chan struct{} // nil renders at once
}

func (f *fakeImageWorker) Ready(string) bool { return f.ready.Load() }

func (f *fakeImageWorker) Render(ctx context.Context, _ string, r media.Request, out io.Writer) error {
	f.renders.Add(1)
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-gate:
		}
	}
	if f.fail.Load() {
		return errors.New("fake worker failure")
	}
	return png.Encode(out, image.NewGray(image.Rect(0, 0, r.Size, r.Size)))
}

var (
	fakeImage         = &fakeImageWorker{}
	registerFakeImage sync.Once
)

func registerFakeImageWorkers(t *testing.T) {
	t.Helper()
	registerFakeImageWorkersOnce()
	fakeImage.ready.Store(true)
	fakeImage.fail.Store(false)
	fakeImage.renders.Store(0)
	fakeImage.mu.Lock()
	fakeImage.gate = nil
	fakeImage.mu.Unlock()
}

// setFakeImageReady makes the fake report its worker installed or not.
func setFakeImageReady(ready bool) { fakeImage.ready.Store(ready) }

// setFakeImageFail makes renders fail after the gate opens.
func setFakeImageFail(fail bool) { fakeImage.fail.Store(fail) }

// holdFakeImageRenders blocks renders until the returned release runs.
func holdFakeImageRenders(t *testing.T) (release func()) {
	gate := make(chan struct{})
	fakeImage.mu.Lock()
	fakeImage.gate = gate
	fakeImage.mu.Unlock()
	var once sync.Once
	release = func() {
		once.Do(func() {
			fakeImage.mu.Lock()
			if fakeImage.gate == gate {
				fakeImage.gate = nil
			}
			fakeImage.mu.Unlock()
			close(gate)
		})
	}
	t.Cleanup(release)
	return release
}

func fakeImageRenders() int { return int(fakeImage.renders.Load()) }

// fakeVoter is a System One decision model. It answers every question with
// the same probability and counts requests per path.
type fakeVoter struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls map[string]int
}

func newFakeVoter(t *testing.T, score float64) *fakeVoter {
	v := &fakeVoter{calls: map[string]int{}}
	v.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		v.calls[r.URL.Path]++
		v.mu.Unlock()
		switch r.URL.Path {
		case "/api/show":
			io.WriteString(w, `{"model_info":{"general.architecture":"test"},"capabilities":["decision"]}`)
		case "/v1/systemone":
			var body struct {
				Questions map[string]json.RawMessage `json:"questions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad request", 400)
				return
			}
			answers := map[string]any{}
			for k := range body.Questions {
				answers[k] = map[string]any{"type": "noul", "noul": score}
			}
			json.NewEncoder(w).Encode(map[string]any{"answers": answers})
		default:
			http.Error(w, "unexpected path", 404)
		}
	}))
	t.Cleanup(v.srv.Close)
	return v
}

func (v *fakeVoter) count(path string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls[path]
}

func (v *fakeVoter) snapshot() map[string]int {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]int, len(v.calls))
	for k, n := range v.calls {
		out[k] = n
	}
	return out
}

func (v *fakeVoter) total() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, c := range v.calls {
		n += c
	}
	return n
}

type imageServerOptions struct {
	remoteVoter bool     // the only decision model is not local
	candidates  []string // image work type candidates; default fakeImageID
}

// imageServer is a router over a temporary home with one enabled image work
// type, a fake voter and the fake image worker.
type imageServer struct {
	URL, Token, Workspace, Home string
	voter                       *fakeVoter
	client                      *http.Client
	api                         *ingress.Server
	images                      *images.Plugin // the linked images plugin; its Manager is the job queue
}

func newImageServer(t *testing.T, opts imageServerOptions) *imageServer {
	t.Helper()
	registerFakeImageWorkers(t)
	if len(opts.candidates) == 0 {
		opts.candidates = []string{fakeImageID}
	}
	home := t.TempDir()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	voter := newFakeVoter(t, 0.99)
	cfg := config.Unconfigured()
	cfg.Models["voter"] = config.Model{URL: voter.srv.URL, Model: "fake-voter", Protocol: "systemone", Local: !opts.remoteVoter}
	work := config.WorkType{ID: fakeImageType, Name: "Image generation", Description: "Draw an image.", Enabled: true, Capability: config.ImageGeneration}
	for _, id := range opts.candidates {
		cfg.Models[id], _ = config.ImageModel(id)
		work.Candidates = append(work.Candidates, config.WorkCandidate{Model: id})
	}
	cfg.Decision = []string{"voter"}
	cfg.WorkTypes = []config.WorkType{work}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, "config.yaml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return serveImageHome(t, home, workspace, voter)
}

func serveImageHome(t *testing.T, home, workspace string, voter *fakeVoter) *imageServer {
	t.Helper()
	registerFakeImageWorkers(t)
	if err := config.CompleteSetup(home, "", config.Model{}, func(c *config.Config) error { return c.Validate() }); err != nil {
		t.Fatal(err)
	}
	// Build the server the way serve does: plugins first, then the store.
	p, linked := linkedWithImages(home)
	plugins, err := compose(context.Background(), home, linked)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plugins.Close)
	log, err := telemetry.Open(home, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	api := plugins.server(home, "characterization-token", log)
	t.Cleanup(api.Close)
	host := httptest.NewServer(api)
	t.Cleanup(host.Close)
	api.DashboardURL = host.URL
	// Cleanups run last-in first-out: open any held render before Close waits.
	t.Cleanup(func() {
		fakeImage.mu.Lock()
		gate := fakeImage.gate
		fakeImage.gate = nil
		fakeImage.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			default:
				close(gate)
			}
		}
	})
	return &imageServer{URL: host.URL, Token: api.Token, Workspace: workspace, Home: home, voter: voter, client: host.Client(), api: api, images: p}
}

// linkedWithImages returns the plugins linked into this binary with a
// known images plugin, whose Manager is the daemon's job queue.
func linkedWithImages(home string) (*images.Plugin, []linkedPlugin) {
	p := images.New()
	plugins := linkedPlugins(home)
	for i := range plugins {
		if plugins[i].ID == images.ID {
			plugins[i] = linkedPlugin{Entry: imagesEntry(home, p), link: func(c *composed, enabled bool) (pluginLink, error) {
				return linkImages(c, p, enabled)
			}}
		}
	}
	return p, plugins
}

// do sends one request and returns the status and body.
func (s *imageServer) do(t *testing.T, method, path string, header http.Header, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.URL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, raw
}

func (s *imageServer) bearer() http.Header {
	return http.Header{"Authorization": {"Bearer " + s.Token}}
}

func decodeObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("invalid JSON %q: %v", raw, err)
	}
	return v
}

// nativeTurn submits a prompt through the native hook route.
func (s *imageServer) nativeTurn(t *testing.T, prompt, requestID string) map[string]any {
	t.Helper()
	status, raw := s.do(t, http.MethodPost, "/_router/native-turn", s.bearer(), map[string]any{
		"schema_version": 1, "harness": "codex", "cwd": s.Workspace, "prompt": prompt, "request_id": requestID,
	})
	if status != 200 {
		t.Fatalf("native turn HTTP %d: %s", status, raw)
	}
	return decodeObject(t, raw)
}

// testRoute returns the /_router/test-route decision JSON.
func (s *imageServer) testRoute(t *testing.T, prompt string) map[string]any {
	t.Helper()
	status, raw := s.do(t, http.MethodPost, "/_router/test-route", s.bearer(), map[string]any{"prompt": prompt, "cwd": s.Workspace, "harness": "codex"})
	if status != 200 {
		t.Fatalf("test-route HTTP %d: %s", status, raw)
	}
	return decodeObject(t, raw)
}

// gateway sends one chat-completions request through the /v1 gateway.
func (s *imageServer) gateway(t *testing.T, prompt string) (int, []byte) {
	t.Helper()
	h := s.bearer()
	h.Set("X-Harness-Cwd", s.Workspace)
	return s.do(t, http.MethodPost, "/v1/chat/completions", h, map[string]any{
		"model": "auto", "messages": []map[string]any{{"role": "user", "content": prompt}},
	})
}

// operate runs a CLI/MCP operation through the router's operation route.
func (s *imageServer) operate(t *testing.T, command, action string, args map[string]any) (int, []byte) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	return s.do(t, http.MethodPost, "/_router/operate", s.bearer(), map[string]any{
		"cwd": s.Workspace, "command": command, "action": action, "arguments": args,
	})
}

// receiptRequest calls the jobs API with only a receipt credential.
func (s *imageServer) receiptRequest(t *testing.T, method, path, receipt string) (int, []byte) {
	t.Helper()
	h := http.Header{"X-Harness-Router-Receipt": {receipt}}
	var body any
	if method == http.MethodPost {
		h.Set("Origin", s.URL)
		body = map[string]any{}
	}
	return s.do(t, method, path, h, body)
}

// dashboardGet opens a workspace dashboard session and reads one API path.
func (s *imageServer) dashboardGet(t *testing.T, path string) (int, []byte) {
	t.Helper()
	status, raw := s.do(t, http.MethodPost, "/_router/ui/ticket", s.bearer(), map[string]any{"cwd": s.Workspace})
	if status != 200 {
		t.Fatalf("ticket HTTP %d: %s", status, raw)
	}
	ticket, _ := decodeObject(t, raw)["ticket"].(string)
	b, _ := json.Marshal(map[string]string{"ticket": ticket})
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/_router/ui/exchange", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	exchanged, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("exchange HTTP %d: %s", res.StatusCode, exchanged)
	}
	view, _ := decodeObject(t, exchanged)["view"].(string)
	h := http.Header{"X-Harness-Router-View": {view}}
	for _, c := range res.Cookies() {
		h.Add("Cookie", c.Name+"="+c.Value)
	}
	return s.do(t, http.MethodGet, path, h, nil)
}

// waitFor polls until ok returns true or five seconds pass.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// --- CLI entry points ---

// writeVerifiedHome writes config.yaml and completes setup for it.
func writeVerifiedHome(t *testing.T, yamlText string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(yamlText), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.CompleteSetup(home, "", config.Model{}, func(c *config.Config) error { return c.Validate() }); err != nil {
		t.Fatal(err)
	}
	return home
}

// loadHome loads a router home the way every CLI command does.
func loadHome(home string) error {
	registerFakeImageWorkersOnce()
	_, err := load(home)
	return err
}

func registerFakeImageWorkersOnce() {
	registerFakeImage.Do(func() {
		for _, c := range []media.WorkerCapability{
			{Version: 1, ID: fakeImageID, Protocol: "fakeimg", WireModel: "test/fake-image-wire", SquareSizes: []int{1024, 2048}},
			{Version: 1, ID: fakeImageSmallID, Protocol: "fakeimg", WireModel: "test/fake-image-small-wire", SquareSizes: []int{1024}},
		} {
			if err := registerImageWorker(c, fakeImage); err != nil {
				panic(err)
			}
		}
	})
}

// runEnableImages runs `harness-router enable-images [--model m]` with every
// local worker reported as installed.
func runEnableImages(home, model string) error {
	return selectImageWorker(home, model, func(string) bool { return true })
}

// runRulesCommand runs `harness-router rules <verb>` from a directory.
func runRulesCommand(t *testing.T, home, cwd, verb, input string) (map[string]any, error) {
	t.Helper()
	t.Setenv("HARNESS_ROUTER_HOME", home)
	prior, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(prior)
	var out bytes.Buffer
	if err = runRules([]string{verb}, strings.NewReader(input), &out); err != nil {
		return nil, err
	}
	return decodeObject(t, out.Bytes()), nil
}

// serveHome serves an existing verified home with a local fake voter.
func serveHome(t *testing.T, home string) *imageServer {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return serveImageHome(t, home, workspace, newFakeVoter(t, 0.99))
}
