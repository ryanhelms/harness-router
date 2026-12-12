package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const sandboxExec = "/usr/bin/sandbox-exec"

// systemRead is the fixed system read list. It matches the system list in
// internal/sessions/confinement.go and adds nothing from the home directory.
var systemRead = []string{
	"/System/Library", "/System/Volumes/Preboot/Cryptexes", "/usr/lib", "/usr/share",
	"/usr/bin", "/usr/sbin", "/bin", "/sbin", "/private/etc", "/Library/Apple",
	"/dev/fd", "/dev/null", "/dev/zero", "/dev/random", "/dev/urandom",
}

// systemLinks are the root symbolic links into /private. Resolving them needs
// their metadata only.
var systemLinks = []string{"/etc", "/tmp", "/var"}

// sysctlRead is the fixed list of sysctl names a process may read: hardware
// and OS identification only. The Go runtime needs the page size; uname(3),
// which Node and Python call, needs kern.ostype, kern.hostname,
// kern.osrelease, kern.version and hw.machine. Process listings and other
// processes' arguments are never readable: process-info is limited to the
// process itself below.
var sysctlRead = []string{
	"hw.pagesize_compat", "hw.pagesize", "hw.ncpu", "hw.activecpu", "hw.logicalcpu",
	"hw.logicalcpu_max", "hw.physicalcpu", "hw.memsize", "hw.cachelinesize",
	"hw.l1dcachesize", "hw.l2cachesize", "hw.optional.arm64", "hw.cputype",
	"hw.machine", "hw.model", "kern.osrelease", "kern.osversion", "kern.ostype",
	"kern.osproductversion", "kern.version", "kern.hostname", "kern.argmax",
	"kern.ngroups", "kern.boottime", "machdep.cpu.brand_string", "sysctl.proc_translated",
}

// machLookup is the fixed mach-lookup allow list. A minimal Go, Node and
// Python process start under the profile with no mach service at all, so the
// list is empty. It must never name com.apple.nsurlsessiond or
// com.apple.coreservices.launchservicesd.
var machLookup = []string{}

func checkPlatform(c *config) error {
	if st, err := os.Stat(sandboxExec); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is missing", ErrUnavailable, sandboxExec)
	}
	_, err := composeProfile(c)
	return err
}

// quote returns an SBPL string. checkPath already refused every character
// that would need an escape, so the path is used verbatim.
func quote(p string) (string, error) {
	if err := checkPath(p); err != nil {
		return "", err
	}
	return `"` + p + `"`, nil
}

// composeProfile builds the whole deny-by-default profile. Each part is one
// line, so no path can comment out a later rule.
func composeProfile(c *config) (string, error) {
	var parts []string
	var err error
	add := func(format string, paths ...string) {
		if err != nil {
			return
		}
		args := make([]any, len(paths))
		for i, p := range paths {
			var q string
			if q, err = quote(p); err != nil {
				return
			}
			args[i] = q
		}
		parts = append(parts, fmt.Sprintf(format, args...))
	}
	str := func(s string) string { return `"` + s + `"` }

	parts = append(parts, "(version 1)", "(deny default)", "(allow process-fork)")
	execs := dedupe(append([]string{c.Target, c.Router}, c.Exec...))
	for _, p := range execs {
		add("(allow process-exec (literal %s))", p)
		add("(allow file-read* (literal %s))", p)
	}
	// dyld opens the root vnode at startup. Keep the exception exact.
	add("(allow file-read* (literal %s))", "/")
	for _, p := range systemRead {
		add("(allow file-read* (subpath %s))", p)
	}
	for _, p := range c.Read {
		add("(allow file-read* (subpath %s))", p)
	}
	for _, p := range c.Write {
		add("(allow file-read* file-write* (subpath %s))", p)
	}
	// realpath and getcwd stat every ancestor of a path they resolve.
	meta := append([]string{}, systemLinks...)
	for _, p := range append(append(append(execs, c.Read...), c.Write...), c.Dir) {
		if p == "" {
			continue
		}
		if p == c.Dir {
			meta = append(meta, p)
		}
		for d := filepath.Dir(p); d != "/"; d = filepath.Dir(d) {
			meta = append(meta, d)
		}
	}
	for _, p := range dedupe(meta) {
		add("(allow file-read-metadata (literal %s))", p)
	}
	for _, n := range sysctlRead {
		parts = append(parts, "(allow sysctl-read (sysctl-name "+str(n)+"))")
	}
	// (deny default) does not cover reading another process's arguments and
	// environment (kern.procargs2); deny process-info explicitly.
	parts = append(parts, "(deny process-info*)", "(allow process-info* (target self))", "(allow signal (target self))")
	for _, n := range machLookup {
		parts = append(parts, "(allow mach-lookup (global-name "+str(n)+"))")
	}
	parts = append(parts, "(deny lsopen)", "(deny appleevent-send)", "(deny signal (target others))")
	if !c.DenyNetwork {
		parts = append(parts, "(allow network-outbound (remote ip))")
	}
	if err != nil {
		return "", err
	}
	return strings.Join(parts, "\n") + "\n", nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// execConfined sets the limits last and replaces the shim with sandbox-exec,
// which applies the profile and then runs the target. No profile has to
// allow the shim itself.
func execConfined(c *config, argv []string) error {
	profile, err := composeProfile(c)
	if err != nil {
		return err
	}
	args := append([]string{sandboxExec, "-p", profile, c.Target}, argv[1:]...)
	if err := setLimits(c.Limits); err != nil {
		return err
	}
	err = syscall.Exec(sandboxExec, args, os.Environ())
	return fmt.Errorf("exec %s: %w", sandboxExec, err)
}
