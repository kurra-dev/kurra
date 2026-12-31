package typosquat

import (
	"strings"
	"unicode/utf8"
)

// namespace is the part of a package name that one publisher owns, so that only
// that publisher can add a package to it: an npm scope, a Docker Hub or
// Terraform namespace, a Maven group, a Go module's host and owner. Empty when
// the name has none or the registry does not reserve it (a Composer vendor is
// whatever a package says it is).
func namespace(ecosystem, name string) string {
	switch ecosystem {
	case "npm":
		if strings.HasPrefix(name, "@") {
			scope, _, _ := strings.Cut(name, "/")
			return scope
		}
	case "docker", "terraform":
		if ns, _, ok := strings.Cut(name, "/"); ok {
			return ns
		}
	case "maven":
		if ns, _, ok := strings.Cut(name, ":"); ok {
			return ns
		}
	case "go":
		parts := strings.SplitN(name, "/", 3)
		if len(parts) == 3 {
			return parts[0] + "/" + parts[1]
		}
	}
	return ""
}

// sameFamily reports whether two different names are plainly siblings, not one
// an imitation of the other. Both are normalized. Two kinds are: packages in
// one publisher's namespace, which only that publisher can publish into, and
// packages that differ only in numbers ("polyfill-php72" and "polyfill-php73",
// "Manifest-6.0.400" and "Manifest-8.0.100"), which are versions of a family.
// A number added to or taken from a name is not that ("requests2" is not a
// sibling of "requests").
func sameFamily(ecosystem, a, b string) bool {
	if ns := namespace(ecosystem, a); ns != "" && ns == namespace(ecosystem, b) {
		return true
	}
	ma, mb := maskNumbers(a), maskNumbers(b)
	return ma == mb && ma != a
}

// maskNumbers replaces each run of digits with one '#'.
func maskNumbers(s string) string {
	var b strings.Builder
	inRun := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			if !inRun {
				b.WriteByte('#')
			}
			inRun = true
			continue
		}
		inRun = false
		b.WriteRune(r)
	}
	return b.String()
}

// editsAllowed is how many edits may separate a name from a popular one for it
// to be taken for a typo of it. A short name is a few characters from many other
// names whichever way it is spelled, so it gets fewer: none under four
// characters, one under eight. maxDistance caps the rest.
func editsAllowed(a, b string, maxDistance int) int {
	shorter := min(utf8.RuneCountInString(a), utf8.RuneCountInString(b))
	switch {
	case shorter < 5:
		return 0
	case shorter < 8:
		return min(1, maxDistance)
	}
	return maxDistance
}
