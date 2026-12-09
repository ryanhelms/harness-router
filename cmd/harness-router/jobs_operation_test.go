//go:build !no_images

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/mcp"
	"github.com/ryanhelms/harness-router/internal/operation"
	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/internal/service"
)

// operateAt posts one jobs operation to api, as the CLI does.
func operateAt(t *testing.T, api *ingress.Server, cwd, action string, args map[string]any) (int, []byte) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"cwd": cwd, "command": "jobs", "action": action, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/_router/operate", bytes.NewReader(body))
	r.Host = "127.0.0.1"
	r.Header.Set("Authorization", "Bearer "+api.Token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

// TestJobsDisabled503: with images disabled, every jobs action the CLI and
// the MCP tools send answers 503 "images is disabled", not 400, and
// nothing dereferences a missing queue. The MCP tool catalog is static and
// still lists the jobs tools.
func TestJobsDisabled503(t *testing.T) {
	registerFakeImageWorkers(t)
	home := writeVerifiedHome(t, reservedImageConfig+"plugins:\n  disabled: [images]\n")
	c, err := compose(context.Background(), home, linkedPlugins(home))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	api := c.server(home, "jobs-disabled-token", nil)
	defer api.Close()
	daemon := httptest.NewServer(api)
	defer daemon.Close()
	u, err := url.Parse(daemon.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_ROUTER_TOKEN", api.Token)
	for _, action := range []string{"list", "get", "cancel", "retry"} {
		status, raw := operateAt(t, api, workspace, action, map[string]any{"id": strings.Repeat("a", 32)})
		if status != 503 || errorMessage(t, raw) != "images is disabled" {
			t.Fatalf("jobs %s: HTTP %d %s", action, status, raw)
		}
		// The CLI, which the MCP tools run, reads the daemon's message.
		args, _ := json.Marshal(map[string]any{"id": strings.Repeat("a", 32)})
		if _, err := remoteOperation(context.Background(), service.Runtime{Port: port}, workspace, operation.Call{Command: "jobs", Action: action, Arguments: args}); err == nil || err.Error() != "images is disabled" {
			t.Fatalf("CLI jobs %s: %v", action, err)
		}
	}

	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	var out bytes.Buffer
	if err := mcp.Serve(context.Background(), strings.NewReader(in), &out, os.Args[0], workspace); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"list_jobs", "get_job", "cancel_job", "retry_job"} {
		if !strings.Contains(out.String(), `"name":"`+name+`"`) {
			t.Fatalf("tools/list lacks %s: %s", name, out.String())
		}
	}
}

// The daemon has exactly one owner of the job queue's Close: the images
// plugin's link, which the composition closes at shutdown. Closing the
// server leaves the queue running.
func TestImagesQueueClosedByLinkOnly(t *testing.T) {
	registerFakeImageWorkers(t)
	home := writeVerifiedHome(t, reservedImageConfig)
	p, plugins := linkedWithImages(home)
	c, err := compose(context.Background(), home, plugins)
	if err != nil {
		t.Fatal(err)
	}
	api := c.server(home, "token", nil)
	m := p.Manager()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	submit := func(key string) error {
		_, err := m.Submit(workspace, media.Request{Model: fakeImageID, Size: 1024, Harness: "codex", WorkType: fakeImageType, Reason: "Image was requested", Prompt: "Draw a blue fox.", IdempotencyKey: key})
		return err
	}
	api.Close()
	if err := submit("after-server-close"); err != nil {
		t.Fatalf("Server.Close closed the job queue: %v", err)
	}
	c.Close()
	if err := submit("after-shutdown"); err != media.ErrUnavailable {
		t.Fatalf("closing the composition left the job queue open: %v", err)
	}
}

// receiptWorker renders a PNG whose first pixel encodes the seed, so a
// test can tell which job's artifact it got.
type receiptWorker struct{}

func (receiptWorker) Ready(string) bool { return true }
func (receiptWorker) Render(ctx context.Context, home string, r media.Request, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	img := image.NewNRGBA(image.Rect(0, 0, r.Size, r.Size))
	img.SetNRGBA(0, 0, color.NRGBA{R: uint8(r.Seed), A: 255})
	return png.Encode(out, img)
}

const receiptModel = "fixture/receipt"

var registerReceiptWorker sync.Once

// A completed job reads the same through its receipt link and through the
// jobs operation, in its own workspace only. Moved from internal/ingress
// in C2 Phase 12: jobs now needs the images plugin.
func TestCompletedImageJobAgreesAcrossReceiptAndCLIOperation(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("image publication requires a supported local filesystem backend")
	}
	const size = 64
	registerReceiptWorker.Do(func() {
		if err := registerImageWorker(media.WorkerCapability{Version: 1, ID: receiptModel, Protocol: "receiptfixture", WireModel: "fixture/receipt", SquareSizes: []int{size}}, receiptWorker{}); err != nil {
			t.Fatal(err)
		}
	})
	s := newImageServer(t, imageServerOptions{})
	queue := s.images.Manager()
	makeJob := func(seed int64) (string, media.Job) {
		t.Helper()
		ws, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		req := media.Request{Model: receiptModel, Size: size, Seed: seed, Harness: "codex", WorkType: "logo", Reason: "Image was requested", Prompt: "private synthetic illustration", IdempotencyKey: "same-request"}
		j, err := queue.Submit(ws, req)
		if err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			j, err = queue.Get(ws, j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if j.Status == "succeeded" {
				return ws, j
			}
			if j.Status == "failed" || j.Status == "canceled" {
				t.Fatal(j)
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("image job did not finish")
		return "", media.Job{}
	}
	a, ja := makeJob(31)
	b, jb := makeJob(72)
	if ja.ID == jb.ID || ja.Artifact == "" || ja.Attempts != 1 {
		t.Fatal(ja, jb)
	}
	token := func(ws, id string) string {
		t.Helper()
		u, err := url.Parse(s.api.UI.JobLink(s.URL, ws, id))
		if err != nil {
			t.Fatal(err)
		}
		q, err := url.ParseQuery(u.Fragment)
		if err != nil || q.Get("job") != id || q.Get("receipt") == "" {
			t.Fatal(q, err)
		}
		return q.Get("receipt")
	}
	getReceipt := func(id, action, receipt string) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, s.URL+"/api/jobs/"+id+action, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Harness-Router-Receipt", receipt)
		res, err := s.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, out
	}
	operate := func(ws, action string, args map[string]any) (int, []byte) {
		t.Helper()
		return s.do(t, http.MethodPost, "/_router/operate", s.bearer(), map[string]any{"cwd": ws, "command": "jobs", "action": action, "arguments": args})
	}
	for _, tc := range []struct {
		ws, foreign string
		job, other  media.Job
	}{{a, b, ja, jb}, {b, a, jb, ja}} {
		current := tc.job
		tokenHere := token(tc.ws, current.ID)
		n, _, receipt := getReceipt(current.ID, "", tokenHere)
		code, read := operate(tc.ws, "get", map[string]any{"id": current.ID})
		if n != 200 || code != 200 {
			t.Fatal(n, code, string(receipt), string(read))
		}
		for _, encoded := range [][]byte{receipt, read} {
			var row media.Job
			if err := json.Unmarshal(encoded, &row); err != nil || !reflect.DeepEqual(row, current) || bytes.Contains(encoded, []byte("private synthetic illustration")) {
				t.Fatalf("job view %s: %v", encoded, err)
			}
		}
		for _, args := range []map[string]any{{}, {"limit": 10}} {
			n, listing := operate(tc.ws, "list", args)
			var page media.Page
			if n != 200 || json.Unmarshal(listing, &page) != nil || len(page.Jobs) != 1 || !reflect.DeepEqual(page.Jobs[0], current) || strings.Contains(string(listing), tc.other.ID) {
				t.Fatalf("workspace job page %d %s", n, listing)
			}
		}
		if n, _ := operate(tc.ws, "list", map[string]any{"limit": 0}); n != 400 {
			t.Fatalf("explicit zero page size returned %d", n)
		}
		n, header, raw := getReceipt(current.ID, "/preview", tokenHere)
		im, err := png.Decode(bytes.NewReader(raw))
		if n != 200 || header.Get("Content-Type") != "image/png" || err != nil || im.Bounds().Dx() != size || im.Bounds().Dy() != size {
			t.Fatalf("invalid receipt PNG %d %v", n, err)
		}
		r, _, _, _ := im.At(0, 0).RGBA()
		if r != uint32(current.Seed)*257 {
			t.Fatal("receipt returned another job's artifact", r, current.Seed)
		}
		if n, foreign := operate(tc.foreign, "get", map[string]any{"id": current.ID}); n != 404 || bytes.Contains(foreign, []byte(current.Artifact)) {
			t.Fatalf("foreign job metadata %d %s", n, foreign)
		}
		if n, _, _ := getReceipt(tc.other.ID, "", tokenHere); n != 401 {
			t.Fatal("receipt was reusable for another job", n)
		}
		if n, _, _ := getReceipt(current.ID, "", token(tc.foreign, current.ID)); n != 404 {
			t.Fatal("dashboard reached a foreign workspace", n)
		}
	}
}
