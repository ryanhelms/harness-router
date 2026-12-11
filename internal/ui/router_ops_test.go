package ui

import (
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
const window = { crypto: globalThis.crypto };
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
