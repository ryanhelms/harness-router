package broker

import (
	"errors"
	"slices"

	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// These alias the registry's types, so the loader's Plugin and
// Contribution records carry them unchanged.
type (
	Grant    = slots.Grant
	Label    = slots.Label
	Locality = slots.Locality
)

const (
	Network       = slots.Network
	LocalVerified = slots.LocalVerified
)

// Data labels a call can carry.
const (
	Prompt        Label = "prompt"         // the turn's prompt text
	Private       Label = "private"        // a private turn
	WorkspacePath Label = "workspace-path" // a path in the user's workspace
)

// Grants that cover labels.
const (
	PromptRead    Grant = "prompt.read"
	PromptPrivate Grant = "prompt.private"
	WorkspaceRead Grant = "workspace.read"
)

var (
	ErrLabelDenied   = errors.New("broker: label not granted")
	ErrDepth         = errors.New("broker: nesting depth exceeded")
	ErrReplyInvalid  = errors.New("broker: reply rejected by the slot's validator")
	ErrCaller        = errors.New("broker: caller may not call this slot")
	ErrNotHandler    = errors.New("broker: slot contribution is not a broker.Handler")
	ErrPanic         = errors.New("broker: handler panicked")
	ErrNoContributor = errors.New("broker: plugin does not contribute to this slot")
)

// labelGrants says which grant covers each label. A label missing here is
// covered by no grant, so only the kernel may carry it.
var labelGrants = map[Label]Grant{
	Prompt:        PromptRead,
	Private:       PromptPrivate,
	WorkspacePath: WorkspaceRead,
}

// holds reports whether a plugin of this tier, with these grants and
// locality, may receive or pass data with label l. The kernel holds every
// label. The third-party tier never holds private, whatever its grants and
// locality: LocalVerified opens private data only to trusted tiers.
func holds(plugin string, tier slots.Tier, grants []Grant, loc Locality, l Label) bool {
	if plugin == slots.Kernel {
		return true
	}
	if l == Private && tier != slots.Internal && tier != slots.Private {
		return false
	}
	g, ok := labelGrants[l]
	if !ok || !slices.Contains(grants, g) {
		return false
	}
	// Private data reaches only code that cannot send it off the machine.
	return l != Private || loc == LocalVerified
}

// holdsAll returns the first label in ls the plugin does not hold.
func holdsAll(plugin string, tier slots.Tier, grants []Grant, loc Locality, ls []Label) (Label, bool) {
	for _, l := range ls {
		if !holds(plugin, tier, grants, loc, l) {
			return l, false
		}
	}
	return "", true
}
