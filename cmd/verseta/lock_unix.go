//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// lockFile takes an exclusive lock on path, waiting for another process to release it, and returns how to release
// it. It keeps two processes from spending the same refresh token: the second waits, then finds the first's result.
func lockFile(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
