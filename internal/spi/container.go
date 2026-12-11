package spi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Container resolves 6-tier DI bindings and invokes typed Harness SPI contract ports.
type Container struct {
	paths         *PathResolver
	transports    *TransportRegistry
	workspaceRoot string
	caller        string
	config        Config
	injected      map[string][]InjectedProvider
}

// ContainerOption configures a Container via the functional options / Builder pattern.
type ContainerOption func(*Container)

// WithEnvLookup overrides environment resolution (useful in isolated tests).
func WithEnvLookup(lookup EnvLookup) ContainerOption {
	return func(c *Container) {
		c.paths = NewPathResolver(lookup)
	}
}

// WithWorkspaceRoot sets the active workspace root for .harness-spi.json resolution.
func WithWorkspaceRoot(root string) ContainerOption {
	return func(c *Container) {
		c.workspaceRoot = root
	}
}

// WithCaller sets the WireRequestContext caller identifier.
func WithCaller(caller string) ContainerOption {
	return func(c *Container) {
		c.caller = caller
	}
}

// WithInjectedProvider registers a Tier-1 in-process provider for a contract.
func WithInjectedProvider(contractID string, provider InjectedProvider) ContainerOption {
	return func(c *Container) {
		if c.injected == nil {
			c.injected = map[string][]InjectedProvider{}
		}
		c.injected[contractID] = append(c.injected[contractID], provider)
	}
}

// NewContainer constructs a Container with default transports and optional overrides.
func NewContainer(opts ...ContainerOption) *Container {
	c := &Container{
		paths:      NewPathResolver(os.LookupEnv),
		transports: NewDefaultTransportRegistry(),
		caller:     "harness-router",
		injected:   map[string][]InjectedProvider{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.config = c.readConfig()
	return c
}

// Paths returns the container's PathResolver.
func (c *Container) Paths() *PathResolver {
	return c.paths
}

// HasProviders reports whether any injected provider, env binding, or descriptor
// exists for contractID without running full transport health checks.
func (c *Container) HasProviders(contractID string) bool {
	if c == nil || !IsValidContractID(contractID) {
		return false
	}
	if len(c.injected[contractID]) > 0 {
		return true
	}
	if envVar, err := ContractToEnvVar(contractID); err == nil {
		if v, ok := c.paths.env(envVar); ok {
			t := strings.TrimSpace(v)
			if t == "builtin" || t == "disabled" {
				return false
			}
		}
	}
	dir, err := c.paths.ProvidersDir(contractID)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			return true
		}
	}
	return false
}

func (c *Container) readConfig() Config {
	cfg := Config{
		SPIVersion: Version,
		Timeouts:   TimeoutsConfig{StateMs: 200, IPCMs: 1500, ExecMs: 3000},
	}
	raw, err := os.ReadFile(c.paths.ConfigPath())
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	if cfg.Timeouts.StateMs <= 0 {
		cfg.Timeouts.StateMs = 200
	}
	if cfg.Timeouts.IPCMs <= 0 {
		cfg.Timeouts.IPCMs = 1500
	}
	if cfg.Timeouts.ExecMs <= 0 {
		cfg.Timeouts.ExecMs = 3000
	}
	return cfg
}

func (c *Container) readUserBindings() UserBindingsFile {
	out := UserBindingsFile{SPIVersion: Version, Contracts: map[string]UserContractBinding{}}
	raw, err := os.ReadFile(c.paths.BindingsPath())
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out.Contracts == nil {
		out.Contracts = map[string]UserContractBinding{}
	}
	return out
}

func (c *Container) readWorkspaceBindings() *WorkspaceBindingsFile {
	if strings.TrimSpace(c.workspaceRoot) == "" {
		return nil
	}
	abs, err := filepath.Abs(c.workspaceRoot)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(abs, ".harness-spi.json"))
	if err != nil {
		return nil
	}
	var out WorkspaceBindingsFile
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	if out.Bindings == nil {
		out.Bindings = map[string]WorkspaceContractBinding{}
	}
	return &out
}

