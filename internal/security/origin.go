package security

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// NormalizeHTTPURL validates a browser navigation target and returns its
// canonical URL and origin. Only ordinary HTTP(S) URLs are acceptable: URL
// credentials, userinfo, opaque schemes such as javascript:, and local schemes
// such as file: are rejected before a browser or policy decision sees them.
func NormalizeHTTPURL(raw string) (canonicalURL, origin string, err error) {
	if strings.TrimSpace(raw) != raw || raw == "" || strings.ContainsAny(raw, " \t\r\n\x00") {
		return "", "", fmt.Errorf("URL must be a non-empty HTTP or HTTPS address without whitespace")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("invalid URL: %w", err)
	}
	if !u.IsAbs() || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", fmt.Errorf("URL must use http or https")
	}
	if u.User != nil {
		return "", "", fmt.Errorf("URL must not contain a username or password")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", "", fmt.Errorf("URL must include a host")
	}
	hostport := canonicalHostPort(u.Scheme, u.Hostname(), u.Port())
	if hostport == "" {
		return "", "", fmt.Errorf("URL has an invalid host or port")
	}
	canonical := *u
	canonical.Host = hostport
	origin = u.Scheme + "://" + hostport
	return canonical.String(), origin, nil
}

// NormalizeOrigin validates and canonicalizes one exact policy origin.
func NormalizeOrigin(raw string) (string, error) {
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return "", fmt.Errorf("origin must not contain whitespace")
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("origin must be an http or https origin")
	}
	if u.User != nil || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("origin must be scheme://host[:port] without credentials")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("origin must not include a path, query, or fragment")
	}
	hostport := canonicalHostPort(u.Scheme, u.Hostname(), u.Port())
	if hostport == "" {
		return "", fmt.Errorf("origin has an invalid host or port")
	}
	return u.Scheme + "://" + hostport, nil
}

func canonicalHostPort(scheme, hostname, port string) string {
	host := strings.ToLower(strings.TrimSuffix(hostname, "]"))
	host = strings.TrimPrefix(host, "[")
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00/\\@") {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		if strings.Contains(host, ":") && ip.To4() != nil {
			return ""
		}
		host = ip.String()
	}
	if port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ""
		}
	}
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

// IsLoopbackOrigin reports only literal loopback hosts. It deliberately does
// not resolve DNS: names such as localhost.attacker.test, localhost., and
// rebinding domains never qualify even if they would resolve to 127.0.0.1.
func IsLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	// IPv6 notation can spell IPv4-mapped addresses such as ::ffff:127.0.0.1.
	// The auto-allow rule is deliberately narrower than net.IP.IsLoopback: only
	// the literal unspecified-loopback IPv6 address and dotted IPv4 loopback qualify.
	if strings.Contains(host, ":") {
		return host == "::1"
	}
	return ip.IsLoopback()
}

// MatchOriginGlob matches a conservative host glob against a canonical origin.
// The scheme and optional port must match literally. `*` and `?` do not cross
// DNS labels; `**` is valid only as a complete label and matches zero or more
// complete labels. This is host matching, not path.Match over a URL.
func MatchOriginGlob(pattern, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	scheme, hostPattern, port, ok := splitOriginGlob(pattern)
	if !ok || scheme != u.Scheme || port != u.Port() {
		return false
	}
	return matchHostLabels(hostPattern, strings.ToLower(u.Hostname()))
}

func splitOriginGlob(pattern string) (scheme, host, port string, ok bool) {
	if strings.ContainsAny(pattern, " \t\r\n\x00") {
		return "", "", "", false
	}
	u, err := url.Parse(pattern)
	if err != nil || !u.IsAbs() || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", "", false
	}
	if u.User != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", false
	}
	host = strings.ToLower(u.Hostname())
	if host == "" || strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		return "", "", "", false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || strings.Contains(label, "**") && label != "**" {
			return "", "", "", false
		}
		if _, err := path.Match(label, ""); err != nil {
			return "", "", "", false
		}
	}
	port = u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	return u.Scheme, host, port, true
}

func matchHostLabels(pattern, host string) bool {
	parts := strings.Split(pattern, ".")
	labels := strings.Split(host, ".")
	var match func(pi, hi int) bool
	match = func(pi, hi int) bool {
		if pi == len(parts) {
			return hi == len(labels)
		}
		if parts[pi] == "**" {
			for next := hi; next <= len(labels); next++ {
				if match(pi+1, next) {
					return true
				}
			}
			return false
		}
		if hi == len(labels) {
			return false
		}
		ok, err := path.Match(parts[pi], labels[hi])
		return err == nil && ok && match(pi+1, hi+1)
	}
	return match(0, 0)
}
