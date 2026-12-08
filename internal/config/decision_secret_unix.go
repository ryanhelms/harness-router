//go:build !windows

package config

import "os"

func createDecisionDirectory(dir string) error { return os.MkdirAll(dir, 0700) }

func privateDecisionPath(_ string, info os.FileInfo) bool {
	return info.Mode().Perm()&0077 == 0
}
