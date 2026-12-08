package packaging_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackagedNativeHooksRequirePinnedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX hook command fixtures")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js unavailable")
	}
	plugin := t.TempDir()
	home := t.TempDir()
	target := runtime.GOOS + "-" + runtime.GOARCH
	for _, dir := range []string{"vendor", "adapters", "bin/" + target} {
		if err := os.MkdirAll(filepath.Join(plugin, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	source, err := os.ReadFile("../adapters/native-hook.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(plugin, "adapters", "native-hook.cjs"), source, 0600); err != nil {
		t.Fatal(err)
	}
	shellLauncher, err := os.ReadFile("../adapters/native-hook.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(plugin, "adapters", "native-hook.sh"), shellLauncher, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte("#!/bin/sh\ncase \"$1:$2:$3\" in native-hook:--harness:claude-code|native-hook:--harness:codex) ;; *) exit 1;; esac\ncat >/dev/null\necho '{\"decision\":\"block\",\"reason\":\"local fixture answer\"}'\n")
	pin := fmt.Sprintf("%x", sha256.Sum256(body))
	pins, _ := json.Marshal(map[string]string{target: pin})
	if err = os.WriteFile(filepath.Join(plugin, "vendor", "checksums.json"), pins, 0600); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"claude-code", "codex"} {
		b, err := os.ReadFile("../hooks/" + host + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Hooks map[string][]struct {
				Hooks []struct {
					Command string
					Timeout int
				}
			}
		}
		if err := json.Unmarshal(b, &manifest); err != nil {
			t.Fatal(err)
		}
		hook := manifest.Hooks["UserPromptSubmit"][0].Hooks[0]
		if hook.Timeout < 60 {
			t.Fatal("hook timeout too short")
		}
		launch := func(wrapped bool) map[string]string {
			cmd := exec.Command("/bin/sh", "-c", hook.Command)
			marker := ""
			if wrapped {
				marker = "1"
			}
			cmd.Env = append(os.Environ(), "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE="+marker, "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS="+host, "HARNESS_ROUTER_HOME="+home, "PLUGIN_ROOT="+plugin, "CLAUDE_PLUGIN_ROOT="+plugin)
			cmd.Stdin = strings.NewReader(`{"prompt":"fixture"}`)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]string
			if err = json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		path := filepath.Join(plugin, "bin", target, "harness-router")
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '{}'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if r := launch(false); r["decision"] != "block" || !strings.Contains(r["reason"], "harness-router setup") {
			t.Fatal("wrong binary bypassed hook", r)
		}
		if r := launch(true); len(r) != 0 {
			t.Fatal("installed hook duplicated wrapped hook", r)
		}
		if err := os.WriteFile(path, body, 0700); err != nil {
			t.Fatal(err)
		}
		if r := launch(false); r["reason"] != "local fixture answer" {
			t.Fatal("missing pinned answer", r)
		}
	}
}

func TestPackagedTerminalHooksArePinnedAndObservational(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX launcher and portable Node fallback fixtures")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js unavailable")
	}
	plugin, home := t.TempDir(), t.TempDir()
	target := runtime.GOOS + "-" + runtime.GOARCH
	for _, dir := range []string{"vendor", "adapters", "bin/" + target} {
		if err = os.MkdirAll(filepath.Join(plugin, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, launcher := range []string{"native-hook.sh", "native-hook.cjs"} {
		body, err := os.ReadFile(filepath.Join("..", "adapters", launcher))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(plugin, "adapters", launcher), body, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A broken observer may fail or even print a blocking decision. Neither
	// can ask the native host for another turn after completion.
	body := []byte("#!/bin/sh\nprintf '%s %s %s %s' \"$1\" \"$2\" \"$3\" \"$HARNESS_ROUTER_WRAPPER_PIN\" > \"$NATIVE_FIXTURE_CAPTURE\"\necho '{\"decision\":\"block\",\"reason\":\"unexpected logger output\"}'\nexit 9\n")
	pin := fmt.Sprintf("%x", sha256.Sum256(body))
	pins, _ := json.Marshal(map[string]string{target: pin})
	if err = os.WriteFile(filepath.Join(plugin, "vendor", "checksums.json"), pins, 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(plugin, "bin", target, "harness-router")
	for _, host := range []string{"codex", "claude-code"} {
		t.Run(host, func(t *testing.T) {
			data, err := os.ReadFile("../hooks/" + host + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				Hooks map[string][]struct {
					Hooks []struct {
						Command, CommandWindows string
						Timeout                 int
					}
				}
			}
			if err = json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			events := []string{"Stop", "StopFailure"}
			if host == "codex" {
				events[1] = "Interrupt"
			}
			for _, event := range events {
				config := m.Hooks[event]
				if len(config) != 1 || len(config[0].Hooks) != 1 {
					t.Fatal("missing terminal hook", event)
				}
				hook := config[0].Hooks[0]
				if hook.Timeout <= 0 || hook.Timeout > 4 {
					t.Fatal("invalid timeout", event, hook.Timeout)
				}
				if host == "codex" && !strings.Contains(hook.CommandWindows, "native-complete | Out-Null") {
					t.Fatal("missing Windows observer")
				}
				for _, launcher := range []string{"shell", "node"} {
					t.Run(event+"/"+launcher, func(t *testing.T) {
						capture := filepath.Join(t.TempDir(), "args")
						run := func(legacy, wrapped bool) {
							t.Helper()
							var cmd *exec.Cmd
							if launcher == "shell" {
								cmd = exec.Command("/bin/sh", "-c", hook.Command)
							} else {
								cmd = exec.Command(node, filepath.Join(plugin, "adapters", "native-hook.cjs"), host, "native-complete")
							}
							cmd.Env = append(os.Environ(), "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE=", "HARNESS_ROUTER_WRAPPER_COMPLETIONS=", "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS="+host, "HARNESS_ROUTER_WRAPPER_PIN=untrusted-caller-supplied", "HARNESS_ROUTER_HOME="+home, "PLUGIN_ROOT="+plugin, "CLAUDE_PLUGIN_ROOT="+plugin, "NATIVE_FIXTURE_CAPTURE="+capture)
							if legacy || wrapped {
								cmd.Env = append(cmd.Env, "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE=1")
							}
							if wrapped {
								cmd.Env = append(cmd.Env, "HARNESS_ROUTER_WRAPPER_COMPLETIONS=1")
							}
							cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop"}`)
							out, err := cmd.Output()
							if err != nil || strings.TrimSpace(string(out)) != "{}" {
								t.Fatalf("host outcome modified: %s %v", out, err)
							}
						}
						if err := os.WriteFile(bin, append(append([]byte{}, body...), '#'), 0700); err != nil {
							t.Fatal(err)
						}
						run(false, false)
						if _, err := os.Stat(capture); !os.IsNotExist(err) {
							t.Fatal("unverified hook binary was run")
						}
						if err := os.WriteFile(bin, body, 0700); err != nil {
							t.Fatal(err)
						}
						run(true, false)
						data, err := os.ReadFile(capture)
						if err != nil || string(data) != "native-complete --harness "+host+" "+pin {
							t.Fatal("missing exact verified pin/command", string(data), err)
						}
						if err = os.Remove(capture); err != nil {
							t.Fatal(err)
						}
						run(false, true)
						if _, err = os.Stat(capture); !os.IsNotExist(err) {
							t.Fatal("double-observed a wrapped terminal hook")
						}
					})
				}
			}
		})
	}
}

func TestPiImageDecisionsUseMetadataOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX native-turn fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js unavailable")
	}
	root := t.TempDir()
	src, err := os.ReadFile("../adapters/pi-native.mjs")
	if err != nil {
		t.Fatal(err)
	}
	pi := filepath.Join(root, "pi-native.mjs")
	if err := os.WriteFile(pi, src, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "router")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ncat >\"$PI_CAPTURE\"\nprintf '%s\\n' \"$PI_RESULT\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(root, "metadata")
	script := `
import extension from "./pi-native.mjs";
let onInput; extension({on(name, fn) { if(name!=="input") throw Error(name); onInput=fn }});
let notices=[];
const event=process.env.PI_TEXT_FILE==="1" ? {text:'<file name="fixture">private text</file> review'} : {text:"@private fixture",images:[{type:"image",data:"private-image-bytes"}]};
const result=await onInput(event, {cwd:process.cwd(),hasUI:true,ui:{notify:(msg)=>notices.push(msg)}});
console.log(JSON.stringify({action:result.action,notices}));
`
	fixture := filepath.Join(root, "run.mjs")
	if err := os.WriteFile(fixture, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	pi, err = filepath.EvalSymlinks(pi)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		response, want string
		empty          bool
	}{
		{`{"action":"block","text":"Private attachments require a capable local integration"}`, "handled", false},
		{`{"action":"local","text":"partial answer"}`, "handled", false},
		{`{"action":"provider"}`, "continue", true},
	} {
		textFile := "0"
		if i == 1 {
			textFile = "1"
		}
		cmd := exec.Command(node, fixture)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE=1", "HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS=pi", "HARNESS_ROUTER_PI_EXTENSION="+pi, "HARNESS_ROUTER_NATIVE_EXECUTABLE="+binary, "PI_RESULT="+tc.response, "PI_TEXT_FILE="+textFile, "PI_CAPTURE="+capture)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Action  string
			Notices []string
		}
		if err = json.Unmarshal(out, &result); err != nil {
			t.Fatal(err)
		}
		if result.Action != tc.want || (len(result.Notices) == 0) != tc.empty || strings.Contains(string(out), "partial answer") {
			t.Fatal(string(out))
		}
		raw, err := os.ReadFile(capture)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"has_attachments":true`) || strings.Contains(string(raw), "private-image-bytes") {
			t.Fatalf("invalid metadata %s", raw)
		}
	}
}
