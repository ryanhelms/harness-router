//go:build !darwin && !(linux && (amd64 || arm64))

package sandbox

import (
	"errors"
	"fmt"
	"runtime"
)

// checkPlatform fails closed: this system has no confinement.
func checkPlatform(*config) error {
	return fmt.Errorf("%w on %s/%s", ErrUnavailable, runtime.GOOS, runtime.GOARCH)
}

func refuseInheritedSockets() error { return checkPlatform(nil) }

func execConfined(*config, []string) error {
	return errors.Join(errors.New("refusing to run unconfined"), checkPlatform(nil))
}
