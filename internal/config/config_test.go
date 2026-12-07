package config

import (
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateRootSymlinkAndFailedReload(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "directory")
	link := filepath.Join(home, "alias")
	if e := os.Mkdir(real, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(real, link); e != nil {
		t.Skip(e)
	}
	c := Defaults()
	c.PrivatePaths = []string{link}
	b, _ := yaml.Marshal(c)
	os.WriteFile(filepath.Join(home, "config.yaml"), b, 0600)
	st := new(Store)
	if e := st.Reload(home); e != nil {
		t.Fatal(e)
	}
	canon, _ := filepath.EvalSymlinks(real)
	if st.Load().PrivatePaths[0] != canon {
		t.Fatal(st.Load().PrivatePaths)
	}
	prior := st.Load()
	os.Remove(link)
	if st.Reload(home) == nil || st.Load() != prior {
		t.Fatal("lost last valid privacy configuration")
	}
}
func TestKnownCloudModelCannotBePrivate(t *testing.T) {
	c := Defaults()
	m := c.Models[c.Decision[0]]
	m.Model = "example:cloud"
	c.Models[c.Decision[0]] = m
	if c.Validate() == nil {
		t.Fatal("remote engine allowed")
	}
}
