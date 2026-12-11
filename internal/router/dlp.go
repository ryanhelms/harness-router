package router

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/ir"
	"github.com/ryanhelms/harness-router/internal/spi"
)

// DLPScanner abstracts secret/PII payload scanning so the router can consult
// dlp-sanitizer@0.1 SPI pipelines before falling back to local pattern checks.
type DLPScanner interface {
	ScanSensitive(ctx context.Context, text, workspaceRoot, channel string) bool
}

// SPIDLPScanner consults the dlp-sanitizer@0.1 pipeline (fail-closed) when
// providers are configured, and falls back to localSecretMatch when zero
// providers are installed.
type SPIDLPScanner struct {
	Container *spi.Container
}

// SetSPIContainer overrides the Engine's SPI container (useful for tests).
func (e *Engine) SetSPIContainer(c *spi.Container) {
	e.spi = c
}

func (e *Engine) activeScanner(workspaceRoot string) *SPIDLPScanner {
	if e.spi != nil {
		return &SPIDLPScanner{Container: e.spi}
	}
	return &SPIDLPScanner{
		Container: spi.NewContainer(
			spi.WithWorkspaceRoot(workspaceRoot),
			spi.WithCaller("harness-router/router"),
		),
	}
}

// ScanSensitive consults dlp-sanitizer@0.1 first when providers or workspace
// bindings exist, failing closed (returning true) if any registered DLP stage
// denies, detects findings, or fails, and falling back to localSecretMatch when
// zero dlp-sanitizer@0.1 providers are registered.
func (s *SPIDLPScanner) ScanSensitive(ctx context.Context, text, workspaceRoot, channel string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	container := s.Container
	if container == nil {
		container = spi.NewContainer(
			spi.WithWorkspaceRoot(workspaceRoot),
			spi.WithCaller("harness-router/router"),
		)
	} else if workspaceRoot != "" {
		// Re-scope container only if a workspace .harness-spi.json exists so hot-path
		// Stage A calls avoid unnecessary config reads when no workspace override exists.
		if _, err := os.Stat(filepath.Join(workspaceRoot, ".harness-spi.json")); err == nil {
			container = spi.NewContainer(
				spi.WithWorkspaceRoot(workspaceRoot),
				spi.WithCaller("harness-router/router"),
			)
		}
	}

	if container.HasProviders(spi.ContractDlpSanitizer) {
		ch := channel
		if ch == "" {
			ch = "harness-router"
		}
		res := spi.InvokePipeline[spi.DlpScanPayloadParams, spi.DlpScanPayloadResult](
			ctx,
			container,
			spi.ContractDlpSanitizer,
			"scan-payload",
			spi.DlpScanPayloadParams{
				Text:           &text,
				Direction:      "egress",
				Channel:        &ch,
				FailOnSeverity: "medium",
			},
			spi.PipelineOptions{
				RequiredFeatures: []string{"scan-payload"},
				ContractRange:    "^0.1.0",
				FailMode:         spi.FailClosed,
				Timeout:          2 * time.Second,
			},
		)
		if !res.FallbackUsed {
			// Pipeline is fail-closed when providers are configured: any stage error,
			// deny/ask decision, non-clean flag, or finding marks the payload sensitive.
			if !res.OK || len(res.FailedProviders) > 0 || len(res.Stages) == 0 {
				return true
			}
			for _, stage := range res.Stages {
				if !stage.OK {
					return true
				}
				if stage.Result.Decision == "deny" || stage.Result.Decision == "ask" || !stage.Result.Clean || stage.Result.FindingCount > 0 || len(stage.Result.Findings) > 0 {
					return true
				}
			}
			// Defense-in-depth local secret check in case a custom DLP stage only
			// covers domain-specific patterns.
			return localSecretMatch(text)
		}
	}
	return localSecretMatch(text)
}

func (e *Engine) sensitive(ctx context.Context, c *config.Config, r *ir.Request) bool {
	for _, p := range c.PrivatePaths {
		if config.Within(p, r.Cwd) || config.Within(p, r.Repo) {
			return true
		}
	}
	if r.SensitiveText == "" {
		return false
	}
	return e.activeScanner(r.Cwd).ScanSensitive(ctx, r.SensitiveText, r.Cwd, r.Harness)
}

func (e *Engine) scanText(ctx context.Context, text, workspaceRoot, channel string) bool {
	if text == "" {
		return false
	}
	return e.activeScanner(workspaceRoot).ScanSensitive(ctx, text, workspaceRoot, channel)
}

func localSecretMatch(text string) bool {
	// RE2 checks precise formats only after a cheap marker scan. Ordinary long
	// code blocks and media do not pay for a full regexp search.
	lower := strings.ToLower(text)
	for _, marker := range []string{"private key", "api", "token", "secret", "password", "sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "akia"} {
		if strings.Contains(lower, marker) {
			return secret.MatchString(text)
		}
	}
	return false
}
