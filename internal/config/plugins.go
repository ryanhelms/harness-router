package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// kernelPluginID is the kernel's owner ID (slots.Kernel). It can never be
// disabled. config does not import the kernel packages, so it repeats it.
const kernelPluginID = "kernel"

// Plugins is the plugins: section of config.yaml. A missing section enables
// every linked plugin and reorders nothing. Turning a plugin on or off needs
// a restart. The section is not part of the setup fingerprint, so changing it
// does not relock routing (see plans/plugin-architecture/decisions.md).
type Plugins struct {
	// Disabled lists plugin IDs whose contributions are dropped at Resolve.
	Disabled []string `yaml:"disabled,omitempty"`
	// Order maps a slot ID to plugin IDs in the order their contributions
	// run; unlisted plugins follow in list position.
	Order map[string][]string `yaml:"order,omitempty"`
}

// UnmarshalYAML decodes the section strictly on every path: the full decode
// and the lenient PluginSettings reader reject the same documents.
func (p *Plugins) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		*p = Plugins{}
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: plugins must be a mapping", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		switch k := n.Content[i]; k.Value {
		case "disabled", "order":
		default:
			return fmt.Errorf("line %d: field %s not found in plugins", k.Line, k.Value)
		}
	}
	type plain Plugins
	var v plain
	if err := n.Decode(&v); err != nil {
		return err
	}
	*p = Plugins(v)
	return p.Validate()
}

// Validate rejects duplicate or malformed plugin IDs, slot IDs without an
// owner prefix, and disabling the kernel.
func (p Plugins) Validate() error {
	seen := make(map[string]bool, len(p.Disabled))
	for _, id := range p.Disabled {
		if err := checkPluginID(id); err != nil {
			return err
		}
		if id == kernelPluginID {
			return errors.New("plugins: the kernel cannot be disabled")
		}
		if seen[id] {
			return fmt.Errorf("plugins: %q is disabled twice", id)
		}
		seen[id] = true
	}
	for slot, ids := range p.Order {
		owner, name, ok := strings.Cut(slot, ".")
		if !ok || owner == "" || name == "" {
			return fmt.Errorf("plugins: order key %q is not a slot ID (owner.name)", slot)
		}
		listed := make(map[string]bool, len(ids))
		for _, id := range ids {
			if err := checkPluginID(id); err != nil {
				return err
			}
			if listed[id] {
				return fmt.Errorf("plugins: %q is listed twice in order for %s", id, slot)
			}
			listed[id] = true
		}
	}
	return nil
}

func checkPluginID(id string) error {
	if id == "" || strings.Contains(id, ".") {
		return fmt.Errorf("plugins: invalid plugin ID %q", id)
	}
	return nil
}

// PluginSettings reads only the plugins: section of a policy document. The
// loader calls it before the full decode, so other sections may be invalid
// here; the plugins: section itself is decoded and validated strictly. Like
// the full decode it reads the first YAML document. An empty document gives
// the zero value.
func PluginSettings(raw []byte) (Plugins, error) {
	var doc struct {
		Plugins Plugins `yaml:"plugins"`
	}
	if err := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return Plugins{}, err
	}
	return doc.Plugins, nil
}
