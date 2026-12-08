//go:build !darwin && !linux

package media

import "os"

func openWorkspace(string) (*os.File, error)                    { return nil, ErrUnavailable }
func sameWorkspace(string, *os.File) bool                       { return false }
func lockManager(string) (*os.File, error)                      { return nil, ErrUnavailable }
func publish(*os.File, string, []byte) error                    { return ErrUnavailable }
func verifiedArtifact(string, string, string) (*os.File, error) { return nil, ErrNotFound }