type providerCandidate struct {
	kind            string // "injected" or "registry"
	id              string
	contractVersion string
	features        []string
	priority        int
	descriptor      ProviderDescriptor
	file            string
	permErr         error
	injected        InjectedProvider
}

type resolutionPlan struct {
	tier       ResolutionTier
	directive  string
	candidates []providerCandidate
}

func (c *Container) resolveCandidates(
	contractID string,
	cardinality Cardinality,
	requiredFeatures []string,
	contractRange string,
	includePrerelease bool,
) (resolutionPlan, error) {
	if !IsValidContractID(contractID) {
		return resolutionPlan{}, fmt.Errorf("invalid contract ID %q", contractID)
	}
	var activeRanges []string
	if strings.TrimSpace(contractRange) != "" {
		activeRanges = append(activeRanges, strings.TrimSpace(contractRange))
	}
	wsData := c.readWorkspaceBindings()
	var wsBind *WorkspaceContractBinding
	if wsData != nil {
		if b, ok := wsData.Bindings[contractID]; ok {
			wsBind = &b
			if strings.TrimSpace(b.ContractRange) != "" {
				activeRanges = append(activeRanges, strings.TrimSpace(b.ContractRange))
			}
		}
	}
	userBindings := c.readUserBindings()
	var userBind *UserContractBinding
	if b, ok := userBindings.Contracts[contractID]; ok {
		userBind = &b
		if strings.TrimSpace(b.ContractRange) != "" {
			activeRanges = append(activeRanges, strings.TrimSpace(b.ContractRange))
		}
	}
	checkRanges := func(ver string) bool {
		for _, r := range activeRanges {
			if !SatisfiesSemver(ver, r, includePrerelease) {
				return false
			}
		}
		return true
	}

	// Tier 1: Programmatic injected DI
	if inj := c.injected[contractID]; len(inj) > 0 {
		var selected []providerCandidate
		for _, p := range inj {
			ver := p.ContractVersion()
			if ver == "" {
				ver = ChannelToDefaultVersion(contractID)
			}
			if !checkRanges(ver) || !hasFeatures(p.Features(), requiredFeatures) {
				continue
			}
			selected = append(selected, providerCandidate{
				kind:            "injected",
				id:              p.ID(),
				contractVersion: ver,
				features:        p.Features(),
				priority:        p.Priority(),
				injected:        p,
			})
		}
		if cardinality == CardinalitySingleton && len(selected) > 1 {
			selected = selected[:1]
		}
		return resolutionPlan{tier: TierInjected, candidates: selected}, nil
	}

	// Tier 2: Env var directive
	envVar, err := ContractToEnvVar(contractID)
	if err != nil {
		return resolutionPlan{}, err
	}
	envRaw := ""
	if v, ok := c.paths.env(envVar); ok {
		envRaw = strings.TrimSpace(v)
	}
	if envRaw == "builtin" || envRaw == "disabled" {
		return resolutionPlan{tier: TierEnv, directive: envRaw}, nil
	}

	disabledSet := map[string]bool{}
	if userBind != nil {
		for _, id := range userBind.Disabled {
			disabledSet[id] = true
		}
	}
	if wsBind != nil {
		for _, id := range wsBind.Disabled {
			disabledSet[id] = true
		}
	}

	dir, err := c.paths.ProvidersDir(contractID)
	if err != nil {
		return resolutionPlan{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return resolutionPlan{tier: TierFallback, directive: "builtin"}, nil
		}
		return resolutionPlan{}, err
	}

	var eligible []providerCandidate
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		file := filepath.Join(dir, ent.Name())
		raw, readErr := os.ReadFile(file)
		if readErr != nil {
			continue
		}
		var desc ProviderDescriptor
		if json.Unmarshal(raw, &desc) != nil || desc.ID == "" || desc.Contract != contractID {
			continue
		}
		if !desc.IsEnabled() || disabledSet[desc.ID] {
			continue
		}
		ver := strings.TrimSpace(desc.ContractVersion)
		if ver == "" {
			ver = ChannelToDefaultVersion(contractID)
		} else if !MatchesChannel(contractID, ver) {
			continue
		}
		if !checkRanges(ver) || !hasFeatures(desc.Features, requiredFeatures) {
			continue
		}
		permErr := CheckDescriptorPermissions(file)
		driver, _ := c.transports.Get(desc.Transport)
		needsStrict := desc.Transport == TransportHybrid || (driver != nil && driver.RequiresStrictPermissions())
		if permErr != nil && needsStrict {
			continue
		}
		if !c.checkDescriptorHealth(desc) {
			continue
		}
		eligible = append(eligible, providerCandidate{
			kind:            "registry",
			id:              desc.ID,
			contractVersion: ver,
			features:        desc.Features,
			priority:        desc.Priority,
			descriptor:      desc,
			file:            file,
			permErr:         permErr,
		})
	}

	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].priority != eligible[j].priority {
			return eligible[i].priority > eligible[j].priority
		}
		svI, okI := ParseSemver(eligible[i].contractVersion)
		svJ, okJ := ParseSemver(eligible[j].contractVersion)
		if okI && okJ {
			if cmp := CompareSemver(svI, svJ); cmp != 0 {
				return cmp > 0
			}
		}
		return eligible[i].id < eligible[j].id
	})

	if cardinality == CardinalitySingleton {
		if envRaw != "" {
			if hit, ok := findCandidate(eligible, envRaw); ok {
				return resolutionPlan{tier: TierEnv, directive: envRaw, candidates: []providerCandidate{hit}}, nil
			}
		}
		if wsBind != nil {
			prefs := wsBind.Preferred
			if len(prefs) == 0 && wsBind.Provider != "" {
				prefs = []string{wsBind.Provider}
			}
			for _, id := range prefs {
				if id == "builtin" || id == "disabled" {
					return resolutionPlan{tier: TierWorkspace, directive: id}, nil
				}
				if hit, ok := findCandidate(eligible, id); ok {
					return resolutionPlan{tier: TierWorkspace, directive: id, candidates: []providerCandidate{hit}}, nil
				}
			}
		}
		if userBind != nil && userBind.Provider != "" {
			if userBind.Provider == "builtin" || userBind.Provider == "disabled" {
				return resolutionPlan{tier: TierUserBinding, directive: userBind.Provider}, nil
			}
			if hit, ok := findCandidate(eligible, userBind.Provider); ok {
				return resolutionPlan{tier: TierUserBinding, directive: userBind.Provider, candidates: []providerCandidate{hit}}, nil
			}
		}
		if len(eligible) > 0 {
			return resolutionPlan{tier: TierAuto, directive: eligible[0].id, candidates: eligible[:1]}, nil
		}
		return resolutionPlan{tier: TierFallback, directive: "builtin"}, nil
	}

	// Collection or Pipeline ordering
	var explicitOrder []string
	tier := TierAuto
	switch {
	case envRaw != "":
		tier = TierEnv
		for _, s := range strings.Split(envRaw, ",") {
			if t := strings.TrimSpace(s); t != "" {
				explicitOrder = append(explicitOrder, t)
			}
		}
	case wsBind != nil && len(wsBind.Order) > 0:
		tier = TierWorkspace
		explicitOrder = wsBind.Order
	case userBind != nil && len(userBind.Order) > 0:
		tier = TierUserBinding
		explicitOrder = userBind.Order
	}
	ordered := eligible
	if len(explicitOrder) > 0 {
		byID := make(map[string]providerCandidate, len(eligible))
		for _, cand := range eligible {
			byID[cand.id] = cand
		}
		var pinned []providerCandidate
		seen := map[string]bool{}
		for _, id := range explicitOrder {
			if cand, ok := byID[id]; ok && !seen[id] {
				pinned = append(pinned, cand)
				seen[id] = true
			}
		}
		for _, cand := range eligible {
			if !seen[cand.id] {
				pinned = append(pinned, cand)
			}
		}
		ordered = pinned
	}
	if len(ordered) == 0 {
		return resolutionPlan{tier: TierFallback, directive: "none"}, nil
	}
	return resolutionPlan{tier: tier, candidates: ordered}, nil
}

