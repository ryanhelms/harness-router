package sessions

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ACP agents can have user-configured tool approvals. The native sandbox protects
// subprocesses; this outer policy also constrains writes made directly by the agent.
func confinedCommand(spec Spec, args []string) (*exec.Cmd, error) {
	if spec.Target.Kind != "antigravity" {
		return exec.Command(spec.Target.Executable, args...), nil
	}
	if spec.Target.ProfileDir != "" {
		return nil, fmt.Errorf("%w: Antigravity uses a shared native keyring profile", ErrUnavailable)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if spec.Directory == home || spec.Directory == string(filepath.Separator) {
		return nil, errors.New("managed sessions require a project directory")
	}
	exe, err := filepath.EvalSymlinks(spec.Target.Executable)
	if err != nil {
		return nil, fmt.Errorf("%w: executable unavailable", ErrUnavailable)
	}
	native := []string{filepath.Join(home, ".gemini", "antigravity-cli"), filepath.Join(home, ".gemini", "antigravity"), filepath.Join(home, ".config", "antigravity"), filepath.Join(home, ".local", "share", "antigravity"), filepath.Join(home, "Library", "Application Support", "Google", "Antigravity"), filepath.Join(home, "Library", "Caches", "Google", "Antigravity")}
	switch runtime.GOOS {
	case "darwin":
		tool := "/usr/bin/sandbox-exec"
		if _, err := os.Stat(tool); err != nil {
			return nil, fmt.Errorf("%w: required macOS workspace sandbox unavailable", ErrUnavailable)
		}
		var policy strings.Builder
		rule := func(action, op, kind, path string) {
			fmt.Fprintf(&policy, "(%s %s (%s %s))\n", action, op, kind, strconv.Quote(path))
		}
		policy.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n(deny file-read-data)\n")
		// dyld opens the root vnode at startup. Keep the exception exact.
		rule("allow", "file-read-data", "literal", "/")
		for _, path := range []string{"/System/Library", "/System/Volumes/Preboot/Cryptexes", "/usr/lib", "/usr/share", "/usr/bin", "/usr/sbin", "/bin", "/sbin", "/private/etc", "/Library/Apple", "/dev/fd", "/dev/null", "/dev/zero", "/dev/random", "/dev/urandom"} {
			rule("allow", "file-read-data", "subpath", path)
		}
		rule("allow", "file-read-data", "subpath", spec.Directory)
		rule("allow", "file-read-data", "literal", exe)
		// The Apple Security framework opens this encrypted file during the
		// vendor's native Keychain authentication. Never grant writes or a
		// directory-wide Keychain exception.
		rule("allow", "file-read-data", "literal", filepath.Join(home, "Library", "Keychains", "login.keychain-db"))
		rule("allow", "file-read-data", "literal", filepath.Join(home, ".gemini", "config", "config.json"))
		// Known installation directories may contain the executable's own assets.
		for _, dir := range []string{filepath.Join(home, ".local", "share", "antigravity"), filepath.Join(home, ".local", "lib", "antigravity")} {
			rule("allow", "file-read-data", "subpath", dir)
		}
		for _, path := range append(native, spec.TempDir, "/dev/null") {
			if path == "" {
				continue
			}
			p, err := filepath.EvalSymlinks(path)
			if err != nil {
				p = path
			}
			rule("allow", "file-read*", "subpath", p)
			rule("allow", "file-read-data", "subpath", p)
			rule("allow", "file-write*", "subpath", p)
		}
		if spec.Workspace != "" {
			rule("deny", "file-write*", "subpath", spec.Workspace)
		}
		if spec.Mode == "isolated" {
			rule("allow", "file-write*", "subpath", spec.Directory)
		} else {
			rule("deny", "file-write*", "subpath", spec.Directory)
		}
		return exec.Command(tool, append([]string{"-p", policy.String(), exe}, args...)...), nil
	case "linux":
		tool, err := exec.LookPath("bwrap")
		if err != nil {
			return nil, fmt.Errorf("%w: Bubblewrap is required for Antigravity workspace isolation", ErrUnavailable)
		}
		// Start with an empty root. A read-only bind of / would still expose
		// sibling projects mounted under /workspace, /mnt or another user's home.
		opts := []string{"--die-with-parent", "--unshare-pid", "--tmpfs", "/", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp"}
		for _, path := range []string{"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib64", "/usr/libexec", "/usr/share", "/bin", "/sbin", "/lib", "/lib64", "/etc/ssl/certs", "/etc/pki", "/etc/hosts", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/localtime", "/etc/passwd", "/etc/group", "/etc/os-release", "/etc/ld.so.cache", "/etc/machine-id"} {
			if _, err := os.Stat(path); err == nil {
				opts = append(opts, "--ro-bind", path, path)
			}
		}
		// Secret Service is reached through its session bus socket. Leave other
		// applications' runtime directories outside the native child's view.
		if xdg := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(xdg) {
			socket := filepath.Join(xdg, "bus")
			if st, err := os.Stat(socket); err == nil && st.Mode()&os.ModeSocket != 0 {
				opts = append(opts, "--ro-bind", socket, socket)
			}
		}
		configFile := filepath.Join(home, ".gemini", "config", "config.json")
		if st, err := os.Stat(configFile); err == nil && st.Mode().IsRegular() {
			opts = append(opts, "--ro-bind", configFile, configFile)
		}
		for _, path := range append(native, spec.TempDir) {
			st, e := os.Stat(path)
			if e != nil || !st.IsDir() {
				continue
			}
			opts = append(opts, "--bind", path, path)
		}
		opts = append(opts, "--ro-bind", exe, exe)
		mode := "--ro-bind"
		if spec.Mode == "isolated" {
			mode = "--bind"
		}
		opts = append(opts, mode, spec.Directory, spec.Directory, "--chdir", spec.Directory, "--", exe)
		return exec.Command(tool, append(opts, args...)...), nil
	default:
		return nil, fmt.Errorf("%w: this platform lacks an enforced Antigravity workspace sandbox", ErrUnavailable)
	}
}
