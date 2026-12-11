// Package spi implements a zero-dependency Harness SPI v0.2 kernel and typed
// contract ports with 6-tier DI binding resolution, Option C SemVer matching,
// and pluggable Strategy transports (static, state, exec, ipc, injected).
package spi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Version is the Harness SPI wire protocol version implemented by this package.
const Version = "0.2"

// ErrorCode identifies a structured Harness SPI error returned on the wire.
type ErrorCode string

const (
	ErrInvalidRequest   ErrorCode = "INVALID_REQUEST"
	ErrInvalidParams    ErrorCode = "INVALID_PARAMS"
	ErrUnsupportedOp    ErrorCode = "UNSUPPORTED_OP"
	ErrTimeout          ErrorCode = "TIMEOUT"
	ErrUnavailable      ErrorCode = "UNAVAILABLE"
	ErrPermissionDenied ErrorCode = "PERMISSION_DENIED"
	ErrSchemaMismatch   ErrorCode = "SCHEMA_MISMATCH"
	ErrInternal         ErrorCode = "INTERNAL"
)

// TransportKind identifies a supported Harness SPI provider transport.
type TransportKind string

const (
	TransportStatic   TransportKind = "static"
	TransportState    TransportKind = "state"
	TransportExec     TransportKind = "exec"
	TransportIPC      TransportKind = "ipc"
	TransportHybrid   TransportKind = "hybrid"
	TransportInjected TransportKind = "injected"
)

// Cardinality defines how candidates are selected and composed for a contract.
type Cardinality string

const (
	CardinalitySingleton  Cardinality = "singleton"
	CardinalityCollection Cardinality = "collection"
	CardinalityPipeline   Cardinality = "pipeline"
)

// FailMode defines behavior when no provider succeeds or a stage errors.
type FailMode string

const (
	FailOpen   FailMode = "fail-open"
	FailClosed FailMode = "fail-closed"
)

// ResolutionTier indicates which DI precedence tier selected a provider.
type ResolutionTier string

const (
	TierInjected    ResolutionTier = "injected"
	TierEnv         ResolutionTier = "env"
	TierWorkspace   ResolutionTier = "workspace"
	TierUserBinding ResolutionTier = "user-binding"
	TierAuto        ResolutionTier = "auto-priority"
	TierFallback    ResolutionTier = "fallback"
)

// WireError represents a structured SPI error envelope payload.
type WireError struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	Retryable bool      `json:"retryable,omitempty"`
}

func (e *WireError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("spi %s: %s", e.Code, e.Message)
}