func findCandidate(list []providerCandidate, id string) (providerCandidate, bool) {
	for _, c := range list {
		if c.id == id {
			return c, true
		}
	}
	return providerCandidate{}, false
}

func hasFeatures(have, required []string) bool {
	for _, req := range required {
		if !slices.Contains(have, req) {
			return false
		}
	}
	return true
}

func (c *Container) checkDescriptorHealth(desc ProviderDescriptor) bool {
	if desc.Health != nil && desc.Health.Mode == "file-exists" && desc.Health.Path != "" {
		if _, err := os.Stat(c.paths.ExpandTilde(desc.Health.Path)); err != nil {
			return false
		}
	}
	var kinds []TransportKind
	if desc.Transport == TransportHybrid && desc.Transports != nil {
		if desc.Transports.Static != nil {
			kinds = append(kinds, TransportStatic)
		}
		if desc.Transports.State != nil {
			kinds = append(kinds, TransportState)
		}
		if desc.Transports.Exec != nil {
			kinds = append(kinds, TransportExec)
		}
		if desc.Transports.IPC != nil {
			kinds = append(kinds, TransportIPC)
		}
	} else {
		kinds = []TransportKind{desc.Transport}
	}
	if len(kinds) == 0 {
		return false
	}
	if desc.Transport != TransportHybrid {
		if driver, ok := c.transports.Get(desc.Transport); ok {
			return driver.CheckHealth(desc, c.paths) == nil
		}
	}
	return true
}

