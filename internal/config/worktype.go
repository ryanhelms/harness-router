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

var imageWorkers = struct {
	sync.RWMutex
	byID      map[string]ImageWorkerCapability
	protocols map[string]bool
}{byID: map[string]ImageWorkerCapability{}, protocols: map[string]bool{}}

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
func RegisterImageWorker(d ImageWorkerCapability) error {
	if d.Version != 1 || !decisionModelID.MatchString(d.ID) || !workTypeID.MatchString(d.Protocol) || !ruleText(d.WireModel, 256) || len(d.SquareSizes) == 0 || len(d.SquareSizes) > 32 ||
		slices.Contains([]string{"chat", "anthropic", "ollama", "responses", "gemini", "systemone"}, d.Protocol) {
		return errors.New("invalid image worker capability")
	}
	d.SquareSizes = slices.Clone(d.SquareSizes)
	slices.Sort(d.SquareSizes)
	for i, n := range d.SquareSizes {
		if n < 1 || n > 2048 || i > 0 && n == d.SquareSizes[i-1] {
			return errors.New("invalid image worker sizes")
		}
	}
	imageWorkers.Lock()
	defer imageWorkers.Unlock()
	if prior, exists := imageWorkers.byID[d.ID]; exists {
		if reflect.DeepEqual(prior, d) {
			return nil
		}
		return errors.New("image worker ID already registered")
	}
	imageWorkers.byID[d.ID] = d
	imageWorkers.protocols[d.Protocol] = true
	return nil
}
func ImageWorker(id string) (ImageWorkerCapability, bool) {
	imageWorkers.RLock()
	defer imageWorkers.RUnlock()
	d, ok := imageWorkers.byID[id]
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
func (m Model) Capability() string {
	switch m.Protocol {
	case "systemone":
		return ""
	case "chat", "ollama", "anthropic", "responses", "gemini":
		return TextGeneration
	}
	imageWorkers.RLock()
	image := imageWorkers.protocols[m.Protocol]
	imageWorkers.RUnlock()
	if image {
		return ImageGeneration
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
			if !ok || seen[candidate.Model] || m.Capability() != w.Capability {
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
