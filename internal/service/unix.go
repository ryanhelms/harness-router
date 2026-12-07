//go:build darwin || linux

package service

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
)

func tryLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
func detachProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func activated() (net.Listener, error) {
	fd := -1
	if runtime.GOOS == "linux" && os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) && os.Getenv("LISTEN_FDS") != "" {
		if os.Getenv("LISTEN_FDS") != "1" {
			return nil, fmt.Errorf("expected one systemd listener")
		}
		fd = 3
	} else if runtime.GOOS == "darwin" && os.Getenv("HARNESS_ROUTER_LAUNCHD_SOCKET") == "1" {
		fd = 0
	}
	if fd < 0 {
		return nil, nil
	}
	// FileListener duplicates the inherited fd. Take a private dup to keep
	// stdin and the Go runtime's descriptor ownership separate on Darwin.
	owned, err := unix.Dup(fd)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(owned)
	f := os.NewFile(uintptr(owned), "activated")
	defer f.Close()
	return net.FileListener(f)
}
