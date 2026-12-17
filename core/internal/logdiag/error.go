// Package logdiag formats operational errors for logs only. Do not use its
// output in client responses, audit records, trace attributes or metric labels.
package logdiag

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

const MaxBytes = 2048
const masked = "[REDACTED]"

var (
	// go-oidc appends the raw response to discovery and JWKS errors.
	// Keep the operation and status code, never the response body.
	oidcResponse = regexp.MustCompile(`(?:oidc discovery: [0-9]{3}|oidc: get keys failed: [0-9]{3}|oidc: failed to decode keys:)`)
	endpoint     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	// Quoted secrets and headers may contain whitespace and separators. Fail
	// closed on the remainder when a value cannot safely be delimited.
	sensitive  = regexp.MustCompile(`(?i)\b(?:[\w.-]*[_-])?(?:authorization|cookie|pass(?:word|wd)?|pwd|secret|clientsecret|api[_-]?key|api[_-]?token|access[_-]?key|authorization[_-]?code|session[_-]?id|token|accesstoken|refreshtoken|idtoken|master[_-]?key|dsn|payload|private[_-]?key|signature|credential)s?["']?\s*[:=]\s*`)
	auth       = regexp.MustCompile(`(?i)\b(bearer|basic|dsn|payload)\s+[^\s,;]+`)
	standalone = regexp.MustCompile(`(?:vmcp_(?:d\.)?[A-Za-z0-9_-]{43}|eyJ[\w-]*\.[\w-]+\.[\w.-]*|-----BEGIN [^-]*PRIVATE KEY-----.*)`)
)

// Error preserves unclassified causes. Redaction is best effort for arbitrary
// third-party text. Never pass raw request/response bodies or secret values.
func Error(err error) string {
	if err == nil {
		return ""
	}
	// A malformed DSN can contain credentials outside URL syntax.
	var parse *pgconn.ParseConfigError
	if errors.As(err, &parse) {
		return "invalid PostgreSQL connection configuration (DSN redacted)"
	}
	return Text(err.Error())
}

// Text applies the same policy when an SDK exposes the cause as a string.
func Text(s string) string {
	// Bound work on peer-controlled text before running regular expressions.
	truncated := len(s) > MaxBytes*2
	if truncated {
		s = s[:MaxBytes*2]
	}
	if loc := oidcResponse.FindStringIndex(s); loc != nil {
		s = s[:loc[1]] + " [response omitted]"
		truncated = false
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\/`, "/")
	s = endpoint.ReplaceAllStringFunc(s, func(raw string) string {
		u, e := url.Parse(raw)
		if e != nil || u.Host == "" {
			return masked
		}
		// Keep scheme and authority for routing diagnostics, never userinfo,
		// paths (which may contain webhook secrets), queries or fragments.
		return u.Scheme + "://" + u.Host
	})
	s = auth.ReplaceAllString(s, "$1 "+masked)
	s = standalone.ReplaceAllString(s, masked)
	// go-oidc uses this literal prefix before a nested transport error.
	// Skip only that label, then inspect the entire remaining cause.
	const prefix = "failed to verify signature: fetching keys "
	start := 0
	if strings.HasPrefix(s, prefix) {
		start = len(prefix)
	}
	if loc := sensitive.FindStringIndex(s[start:]); loc != nil {
		s = s[:start+loc[1]] + masked
	}
	const suffix = " [truncated]"
	if len(s) > MaxBytes || truncated {
		n := min(len(s), MaxBytes-len(suffix))
		for n > 0 && !utf8.ValidString(s[:n]) {
			n--
		}
		s = s[:n] + suffix
	}
	return s
}
