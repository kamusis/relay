package antigravity

import (
	"fmt"
	"os"
)

// explicitLSEnv inspects ANTIGRAVITY_LS_ADDRESS and ANTIGRAVITY_CSRF_TOKEN.
// Both variables must be provided together; a partial pair fails closed with an error.
func explicitLSEnv() (addr, token string, ok bool, err error) {
	addr = os.Getenv("ANTIGRAVITY_LS_ADDRESS")
	token = os.Getenv("ANTIGRAVITY_CSRF_TOKEN")

	if addr != "" && token != "" {
		return addr, token, true, nil
	}
	if addr != "" && token == "" {
		return "", "", false, fmt.Errorf("ANTIGRAVITY_LS_ADDRESS is set but ANTIGRAVITY_CSRF_TOKEN is missing")
	}
	if addr == "" && token != "" {
		return "", "", false, fmt.Errorf("ANTIGRAVITY_CSRF_TOKEN is set but ANTIGRAVITY_LS_ADDRESS is missing")
	}
	return "", "", false, nil
}

// resolveLSConnection resolves the Antigravity Language Server address and CSRF token.
// Explicit environment variables (ANTIGRAVITY_LS_ADDRESS and ANTIGRAVITY_CSRF_TOKEN) must be provided in pairs.
// When neither is set, it discovers them from the running language_server process.
func (a *Adapter) resolveLSConnection() (string, string, error) {
	addr, token, ok, err := explicitLSEnv()
	if err != nil {
		return "", "", err
	}
	if ok {
		return addr, token, nil
	}

	// Auto-discovery
	return a.discoverLS()
}

func (a *Adapter) discoverLS() (string, string, error) {
	if a.discoverLSFn != nil {
		return a.discoverLSFn()
	}
	return discoverLS()
}
