package security

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
)

const maxURLLength = 2048

var (
	aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,32}$`)
	reservedPath = map[string]struct{}{
		"api":         {},
		"health":      {},
		"healthz":     {},
		"readyz":      {},
		"metrics":     {},
		"static":      {},
		"assets":      {},
		"favicon.ico": {},
		"robots.txt":  {},
	}
)

var (
	ErrInvalidURL     = errors.New("destination must be a valid http or https URL")
	ErrURLTooLong     = errors.New("destination URL exceeds 2048 characters")
	ErrBlockedHost    = errors.New("destination host points to a private or loopback network")
	ErrInvalidAlias   = errors.New("custom alias must be 3 to 32 characters (letters, digits, hyphen, underscore)")
	ErrReservedAlias  = errors.New("custom alias conflicts with a reserved service route")
)

func ValidateDestinationURL(raw string, blockPrivate bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxURLLength {
		if len(trimmed) > maxURLLength {
			return "", ErrURLTooLong
		}
		return "", ErrInvalidURL
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", ErrInvalidURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidURL
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", ErrInvalidURL
	}
	// Reject embedded credentials to avoid phishing-style redirect URLs.
	if parsed.User != nil {
		return "", ErrInvalidURL
	}

	host := strings.ToLower(parsed.Hostname())
	if blockPrivate && isPrivateHost(host) {
		return "", ErrBlockedHost
	}

	return parsed.String(), nil
}

func ValidateAlias(alias string) (string, error) {
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		return "", nil
	}
	if !aliasPattern.MatchString(trimmed) {
		return "", ErrInvalidAlias
	}
	if _, reserved := reservedPath[strings.ToLower(trimmed)]; reserved {
		return "", ErrReservedAlias
	}
	return trimmed, nil
}

func isPrivateHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}
