package config

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	TextGeneration  = "text.generate"
	ImageGeneration = "image.generate"
	MingModelID     = "mlx/ming"
	MingWireModel   = "amarck/Ming-Image-0.2-Design-MLX"
	Flux3ModelID    = "mlx/flux3-klein"
	Flux3WireModel  = "VisualInference/FLUX-3-Image-Klein-MLX-8bit"
)

func MingModel() Model { return Model{Model: MingWireModel, Protocol: "ming", Local: true} }

func Flux3Model() Model { return Model{Model: Flux3WireModel, Protocol: "flux3", Local: true} }

// Unavailable is the capability of a reserved first-party generator model
// that no linked plugin registered. It differs from "" (decision-only), is
// kept in the configuration and is never eligible for routing.
const Unavailable = "unavailable"

var kernelProtocols = []string{"chat", "anthropic", "ollama", "responses", "gemini", "systemone"}

// GeneratorModel describes a non-text model a linked plugin contributes.
// It holds data only: the plugin owns the code that executes it.
type GeneratorModel struct {
	ID         string `json:"id"`
	Protocol   string `json:"protocol"`
	WireModel  string `json:"wire_model"`
	Capability string `json:"capability"`
}

// Model is the only configuration a generator model accepts.
func (g GeneratorModel) Model() Model {
	return Model{Model: g.WireModel, Protocol: g.Protocol, Local: true}
}

// reservedGenerators names the first-party generator models. A configuration
// may keep one of these while its plugin is not linked; any other unknown
// protocol stays fatal at load.
var reservedGenerators = map[string]GeneratorModel{
	MingModelID:  {MingModelID, "ming", MingWireModel, ImageGeneration},
	Flux3ModelID: {Flux3ModelID, "flux3", Flux3WireModel, ImageGeneration},
}

func reservedProtocol(protocol string) bool {
	for _, g := range reservedGenerators {
		if g.Protocol == protocol {
			return true
		}
	}
	return false
}

// reservedUnavailable reports whether id names a reserved, unregistered
// generator model configured exactly as its reservation: local, with no url
// or key_env.
func reservedUnavailable(id string, m Model) bool {
	g, ok := reservedGenerators[id]
	return ok && m.Capability() == Unavailable && m == g.Model()
}

// ImageWorkerCapability describes a trusted adapter's versioned wire contract.
// Register adapters from Go at startup. YAML cannot supply a program or endpoint.
type ImageWorkerCapability struct {
	Version     int    `json:"version"`
	ID          string `json:"id"`
	Protocol    string `json:"protocol"`
	WireModel   string `json:"wire_model"`
	SquareSizes []int  `json:"square_sizes"`
}

func (w ImageWorkerCapability) SupportsSize(size int) bool {
	return slices.Contains(w.SquareSizes, size)
}

type generatorCatalog struct {
	models    map[string]GeneratorModel
	protocols map[string]string // protocol -> capability
	workers   map[string]ImageWorkerCapability
}

func (c generatorCatalog) clone() generatorCatalog {
	out := generatorCatalog{models: map[string]GeneratorModel{}, protocols: map[string]string{}, workers: map[string]ImageWorkerCapability{}}
	for k, v := range c.models {
		out.models[k] = v
	}
	for k, v := range c.protocols {
		out.protocols[k] = v
	}
	for k, v := range c.workers {
		v.SquareSizes = slices.Clone(v.SquareSizes)
		out.workers[k] = v
	}
	return out
}

var generators = struct {
	sync.RWMutex
	generatorCatalog
}{generatorCatalog: generatorCatalog{}.clone()}

// GeneratorCatalog is an opaque copy of the registered generator models.
// Tests take one and restore it with t.Cleanup; compare two with reflect.DeepEqual.
type GeneratorCatalog struct{ c generatorCatalog }

// SnapshotGeneratorCatalog copies the registered generator models.
func SnapshotGeneratorCatalog() GeneratorCatalog {
	generators.RLock()
	defer generators.RUnlock()
	return GeneratorCatalog{generators.clone()}
}

// RestoreGeneratorCatalog replaces the registered generator models with a
// snapshot. The zero GeneratorCatalog empties the catalog. It is meant for
// tests; production code registers at startup only.
func RestoreGeneratorCatalog(s GeneratorCatalog) {
	next := s.c.clone()
	generators.Lock()
	defer generators.Unlock()
	generators.generatorCatalog = next
}