func (c *Container) invokeCandidateRaw(
	ctx context.Context,
	cand providerCandidate,
	op string,
	params json.RawMessage,
	overrideTimeout time.Duration,
) (json.RawMessage, TransportKind, error) {
	if cand.kind == "injected" {
		raw, err := cand.injected.InvokeRaw(ctx, op, params)
		return raw, TransportInjected, err
	}
	desc := cand.descriptor
	var route []TransportKind
	if desc.Transport == TransportHybrid {
		if explicit, ok := desc.OpRouting[op]; ok && len(explicit) > 0 {
			for _, k := range explicit {
				route = append(route, TransportKind(k))
			}
		} else if desc.Transports != nil {
			if desc.Transports.State != nil {
				route = append(route, TransportState)
			}
			if desc.Transports.IPC != nil {
				route = append(route, TransportIPC)
			}
			if desc.Transports.Exec != nil {
				route = append(route, TransportExec)
			}
			if desc.Transports.Static != nil {
				route = append(route, TransportStatic)
			}
		}
	} else {
		route = []TransportKind{desc.Transport}
	}

	wireCtx := WireRequestContext{
		Caller:    c.caller,
		Workspace: c.workspaceRoot,
		TraceID:   "tr_" + randomHex(4),
	}
	var lastErr error = &WireError{Code: ErrUnavailable, Message: fmt.Sprintf("no usable transport for op %q", op)}
	for i, kind := range route {
		driver, ok := c.transports.Get(kind)
		if !ok {
			lastErr = &WireError{Code: ErrUnavailable, Message: fmt.Sprintf("unknown transport %q", kind)}
			continue
		}
		if driver.RequiresStrictPermissions() && cand.permErr != nil {
			lastErr = &WireError{Code: ErrPermissionDenied, Message: cand.permErr.Error()}
			continue
		}
		timeout := overrideTimeout
		if timeout <= 0 {
			switch kind {
			case TransportIPC:
				timeout = time.Duration(c.config.Timeouts.IPCMs) * time.Millisecond
			case TransportState:
				timeout = time.Duration(c.config.Timeouts.StateMs) * time.Millisecond
			default:
				timeout = time.Duration(c.config.Timeouts.ExecMs) * time.Millisecond
			}
		}
		res, stale, err := driver.InvokeRaw(ctx, desc, op, params, wireCtx, c.paths, timeout)
		if err == nil {
			if kind == TransportState && stale && i+1 < len(route) {
				continue
			}
			return res, kind, nil
		}
		lastErr = err
		var we *WireError
		if errors.As(err, &we) && we.Code == ErrInvalidParams {
			break
		}
	}
	return nil, desc.Transport, lastErr
}

