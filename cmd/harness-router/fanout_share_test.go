package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ryanhelms/harness-router/internal/spi"
)

const fixtureFan = "fan_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fixtureJSONFile[T any](t *testing.T, file string, v T) {
	t.Helper()
	if err := spi.WriteJSONAtomic(file, v); err != nil {
		t.Fatal(err)
	}
}

func shareFixtureResult(_ context.Context, groupID string) (json.RawMessage, error) {
	if groupID != fixtureFan {
		panic("unexpected group ID: " + groupID)
	}
	return json.RawMessage(`{"done":true,"group":{"id":"` + fixtureFan + `","status":"partial","children":[
		{"target":"codex","status":"completed","prompt":"private raw prompt","final":"private completion","model":"private model","artifacts":["/private/path"]},
		{"target":"claude","status":"failed","error":"sensitive trace","session_id":"private session"}]}}`), nil
}

func TestShareFanoutZeroProviderFailOpenFallback(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi-empty")
	cwd := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_SPI_HOME", spiHome)

	input := json.RawMessage(`{"id":"` + fixtureFan + `","room":"work-fanout"}`)
	receipt, err := shareFanout(context.Background(), filepath.Join(dir, "router"), cwd, input, shareFixtureResult)
	if err != nil {
		t.Fatalf("expected fail-open fallback with zero providers, got error: %v", err)
	}
	if receipt.Status != "fallback" || !receipt.Fallback || receipt.ConfirmedRoutes != 0 || receipt.Provider != "builtin-fallback" {
		t.Fatalf("unexpected fallback receipt: %+v", receipt)
	}
	if receipt.Summary != "Fan-out partial.\nclaude failed\ncodex completed" {
		t.Fatalf("unexpected fallback summary: %q", receipt.Summary)
	}
	if strings.Contains(receipt.Summary, "private") || strings.Contains(receipt.Summary, "sensitive") {
		t.Fatal("private fields leaked into fallback summary")
	}
}