// WireRequestContext carries caller, workspace, and deadline metadata across transports.
type WireRequestContext struct {
	Caller        string `json:"caller,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	TraceID       string `json:"traceId,omitempty"`
	DeadlineMs    int64  `json:"deadlineMs,omitempty"`
	ContractRange string `json:"contractRange,omitempty"`
}

// WireRequestEnvelope is the typed Envelope Wrapper sent over exec/ipc transports.
type WireRequestEnvelope[TParams any] struct {
	SPI             string             `json:"spi"`
	ID              string             `json:"id"`
	Contract        string             `json:"contract"`
	ContractVersion string             `json:"contractVersion,omitempty"`
	Op              string             `json:"op"`
	Params          TParams            `json:"params"`
	Context         WireRequestContext `json:"context,omitempty"`
}

// WireResponseMetadata captures transport-level timing and staleness diagnostics.
type WireResponseMetadata struct {
	DurationMs int64 `json:"durationMs,omitempty"`
	Stale      bool  `json:"stale,omitempty"`
}

// WireResponseEnvelope is the typed Envelope Wrapper received from exec/ipc providers.
type WireResponseEnvelope[TResult any] struct {
	SPI             string                `json:"spi"`
	ID              string                `json:"id"`
	OK              bool                  `json:"ok"`
	Provider        string                `json:"provider"`
	ContractVersion string                `json:"contractVersion,omitempty"`
	Result          *TResult              `json:"result,omitempty"`
	Error           *WireError            `json:"error,omitempty"`
	Meta            *WireResponseMetadata `json:"meta,omitempty"`
}

// StateTransportConfig configures atomic JSON state-file projections.
type StateTransportConfig struct {
	RegistryFile   string `json:"registryFile,omitempty"`
	WorkspacesDir  string `json:"workspacesDir,omitempty"`
	HarnessesDir   string `json:"harnessesDir,omitempty"`
	MaxStalenessMs int64  `json:"maxStalenessMs,omitempty"`
}

// ExecTransportConfig configures an NDJSON stdio subprocess provider.
type ExecTransportConfig struct {
	Command   string            `json:"command"`
	Args      []string          `json:"args,omitempty"`
	TimeoutMs int64             `json:"timeoutMs,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// IPCTransportConfig configures Unix domain socket or loopback HTTP/HTTPS IPC.
type IPCTransportConfig struct {
	Protocol        string   `json:"protocol"`
	SocketPath      string   `json:"socketPath,omitempty"`
	PipeName        string   `json:"pipeName,omitempty"`
	Endpoint        string   `json:"endpoint,omitempty"`
	TokenFile       string   `json:"tokenFile,omitempty"`
	TokenEnv        string   `json:"tokenEnv,omitempty"`
	AllowRemoteHTTP bool     `json:"allowRemoteHttps,omitempty"`
	TimeoutMs       int64    `json:"timeoutMs,omitempty"`
	Command         string   `json:"command,omitempty"`
	Args            []string `json:"args,omitempty"`
}

// ProviderHealthConfig defines lightweight descriptor liveness checks.
type ProviderHealthConfig struct {
	Mode string `json:"mode,omitempty"`
	Path string `json:"path,omitempty"`
}

// HybridTransports configures one or more transports inside a hybrid provider.
type HybridTransports struct {
	Static map[string]json.RawMessage `json:"static,omitempty"`
	State  *StateTransportConfig      `json:"state,omitempty"`
	Exec   *ExecTransportConfig       `json:"exec,omitempty"`
	IPC    *IPCTransportConfig        `json:"ipc,omitempty"`
}

// ProviderMetadata holds structured provenance fields on a provider descriptor.
type ProviderMetadata struct {
	RegisteredBy string `json:"registeredBy,omitempty"`
	RegisteredAt string `json:"registeredAt,omitempty"`
}

// ProviderDescriptor models a provider JSON file under <spiHome>/contracts/<contract>/providers/.
type ProviderDescriptor struct {
	SPIVersion      string                     `json:"spiVersion"`
	Contract        string                     `json:"contract"`
	ContractVersion string                     `json:"contractVersion,omitempty"`
	ContractURI     string                     `json:"contractUri,omitempty"`
	ID              string                     `json:"id"`
	Name            string                     `json:"name,omitempty"`
	Version         string                     `json:"version,omitempty"`
	Enabled         *bool                      `json:"enabled,omitempty"`
	Priority        int                        `json:"priority,omitempty"`
	Stage           string                     `json:"stage,omitempty"`
	Features        []string                   `json:"features,omitempty"`
	Transport       TransportKind              `json:"transport"`
	Static          map[string]json.RawMessage `json:"static,omitempty"`
	State           *StateTransportConfig      `json:"state,omitempty"`
	Exec            *ExecTransportConfig       `json:"exec,omitempty"`
	IPC             *IPCTransportConfig        `json:"ipc,omitempty"`
	Transports      *HybridTransports          `json:"transports,omitempty"`
	OpRouting       map[string][]string        `json:"opRouting,omitempty"`
	Health          *ProviderHealthConfig      `json:"health,omitempty"`
	Metadata        *ProviderMetadata          `json:"metadata,omitempty"`
}

// IsEnabled reports whether the descriptor is enabled (defaults to true when omitted).
func (d ProviderDescriptor) IsEnabled() bool {
	return d.Enabled == nil || *d.Enabled
}

// UserContractBinding stores per-contract user DI overrides in bindings.json.
type UserContractBinding struct {
	Mode          Cardinality `json:"mode,omitempty"`
	Provider      string      `json:"provider,omitempty"`
	ContractRange string      `json:"contractRange,omitempty"`
	Order         []string    `json:"order,omitempty"`
	Disabled      []string    `json:"disabled,omitempty"`
	FailMode      FailMode    `json:"failMode,omitempty"`
}

// UserBindingsFile models ~/.config/harness-spi/bindings.json.
type UserBindingsFile struct {
	SPIVersion string                         `json:"spiVersion"`
	Contracts  map[string]UserContractBinding `json:"contracts"`
	UpdatedAt  string                         `json:"updatedAt,omitempty"`
}

// WorkspaceContractBinding stores per-contract workspace DI overrides in .harness-spi.json.
type WorkspaceContractBinding struct {
	Preferred     []string `json:"preferred,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	ContractRange string   `json:"contractRange,omitempty"`
	Order         []string `json:"order,omitempty"`
	Disabled      []string `json:"disabled,omitempty"`
	Require       []string `json:"require,omitempty"`
	AllowFallback *bool    `json:"allowFallback,omitempty"`
}

// WorkspaceBindingsFile models <workspace>/.harness-spi.json.
type WorkspaceBindingsFile struct {
	SPIVersion string                              `json:"spiVersion"`
	Bindings   map[string]WorkspaceContractBinding `json:"bindings"`
}

// TimeoutsConfig holds default transport deadlines.
type TimeoutsConfig struct {
	StateMs int64 `json:"stateMs,omitempty"`
	IPCMs   int64 `json:"ipcMs,omitempty"`
	ExecMs  int64 `json:"execMs,omitempty"`
}

// Config models ~/.config/harness-spi/config.json.
type Config struct {
	SPIVersion string         `json:"spiVersion"`
	Timeouts   TimeoutsConfig `json:"timeouts"`
}

// InjectedProvider defines an in-process Go provider for unit testing and DI.
type InjectedProvider interface {
	ID() string
	ContractVersion() string
	Features() []string
	Priority() int
	Stage() string
	InvokeRaw(ctx context.Context, op string, params json.RawMessage) (json.RawMessage, error)
}

// InvocationOutcome is the typed result returned by SingletonPort invocations.
type InvocationOutcome[TResult any] struct {
	OK              bool           `json:"ok"`
	Result          TResult        `json:"result"`
	ProviderID      string         `json:"providerId,omitempty"`
	ContractVersion string         `json:"contractVersion,omitempty"`
	Tier            ResolutionTier `json:"tier"`
	Transport       TransportKind  `json:"transport,omitempty"`
	FallbackUsed    bool           `json:"fallbackUsed,omitempty"`
	FallbackReason  string         `json:"fallbackReason,omitempty"`
	Error           *WireError     `json:"error,omitempty"`
}

// PipelineStageOutcome records a single stage execution inside a PipelinePort call.
type PipelineStageOutcome[TResult any] struct {
	ProviderID      string        `json:"providerId"`
	ContractVersion string        `json:"contractVersion,omitempty"`
	Transport       TransportKind `json:"transport"`
	OK              bool          `json:"ok"`
	Result          TResult       `json:"result"`
	Error           *WireError    `json:"error,omitempty"`
}

// PipelineResult aggregates ordered stage outcomes across a pipeline contract.
type PipelineResult[TResult any] struct {
	OK              bool                            `json:"ok"`
	Tier            ResolutionTier                  `json:"tier"`
	Stages          []PipelineStageOutcome[TResult] `json:"stages,omitempty"`
	FallbackUsed    bool                            `json:"fallbackUsed,omitempty"`
	FallbackReason  string                          `json:"fallbackReason,omitempty"`
	FailedProviders []string                        `json:"failedProviders,omitempty"`
	Error           *WireError                      `json:"error,omitempty"`
}

// CollectionItem holds one contributor's output in a CollectionPort invocation.
type CollectionItem[TResult any] struct {
	ProviderID      string        `json:"providerId"`
	ContractVersion string        `json:"contractVersion,omitempty"`
	Transport       TransportKind `json:"transport"`
	OK              bool          `json:"ok"`
	Result          TResult       `json:"result"`
	Error           *WireError    `json:"error,omitempty"`
}

// CollectionResult aggregates isolated contributor results.
type CollectionResult[TResult any] struct {
	OK           bool                      `json:"ok"`
	Tier         ResolutionTier            `json:"tier"`
	Items        []CollectionItem[TResult] `json:"items,omitempty"`
	FallbackUsed bool                      `json:"fallbackUsed,omitempty"`
}

// SingletonOptions configures a typed singleton SPI invocation.
type SingletonOptions[TParams any, TResult any] struct {
	RequiredFeatures  []string
	ContractRange     string
	IncludePrerelease bool
	FailMode          FailMode
	Timeout           time.Duration
}

// PipelineOptions configures a typed pipeline SPI invocation.
type PipelineOptions struct {
	RequiredFeatures  []string
	ContractRange     string
	IncludePrerelease bool
	FailMode          FailMode
	Timeout           time.Duration
}

// CollectionOptions configures a typed collection SPI invocation.
type CollectionOptions struct {
	RequiredFeatures  []string
	ContractRange     string
	IncludePrerelease bool
	Timeout           time.Duration
}

// RegisterResult reports the outcome of registering a provider descriptor.
type RegisterResult struct {
	OK      bool   `json:"ok"`
	File    string `json:"file,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
	Reason  string `json:"reason,omitempty"`
}