// InvokeSingleton resolves and executes a singleton SPI contract port with typed params and result.
func InvokeSingleton[TParams any, TResult any](
	ctx context.Context,
	c *Container,
	contractID, op string,
	params TParams,
	opts SingletonOptions[TParams, TResult],
) InvocationOutcome[TResult] {
	var zero TResult
	plan, err := c.resolveCandidates(contractID, CardinalitySingleton, opts.RequiredFeatures, opts.ContractRange, opts.IncludePrerelease)
	if err != nil {
		return InvocationOutcome[TResult]{
			OK:             false,
			Result:         zero,
			Tier:           TierFallback,
			FallbackUsed:   opts.FailMode != FailClosed,
			FallbackReason: err.Error(),
			Error:          toWireError(err),
		}
	}
	if len(plan.candidates) == 0 {
		reason := "no provider registered"
		if plan.directive == "builtin" || plan.directive == "disabled" {
			reason = "binding directive: " + plan.directive
		}
		return InvocationOutcome[TResult]{
			OK:             false,
			Result:         zero,
			Tier:           plan.tier,
			FallbackUsed:   true,
			FallbackReason: reason,
			Error:          &WireError{Code: ErrUnavailable, Message: reason, Retryable: true},
		}
	}
	cand := plan.candidates[0]
	rawParams, err := json.Marshal(params)
	if err != nil {
		return InvocationOutcome[TResult]{
			OK:    false,
			Tier:  plan.tier,
			Error: &WireError{Code: ErrInvalidParams, Message: err.Error()},
		}
	}
	rawResult, transport, err := c.invokeCandidateRaw(ctx, cand, op, rawParams, opts.Timeout)
	if err != nil {
		return InvocationOutcome[TResult]{
			OK:              false,
			ProviderID:      cand.id,
			ContractVersion: cand.contractVersion,
			Tier:            plan.tier,
			Transport:       transport,
			Error:           toWireError(err),
		}
	}
	var decoded TResult
	if err := json.Unmarshal(rawResult, &decoded); err != nil {
		return InvocationOutcome[TResult]{
			OK:              false,
			ProviderID:      cand.id,
			ContractVersion: cand.contractVersion,
			Tier:            plan.tier,
			Transport:       transport,
			Error:           &WireError{Code: ErrSchemaMismatch, Message: err.Error()},
		}
	}
	return InvocationOutcome[TResult]{
		OK:              true,
		Result:          decoded,
		ProviderID:      cand.id,
		ContractVersion: cand.contractVersion,
		Tier:            plan.tier,
		Transport:       transport,
	}
}