func TestShareFanoutWithSwappedMockAgentMessagingProviders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock provider test")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi")
	cwd := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_SPI_HOME", spiHome)

	// Create two distinct mock exec providers for agent-messaging@1 to verify
	// bindings.json selection and swapping without touching any plugin cache.
	alphaLog := filepath.Join(dir, "alpha-calls.jsonl")
	betaLog := filepath.Join(dir, "beta-calls.jsonl")
	alphaScript := filepath.Join(dir, "mock-alpha.sh")
	betaScript := filepath.Join(dir, "mock-beta.sh")
	denyScript := filepath.Join(dir, "mock-deny.sh")

	writeExecMock := func(scriptPath, logPath, msgID string) {
		body := "#!/bin/sh\nread -r line\nprintf '%s\\n' \"$line\" >> " + logPath + "\nprintf '{\"spi\":\"0.2\",\"id\":\"req1\",\"ok\":true,\"provider\":\"mock\",\"result\":{\"delivered\":true,\"messageId\":\"" + msgID + "\"}}\\n'\n"
		if err := os.WriteFile(scriptPath, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeExecMock(alphaScript, alphaLog, "msg-alpha-1")
	writeExecMock(betaScript, betaLog, "msg-beta-2")
	if err := os.WriteFile(denyScript, []byte("#!/bin/sh\nread -r line\nprintf '{\"spi\":\"0.2\",\"id\":\"req1\",\"ok\":false,\"provider\":\"mock-deny\",\"error\":{\"code\":\"PERMISSION_DENIED\",\"message\":\"not_member\"}}\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}

	providersDir := filepath.Join(spiHome, "contracts", "agent-messaging@1", "providers")
	fixtureJSONFile(t, filepath.Join(providersDir, "mock-alpha.json"), spi.ProviderDescriptor{
		SPIVersion:      spi.Version,
		Contract:        spi.ContractAgentMessaging,
		ContractVersion: "1.1.0",
		ID:              "mock-alpha",
		Priority:        200,
		Features:        []string{"status", "send"},
		Transport:       spi.TransportExec,
		Exec:            &spi.ExecTransportConfig{Command: alphaScript, TimeoutMs: 2000},
	})
	fixtureJSONFile(t, filepath.Join(providersDir, "mock-beta.json"), spi.ProviderDescriptor{
		SPIVersion:      spi.Version,
		Contract:        spi.ContractAgentMessaging,
		ContractVersion: "1.0.0",
		ID:              "mock-beta",
		Priority:        100,
		Features:        []string{"status", "send"},
		Transport:       spi.TransportExec,
		Exec:            &spi.ExecTransportConfig{Command: betaScript, TimeoutMs: 2000},
	})

	input := json.RawMessage(`{"id":"` + fixtureFan + `","room":"work-fanout"}`)
	first, err := shareFanout(context.Background(), filepath.Join(dir, "router"), cwd, input, shareFixtureResult)
	if err != nil {
		t.Fatalf("expected auto-priority mock-alpha delivery, got error: %v", err)
	}
	if first.Status != "delivered" || first.Provider != "mock-alpha" || first.EnvelopeID != "msg-alpha-1" || first.ConfirmedRoutes != 1 || first.Fallback {
		t.Fatalf("unexpected alpha receipt: %+v", first)
	}

	loggedAlpha, err := os.ReadFile(alphaLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(loggedAlpha), "private raw") || strings.Contains(string(loggedAlpha), "private completion") ||
		strings.Contains(string(loggedAlpha), "private model") || strings.Contains(string(loggedAlpha), "private session") ||
		strings.Contains(string(loggedAlpha), "sensitive") {
		t.Fatal("private fields leaked into agent-messaging@1 wire request")
	}
	if !strings.Contains(string(loggedAlpha), `"room":"work-fanout"`) || !strings.Contains(string(loggedAlpha), first.SubmissionID) {
		t.Fatalf("unexpected wire payload: %s", string(loggedAlpha))
	}

	// Swap active provider via bindings.json to mock-beta.
	fixtureJSONFile(t, filepath.Join(spiHome, "bindings.json"), spi.UserBindingsFile{
		SPIVersion: spi.Version,
		Contracts: map[string]spi.UserContractBinding{
			spi.ContractAgentMessaging: {Provider: "mock-beta"},
		},
	})
	second, err := shareFanout(context.Background(), filepath.Join(dir, "router"), cwd, input, shareFixtureResult)
	if err != nil {
		t.Fatalf("expected bindings.json swapped mock-beta delivery, got error: %v", err)
	}
	if second.Status != "delivered" || second.Provider != "mock-beta" || second.EnvelopeID != "msg-beta-2" {
		t.Fatalf("unexpected swapped beta receipt: %+v", second)
	}

	// Verify permission denial from a provider surfaces as an error rather than failing open.
	fixtureJSONFile(t, filepath.Join(providersDir, "mock-deny.json"), spi.ProviderDescriptor{
		SPIVersion:      spi.Version,
		Contract:        spi.ContractAgentMessaging,
		ContractVersion: "1.1.0",
		ID:              "mock-deny",
		Priority:        50,
		Features:        []string{"status", "send"},
		Transport:       spi.TransportExec,
		Exec:            &spi.ExecTransportConfig{Command: denyScript, TimeoutMs: 2000},
	})
	fixtureJSONFile(t, filepath.Join(spiHome, "bindings.json"), spi.UserBindingsFile{
		SPIVersion: spi.Version,
		Contracts: map[string]spi.UserContractBinding{
			spi.ContractAgentMessaging: {Provider: "mock-deny"},
		},
	})
	if _, err := shareFanout(context.Background(), filepath.Join(dir, "router"), cwd, input, shareFixtureResult); err == nil || !strings.Contains(err.Error(), "not_member") {
		t.Fatalf("expected permission error from mock-deny, got: %v", err)
	}
}

func TestShareValidatesDestinationBeforeReadingResults(t *testing.T) {
	for _, input := range []string{`{"id":"` + fixtureFan + `"}`, `{"id":"` + fixtureFan + `","room":"../a"}`, `{"id":"wrong","room":"a"}`,
		`{"id":"` + fixtureFan + `","room":"a","prompt":"extra"}`} {
		_, err := shareFanout(context.Background(), t.TempDir(), t.TempDir(), json.RawMessage(input), func(context.Context, string) (json.RawMessage, error) {
			t.Fatal("looked up results before input validation")
			return nil, nil
		})
		if err == nil {
			t.Fatal("accepted invalid share", input)
		}
	}
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"id":"` + fixtureFan + `","room":"work"}`)
	for _, data := range []string{`{"done":false,"group":{"id":"` + fixtureFan + `","status":"running"}}`,
		`{"done":true,"group":{"id":"fan_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","status":"complete"}}`,
		`{"done":true,"group":{"id":"` + fixtureFan + `","status":"complete","children":[{"target":"fake\nleak","status":"completed"}]}}`} {
		_, err = shareFanout(context.Background(), d, d, input, func(context.Context, string) (json.RawMessage, error) {
			return json.RawMessage(data), nil
		})
		if err == nil {
			t.Fatal("accepted unfinished, cross-group, or invalid projection")
		}
	}
}
