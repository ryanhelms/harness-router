package config

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const pluginsSection = "plugins:\n  disabled: [images]\n  order:\n    kernel.generate: [images]\n"

func wantPluginsSection() Plugins {
	return Plugins{Disabled: []string{"images"}, Order: map[string][]string{"kernel.generate": {"images"}}}
}

func TestPluginSettingsDefault(t *testing.T) {
	s, _, _ := routingFixture(t, editorConfig)
	if p := s.Load().Plugins; len(p.Disabled) != 0 || len(p.Order) != 0 {
		t.Fatalf("missing plugins: section must enable everything and reorder nothing, got %#v", p)
	}
	for _, raw := range []string{editorConfig, "", "plugins:\n", "plugins: {}\n"} {
		p, err := PluginSettings([]byte(raw))
		if err != nil || len(p.Disabled) != 0 || len(p.Order) != 0 {
			t.Fatalf("PluginSettings(%q) = %#v, %v; want the zero value", raw, p, err)
		}
	}
}

func TestPluginSettingsRoundTrip(t *testing.T) {
	raw := []byte(editorConfig + pluginsSection)
	home := t.TempDir()
	b := FileBackend(home)
	if _, err := b.Write(context.Background(), PolicyKey, raw, ""); err != nil {
		t.Fatal(err)
	}
	doc, err := b.Read(context.Background(), PolicyKey)
	if err != nil || !bytes.Equal(doc.Raw, raw) {
		t.Fatalf("file backend changed the document: %v\n%s", err, doc.Raw)
	}
	s := new(Store)
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	if got := s.Load().Plugins; !reflect.DeepEqual(got, wantPluginsSection()) {
		t.Fatalf("decoded %#v", got)
	}
	if got, err := PluginSettings(doc.Raw); err != nil || !reflect.DeepEqual(got, wantPluginsSection()) {
		t.Fatalf("PluginSettings = %#v, %v", got, err)
	}
	encoded, err := yaml.Marshal(s.Load().Plugins)
	if err != nil {
		t.Fatal(err)
	}
	var again Plugins
	if err := yaml.Unmarshal(encoded, &again); err != nil || !reflect.DeepEqual(again, wantPluginsSection()) {
		t.Fatalf("re-encoded plugins do not round-trip: %#v, %v", again, err)
	}

	// An editor save keeps the section exactly as it was.
	r, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}
	if _, err := s.SaveRouting(home, r.Revision, r.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(home + "/config.yaml")
	if err != nil || !bytes.Contains(saved, []byte(pluginsSection)) || !reflect.DeepEqual(s.Load().Plugins, wantPluginsSection()) {
		t.Fatalf("editor save changed plugins: %v\n%s", err, saved)
	}
}

func TestPluginSettingsOmittedWhenEmpty(t *testing.T) {
	encoded, err := yaml.Marshal(Unconfigured())
	if err != nil || bytes.Contains(encoded, []byte("plugins")) {
		t.Fatalf("an empty plugins section must not be written: %v\n%s", err, encoded)
	}
	s, home, path := routingFixture(t, editorConfig)
	r, err := s.Routing(home)
	if err != nil {
		t.Fatal(err)
	}
	r.Tiers["coding"] = []string{"local"}
	if _, err := s.SaveRouting(home, r.Revision, r.RoutingSettings); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	if bytes.Contains(saved, []byte("plugins")) {
		t.Fatalf("an unchanged save wrote a plugins key:\n%s", saved)
	}
}

