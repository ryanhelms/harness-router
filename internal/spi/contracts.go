package spi

import "encoding/json"

// Contract IDs and compatibility-epoch defaults.
const (
	ContractAgentMessaging   = "agent-messaging@1"
	ContractHarnessDiscovery = "harness-discovery@1"
	ContractHarnessCatalog   = "harness-catalog@1"
	ContractAgentInvocation  = "agent-invocation@0.1"
	ContractDlpSanitizer     = "dlp-sanitizer@0.1"
)

// SpiPingResult is the standard response payload for the spi.ping health check op.
type SpiPingResult struct {
	Pong bool `json:"pong"`
}

// --- agent-messaging@1 ---

type AgentMessagingStatusParams struct{}

type AgentMessagingStatusResult struct {
	Connected bool    `json:"connected"`
	Identity  *string `json:"identity,omitempty"`
	Transport string  `json:"transport,omitempty"`
}

type AgentMessagingSendParams struct {
	To            string  `json:"to"`
	Room          *string `json:"room,omitempty"`
	Body          string  `json:"body"`
	CorrelationID *string `json:"correlationId,omitempty"`
}

type AgentMessagingSendResult struct {
	Delivered bool    `json:"delivered"`
	MessageID *string `json:"messageId,omitempty"`
}

type AgentMessagingRoomsParams struct {
	IncludeArchived bool `json:"includeArchived,omitempty"`
	Limit           int  `json:"limit,omitempty"`
}

type AgentMessagingRoom struct {
	ID          string   `json:"id"`
	Name        *string  `json:"name,omitempty"`
	Topic       *string  `json:"topic,omitempty"`
	MemberCount *int     `json:"memberCount,omitempty"`
	Members     []string `json:"members,omitempty"`
	CreatedAt   *string  `json:"createdAt,omitempty"`
}

type AgentMessagingRoomsResult struct {
	Rooms []AgentMessagingRoom `json:"rooms"`
}

type AgentMessagingPeersParams struct {
	Room   *string `json:"room,omitempty"`
	Status string  `json:"status,omitempty"`
	Limit  int     `json:"limit,omitempty"`
}

type AgentMessagingPeer struct {
	ID         string   `json:"id"`
	Name       *string  `json:"name,omitempty"`
	Harness    *string  `json:"harness,omitempty"`
	Status     string   `json:"status,omitempty"`
	Rooms      []string `json:"rooms,omitempty"`
	LastSeenAt *string  `json:"lastSeenAt,omitempty"`
}

type AgentMessagingPeersResult struct {
	Peers []AgentMessagingPeer `json:"peers"`
}

// --- harness-discovery@1 ---

type HarnessDiscoveryDetectParams struct {
	Scope    string  `json:"scope,omitempty"`
	RepoRoot *string `json:"repoRoot,omitempty"`
}

type HarnessDiscoveryMetadata struct {
	Executable string `json:"executable,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

type HarnessDiscoveryInfo struct {
	ID               string                    `json:"id"`
	DisplayName      string                    `json:"displayName,omitempty"`
	ConfigDir        *string                   `json:"configDir,omitempty"`
	Adapter          *string                   `json:"adapter,omitempty"`
	BinaryVersion    *string                   `json:"binaryVersion,omitempty"`
	Version          *string                   `json:"version,omitempty"`
	Detected         bool                      `json:"detected"`
	Confidence       string                    `json:"confidence,omitempty"`
	DetectionSignals []string                  `json:"detectionSignals,omitempty"`
	Metadata         *HarnessDiscoveryMetadata `json:"metadata,omitempty"`
}

type HarnessDiscoveryDetectResult struct {
	DetectedIDs []string                        `json:"detectedIds"`
	Harnesses   map[string]HarnessDiscoveryInfo `json:"harnesses"`
	UpdatedAt   *string                         `json:"updatedAt,omitempty"`
}

type HarnessDiscoveryResolveHomesParams struct{}

type HarnessDiscoveryResolveHomesResult struct {
	Homes     map[string]string `json:"homes"`
	UpdatedAt *string           `json:"updatedAt,omitempty"`
}

type HarnessDiscoveryGetHarnessParams struct {
	ID string `json:"id"`
}

type HarnessDiscoveryGetHarnessResult struct {
	Harness *HarnessDiscoveryInfo `json:"harness"`
}

// --- harness-catalog@1 ---

type HarnessCatalogGlobalPaths struct {
	ConfigDir     string `json:"configDir,omitempty"`
	ModelsFile    string `json:"modelsFile,omitempty"`
	ExtensionsDir string `json:"extensionsDir,omitempty"`
}

type HarnessCatalogCapabilities struct {
	MarkdownRules  bool `json:"markdownRules"`
	Globs          bool `json:"globs"`
	BraceExpansion bool `json:"braceExpansion"`
	Execpolicy     bool `json:"execpolicy"`
	MCP            bool `json:"mcp"`
	Hooks          bool `json:"hooks"`
	Skills         bool `json:"skills"`
	Plugins        bool `json:"plugins"`
	Symlinks       bool `json:"symlinks"`
	AgentsMdNative bool `json:"agentsMdNative"`
}

type HarnessCatalogMetadata struct {
	ContributedBy string `json:"contributedBy,omitempty"`
	ConfigRootEnv string `json:"configRootEnv,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
}

