package ui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var developmentFiles = []string{
	"index.html", "style.css", "app.js",
	"routing.html", "routing.css", "routing.js", "work-types.js", "router-ops.js", "jobs.js", "operations.js", "job.html",
	"../dev-reload.js",
}

// Development assets are opt-in and constrained to the known dashboard
// resources. The installed binary serves embedded assets by default.
func (s *Server) UseDevelopmentAssets(root string) error {
	abs, e := filepath.Abs(root)
	if e != nil {
		return e
	}
	for _, name := range developmentFiles {
		fi, e := os.Stat(filepath.Join(abs, name))
		if e != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("missing dashboard asset %s", name)
		}
	}
	s.devRoot = abs
	return nil
}
func (s *Server) revision() (string, error) {
	h := sha256.New()
	for _, name := range developmentFiles {
		b, e := os.ReadFile(filepath.Join(s.devRoot, name))
		if e != nil {
			return "", e
		}
		h.Write(b)
	}
	// Panel assets count too, so editing a panel reloads the dashboard when
	// its files come from disk. With no panels the revision is unchanged.
	for _, p := range s.sortedPanels() {
		for _, name := range p.Meta.Assets {
			b, e := fs.ReadFile(p.Assets, string(name))
			if e != nil {
				return "", e
			}
			fmt.Fprintf(h, "\x00%s/%s\x00%d\x00", p.Plugin, name, len(b))
			h.Write(b)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:16]), nil
}
func (s *Server) asset(name string) ([]byte, error) {
	if s.devRoot == "" {
		return assets.ReadFile("public/" + name)
	}
	b, e := os.ReadFile(filepath.Join(s.devRoot, name))
	if e != nil || (name != "app.js" && name != "routing.js") {
		return b, e
	}
	client, e := os.ReadFile(filepath.Join(s.devRoot, "..", "dev-reload.js"))
	if e != nil {
		return b, nil
	}
	rev, e := s.revision()
	if e != nil {
		return nil, e
	}
	b = append(b, '\n', ';', '\n')
	return append(b, bytes.ReplaceAll(client, []byte("__HARNESS_ROUTER_DEV_REVISION__"), []byte(rev))...), nil
}
