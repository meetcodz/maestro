package tools

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	maxSearchQueryLength = 500
	maxTypeTextLength    = 2000
	maxMatchTextLength   = 200
)

var elementRefPattern = regexp.MustCompile(`^e[0-9]{1,5}$`)

// ValidateNavigateURL normalizes and validates a user- or model-supplied URL.
// Only http and https URLs are permitted; dangerous schemes are rejected.
func ValidateNavigateURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("url cannot be empty")
	}
	if strings.ContainsAny(trimmed, "\r\n\t") {
		return "", errors.New("url contains invalid whitespace")
	}

	lower := strings.ToLower(trimmed)
	for _, blocked := range []string{"javascript:", "data:", "vbscript:", "file:", "chrome:", "chrome-extension:", "about:"} {
		if strings.HasPrefix(lower, blocked) {
			return "", fmt.Errorf("disallowed url scheme %q", strings.TrimSuffix(blocked, ":"))
		}
	}

	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		if colonIdx := strings.IndexByte(candidate, ':'); colonIdx > 0 {
			beforeColon := candidate[:colonIdx]
			if !strings.ContainsAny(beforeColon, "./") && !isHostPortPrefix(candidate) {
				return "", fmt.Errorf("disallowed url scheme %q", strings.ToLower(beforeColon))
			}
		}
		if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") {
			candidate = "http://" + candidate
		} else {
			candidate = "https://" + candidate
		}
	}

	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported url scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("url must include a valid host")
	}
	if parsed.User != nil {
		return "", errors.New("embedded credentials in url are not allowed")
	}

	return parsed.String(), nil
}

func isHostPortPrefix(s string) bool {
	host, rest, ok := strings.Cut(s, ":")
	if !ok || host == "" {
		return false
	}
	portPart, _, _ := strings.Cut(rest, "/")
	if portPart == "" {
		return false
	}
	for i := 0; i < len(portPart); i++ {
		if portPart[i] < '0' || portPart[i] > '9' {
			return false
		}
	}
	return true
}

// ValidateSearchQuery validates and normalizes a web search query.
func ValidateSearchQuery(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("search query cannot be empty")
	}
	if len(trimmed) > maxSearchQueryLength {
		return "", fmt.Errorf("search query exceeds %d characters", maxSearchQueryLength)
	}
	return trimmed, nil
}

// ValidateElementRef checks that an element reference matches "e<number>" (accepting "[e<number>]").
func ValidateElementRef(raw string) (string, error) {
	trimmed := strings.Trim(strings.TrimSpace(raw), "[]")
	if !elementRefPattern.MatchString(trimmed) {
		return "", fmt.Errorf("invalid element_ref %q; call get_page_content first to get valid refs like e1", raw)
	}
	return trimmed, nil
}

// ValidateTypeText checks text length for typing into page fields.
func ValidateTypeText(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("text cannot be empty")
	}
	if len(raw) > maxTypeTextLength {
		return "", fmt.Errorf("text exceeds %d characters", maxTypeTextLength)
	}
	return raw, nil
}

// ValidateScrollDirection normalizes scroll directions.
func ValidateScrollDirection(raw string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	switch norm {
	case "up", "down", "top", "bottom":
		return norm, nil
	default:
		return "", fmt.Errorf("invalid scroll direction %q; use up, down, top, or bottom", raw)
	}
}

// ValidateMatchText checks visible text targets used by click_text / scroll_to_text.
func ValidateMatchText(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("text cannot be empty")
	}
	if len(trimmed) > maxMatchTextLength {
		return "", fmt.Errorf("text exceeds %d characters", maxMatchTextLength)
	}
	return trimmed, nil
}
