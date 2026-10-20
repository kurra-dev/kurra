// Package gomodpath converts Go module paths and versions between the form a
// module is named in ("github.com/Azure/x", "v1.0.0-RC1") and the form the
// GOPROXY wire and kurra's object keys use, where each uppercase letter is "!"
// plus its lowercase letter ("github.com/!azure/x", "v1.0.0-!r!c1").
//
// "!" can never occur in a module path or a version, and an uppercase letter
// can never occur in an escaped one, so the two spellings cannot be confused.
package gomodpath

import "strings"

// Escape returns s with each uppercase ASCII letter written as "!" plus the
// lowercase letter, wherever it occurs. A string that already contains "!" is
// returned as it is: it is already escaped.
func Escape(s string) string {
	if strings.IndexByte(s, '!') >= 0 {
		return s
	}
	upper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			upper = true
			break
		}
	}
	if !upper {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b.WriteByte('!')
			b.WriteByte(c + ('a' - 'A'))
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Unescape reverses Escape. ok is false for a malformed string: a "!" not
// followed by a lowercase letter, an uppercase letter, or a non-ASCII byte.
// It does not validate the result as a module path or version.
func Unescape(s string) (string, bool) {
	if strings.IndexByte(s, '!') < 0 {
		for i := 0; i < len(s); i++ {
			if c := s[i]; c >= 'A' && c <= 'Z' || c >= 0x80 {
				return "", false
			}
		}
		return s, true
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 0x80:
			return "", false
		case c == '!':
			i++
			if i >= len(s) || s[i] < 'a' || s[i] > 'z' {
				return "", false
			}
			b.WriteByte(s[i] - ('a' - 'A'))
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), true
}

// Canonical returns the unescaped spelling of s. A string without "!", and a
// malformed one, is returned unchanged, so it is safe on a value of either
// spelling and on one that is already canonical.
func Canonical(s string) string {
	if strings.IndexByte(s, '!') < 0 {
		return s
	}
	if u, ok := Unescape(s); ok {
		return u
	}
	return s
}