func init() {
	for _, d := range []ImageWorkerCapability{
		{1, MingModelID, "ming", MingWireModel, []int{1024, 2048}},
		{1, Flux3ModelID, "flux3", Flux3WireModel, []int{1024, 2048}},
	} {
		if err := RegisterImageWorker(d); err != nil {
			panic(err)
		}
	}
}

// RegisterGeneratorModel adds a linked plugin's generator model. Registering
// an identical descriptor again is a no-op; a different descriptor for a known
// ID, a kernel protocol or a protocol with another capability is rejected.
func RegisterGeneratorModel(g GeneratorModel) error {
	generators.Lock()
	defer generators.Unlock()
	return registerGeneratorLocked(g)
}

func registerGeneratorLocked(g GeneratorModel) error {
	if !decisionModelID.MatchString(g.ID) || !workTypeID.MatchString(g.Protocol) || !ruleText(g.WireModel, 256) ||
		g.Capability != ImageGeneration || slices.Contains(kernelProtocols, g.Protocol) {
		return errors.New("invalid generator model")
	}
	if r, reserved := reservedGenerators[g.ID]; reserved && r != g {
		return errors.New("generator model does not match its reserved ID")
	}
	if prior, exists := generators.models[g.ID]; exists {
		if prior == g {
			return nil
		}
		return errors.New("generator model ID already registered")
	}
	if capability, exists := generators.protocols[g.Protocol]; exists && capability != g.Capability {
		return errors.New("generator protocol already registered with another capability")
	}
	generators.models[g.ID] = g
	generators.protocols[g.Protocol] = g.Capability
	return nil
}

// RegisteredGeneratorModel returns the generator model a linked plugin
// registered under id.
func RegisteredGeneratorModel(id string) (GeneratorModel, bool) {
	generators.RLock()
	defer generators.RUnlock()
	g, ok := generators.models[id]
	return g, ok
}

// RegisterImageWorker is a shim until images owns its sizes (C2 Phase 8): it
// registers the generator model and keeps the worker's square sizes.
func RegisterImageWorker(d ImageWorkerCapability) error {
	if d.Version != 1 || !decisionModelID.MatchString(d.ID) || !workTypeID.MatchString(d.Protocol) || !ruleText(d.WireModel, 256) || len(d.SquareSizes) == 0 || len(d.SquareSizes) > 32 ||
		slices.Contains(kernelProtocols, d.Protocol) {
		return errors.New("invalid image worker capability")
	}
	d.SquareSizes = slices.Clone(d.SquareSizes)
	slices.Sort(d.SquareSizes)
	for i, n := range d.SquareSizes {
		if n < 1 || n > 2048 || i > 0 && n == d.SquareSizes[i-1] {
			return errors.New("invalid image worker sizes")
		}
	}
	generators.Lock()
	defer generators.Unlock()
	if prior, exists := generators.workers[d.ID]; exists {
		if reflect.DeepEqual(prior, d) {
			return nil
		}
		return errors.New("image worker ID already registered")
	}
	if err := registerGeneratorLocked(GeneratorModel{d.ID, d.Protocol, d.WireModel, ImageGeneration}); err != nil {
		return err
	}
	generators.workers[d.ID] = d
	return nil
}
func ImageWorker(id string) (ImageWorkerCapability, bool) {
	generators.RLock()
	defer generators.RUnlock()
	d, ok := generators.workers[id]
	d.SquareSizes = slices.Clone(d.SquareSizes)
	return d, ok
}
func ImageModel(id string) (Model, bool) {
	d, ok := ImageWorker(id)
	if !ok {
		return Model{}, false
	}
	return Model{Model: d.WireModel, Protocol: d.Protocol, Local: true}, true
}

// Capability reports what a model produces. An unknown protocol reports
// TextGeneration so validation rejects it as "unknown protocol"; only a
// reserved, unregistered generator protocol reports Unavailable.
func (m Model) Capability() string {
	switch m.Protocol {
	case "systemone":
		return ""
	case "chat", "ollama", "anthropic", "responses", "gemini":
		return TextGeneration
	}
	generators.RLock()
	capability, registered := generators.protocols[m.Protocol]
	generators.RUnlock()
	if registered {
		return capability
	}
	if reservedProtocol(m.Protocol) {
		return Unavailable
	}
	return TextGeneration
}

