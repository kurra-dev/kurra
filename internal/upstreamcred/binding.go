package upstreamcred

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// MaxAllowedUpstreams bounds a submitted allowed_upstreams list.
const MaxAllowedUpstreams = 25

// ErrNotBound is returned when a credential is not bound to an upstream url.
var ErrNotBound = errors.New("upstreamcred: credential is not bound to this upstream")

// BindingInUseError is returned when narrowing a credential's allowed
// upstreams would leave registries (in any state) outside them. It carries
// registry ids only.
type BindingInUseError struct {
	RegistryIDs []string
}

func (e *BindingInUseError) Error() string {
	return fmt.Sprintf("upstreamcred: %d registries use an upstream outside the new allowed upstreams", len(e.RegistryIDs))
}

const invalidUpstreamMessage = "must be an http(s) URL without credentials, query or fragment"

// canonParts splits an upstream URL (or prefix) into its canonical origin
// (scheme://host[:port]) and path (no trailing slash, empty for the root).
// It refuses every spelling a server could read as another path: dot
// segments, empty segments, percent escapes, path parameters (";", which
// Tomcat-based servers treat as part of a dot segment), backslashes,
// control characters and anything outside a small segment charset.
func canonParts(raw string) (origin, path string, err error) {
	bad := func() (string, string, error) {
		return "", "", fmt.Errorf("upstreamcred: %q is not a canonical upstream url", raw)
	}
	if strings.ContainsAny(raw, "?#") {
		return bad()
	}
	u, perr := url.Parse(raw)
	if perr != nil || u.Opaque != "" || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return bad()
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return bad()
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return bad()
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == ':':
		default:
			return bad() // non-ASCII (use punycode), zone ids and the like
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	origin = u.Scheme + "://" + host
	if port != "" {
		origin += ":" + port
	}

	p := u.EscapedPath()
	for i := 0; i < len(p); i++ {
		if c := p[i]; c < 0x20 || c == 0x7f || c == ' ' || c == '%' || c == ';' || c == '\\' {
			return bad()
		}
	}
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return origin, "", nil
	}
	if p[0] != '/' {
		return bad()
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." || !segmentChars(seg) {
			return bad()
		}
	}
	return origin, p, nil
}

func segmentChars(seg string) bool {
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("-._~+@:!$&'()*,=", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// CanonicalUpstream returns the stored form of an upstream URL prefix: http
// or https, lower-case ASCII host without trailing dots and with the
// scheme's default port dropped, no user info, query or fragment, no dot or
// empty path segments, a path without a trailing slash (case preserved).
func CanonicalUpstream(raw string) (string, error) {
	origin, path, err := canonParts(raw)
	if err != nil {
		return "", err
	}
	return origin + path, nil
}

// NormalizeAllowed canonicalises, de-duplicates and sorts a submitted
// allowed_upstreams list, which must hold 1..MaxAllowedUpstreams entries.
func NormalizeAllowed(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, invalid("allowed_upstreams", "is required")
	}
	if len(in) > MaxAllowedUpstreams {
		return nil, invalid("allowed_upstreams", fmt.Sprintf("must hold at most %d entries", MaxAllowedUpstreams))
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		c, err := CanonicalUpstream(strings.TrimSpace(raw))
		if err != nil {
			return nil, invalid("allowed_upstreams", invalidUpstreamMessage)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out, nil
}

// BoundTo reports whether upstreamURL lies at or below one of prefixes: same
// scheme, host and port, and a path equal to the prefix's or below it on a
// segment boundary ("/repo" covers "/repo/x", not "/repo-evil"). An entry or
// url that does not canonicalise never matches.
func BoundTo(prefixes []string, upstreamURL string) bool {
	origin, path, err := canonParts(upstreamURL)
	if err != nil {
		return false
	}
	for _, p := range prefixes {
		po, pp, err := canonParts(p)
		if err != nil || po != origin {
			continue
		}
		if pp == "" || path == pp || strings.HasPrefix(path, pp+"/") {
			return true
		}
	}
	return false
}

// canonSet is the sorted, de-duplicated canonical form of a list; an entry
// that does not canonicalise stays as written.
func canonSet(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		c, err := CanonicalUpstream(raw)
		if err != nil {
			c = raw
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// SameAllowed reports whether two lists hold the same canonical entries.
func SameAllowed(a, b []string) bool {
	ca, cb := canonSet(a), canonSet(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}

// Widens reports whether next names any destination that old does not
// already cover. A change that only removes destinations cannot send the
// secret anywhere new; adding or widening an entry can.
func Widens(old, next []string) bool {
	for _, n := range next {
		if !BoundTo(old, n) {
			return true
		}
	}
	return false
}
