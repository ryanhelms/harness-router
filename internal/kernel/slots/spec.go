// Package slots is the kernel's slot registry. It enforces slot ownership,
// openness, minimum tier, requires and contribution order.
//
// The loader builds every Plugin record: tier, grants, locality and
// requires come from how the plugin arrived and from its verified manifest,
// never from the plugin's own code. A plugin supplies only slot specs and
// contribution values.
package slots

import (
	"fmt"
	"reflect"
	"strings"
)

// Kernel is the owner ID of kernel slots (kernel.*). No plugin may use it.
const Kernel = "kernel"

// Tier says how a plugin arrived. Lower values are more trusted. The zero
// value is not a tier, so a loader that forgets to set one is refused.
type Tier int

const (
	Internal   Tier = iota + 1 // linked in, required to run
	Private                    // first-party, can be disabled
	ThirdParty                 // separate process, only what the user grants
)

func (t Tier) valid() bool { return t >= Internal && t <= ThirdParty }

func (t Tier) String() string {
	switch t {
	case Internal:
		return "internal"
	case Private:
		return "private"
	case ThirdParty:
		return "third-party"
	}
	return fmt.Sprintf("Tier(%d)", int(t))
}

// Openness says who may contribute to a slot. The zero value is Sealed.
type Openness int

const (
	Sealed  Openness = iota // only the owner's tier
	Extend                  // others add contributions in configured order
	Replace                 // exactly one provider
)

// Grant is a capability the user or release key gave a plugin, such as
// "prompt.read" or "prompt.private".
type Grant string

// Label marks data a slot call carries, such as "prompt" or "private".
type Label string

// Locality is where a plugin's code can send data. The zero value is
// Network: only the loader can mark a plugin LocalVerified.
type Locality int

const (
	Network       Locality = iota // may reach the network
	LocalVerified                 // runs in-process or in a verified no-network sandbox
)

// Plugin is the loader's record of one plugin.
type Plugin struct {
	ID       string
	Tier     Tier
	Grants   []Grant
	Locality Locality
	Requires []string // plugin IDs whose slots this plugin contributes to
}

// SlotSpec describes a slot. Its owner is the prefix of ID.
type SlotSpec struct {
	ID       string
	Openness Openness
	// MinTier is the least trusted tier that may contribute. Sealed slots
	// ignore it: only the owner's tier may contribute.
	MinTier Tier
	// Labels are the data labels the slot's calls carry.
	Labels []Label
	// Validator checks a contributor's reply. Nil accepts every reply.
	Validator func(reply any) error

	typ reflect.Type // contribution type, set by Declare
}

// Contribution is one value registered into a slot. Every field except
// Value comes from the loader's Plugin record and configuration.
type Contribution struct {
	Plugin   string
	Slot     string
	Tier     Tier
	Grants   []Grant
	Locality Locality
	Order    int // configured position; lower runs first within a tier
	Value    any
}

// Owner returns the owner ID of a slot: the text before its first dot.
func Owner(slotID string) string {
	owner, _, _ := strings.Cut(slotID, ".")
	return owner
}

func (c Contribution) clone() Contribution {
	c.Grants = append([]Grant(nil), c.Grants...)
	return c
}

func (p Plugin) clone() Plugin {
	p.Grants = append([]Grant(nil), p.Grants...)
	p.Requires = append([]string(nil), p.Requires...)
	return p
}

func (s SlotSpec) clone() SlotSpec {
	s.Labels = append([]Label(nil), s.Labels...)
	return s
}
