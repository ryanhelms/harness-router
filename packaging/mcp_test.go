package packaging_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type mcpLauncher struct {
	Command string
	Args    []string
	CWD     string
}

func readMCPLauncher(t *testing.T, root string) mcpLauncher {
	t.Helper()
	var m struct{ MCPServers map[string]mcpLauncher }
	read := func(path string, value any) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{".claude-plugin/plugin.json", ".codex-plugin/plugin.json"} {
		var host struct{ MCPServers string }
		read(path, &host)
		if host.MCPServers != "./.mcp.json" {
			t.Fatalf("%s omits local MCP configuration", path)
		}
	}
	read(".mcp.json", &m)
	server := m.MCPServers["harness-router"]
	if server.Command != "node" || len(server.Args) != 3 || server.Args[0] != "-e" || server.CWD != "" {
		t.Fatal("launcher must preserve the host's working directory")
	}
	var pins, args map[string]string
	read("vendor/checksums.json", &pins)
	if err := json.Unmarshal([]byte(server.Args[2]), &args); err != nil || !maps.Equal(pins, args) || len(pins) != 6 {
		t.Fatal("MCP registration differs from the package's six release pins", err)
	}
	return server
}

func TestPackagedMCPChecksPinnedBinaryAndPreservesWorkspace(t *testing.T) {
	root := packageRoot(t)
	server := readMCPLauncher(t, root)
	launcher, err := os.ReadFile(filepath.Join(root, "scripts", "mcp-launch.cjs"))
	if err != nil || server.Args[1] != string(launcher) {
		t.Fatal("regenerate .mcp.json after changing the launcher", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node unavailable")
	}
	workspace, home := t.TempDir(), t.TempDir()
	body := []byte("#!/bin/sh\n[ \"$1\" = mcp ] && [ \"$#\" -eq 1 ] || exit 2\ncat\npwd -P\n")
	target := runtime.GOOS + "-" + runtime.GOARCH
	pin := fmt.Sprintf("%x", sha256.Sum256(body))
	pins, _ := json.Marshal(map[string]string{target: pin})
	server.Args[2] = string(pins)
	path := filepath.Join(home, "bin", target, pin, "harness-router")
	run := func() (string, string, error) {
		cmd := exec.Command(server.Command, server.Args...)
		cmd.Dir = workspace
		cmd.Env = append(os.Environ(), "HARNESS_ROUTER_HOME="+home)
		cmd.Stdin = strings.NewReader("protocol-frame\n")
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		return out.String(), diag.String(), err
	}
	for _, tampered := range []bool{false, true} {
		if tampered {
			put(t, path, []byte("#!/bin/sh\necho UNVERIFIED\n"))
		}
		if out, diag, err := run(); err == nil || out != "" || !strings.Contains(diag, "ensure-binary") {
			t.Fatalf("unavailable binary: stdout=%q stderr=%q err=%v", out, diag, err)
		}
	}
	put(t, path, body)
	cwd, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if out, diag, err := run(); err != nil || out != "protocol-frame\n"+cwd+"\n" || diag != "" {
		t.Fatalf("stdio/CWD: stdout=%q stderr=%q err=%v", out, diag, err)
	}
}
