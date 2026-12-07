package service

import (
	"context"
	"os"
	"time"
)

// WithFileLock serializes adapter journal updates across CLI invocations.
func WithFileLock(ctx context.Context, path string, fn func() error) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	for {
		ok, e := tryLock(f)
		if e != nil {
			return e
		}
		if ok {
			return fn()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}
