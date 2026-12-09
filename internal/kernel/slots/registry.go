package slots

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
)

var (
	ErrTier           = errors.New("slots: tier not allowed")
	ErrReplaceTaken   = errors.New("slots: replace slot already has a provider")
	ErrRequires       = errors.New("slots: missing requires")
	ErrCycle          = errors.New("slots: requires cycle")
	ErrSlotID         = errors.New("slots: slot ID not prefixed by its owner")
	ErrUnknown        = errors.New("slots: unknown plugin or slot")
	ErrDuplicate      = errors.New("slots: duplicate")
	ErrTie            = errors.New("slots: contribution order tie")
	ErrType           = errors.New("slots: wrong contribution type")
	ErrResolved       = errors.New("slots: registry already resolved")
	ErrNotDisableable = errors.New("slots: plugin cannot be disabled")
)

// Registry holds plugins, slots and contributions. The loader fills it,
// calls Resolve once, and from then on it is read-only.
type Registry struct {
	mu       sync.RWMutex
	plugins  map[string]Plugin
	specs    map[string]SlotSpec
	pending  map[string][]Contribution // slot ID → contributions, in registration order
	resolved map[string][]Contribution // nil until Resolve succeeds
}

// New returns an empty registry. The kernel is its only owner until the
// loader adds plugins.
func New() *Registry {
	return &Registry{
		plugins: map[string]Plugin{Kernel: {ID: Kernel, Tier: Internal, Locality: LocalVerified}},
		specs:   map[string]SlotSpec{},
		pending: map[string][]Contribution{},
	}
}

// AddPlugin records a plugin. Only the loader calls it.
func (r *Registry) AddPlugin(p Plugin) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved != nil {
		return ErrResolved
	}
	switch {
	case p.ID == "" || strings.Contains(p.ID, "."):
		return fmt.Errorf("slots: invalid plugin ID %q", p.ID)
	case p.ID == Kernel:
		return fmt.Errorf("%w: plugin ID %q is reserved", ErrDuplicate, p.ID)
	case !p.Tier.valid():
		return fmt.Errorf("%w: plugin %s has no tier", ErrTier, p.ID)
	}
	if _, ok := r.plugins[p.ID]; ok {
		return fmt.Errorf("%w: plugin %s", ErrDuplicate, p.ID)
	}
	r.plugins[p.ID] = p.clone()
	return nil
}

// Declare records a slot owned by owner whose contributions have type T.
// The slot ID must be "<owner>." followed by a name.
func Declare[T any](r *Registry, owner string, spec SlotSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved != nil {
		return ErrResolved
	}
	if _, ok := r.plugins[owner]; !ok {
		return fmt.Errorf("%w: owner %s", ErrUnknown, owner)
	}
	if !strings.HasPrefix(spec.ID, owner+".") || len(spec.ID) == len(owner)+1 {
		return fmt.Errorf("%w: %q for owner %s", ErrSlotID, spec.ID, owner)
	}
	if !spec.MinTier.valid() {
		return fmt.Errorf("%w: slot %s has no minimum tier", ErrTier, spec.ID)
	}
	if _, ok := r.specs[spec.ID]; ok {
		return fmt.Errorf("%w: slot %s", ErrDuplicate, spec.ID)
	}
	spec = spec.clone()
	spec.typ = reflect.TypeFor[T]()
	r.specs[spec.ID] = spec
	return nil
}

// Contribute adds value from plugin to a declared slot. order is the
// plugin's configured position for this slot, supplied by the loader.
func (r *Registry) Contribute(plugin, slotID string, order int, value any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved != nil {
		return ErrResolved
	}
	p, ok := r.plugins[plugin]
	if !ok {
		return fmt.Errorf("%w: plugin %s", ErrUnknown, plugin)
	}
	spec, ok := r.specs[slotID]
	if !ok {
		return fmt.Errorf("%w: slot %s", ErrUnknown, slotID)
	}
	owner := Owner(slotID)
	if owner != Kernel && owner != plugin && !slices.Contains(p.Requires, owner) {
		return fmt.Errorf("%w: %s contributes to %s without requires: %s", ErrRequires, plugin, slotID, owner)
	}
	if spec.Openness == Sealed {
		if ownerTier := r.plugins[owner].Tier; p.Tier != ownerTier {
			return fmt.Errorf("%w: sealed slot %s accepts only %s, not %s", ErrTier, slotID, ownerTier, p.Tier)
		}
	} else if p.Tier > spec.MinTier {
		return fmt.Errorf("%w: slot %s accepts %s or more trusted, not %s", ErrTier, slotID, spec.MinTier, p.Tier)
	}
	if spec.Openness == Replace && len(r.pending[slotID]) > 0 {
		return fmt.Errorf("%w: %s has %s", ErrReplaceTaken, slotID, r.pending[slotID][0].Plugin)
	}
	if value == nil || !reflect.TypeOf(value).AssignableTo(spec.typ) {
		return fmt.Errorf("%w: slot %s wants %s, got %T", ErrType, slotID, spec.typ, value)
	}
	r.pending[slotID] = append(r.pending[slotID], Contribution{
		Plugin:   plugin,
		Slot:     slotID,
		Tier:     p.Tier,
		Grants:   slices.Clone(p.Grants),
		Locality: p.Locality,
		Order:    order,
		Value:    value,
	})
	return nil
}

