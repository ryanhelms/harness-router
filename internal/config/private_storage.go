package config

import (
	"errors"
	"os"
)

// EnsurePrivateDirectory applies the same per-user permission or ACL checks
// used for native decision credentials to additional private runtime stores.
func EnsurePrivateDirectory(path string) error {
	if err := createDecisionDirectory(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !privateDecisionPath(path, info) {
		return errors.New("private runtime directory failed its ownership or access checks")
	}
	return nil
}

func PrivateRegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && privateDecisionPath(path, info)
}
