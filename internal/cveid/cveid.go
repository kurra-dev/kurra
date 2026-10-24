// Package cveid recognises CVE identifiers, so every feature that keys on a
// CVE id (exploit scores, the known-exploited catalogue) applies one rule.
package cveid

import (
	"regexp"
	"slices"
	"strings"
)

var pattern = regexp.MustCompile(`^CVE-\d{4}-\d{4,}$`)

// Valid reports whether s is exactly a CVE id such as CVE-2026-1234. It does
// not normalise: callers that accept lower case or surrounding space trim and
// upper-case first.
func Valid(s string) bool { return pattern.MatchString(s) }

// IDs returns the CVE ids among id and aliases: upper-cased, deduplicated,
// in first-seen order. Callers pass an advisory's own id as well as its
// aliases, since an alias list leaves the primary id out.
func IDs(id string, aliases []string) []string {
	var out []string
	for _, v := range append([]string{id}, aliases...) {
		v = strings.ToUpper(strings.TrimSpace(v))
		if Valid(v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