func TestPluginSettingsRejected(t *testing.T) {
	for name, section := range map[string]string{
		"unknown key":            "plugins:\n  enabled: [images]\n",
		"unknown order key":      "plugins:\n  order:\n    kernel.generate: [images]\n  extra: 1\n",
		"duplicate disabled":     "plugins:\n  disabled: [images, images]\n",
		"duplicate in order":     "plugins:\n  order:\n    kernel.generate: [images, images]\n",
		"slot without a dot":     "plugins:\n  order:\n    generate: [images]\n",
		"slot with empty owner":  "plugins:\n  order:\n    .generate: [images]\n",
		"slot with empty name":   "plugins:\n  order:\n    kernel.: [images]\n",
		"disable kernel":         "plugins:\n  disabled: [kernel]\n",
		"empty plugin ID":        "plugins:\n  disabled: ['']\n",
		"plugin ID with a dot":   "plugins:\n  disabled: [images.worker]\n",
		"order plugin with dot":  "plugins:\n  order:\n    kernel.generate: [images.worker]\n",
		"order plugin empty":     "plugins:\n  order:\n    kernel.generate: ['']\n",
		"plugins is a sequence":  "plugins: [images]\n",
		"disabled is a mapping":  "plugins:\n  disabled: {images: true}\n",
		"order value not a list": "plugins:\n  order:\n    kernel.generate: images\n",
	} {
		t.Run(name, func(t *testing.T) {
			raw := []byte(editorConfig + section)
			if _, err := decodeConfig(raw); err == nil {
				t.Fatal("full decode accepted invalid plugins section")
			}
			if _, err := PluginSettings(raw); err == nil {
				t.Fatal("PluginSettings accepted invalid plugins section")
			}
		})
	}
	c := Defaults()
	c.Plugins.Disabled = []string{"kernel"}
	if c.Validate() == nil {
		t.Fatal("Validate accepted disabling kernel")
	}
}

func TestPluginSettingsLenient(t *testing.T) {
	// Every other section here fails full validation: an unknown top-level
	// key, an unknown protocol and a tier naming an unknown backend.
	raw := []byte("future_section: {anything: 1}\nmodels:\n  bad: {url: 'http://127.0.0.1:1', model: x, protocol: nope, max_context: 1}\ntiers:\n  default: [missing]\n" + pluginsSection + "---\nsecond: document\n")
	if _, err := decodeConfig(raw); err == nil {
		t.Fatal("fixture must fail full validation")
	}
	got, err := PluginSettings(raw)
	if err != nil || !reflect.DeepEqual(got, wantPluginsSection()) {
		t.Fatalf("PluginSettings = %#v, %v", got, err)
	}
	if _, err := PluginSettings([]byte("models: [unclosed\n")); err == nil {
		t.Fatal("PluginSettings accepted malformed YAML")
	}
}

func TestPluginsOutsideFingerprint(t *testing.T) {
	s, home, path := routingFixture(t, systemOneSetupFixture())
	if err := CompleteSetup(home, "", Model{}, func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil || !s.Load().SetupVerified() {
		t.Fatal("setup not verified", err)
	}
	before := setupFingerprint(s.Load())
	if err := os.WriteFile(path, []byte(systemOneSetupFixture()+pluginsSection), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(home); err != nil {
		t.Fatal(err)
	}
	c := s.Load()
	if !reflect.DeepEqual(c.Plugins, wantPluginsSection()) {
		t.Fatalf("plugins not loaded: %#v", c.Plugins)
	}
	if after := setupFingerprint(c); after != before || after == "" {
		t.Fatalf("plugins: changed the setup fingerprint: %q -> %q", before, after)
	}
	if !c.SetupVerified() || CheckSetup(home, c) != nil {
		t.Fatal("changing plugins: relocked routing")
	}
	// The editor path compares fingerprints too.
	editor, err := s.decodeEditorConfig([]byte(systemOneSetupFixture()))
	if err != nil || !editor.SetupVerified() {
		t.Fatal("editor view lost verification when plugins: changed", err)
	}
}

func TestWorkspaceOverrideRejectsPlugins(t *testing.T) {
	raw := editorConfig + "workspace_overrides:\n  /tmp/example:\n    plugins:\n      disabled: [images]\n"
	if _, err := decodeConfig([]byte(raw)); err == nil || !strings.Contains(err.Error(), "plugins") {
		t.Fatalf("workspace override set plugins: %v", err)
	}
}