type HarnessCatalogDefinition struct {
	ID             string                      `json:"id"`
	Name           string                      `json:"name"`
	Vendor         string                      `json:"vendor,omitempty"`
	Binaries       []string                    `json:"binaries,omitempty"`
	GlobalPaths    *HarnessCatalogGlobalPaths  `json:"globalPaths,omitempty"`
	ProjectMarkers []string                    `json:"projectMarkers,omitempty"`
	Capabilities   *HarnessCatalogCapabilities `json:"capabilities,omitempty"`
	Adapter        *string                     `json:"adapter,omitempty"`
	Metadata       *HarnessCatalogMetadata     `json:"metadata,omitempty"`
}

type HarnessCatalogListParams struct{}

type HarnessCatalogListResult struct {
	Definitions []HarnessCatalogDefinition `json:"definitions"`
}

// --- agent-invocation@0.1 ---

type AgentTargetInfo struct {
	ID           string   `json:"id"`
	Harness      string   `json:"harness"`
	Status       string   `json:"status"`
	Name         string   `json:"name,omitempty"`
	Model        string   `json:"model,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type AgentInvocationListTargetsParams struct {
	Harness            *string `json:"harness,omitempty"`
	IncludeUnavailable bool    `json:"includeUnavailable,omitempty"`
}

type AgentInvocationListTargetsResult struct {
	Targets       []AgentTargetInfo `json:"targets"`
	DefaultTarget *string           `json:"defaultTarget,omitempty"`
}

type AgentInvocationInvokeTurnParams struct {
	Prompt    string  `json:"prompt"`
	Target    *string `json:"target,omitempty"`
	Cwd       *string `json:"cwd,omitempty"`
	SessionID *string `json:"sessionId,omitempty"`
	Model     *string `json:"model,omitempty"`
	TimeoutMs int64   `json:"timeoutMs,omitempty"`
	ReadOnly  bool    `json:"readOnly,omitempty"`
}

type AgentInvocationInvokeTurnResult struct {
	OK         bool   `json:"ok"`
	Target     string `json:"target"`
	Output     string `json:"output"`
	SessionID  string `json:"sessionId,omitempty"`
	ExitCode   *int   `json:"exitCode,omitempty"`
	DurationMs *int64 `json:"durationMs,omitempty"`
	Model      string `json:"model,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type AgentInvocationFanoutParams struct {
	Targets        []string `json:"targets"`
	Prompt         string   `json:"prompt"`
	Cwd            string   `json:"cwd,omitempty"`
	TimeoutMs      int64    `json:"timeoutMs,omitempty"`
	MaxConcurrency int      `json:"maxConcurrency,omitempty"`
	ReadOnly       bool     `json:"readOnly,omitempty"`
}

type AgentInvocationFanoutChildResult struct {
	Target     string `json:"target"`
	OK         bool   `json:"ok"`
	SessionID  string `json:"sessionId,omitempty"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

type AgentInvocationFanoutResult struct {
	Results    []AgentInvocationFanoutChildResult `json:"results"`
	Succeeded  int                              `json:"succeeded"`
	Failed     int                              `json:"failed"`
	DurationMs int64                            `json:"durationMs,omitempty"`
}

type AgentInvocationListSessionsParams struct {
	Target string `json:"target,omitempty"`
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type AgentInvocationSessionInfo struct {
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`
	Harness   string `json:"harness"`
	Status    string `json:"status"`
	Cwd       string `json:"cwd,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type AgentInvocationListSessionsResult struct {
	Sessions []AgentInvocationSessionInfo `json:"sessions"`
}

// --- dlp-sanitizer@0.1 ---

type DlpFinding struct {
	RuleID       string `json:"ruleId"`
	Category     string `json:"category"`
	Severity     string `json:"severity"`
	Path         string `json:"path,omitempty"`
	MatchPreview string `json:"matchPreview,omitempty"`
	Message      string `json:"message,omitempty"`
}

type DlpScanPayloadParams struct {
	Text           *string         `json:"text,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	Direction      string          `json:"direction,omitempty"`
	Channel        *string         `json:"channel,omitempty"`
	FailOnSeverity string          `json:"failOnSeverity,omitempty"`
}

type DlpScanPayloadResult struct {
	Decision     string       `json:"decision"`
	Clean        bool         `json:"clean"`
	Findings     []DlpFinding `json:"findings"`
	FindingCount int          `json:"findingCount"`
	Reason       string       `json:"reason,omitempty"`
	Provider     string       `json:"provider,omitempty"`
	FailClosed   bool         `json:"failClosed,omitempty"`
}

type DlpRedactPayloadParams struct {
	Text        *string         `json:"text,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Replacement string          `json:"replacement,omitempty"`
	Direction   string          `json:"direction,omitempty"`
	Channel     *string         `json:"channel,omitempty"`
}

type DlpRedactPayloadResult struct {
	Clean           bool            `json:"clean"`
	Changed         bool            `json:"changed"`
	RedactedText    string          `json:"redactedText,omitempty"`
	RedactedPayload json.RawMessage `json:"redactedPayload,omitempty"`
	Findings        []DlpFinding    `json:"findings"`
	FindingCount    int             `json:"findingCount"`
	Provider        string          `json:"provider,omitempty"`
}
