package harnesses

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ryanhelms/harness-router/internal/spi"
)

func TestInventoryZeroProviderFallback(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_SPI_HOME", filepath.Join(dir, "spi-empty"))

	m := New(filepath.Join(dir, "router-home"))
	t.Cleanup(m.Close)
	m.locate = func(_ string, p Profile) string {
		if p.Kind == "codex" {
			return "/mock/bin/codex"
		}
		return ""
	}
	m.probe = func(_ context.Context, _ string, p Profile, _ string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "2.3.4", nil
		}
		if len(args) > 0 && args[0] == "app-server" {
			return "codex app-server", nil
		}
		if len(args) > 0 && args[0] == "login" {
			return "Logged in", nil
		}
		return "", nil
	}

	infos, err := m.List(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var codex Info
	for _, info := range infos {
		if info.Target == "codex" {
			codex = info
		}
	}
	if !codex.Installed || !codex.Ready || codex.Version != "2.3.4" || codex.DiscoveryProvider != "" {
		t.Fatalf("expected clean built-in fallback for codex, got %+v", codex)
	}
}

func TestInventorySwappedMockDiscoveryProviders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock provider test")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi")
	t.Setenv("HARNESS_SPI_HOME", spiHome)

	// Provider A: state projection provider (e.g. harness-detection style registry.json)
	stateFile := filepath.Join(dir, "state-registry.json")
	if err := spi.WriteJSONAtomic(stateFile, spi.HarnessDiscoveryDetectResult{
		DetectedIDs: []string{"claude", "pi"},
		Harnesses: map[string]spi.HarnessDiscoveryInfo{
			"claude": {
				ID:            "claude",
				Detected:      true,
				ConfigDir:     strPtr(filepath.Join(dir, "state-claude-home")),
				BinaryVersion: strPtr("1.9.0"),
			},
			"pi": {
				ID:            "pi",
				Detected:      true,
				ConfigDir:     strPtr(filepath.Join(dir, "state-pi-home")),
				BinaryVersion: strPtr("0.9.1"),
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	provDir := filepath.Join(spiHome, "contracts", "harness-discovery@1", "providers")
	if err := spi.WriteJSONAtomic(filepath.Join(provDir, "mock-state.json"), spi.ProviderDescriptor{
		SPIVersion: spi.Version, Contract: spi.ContractHarnessDiscovery, ContractVersion: "1.0.0",
		ID: "mock-state", Priority: 200, Features: []string{"detect", "resolve-homes"},
		Transport: spi.TransportState, State: &spi.StateTransportConfig{RegistryFile: stateFile},
	}); err != nil {
		t.Fatal(err)
	}

	// Provider B: exec provider with different configDir/versions
	mockExec := filepath.Join(dir, "mock-discovery.sh")
	execPayload, _ := json.Marshal(spi.HarnessDiscoveryDetectResult{
		DetectedIDs: []string{"claude"},
		Harnesses: map[string]spi.HarnessDiscoveryInfo{
			"claude": {
				ID:            "claude",
				Detected:      true,
				ConfigDir:     strPtr(filepath.Join(dir, "exec-claude-home")),
				BinaryVersion: strPtr("2.5.0"),
			},
		},
	})
	script := "#!/bin/sh\nread -r _\nprintf '{\"spi\":\"0.2\",\"id\":\"1\",\"ok\":true,\"provider\":\"mock-exec\",\"result\":%s}\\n' '" + string(execPayload) + "'\n"
	if err := os.WriteFile(mockExec, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := spi.WriteJSONAtomic(filepath.Join(provDir, "mock-exec.json"), spi.ProviderDescriptor{
		SPIVersion: spi.Version, Contract: spi.ContractHarnessDiscovery, ContractVersion: "1.0.0",
		ID: "mock-exec", Priority: 100, Features: []string{"detect", "resolve-homes"},
		Transport: spi.TransportExec, Exec: &spi.ExecTransportConfig{Command: mockExec},
	}); err != nil {
		t.Fatal(err)
	}

	m := New(filepath.Join(dir, "router-home"))
	t.Cleanup(m.Close)
	m.locate = func(_ string, _ Profile) string { return "" }

	infos, err := m.List(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	byTarget := map[string]Info{}
	for _, info := range infos {
		byTarget[info.Target] = info
	}
	if byTarget["claude"].DiscoveryProvider != "mock-state" || byTarget["claude"].Version != "1.9.0" ||
		byTarget["claude"].ProfileDir != filepath.Join(dir, "state-claude-home") || !byTarget["claude"].Installed {
		t.Fatalf("expected mock-state enrichment for claude, got %+v", byTarget["claude"])
	}
	if byTarget["pi"].DiscoveryProvider != "mock-state" || !byTarget["pi"].Installed {
		t.Fatalf("expected mock-state enrichment for pi, got %+v", byTarget["pi"])
	}

	// Swap active provider to mock-exec via bindings.json
	if err := spi.WriteJSONAtomic(filepath.Join(spiHome, "bindings.json"), spi.UserBindingsFile{
		SPIVersion: spi.Version,
		Contracts: map[string]spi.UserContractBinding{
			spi.ContractHarnessDiscovery: {Provider: "mock-exec"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	infos, err = m.List(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	byTarget = map[string]Info{}
	for _, info := range infos {
		byTarget[info.Target] = info
	}
	if byTarget["claude"].DiscoveryProvider != "mock-exec" || byTarget["claude"].Version != "2.5.0" ||
		byTarget["claude"].ProfileDir != filepath.Join(dir, "exec-claude-home") {
		t.Fatalf("expected swapped mock-exec enrichment for claude, got %+v", byTarget["claude"])
	}
}

func TestPiCatalogDescriptorAndRegistration(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi")
	t.Setenv("HARNESS_SPI_HOME", spiHome)

	res, err := RegisterPiCatalog("0.2.0", spi.RegisterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped || res.File == "" {
		t.Fatalf("expected pi catalog registration, got %+v", res)
	}

	c := spi.NewContainer()
	col := spi.InvokeCollection[spi.HarnessCatalogListParams, spi.HarnessCatalogListResult](
		context.Background(),
		c,
		spi.ContractHarnessCatalog,
		"list-definitions",
		spi.HarnessCatalogListParams{},
		spi.CollectionOptions{RequiredFeatures: []string{"list-definitions"}, ContractRange: "^1.0.0"},
	)
	if !col.OK || len(col.Items) != 1 || !col.Items[0].OK {
		t.Fatalf("unexpected harness-catalog@1 collection outcome: %+v", col)
	}
	defs := col.Items[0].Result.Definitions
	if len(defs) != 1 || defs[0].ID != "pi" || defs[0].Adapter == nil || *defs[0].Adapter != "pi" {
		t.Fatalf("unexpected pi definition: %+v", defs)
	}
}

func strPtr(s string) *string { return &s }
