package pypiindex

import (
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/fileversion"
)

var nonAlnum = regexp.MustCompile(`[-_.]+`)

// NormalizeName applies PEP 503's project-name normalization.
func NormalizeName(name string) string {
	return nonAlnum.ReplaceAllString(strings.ToLower(name), "-")
}

// FilenameProjects returns the normalized project names a distribution file
// (or its .metadata or .asc sibling) can belong to. A wheel names its
// project in its first dash-separated field. An sdist's name is whatever
// precedes a dash that is followed by a version, which can be more than one
// split when the name itself contains such a dash ("django-2fa-1.0.tar.gz"),
// so every split is returned. ok is false for a name that is not a
// distribution filename.
func FilenameProjects(filename string) (projects []string, ok bool) {
	if strings.ContainsAny(filename, "/\\\x00") {
		return nil, false
	}
	base, wheel, ok := fileversion.PyPIStem(filename)
	if !ok {
		return nil, false
	}
	if wheel {
		parts := strings.Split(base, "-")
		if (len(parts) != 5 && len(parts) != 6) || parts[0] == "" {
			return nil, false
		}
		return []string{NormalizeName(parts[0])}, true
	}
	for i := 1; i < len(base)-1; i++ {
		if base[i] == '-' && startsVersion(base[i+1:]) {
			projects = append(projects, NormalizeName(base[:i]))
		}
	}
	return projects, len(projects) > 0
}

// startsVersion reports whether s begins like a version: a digit, or "v" and
// a digit.
func startsVersion(s string) bool {
	s = strings.TrimPrefix(s, "v")
	return s != "" && s[0] >= '0' && s[0] <= '9'
}
