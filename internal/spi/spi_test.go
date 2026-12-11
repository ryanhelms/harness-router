package spi

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOptionCSemverMatching(t *testing.T) {
	if !MatchesChannel("harness-discovery@1", "1.4.2") || MatchesChannel("harness-discovery@1", "2.0.0") {
		t.Fatal("major channel match mismatch")
	}
	if !MatchesChannel("dlp-sanitizer@0.1", "0.1.3") || MatchesChannel("dlp-sanitizer@0.1", "0.2.0") {
		t.Fatal("0.x channel match mismatch")
	}
	if !SatisfiesSemver("1.2.3", "^1.0.0", false) || SatisfiesSemver("2.0.0", "^1.0.0", false) {
		t.Fatal("caret major mismatch")
	}
	if !SatisfiesSemver("0.1.5", "^0.1.0", false) || SatisfiesSemver("0.2.0", "^0.1.0", false) {
		t.Fatal("caret 0.x mismatch")
	}
	if !SatisfiesSemver("1.5.0", ">=1.2.0 <2.0.0 || ^3.0.0", false) {
		t.Fatal("union range mismatch")
	}
}

func TestSixTierBindingPrecedenceAndPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission and shell exec test")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spiHome := filepath.Join(dir, "spi")
	wsRoot := filepath.Join(dir, "ws")
	if err := os.MkdirAll(wsRoot, 0700); err != nil {
		t.Fatal(err)
	}

	writeMock := func(name, id string) string {
		p := filepath.Join(dir, name+".sh")
		body := "#!/bin/sh\nread -r _\nprintf '{\"spi\":\"0.2\",\"id\":\"1\",\"ok\":true,\"provider\":\"" + id + "\",\"result\":{\"delivered\":true,\"messageId\":\"" + id + "-msg\"}}\\n'\n"
		if err := os.WriteFile(p, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pHigh := writeMock("high", "prov-high")
	pLow := writeMock("low", "prov-low")
	pWorld := writeMock("world", "prov-world")

	provDir := filepath.Join(spiHome, "contracts", "agent-messaging@1", "providers")
	if err := WriteJSONAtomic(filepath.Join(provDir, "prov-high.json"), ProviderDescriptor{
		SPIVersion: Version, Contract: ContractAgentMessaging, ContractVersion: "1.1.0",
		ID: "prov-high", Priority: 200, Features: []string{"status", "send"},
		Transport: TransportExec, Exec: &ExecTransportConfig{Command: pHigh},
	}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSONAtomic(filepath.Join(provDir, "prov-low.json"), ProviderDescriptor{
		SPIVersion: Version, Contract: ContractAgentMessaging, ContractVersion: "1.0.0",
		ID: "prov-low", Priority: 50, Features: []string{"status", "send"},
		Transport: TransportExec, Exec: &ExecTransportConfig{Command: pLow},
	}); err != nil {
		t.Fatal(err)
	}
	// Group/world-writable descriptor (0666) must be rejected for exec transport.
	if err := WriteJSONAtomic(filepath.Join(provDir, "prov-world.json"), ProviderDescriptor{
		SPIVersion: Version, Contract: ContractAgentMessaging, ContractVersion: "1.1.0",
		ID: "prov-world", Priority: 999, Features: []string{"status", "send"},
		Transport: TransportExec, Exec: &ExecTransportConfig{Command: pWorld},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(provDir, "prov-world.json"), 0666); err != nil {
		t.Fatal(err)
	}

	envMap := map[string]string{"HARNESS_SPI_HOME": spiHome}
	lookup := func(k string) (string, bool) {
		v, ok := envMap[k]
		return v, ok
	}

	c := NewContainer(WithEnvLookup(lookup), WithWorkspaceRoot(wsRoot))
	out := InvokeSingleton(context.Background(), c, ContractAgentMessaging, "send", AgentMessagingSendParams{To: "room", Body: "hi"}, SingletonOptions[AgentMessagingSendParams, AgentMessagingSendResult]{RequiredFeatures: []string{"send"}})
	if !out.OK || out.ProviderID != "prov-high" || out.Tier != TierAuto {
		t.Fatalf("expected auto-priority prov-high (skipping insecure 0644 prov-world), got %+v", out)
	}

	// Tier 4: User binding overrides auto-priority.
	if err := WriteJSONAtomic(filepath.Join(spiHome, "bindings.json"), UserBindingsFile{
		SPIVersion: Version,
		Contracts: map[string]UserContractBinding{
			ContractAgentMessaging: {Provider: "prov-low"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	out = InvokeSingleton(context.Background(), c, ContractAgentMessaging, "send", AgentMessagingSendParams{To: "room", Body: "hi"}, SingletonOptions[AgentMessagingSendParams, AgentMessagingSendResult]{RequiredFeatures: []string{"send"}})
	if !out.OK || out.ProviderID != "prov-low" || out.Tier != TierUserBinding {
		t.Fatalf("expected user-binding prov-low, got %+v", out)
	}

	// Tier 3: Workspace binding overrides user binding.
	if err := WriteJSONAtomic(filepath.Join(wsRoot, ".harness-spi.json"), WorkspaceBindingsFile{
		SPIVersion: Version,
		Bindings: map[string]WorkspaceContractBinding{
			ContractAgentMessaging: {Preferred: []string{"prov-high"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	out = InvokeSingleton(context.Background(), c, ContractAgentMessaging, "send", AgentMessagingSendParams{To: "room", Body: "hi"}, SingletonOptions[AgentMessagingSendParams, AgentMessagingSendResult]{RequiredFeatures: []string{"send"}})
	if !out.OK || out.ProviderID != "prov-high" || out.Tier != TierWorkspace {
		t.Fatalf("expected workspace prov-high, got %+v", out)
	}

	// Tier 2: Env var overrides workspace binding (including builtin directive).
	envVar, err := ContractToEnvVar(ContractAgentMessaging)
	if err != nil {
		t.Fatal(err)
	}
	envMap[envVar] = "builtin"
	out = InvokeSingleton(context.Background(), c, ContractAgentMessaging, "send", AgentMessagingSendParams{To: "room", Body: "hi"}, SingletonOptions[AgentMessagingSendParams, AgentMessagingSendResult]{RequiredFeatures: []string{"send"}})
	if out.OK || !out.FallbackUsed || out.Tier != TierEnv {
		t.Fatalf("expected env builtin fallback, got %+v", out)
	}
}

func TestUnixIPCTransport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket test")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(dir, "bus.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		var req WireRequestEnvelope[AgentMessagingSendParams]
		_ = json.Unmarshal([]byte(line), &req)
		msgID := "ipc-msg-99"
		resBytes, _ := json.Marshal(AgentMessagingSendResult{Delivered: req.Params.Body == "ping", MessageID: &msgID})
		rawRes := json.RawMessage(resBytes)
		resp, _ := json.Marshal(WireResponseEnvelope[json.RawMessage]{
			SPI: Version, ID: req.ID, OK: true, Provider: "unix-bus", Result: &rawRes,
		})
		_, _ = conn.Write(append(resp, '\n'))
	}()

	spiHome := filepath.Join(dir, "spi")
	if err := WriteJSONAtomic(filepath.Join(spiHome, "contracts", "agent-messaging@1", "providers", "unix-bus.json"), ProviderDescriptor{
		SPIVersion: Version, Contract: ContractAgentMessaging, ContractVersion: "1.1.0",
		ID: "unix-bus", Priority: 100, Features: []string{"status", "send"},
		Transport: TransportIPC, IPC: &IPCTransportConfig{Protocol: "unix", SocketPath: sockPath, TimeoutMs: 2000},
	}); err != nil {
		t.Fatal(err)
	}

	c := NewContainer(WithEnvLookup(func(k string) (string, bool) {
		if k == "HARNESS_SPI_HOME" {
			return spiHome, true
		}
		return "", false
	}))
	out := InvokeSingleton(context.Background(), c, ContractAgentMessaging, "send", AgentMessagingSendParams{To: "room", Body: "ping"}, SingletonOptions[AgentMessagingSendParams, AgentMessagingSendResult]{RequiredFeatures: []string{"send"}, Timeout: 2 * time.Second})
	if !out.OK || !out.Result.Delivered || out.Result.MessageID == nil || *out.Result.MessageID != "ipc-msg-99" {
		t.Fatalf("unexpected IPC outcome: %+v", out)
	}
}

func TestRegistrationIsolationGuard(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeHome := filepath.Join(dir, "home")
	routerHome := filepath.Join(dir, "router-test")
	env := map[string]string{
		"HOME":                fakeHome,
		"HARNESS_ROUTER_HOME": routerHome,
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}

	desc := ProviderDescriptor{
		SPIVersion: Version, Contract: ContractAgentInvocation, ContractVersion: "0.1.0",
		ID: "harness-router", Features: []string{"list-targets"}, Transport: TransportExec,
		Exec: &ExecTransportConfig{Command: "/bin/true"},
	}
	res, err := RegisterProvider(desc, RegisterOptions{EnvLookup: lookup})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Skipped || !strings.Contains(res.Reason, "isolated-router-home-without-spi-home") {
		t.Fatalf("expected registration skip when HARNESS_ROUTER_HOME is isolated without HARNESS_SPI_HOME, got %+v", res)
	}
	if _, statErr := os.Stat(filepath.Join(fakeHome, ".config", "harness-spi")); !os.IsNotExist(statErr) {
		t.Fatal("registration guard wrote into HOME/.config/harness-spi")
	}

	// Setting HARNESS_SPI_HOME allows isolated test registration safely.
	env["HARNESS_SPI_HOME"] = filepath.Join(dir, "spi-isolated")
	res, err = RegisterProvider(desc, RegisterOptions{EnvLookup: lookup})
	if err != nil || res.Skipped || res.File == "" {
		t.Fatalf("expected registration inside isolated HARNESS_SPI_HOME, got %+v, err=%v", res, err)
	}
	if err := CheckDescriptorPermissions(res.File); err != nil {
		t.Fatalf("expected 0600 descriptor permissions, got %v", err)
	}
}