// InvokePipeline executes all eligible pipeline stages in resolved order.
func InvokePipeline[TParams any, TResult any](
	ctx context.Context,
	c *Container,
	contractID, op string,
	params TParams,
	opts PipelineOptions,
) PipelineResult[TResult] {
	plan, err := c.resolveCandidates(contractID, CardinalityPipeline, opts.RequiredFeatures, opts.ContractRange, opts.IncludePrerelease)
	if err != nil {
		return PipelineResult[TResult]{
			OK:             false,
			Tier:           TierFallback,
			FallbackUsed:   opts.FailMode != FailClosed,
			FallbackReason: err.Error(),
			Error:          toWireError(err),
		}
	}
	if len(plan.candidates) == 0 {
		reason := "no pipeline providers registered"
		if plan.directive == "builtin" || plan.directive == "disabled" {
			reason = "binding directive: " + plan.directive
		}
		return PipelineResult[TResult]{
			OK:             false,
			Tier:           plan.tier,
			FallbackUsed:   true,
			FallbackReason: reason,
		}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return PipelineResult[TResult]{
			OK:    false,
			Tier:  plan.tier,
			Error: &WireError{Code: ErrInvalidParams, Message: err.Error()},
		}
	}
	out := PipelineResult[TResult]{
		OK:     true,
		Tier:   plan.tier,
		Stages: make([]PipelineStageOutcome[TResult], 0, len(plan.candidates)),
	}
	for _, cand := range plan.candidates {
		rawResult, transport, invErr := c.invokeCandidateRaw(ctx, cand, op, rawParams, opts.Timeout)
		if invErr != nil {
			we := toWireError(invErr)
			out.OK = false
			out.FailedProviders = append(out.FailedProviders, cand.id)
			out.Error = we
			out.Stages = append(out.Stages, PipelineStageOutcome[TResult]{
				ProviderID:      cand.id,
				ContractVersion: cand.contractVersion,
				Transport:       transport,
				OK:              false,
				Error:           we,
			})
			continue
		}
		var decoded TResult
		if decErr := json.Unmarshal(rawResult, &decoded); decErr != nil {
			we := &WireError{Code: ErrSchemaMismatch, Message: decErr.Error()}
			out.OK = false
			out.FailedProviders = append(out.FailedProviders, cand.id)
			out.Error = we
			out.Stages = append(out.Stages, PipelineStageOutcome[TResult]{
				ProviderID:      cand.id,
				ContractVersion: cand.contractVersion,
				Transport:       transport,
				OK:              false,
				Error:           we,
			})
			continue
		}
		out.Stages = append(out.Stages, PipelineStageOutcome[TResult]{
			ProviderID:      cand.id,
			ContractVersion: cand.contractVersion,
			Transport:       transport,
			OK:              true,
			Result:          decoded,
		})
	}
	return out
}

// InvokeCollection invokes all eligible collection contributors in isolation.
func InvokeCollection[TParams any, TResult any](
	ctx context.Context,
	c *Container,
	contractID, op string,
	params TParams,
	opts CollectionOptions,
) CollectionResult[TResult] {
	plan, err := c.resolveCandidates(contractID, CardinalityCollection, opts.RequiredFeatures, opts.ContractRange, opts.IncludePrerelease)
	if err != nil {
		return CollectionResult[TResult]{OK: false, Tier: TierFallback, FallbackUsed: true}
	}
	if len(plan.candidates) == 0 {
		return CollectionResult[TResult]{OK: true, Tier: plan.tier, FallbackUsed: true}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return CollectionResult[TResult]{OK: false, Tier: plan.tier}
	}
	out := CollectionResult[TResult]{
		OK:    true,
		Tier:  plan.tier,
		Items: make([]CollectionItem[TResult], 0, len(plan.candidates)),
	}
	for _, cand := range plan.candidates {
		rawResult, transport, invErr := c.invokeCandidateRaw(ctx, cand, op, rawParams, opts.Timeout)
		if invErr != nil {
			out.Items = append(out.Items, CollectionItem[TResult]{
				ProviderID:      cand.id,
				ContractVersion: cand.contractVersion,
				Transport:       transport,
				OK:              false,
				Error:           toWireError(invErr),
			})
			continue
		}
		var decoded TResult
		if decErr := json.Unmarshal(rawResult, &decoded); decErr != nil {
			out.Items = append(out.Items, CollectionItem[TResult]{
				ProviderID:      cand.id,
				ContractVersion: cand.contractVersion,
				Transport:       transport,
				OK:              false,
				Error:           &WireError{Code: ErrSchemaMismatch, Message: decErr.Error()},
			})
			continue
		}
		out.Items = append(out.Items, CollectionItem[TResult]{
			ProviderID:      cand.id,
			ContractVersion: cand.contractVersion,
			Transport:       transport,
			OK:              true,
			Result:          decoded,
		})
	}
	return out
}

