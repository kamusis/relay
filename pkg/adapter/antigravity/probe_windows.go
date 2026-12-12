//go:build windows

package antigravity

import "os"

func probePresenceLocked(string) bool {
	return false
}

func lockPresenceFile(*os.File) error {
	return nil
}

func unlockPresenceFile(*os.File) error {
	return nil
}
