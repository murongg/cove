//go:build !windows

package process

import (
	"os"

	"golang.org/x/sys/unix"
)

// TryLock holds an exclusive, non-blocking lock until f is closed.
func TryLock(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }

// Lock serializes short file transactions across processes until f is closed.
func Lock(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }
