//go:build darwin || linux

package config

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func lockDecisionSetup(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return errDecisionSetupBusy
	}
	return err
}
