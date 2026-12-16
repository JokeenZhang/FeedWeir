package applog

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxRedactedStringBytes = 512
	maxRedactedStackBytes  = 2048
)

var (
	embeddedURLRe     = regexp.MustCompile(`(?i)\b(?:https?|socks5h?|socks4a?)://[^\s"'<>]+`)
	authSchemeRe      = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+`)
	cookieHeaderRe    = regexp.MustCompile(`(?i)\b((?:set-)?cookie)\s*:\s*([^\r\n,"']+)`)
	rawQueryKVRe      = regexp.MustCompile(`(?i)\b(raw_?query)\s*([=:])\s*([^\s,;"'}]+)`)
	jsonSecretRe      = regexp.MustCompile(`(?i)"([a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|cookie|authorization|sig|signature|username|raw_?query))"\s*:\s*"([^"]*)"`)
	kvQuotedSecretRe  = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|cookie|set-cookie|authorization|sig|signature|session|username|raw_?query))\s*([=:])\s*(?:"[^"]*"|'[^']*')`)
	kvSecretRe        = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|cookie|set-cookie|authorization|sig|signature|session|username|raw_?query))\s*([=:])\s*([^\s,;"'&}]+)`)
	sessionCookieRe   = regexp.MustCompile(`(?i)\bfeedweir_session=[^\s;,"']+`)
	trailingURLPunct  = ".,;:)\"'}]"
	hostPortCandidate = regexp.MustCompile(`^[A-Za-z0-9.\[\]-]+:\d+$`)
)

// RedactURL reduces an external or proxy URL to scheme://host, stripping userinfo, path, query, and fragment.
func RedactURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err == nil && u.Scheme != "" && u.Host != "" {
		return strings.ToLower(u.Scheme) + "://" + u.Host
	}

	if idx := strings.Index(trimmed, "://"); idx > 0 {
		scheme := strings.ToLower(trimmed[:idx])
		rest := trimmed[idx+3:]
		endAuth := len(rest)
		if slash := strings.IndexAny(rest, "/?#"); slash >= 0 {
			endAuth = slash
		}
		authority := rest[:endAuth]
		if at := strings.LastIndex(authority, "@"); at >= 0 {
			authority = authority[at+1:]
		}
		if authority != "" && !strings.ContainsAny(authority, " \t\r\n") {
			if parsed, pErr := url.Parse(scheme + "://" + authority); pErr == nil && parsed.Host != "" {
				return scheme + "://" + parsed.Host
			}
		}
		return "[redacted-url]"
	}

	if hostPortCandidate.MatchString(trimmed) {
		if parsed, pErr := url.Parse("http://" + trimmed); pErr == nil && parsed.Host != "" {
			return "http://" + parsed.Host
		}
	}
	return "[redacted-url]"
}

// RedactString strips credentials, query parameters, and tokens from arbitrary log/error strings.
func RedactString(s string) string {
	return redactText(s, maxRedactedStringBytes)
}

// RedactStack strips credentials and tokens from panic stack traces using a larger byte budget.
func RedactStack(s string) string {
	return redactText(s, maxRedactedStackBytes)
}

func redactText(s string, maxBytes int) string {
	if s == "" {
		return ""
	}
	out := embeddedURLRe.ReplaceAllStringFunc(s, func(match string) string {
		clean := strings.TrimRight(match, trailingURLPunct)
		if strings.Contains(clean, "[") && !strings.Contains(clean, "]") && len(match) > len(clean) && match[len(clean)] == ']' {
			clean = match[:len(clean)+1]
		}
		suffix := match[len(clean):]
		return RedactURL(clean) + suffix
	})
	out = authSchemeRe.ReplaceAllString(out, "$1 [REDACTED]")
	out = cookieHeaderRe.ReplaceAllString(out, "$1: [REDACTED]")
	out = jsonSecretRe.ReplaceAllString(out, `"$1":"[REDACTED]"`)
	out = kvQuotedSecretRe.ReplaceAllString(out, "$1$2[REDACTED]")
	out = rawQueryKVRe.ReplaceAllString(out, "$1$2[REDACTED]")
	out = kvSecretRe.ReplaceAllString(out, "$1$2[REDACTED]")
	out = sessionCookieRe.ReplaceAllString(out, "feedweir_session=[REDACTED]")
	return truncateUTF8(out, maxBytes)
}

// RedactError formats an error through RedactString.
func RedactError(err error) string {
	if err == nil {
		return ""
	}
	return RedactString(err.Error())
}

// RedactIP masks the host portion of an IPv4 or IPv6 address (with optional port).
func RedactIP(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return ""
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	} else {
		host = strings.Trim(host, "[]")
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "[redacted-ip]"
	}
	addr = addr.Unmap()
	if addr.Is4() {
		b := addr.As4()
		return fmt.Sprintf("%d.%d.%d.*", b[0], b[1], b[2])
	}
	if addr.Is6() {
		b := addr.As16()
		return fmt.Sprintf("%02x%02x:%02x%02x::*", b[0], b[1], b[2], b[3])
	}
	return "[redacted-ip]"
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "...(truncated)"
}
