// Package redact scrubs credentials from anything the framework prints,
// stores or reports.
package redact

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Mask replaces a redacted value.
const Mask = "[REDACTED]"

var sensitiveHeader = regexp.MustCompile(`(?i)authorization|cookie|token|api[-_]?key|secret|password`)

var patterns = []*regexp.Regexp{
	// Authorization-style values: "Bearer x", "Basic x", "Token x".
	regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+[A-Za-z0-9._~+/=-]{6,}`),
	// key=value / key: value pairs naming a credential.
	regexp.MustCompile(`(?i)((?:_auth(?:token)?|_password|password|passwd|secret|api[-_]?key|access[-_]?token)["']?\s*[:=]\s*["']?)[^\s"',&]+`),
	// user:pass@ in URLs.
	regexp.MustCompile(`(://[^/\s:@]+:)[^/\s@]+@`),
}

var (
	mu      sync.RWMutex
	secrets = map[string]struct{}{}
)

// Register adds a literal secret (a minted token, a password) that is masked
// wherever it appears. Short values are ignored to avoid mangling output.
func Register(secret string) {
	if len(secret) < 6 {
		return
	}
	mu.Lock()
	secrets[secret] = struct{}{}
	mu.Unlock()
}

// Reset forgets every registered secret.
func Reset() {
	mu.Lock()
	secrets = map[string]struct{}{}
	mu.Unlock()
}

// String masks registered secrets and credential-shaped text in s.
func String(s string) string {
	mu.RLock()
	lits := make([]string, 0, len(secrets))
	for v := range secrets {
		lits = append(lits, v)
	}
	mu.RUnlock()
	// Longest first so a secret containing another is masked whole.
	sort.Slice(lits, func(i, j int) bool { return len(lits[i]) > len(lits[j]) })
	for _, v := range lits {
		s = strings.ReplaceAll(s, v, Mask)
	}
	s = patterns[0].ReplaceAllString(s, "$1 "+Mask)
	s = patterns[1].ReplaceAllString(s, "${1}"+Mask)
	s = patterns[2].ReplaceAllString(s, "${1}"+Mask+"@")
	return s
}

var sensitiveParam = regexp.MustCompile(`(?i)signature|credential|token|secret|password|api[-_]?key|^key$`)

// Query masks the values of credential-bearing parameters in a raw URL
// query (a presigned URL's signature, for instance), keeping the parameter
// names so a test can still see that they were present.
func Query(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "&")
	for i, p := range parts {
		k, _, found := strings.Cut(p, "=")
		if found && sensitiveParam.MatchString(k) {
			parts[i] = k + "=" + Mask
		}
	}
	return String(strings.Join(parts, "&"))
}

// Headers flattens h for logging, masking sensitive headers entirely and
// scrubbing the rest.
func Headers(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vs := range h {
		if sensitiveHeader.MatchString(k) {
			out[k] = Mask
			continue
		}
		out[k] = String(strings.Join(vs, ", "))
	}
	return out
}
