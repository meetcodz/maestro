package transport

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const defaultTokenFilename = ".copilot-token"

// EnsureAuthToken returns the configured auth token or creates one on disk.
// The token value itself is never logged.
func EnsureAuthToken(envValue, tokenPath string) (token string, generated bool, err error) {
	if trimmed := strings.TrimSpace(envValue); trimmed != "" {
		return trimmed, false, nil
	}

	if tokenPath == "" {
		tokenPath = defaultTokenFilename
	}

	if data, readErr := os.ReadFile(tokenPath); readErr == nil {
		if existing := strings.TrimSpace(string(data)); existing != "" {
			return existing, false, nil
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return "", false, fmt.Errorf("read token file: %w", readErr)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", false, fmt.Errorf("generate token: %w", err)
	}
	token = hex.EncodeToString(buf)

	if dir := filepath.Dir(tokenPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", false, fmt.Errorf("create token directory: %w", err)
		}
	}
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		return "", false, fmt.Errorf("write token file: %w", err)
	}
	return token, true, nil
}

// ConstantTimeTokenMatch compares two tokens without leaking timing information.
func ConstantTimeTokenMatch(expected, actual string) bool {
	if expected == "" || actual == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

// CheckWebSocketOrigin enforces extension-only WebSocket origins by default.
func CheckWebSocketOrigin(r *http.Request, expectedExtensionID string) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if parsed.Scheme != "chrome-extension" || parsed.Host == "" {
		return false
	}
	if expectedExtensionID != "" {
		return parsed.Host == expectedExtensionID
	}
	return true
}

// ValidateLoopbackAddr ensures the backend only binds to a loopback interface.
func ValidateLoopbackAddr(addr string) error {
	host, _, ok := strings.Cut(addr, ":")
	if !ok || host == "" {
		return fmt.Errorf("address %q must include host and port (e.g. 127.0.0.1:8787)", addr)
	}
	switch host {
	case "127.0.0.1", "localhost", "[::1]", "::1":
		return nil
	default:
		return fmt.Errorf("refusing to bind non-loopback host %q; use 127.0.0.1", host)
	}
}