func toWireError(err error) *WireError {
	if err == nil {
		return nil
	}
	var we *WireError
	if errors.As(err, &we) {
		return we
	}
	return &WireError{Code: ErrInternal, Message: err.Error()}
}

// RegisterOptions controls descriptor registration and isolated-home safety guards.
type RegisterOptions struct {
	EnvLookup EnvLookup
	Force     bool
}

// ShouldSkipRegistration guards against isolated test HARNESS_ROUTER_HOME runs clobbering
// the user's global ~/.config/harness-spi/ directory when HARNESS_SPI_HOME is not overridden.
func ShouldSkipRegistration(opts RegisterOptions) (bool, string) {
	lookup := opts.EnvLookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if opts.Force {
		return false, ""
	}
	if force, ok := lookup("HARNESS_ROUTER_FORCE_SPI_REGISTER"); ok && force == "1" {
		return false, ""
	}
	routerHome, hasRouterHome := lookup("HARNESS_ROUTER_HOME")
	spiHome, hasSPIHome := lookup("HARNESS_SPI_HOME")
	xdgHome, hasXDG := lookup("XDG_CONFIG_HOME")
	if hasRouterHome && strings.TrimSpace(routerHome) != "" &&
		(!hasSPIHome || strings.TrimSpace(spiHome) == "") &&
		(!hasXDG || strings.TrimSpace(xdgHome) == "") {
		return true, "isolated-router-home-without-spi-home"
	}
	return false, ""
}

// RegisterProvider writes a validated ProviderDescriptor atomically to <spiHome>/contracts/<contract>/providers/<id>.json.
func RegisterProvider(desc ProviderDescriptor, opts RegisterOptions) (RegisterResult, error) {
	if skip, reason := ShouldSkipRegistration(opts); skip {
		return RegisterResult{OK: true, Skipped: true, Reason: reason}, nil
	}
	if !IsValidContractID(desc.Contract) {
		return RegisterResult{}, fmt.Errorf("invalid contract ID %q", desc.Contract)
	}
	if !IsValidProviderID(desc.ID) {
		return RegisterResult{}, fmt.Errorf("invalid provider ID %q", desc.ID)
	}
	if desc.SPIVersion == "" {
		desc.SPIVersion = Version
	}
	if desc.ContractVersion == "" {
		desc.ContractVersion = ChannelToDefaultVersion(desc.Contract)
	}
	if !MatchesChannel(desc.Contract, desc.ContractVersion) {
		return RegisterResult{}, fmt.Errorf("contractVersion %q does not match channel %q", desc.ContractVersion, desc.Contract)
	}
	if desc.Enabled == nil {
		enabled := true
		desc.Enabled = &enabled
	}
	if desc.Metadata == nil {
		desc.Metadata = &ProviderMetadata{}
	}
	if desc.Metadata.RegisteredAt == "" {
		desc.Metadata.RegisteredAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	resolver := NewPathResolver(opts.EnvLookup)
	dir, err := resolver.ProvidersDir(desc.Contract)
	if err != nil {
		return RegisterResult{}, err
	}
	file := filepath.Join(dir, desc.ID+".json")
	if err := WriteJSONAtomic(file, desc); err != nil {
		return RegisterResult{}, err
	}
	return RegisterResult{OK: true, File: file}, nil
}
