//go:build !windows

package sessions

import (
	"fmt"
	"os"
	"syscall"
)

func fileIdentity(path string) (string, error) {
	f, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	st := f.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x:%x", st.Dev, st.Ino), nil
}
