//go:build darwin || (linux && (amd64 || arm64))

package sandbox

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// refuseInheritedSockets fails if any descriptor above 2 that survives exec
// is a socket. Descriptors with close-on-exec belong to the Go runtime and
// close at exec. A failed scan fails closed.
func refuseInheritedSockets() error {
	dir := "/dev/fd"
	if runtime.GOOS == "linux" {
		dir = "/proc/self/fd"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list descriptors: %w", err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("list descriptors: %s is empty", dir)
	}
	for _, e := range entries {
		fd, err := strconv.Atoi(e.Name())
		if err != nil {
			return fmt.Errorf("list descriptors: unexpected entry %q", e.Name())
		}
		if fd <= 2 {
			continue
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err == unix.EBADF {
			continue // the directory descriptor used for the listing
		}
		if err != nil {
			return fmt.Errorf("descriptor %d: %w", fd, err)
		}
		if flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return fmt.Errorf("descriptor %d: %w", fd, err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFSOCK {
			return fmt.Errorf("inherited descriptor %d is a socket", fd)
		}
	}
	return nil
}

// setLimits sets every limit with Cur == Max, so the target cannot raise
// them. It uses package syscall, whose Exec otherwise restores the original
// soft RLIMIT_NOFILE. A hard limit already below the wanted value is kept.
func setLimits(l Limits) error {
	set := func(name string, res int, v uint64) error {
		var cur syscall.Rlimit
		if err := syscall.Getrlimit(res, &cur); err != nil {
			return fmt.Errorf("limit %s: %w", name, err)
		}
		if cur.Max < v {
			v = cur.Max
		}
		if err := syscall.Setrlimit(res, &syscall.Rlimit{Cur: v, Max: v}); err != nil {
			return fmt.Errorf("limit %s: %w", name, err)
		}
		return nil
	}
	if err := set("core", syscall.RLIMIT_CORE, 0); err != nil {
		return err
	}
	if err := set("cpu", syscall.RLIMIT_CPU, l.CPUSeconds); err != nil {
		return err
	}
	if err := set("fsize", syscall.RLIMIT_FSIZE, l.FileSize); err != nil {
		return err
	}
	if err := set("nofile", syscall.RLIMIT_NOFILE, l.OpenFiles); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		// macOS does not enforce RLIMIT_AS.
		if err := set("as", syscall.RLIMIT_AS, l.AddressSpace); err != nil {
			return err
		}
	}
	return nil
}
