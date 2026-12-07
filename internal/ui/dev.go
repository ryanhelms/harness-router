package ui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// Development assets are opt-in and constrained to the three known dashboard
// resources. The installed binary serves embedded assets by default.
func (s *Server) UseDevelopmentAssets(root string) error {
	abs, e := filepath.Abs(root)
	if e != nil {
		return e
	}
	for _, name := range []string{"index.html", "style.css", "app.js", "../dev-reload.js"} {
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
	for _, name := range []string{"index.html", "style.css", "app.js", "../dev-reload.js"} {
		b, e := os.ReadFile(filepath.Join(s.devRoot, name))
		if e != nil {
			return "", e
		}
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:16]), nil
}
func (s *Server) asset(name string) ([]byte, error) {
	if s.devRoot == "" {
		return assets.ReadFile("public/" + name)
	}
	b, e := os.ReadFile(filepath.Join(s.devRoot, name))
	if e != nil || name != "app.js" {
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
