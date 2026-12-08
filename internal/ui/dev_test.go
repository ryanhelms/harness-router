package ui

import (
	"bytes"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevelopmentAssetsReloadAndProductionIsolation(t *testing.T) {
	dir := t.TempDir()
	public := filepath.Join(dir, "public")
	os.Mkdir(public, 0700)
	for _, n := range developmentFiles {
		os.WriteFile(filepath.Join(public, n), []byte(n), 0600)
	}
	os.WriteFile(filepath.Join(dir, "dev-reload.js"), []byte("const revision='__HARNESS_ROUTER_DEV_REVISION__';"), 0600)
	srv := New(nil, func() int { return 1500 })
	r := httptest.NewRequest("GET", "/_router/dev/revision", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	if e := srv.UseDevelopmentAssets(public); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	before, _ := srv.revision()
	js, _ := srv.asset("app.js")
	if !bytes.Contains(js, []byte(before)) || bytes.Contains(js, []byte("__HARNESS_ROUTER_DEV_REVISION__")) {
		t.Fatal(string(js))
	}
	os.WriteFile(filepath.Join(public, "style.css"), []byte("body{display:grid}"), 0600)
	after, _ := srv.revision()
	if before == after {
		t.Fatal("edit did not change revision")
	}
	os.WriteFile(filepath.Join(public, "routing.css"), []byte("body{display:block}"), 0600)
	rulesRevision, err := srv.revision()
	if err != nil || after == rulesRevision {
		t.Fatalf("rule editor edit did not advance revision: %v", err)
	}
	editor, err := srv.asset("routing.js")
	if err != nil || !bytes.Contains(editor, []byte(rulesRevision)) {
		t.Fatalf("rule editor reload client is missing: %v", err)
	}
	ticket, e := srv.MintTicket(dir)
	if e != nil {
		t.Fatal(e)
	}
	cookie, view, ok := srv.auth.exchange(ticket)
	if !ok {
		t.Fatal("exchange")
	}
	r.Header.Set("X-Harness-Router-View", view)
	r.AddCookie(&http.Cookie{Name: viewCookieName(sha256.Sum256([]byte(view))), Value: cookie})
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), rulesRevision) {
		t.Fatal(w.Code, w.Body.String())
	}
}
