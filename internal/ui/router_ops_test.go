package ui

import (
	"encoding/json"
	"go/parser"
	gotoken "go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestRouterOpsWithoutJobs: window.RouterOps, which operations.js and the
// all-time stats in app.js call, comes from router-ops.js, so both work
// without jobs.js, which the images panel now owns.
func TestRouterOpsWithoutJobs(t *testing.T) {
	s := New(nil, nil)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	w := get("/router-ops.js")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || !strings.Contains(w.Body.String(), "window.RouterOps = Object.freeze(") {
		t.Fatalf("router-ops.js: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !Handles("/router-ops.js") || !slices.Contains(developmentFiles, "router-ops.js") {
		t.Fatal("router-ops.js is not a dashboard asset")
	}

	// Only router-ops.js defines RouterOps.
	scripts, err := fs.Glob(assets, "public/*.js")
	if err != nil || len(scripts) == 0 {
		t.Fatal(scripts, err)
	}
	define := regexp.MustCompile(`window\.RouterOps\s*=`)
	for _, name := range scripts {
		b, err := assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if defines := define.Match(b); defines != (name == "public/router-ops.js") {
			t.Errorf("%s defines window.RouterOps: %v", name, defines)
		}
	}

	// The console loads router-ops.js before the scripts that use it.
	index := get("/index.html").Body.String()
	at := func(script string) int {
		i := strings.Index(index, `<script src="`+script+`" defer></script>`)
		if i < 0 {
			t.Fatalf("index.html does not load %s", script)
		}
		return i
	}
	if ops := at("router-ops.js"); ops > at("operations.js") || ops > at("app.js") {
		t.Fatal("router-ops.js loads after a script that uses it")
	}

	// jobs.js and job.html belong to the images panel. Without it the
	// kernel serves neither, and the console has no Image jobs section.
	for _, name := range []string{"public/jobs.js", "public/job.html"} {
		if _, err := assets.ReadFile(name); err == nil {
			t.Errorf("the kernel still embeds %s", name)
		}
	}
	for _, path := range []string{"/jobs.js", "/job.html", "/api/jobs", "/api/jobs/" + strings.Repeat("a", 32)} {
		if w := get(path); w.Code != 404 {
			t.Errorf("%s without the images panel: %d", path, w.Code)
		}
	}
	if Handles("/jobs.js") || slices.Contains(developmentFiles, "jobs.js") || slices.Contains(developmentFiles, "job.html") {
		t.Error("jobs.js or job.html is still a kernel asset")
	}
	if strings.Contains(index, "jobs.js") || strings.Contains(index, "Image jobs") || strings.Contains(index, "workspace-jobs") {
		t.Error("index.html still has the image jobs list")
	}
	// routing.html keeps a hidden Image jobs section that routing.js fills
	// from the images panel (TestRoutingHostsImagesJobs).
	if strings.Contains(get("/routing.html").Body.String(), "jobs.js") {
		t.Error("routing.html loads jobs.js itself")
	}

	t.Run("node", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node is not installed")
		}
		src, err := assets.ReadFile("public/router-ops.js")
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		ops := filepath.Join(dir, "router-ops.js")
		if err := os.WriteFile(ops, src, 0600); err != nil {
			t.Fatal(err)
		}
		// Load router-ops.js alone and post one operation through it.
		script := `
const vm = require('vm'), fs = require('fs');
const window = { crypto: globalThis.crypto || require('crypto').webcrypto };
vm.runInNewContext(fs.readFileSync(process.argv[1], 'utf8'), { window, JSON, Error, Uint8Array, Array });
const Ops = window.RouterOps;
if (!Object.isFrozen(Ops) || typeof Ops.post !== 'function' || !/^[0-9a-f-]{36}$/.test(Ops.key())) throw new Error('RouterOps shape');
let seen;
const fetchFn = async (url, o) => { seen = { url, o }; return { ok: true, status: 200, json: async () => ({ dashboard: {} }) }; };
Ops.post(fetchFn, 'stats', 'get', {}).then((data) => {
  const body = JSON.parse(seen.o.body);
  if (seen.url !== '/api/operations' || seen.o.method !== 'POST' || body.command !== 'stats' || body.action !== 'get' || !data.dashboard) throw new Error('post ' + JSON.stringify(seen));
  const failing = async () => ({ ok: false, status: 403, json: async () => ({ error: 'denied' }) });
  return Ops.post(failing, 'session', 'start', {}).then(() => { throw new Error('no error'); }, (e) => {
    if (e.status !== 403 || !e.data || e.data.error !== 'denied') throw e;
    console.log('ok');
  });
}).catch((e) => { console.error(e); process.exit(1); });
`
		out, err := exec.Command(node, "-e", script, ops).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("node: %v\n%s", err, out)
		}
	})
}

