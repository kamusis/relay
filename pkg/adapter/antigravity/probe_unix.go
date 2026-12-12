//go:build !windows

package antigravity

import (
	"os"
	"syscall"
)

// probePresenceLocked checks whether an Antigravity CLI presence lock file
// (presence/<conversation-id>.lock) is actively held via flock by a running agy process.
func probePresenceLocked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// lockPresenceFile acquires an exclusive non-blocking flock (used in tests).
func lockPresenceFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// unlockPresenceFile releases an flock (used in tests).
func unlockPresenceFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