type WorkCandidate struct {
	Model      string `json:"model" yaml:"model"`
	Preference string `json:"preference" yaml:"preference,omitempty"`
}

type WorkType struct {
	ID               string          `json:"id" yaml:"id"`
	Name             string          `json:"name" yaml:"name"`
	Description      string          `json:"description" yaml:"description"`
	Capability       string          `json:"capability" yaml:"capability"`
	Enabled          bool            `json:"enabled" yaml:"enabled"`
	PositiveExamples []string        `json:"positive_examples" yaml:"positive_examples,omitempty"`
	NegativeExamples []string        `json:"negative_examples" yaml:"negative_examples,omitempty"`
	Candidates       []WorkCandidate `json:"candidates" yaml:"candidates"`
}

func (c *Config) WorkType(id string) *WorkType {
	for i := range c.WorkTypes {
		if c.WorkTypes[i].ID == id {
			return &c.WorkTypes[i]
		}
	}
	return nil
}

var workTypeID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func (c *Config) validateWorkTypes() error {
	if len(c.WorkTypes) > 32 {
		return errors.New("configure at most 32 work types per scope")
	}
	questions := 0
	names := make(map[string]bool, len(c.WorkTypes))
	ids := make(map[string]bool, len(c.WorkTypes))
	for _, w := range c.WorkTypes {
		_, model := c.Models[w.ID]
		_, tier := c.Tiers[w.ID]
		if !workTypeID.MatchString(w.ID) || ids[w.ID] || model || tier || slices.Contains([]string{"auto", "provider", "local", "private", "default", "trivial", "coding", "reasoning", "large_context"}, w.ID) {
			return fmt.Errorf("work type ID %q must be a unique, unreserved slug", w.ID)
		}
		ids[w.ID] = true
		if w.Enabled {
			questions++
		}
		if !ruleText(w.Name, 80) || names[strings.ToLower(w.Name)] || !workText(w.Description, 1600) {
			return errors.New("work types require unique names of 1–80 bytes and a description of 1–1600 bytes")
		}
		names[strings.ToLower(w.Name)] = true
		if w.Capability != TextGeneration && w.Capability != ImageGeneration {
			return errors.New("a work type requires text.generate or image.generate")
		}
		for _, examples := range [][]string{w.PositiveExamples, w.NegativeExamples} {
			if len(examples) > 8 {
				return errors.New("use at most eight positive or negative examples per work type")
			}
			for _, text := range examples {
				if !workText(text, 512) {
					return errors.New("examples require 1–512 bytes of text")
				}
			}
		}
		if len(w.Candidates) > 8 || w.Enabled && len(w.Candidates) == 0 {
			return errors.New("enabled work types require 1–8 candidates")
		}
		eligible := false
		seen := map[string]bool{}
		for _, candidate := range w.Candidates {
			m, ok := c.Models[candidate.Model]
			capability := m.Capability()
			if ok && reservedUnavailable(candidate.Model, m) {
				// Kept and valid, but never eligible: the router skips it.
				capability = reservedGenerators[candidate.Model].Capability
			}
			if !ok || seen[candidate.Model] || capability != w.Capability {
				return fmt.Errorf("work type %q needs distinct configured models with capability %s", w.ID, w.Capability)
			}
			if candidate.Preference != "" && !workText(candidate.Preference, 512) {
				return errors.New("candidate preferences require 1–512 bytes of text")
			}
			eligible = eligible || m.Local || c.TierFirst() && w.Capability == TextGeneration
			seen[candidate.Model] = true
			if w.Enabled && len(w.Candidates) > 1 && candidate.Preference != "" {
				questions++
			}
		}
		if w.Enabled && !eligible {
			return fmt.Errorf("enabled work type %q has no executable candidate in the current routing mode", w.ID)
		}
	}
	if questions > 256 {
		return errors.New("enabled work types exceed 256 decision questions")
	}
	return nil
}

func workText(s string, max int) bool {
	if s == "" || len(s) > max || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if r < ' ' && r != '\n' && r != '\t' || r == '\x7f' {
			return false
		}
	}
	return true
}

// WorkScores carries only probabilities for configured work types and models.
// A decision provider cannot introduce an executable backend ID.
type WorkScores struct {
	Matches     map[string]float64
	Preferences map[string]map[string]float64
}
