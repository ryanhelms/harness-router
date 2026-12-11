// Package kernelslots is the kernel's slot table: every kernel.* slot from
// design/plugin-architecture.md, with its openness, minimum tier and
// contribution type. The kernel's loader entry calls Declare, so the loader
// refuses a contribution of the wrong tier, type or count with the
// registry's error.
//
// Plan C routes kernel.generate and kernel.config.backend; Plan C2 wires
// kernel.operation and kernel.ui.panel. The other slots are declared only:
// nothing reads them yet.
package kernelslots

import (
	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/kernel/broker"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// Kernel slot IDs.
const (
	Pipeline        = "kernel.pipeline"
	NativeTurn      = "kernel.native-turn"
	SetupReceipt    = "kernel.setup-receipt"
	ConfigDecode    = "kernel.config.decode"
	ExecutionPolicy = "kernel.execution.policy"
	State           = "kernel.state"

	// ConfigBackend holds the one config.Backend that stores the policy.
	// It is selected before Resolve, from internal contributions only.
	ConfigBackend = "kernel.config.backend"
	ConfigLayer   = "kernel.config.layer"

	Privacy       = "kernel.privacy"
	DecisionVoter = "kernel.decision.voter"
	// Generate holds generators: broker.Handler values that answer a
	// generate request. The kernel selects one per capability and calls
	// only that one.
	Generate     = "kernel.generate"
	Intent       = "kernel.intent"
	Adapter      = "kernel.adapter"
	RulesMatcher = "kernel.rules.matcher"
	Augment      = "kernel.augment"
	Budget       = "kernel.budget"

	Observe     = "kernel.observe"
	ObserveSink = "kernel.observe.sink"

	Operation = "kernel.operation"
	UIPanel   = "kernel.ui.panel"
	Secrets   = "kernel.secrets"
)

// Slot is one row of the table.
type Slot struct {
	Spec slots.SlotSpec
	// declare records the slot with its contribution type.
	declare func(*loader.Registrar, slots.SlotSpec) error
}

func brokered(id string, o slots.Openness, min slots.Tier) Slot {
	return Slot{Spec: slots.SlotSpec{ID: id, Openness: o, MinTier: min}, declare: loader.Declare[broker.Handler]}
}

// Table returns every kernel slot. Sealed slots take only internal
// contributions. kernel.config.backend takes exactly one, from an internal
// plugin. Extend slots take third-party contributions, except configuration
// layers and secrets, which stay first-party until Plan E defines their
// enforced-field rules.
//
// Brokered slots have no fixed labels: each call names the labels of the
// data it carries, such as prompt on every generate run and private on a
// private turn's.
//
// Every slot except kernel.config.backend takes broker.Handler values,
// kernel.operation and kernel.ui.panel included: the kernel host adapts
// an SDK plugin's operation.v1 and uipanel.v1 contributions to handlers,
// and the kernel calls them through the broker.
func Table() []Slot {
	const (
		internal   = slots.Internal
		private    = slots.Private
		thirdParty = slots.ThirdParty
	)
	return []Slot{
		brokered(Pipeline, slots.Sealed, internal),
		brokered(NativeTurn, slots.Sealed, internal),
		brokered(SetupReceipt, slots.Sealed, internal),
		brokered(ConfigDecode, slots.Sealed, internal),
		brokered(ExecutionPolicy, slots.Sealed, internal),
		brokered(State, slots.Sealed, internal),

		{Spec: slots.SlotSpec{ID: ConfigBackend, Openness: slots.Replace, MinTier: internal}, declare: loader.Declare[config.Backend]},
		brokered(ConfigLayer, slots.Extend, private),

		brokered(Privacy, slots.Extend, thirdParty),
		brokered(DecisionVoter, slots.Extend, thirdParty),
		brokered(Generate, slots.Extend, thirdParty),
		brokered(Intent, slots.Extend, thirdParty),
		brokered(Adapter, slots.Extend, thirdParty),
		brokered(RulesMatcher, slots.Extend, thirdParty),
		brokered(Augment, slots.Extend, thirdParty),
		brokered(Budget, slots.Extend, thirdParty),

		brokered(Observe, slots.Extend, thirdParty),
		brokered(ObserveSink, slots.Extend, thirdParty),

		brokered(Operation, slots.Extend, thirdParty),
		brokered(UIPanel, slots.Extend, thirdParty),
		brokered(Secrets, slots.Extend, private),
	}
}

// Declare declares every kernel slot. Only the kernel's loader entry, whose
// ID is slots.Kernel, calls it; Load reports any other caller.
func Declare(r *loader.Registrar) error {
	for _, s := range Table() {
		if err := s.declare(r, s.Spec); err != nil {
			return err
		}
	}
	return nil
}