// Resolve checks requires, drops what disabled plugins own or contribute,
// and orders each slot: internal tier first, then configured order. A tie
// fails. It returns the contributions other plugins lost because their
// slot's owner is disabled. On success the registry becomes read-only.
func (r *Registry) Resolve(disabled []string) ([]Contribution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved != nil {
		return nil, ErrResolved
	}
	off := map[string]bool{}
	for _, id := range disabled {
		if p, ok := r.plugins[id]; ok && p.Tier == Internal {
			return nil, fmt.Errorf("%w: %s is internal", ErrNotDisableable, id)
		}
		off[id] = true
	}
	if err := r.checkRequires(); err != nil {
		return nil, err
	}

	var report []Contribution
	resolved := map[string][]Contribution{}
	for _, slotID := range slices.Sorted(maps.Keys(r.pending)) {
		ownerOff := off[Owner(slotID)]
		var kept []Contribution
		for _, c := range r.pending[slotID] {
			switch {
			case off[c.Plugin]:
			case ownerOff:
				report = append(report, c.clone())
			default:
				kept = append(kept, c)
			}
		}
		slices.SortStableFunc(kept, func(a, b Contribution) int {
			return cmp.Or(cmp.Compare(a.Tier, b.Tier), cmp.Compare(a.Order, b.Order))
		})
		for i := 1; i < len(kept); i++ {
			if a, b := kept[i-1], kept[i]; a.Tier == b.Tier && a.Order == b.Order {
				return nil, fmt.Errorf("%w: %s and %s in %s share %s order %d", ErrTie, a.Plugin, b.Plugin, slotID, a.Tier, a.Order)
			}
		}
		if len(kept) > 0 {
			resolved[slotID] = kept
		}
	}
	r.resolved = resolved
	return report, nil
}

// checkRequires rejects requires that name unknown plugins or form a cycle.
func (r *Registry) checkRequires() error {
	const (
		visiting = 1
		done     = 2
	)
	state := map[string]int{}
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case visiting:
			return fmt.Errorf("%w: through %s", ErrCycle, id)
		case done:
			return nil
		}
		state[id] = visiting
		for _, dep := range r.plugins[id].Requires {
			if _, ok := r.plugins[dep]; !ok {
				return fmt.Errorf("%w: %s requires unknown plugin %s", ErrRequires, id, dep)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = done
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(r.plugins)) {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

// Get returns the values contributed to a slot, in resolved order. It
// returns nil before Resolve and for unknown or empty slots. Asking for a
// type the contributions do not have is a wiring bug and panics.
func Get[T any](r *Registry, slotID string) []T {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cs := r.resolved[slotID]
	if len(cs) == 0 {
		return nil
	}
	out := make([]T, len(cs))
	for i, c := range cs {
		out[i] = c.Value.(T)
	}
	return out
}

// Contributions returns copies of a slot's contributions, in resolved
// order, with the contributor's tier, grants and locality.
func (r *Registry) Contributions(slotID string) []Contribution {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cs := r.resolved[slotID]
	if len(cs) == 0 {
		return nil
	}
	out := make([]Contribution, len(cs))
	for i, c := range cs {
		out[i] = c.clone()
	}
	return out
}

// Spec returns a declared slot's spec.
func (r *Registry) Spec(slotID string) (SlotSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.specs[slotID]
	return s.clone(), ok
}

// Plugin returns the loader's record of a plugin, including Kernel.
func (r *Registry) Plugin(id string) (Plugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.plugins[id]
	return p.clone(), ok
}