// The dashboard no longer imports the images plugin or its media package:
// the jobs panel and its API belong to the plugin.
func TestUIDoesNotImportPlugins(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			if strings.Contains(spec.Path.Value, "/internal/plugins/") {
				t.Errorf("%s imports %s", name, spec.Path.Value)
			}
		}
	}
}

// TestRoutingHostsImagesJobs: the work-types page shows its Image jobs
// section, hosting the images panel's <images-jobs>, only when
// /api/plugins lists that panel. Without it the section stays hidden and
// the page requests nothing else.
func TestRoutingHostsImagesJobs(t *testing.T) {
	s := New(nil, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/routing.html", nil))
	if !strings.Contains(w.Body.String(), `<section id="workspace-jobs" class="block" aria-labelledby="h-workspace-jobs" hidden>`) {
		t.Fatal("routing.html has no hidden Image jobs section")
	}
	src, err := assets.ReadFile("public/routing.js")
	if err != nil {
		t.Fatal(err)
	}
	const begin, end = "// ---------- image jobs panel ----------", "// ---------- end image jobs panel ----------"
	i, j := strings.Index(string(src), begin), strings.Index(string(src), end)
	if i < 0 || j < i {
		t.Fatal("routing.js has no image jobs panel block")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	block := filepath.Join(dir, "jobs-block.js")
	if err := os.WriteFile(block, src[i:j], 0600); err != nil {
		t.Fatal(err)
	}
	// Run routing.js's block against a fake page for each /api/plugins answer.
	script := `
const fs = require('fs'), vm = require('vm');
const block = fs.readFileSync(process.argv[1], 'utf8');
async function run(answer) {
  const requests = [], scripts = [], started = [];
  const section = { hidden: true, children: [], append(n) { this.children.push(n); } };
  const document = {
    createElement: (tag) => ({ tag, start(f) { started.push(f); } }),
    head: { append: (s) => scripts.push(s.src + ' ' + s.type) },
  };
  let define;
  const customElements = { whenDefined: (name) => new Promise((r) => { define = () => r(name); }) };
  const authedFetch = async (url) => { requests.push(url); return answer; };
  const ctx = { document, customElements, authedFetch, $: (id) => (id === 'workspace-jobs' ? section : null), Array, JSON };
  vm.runInNewContext(block + '\nthis.jobsStart = jobsStart;', ctx);
  await ctx.jobsStart();
  await ctx.jobsStart();
  if (define) { define(); await new Promise((r) => setTimeout(r, 0)); }
  return { hidden: section.hidden, elements: section.children.map((n) => n.tag), requests, scripts, started: started.length };
}
const json = (v) => ({ ok: true, json: async () => v });
const images = { plugin: 'images', id: 'jobs', title: 'Image jobs', element: 'images-jobs', module: '/plugins/images/jobs.js' };
(async () => {
  console.log(JSON.stringify({
    enabled: await run(json({ panels: [images] })),
    disabled: await run(json({ panels: [] })),
    signedOut: await run(null),
    refused: await run({ ok: false, json: async () => ({}) }),
  }));
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := exec.Command(node, "-e", script, block).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]struct {
		Hidden   bool
		Elements []string
		Requests []string
		Scripts  []string
		Started  int
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	on := got["enabled"]
	if on.Hidden || !slices.Equal(on.Elements, []string{"images-jobs"}) || !slices.Equal(on.Scripts, []string{"/plugins/images/jobs.js module"}) ||
		on.Started != 1 || !slices.Equal(on.Requests, []string{"/api/plugins"}) {
		t.Fatalf("images enabled: %+v", on)
	}
	for _, name := range []string{"disabled", "signedOut", "refused"} {
		off := got[name]
		if !off.Hidden || len(off.Elements) != 0 || len(off.Scripts) != 0 || off.Started != 0 {
			t.Fatalf("%s: %+v", name, off)
		}
		for _, r := range off.Requests {
			if r != "/api/plugins" {
				t.Fatalf("%s requested %s", name, r)
			}
		}
	}
}
