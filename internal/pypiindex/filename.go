package pypiindex

import (
	"regexp"
	"strings"
)

var nonAlnum = regexp.MustCompile(`[-_.]+`)

// NormalizeName applies PEP 503's project-name normalization.
func NormalizeName(name string) string {
	return nonAlnum.ReplaceAllString(strings.ToLower(name), "-")
}

var sdistExtensions = []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".zip", ".egg", ".exe", ".msi", ".rpm"}

// FilenameProjects returns the normalized project names a distribution file
// (or its .metadata or .asc sibling) can belong to. A wheel names its
// project in its first dash-separated field. An sdist's name is whatever
// precedes a dash that is followed by a version, which can be more than one
// split when the name itself contains such a dash ("django-2fa-1.0.tar.gz"),
// so every split is returned. ok is false for a name that is not a
// distribution filename.
func FilenameProjects(filename string) (projects []string, ok bool) {
	for _, suffix := range []string{".metadata", ".asc"} {
		if trimmed, found := strings.CutSuffix(filename, suffix); found {
			filename = trimmed
			break
		}
	}
	if filename == "" || strings.ContainsAny(filename, "/\\\x00") {
		return nil, false
	}

	if base, found := strings.CutSuffix(filename, ".whl"); found {
		parts := strings.Split(base, "-")
		if (len(parts) != 5 && len(parts) != 6) || parts[0] == "" {
			return nil, false
		}
		return []string{NormalizeName(parts[0])}, true
	}

	base := ""
	for _, ext := range sdistExtensions {
		if trimmed, found := strings.CutSuffix(filename, ext); found {
			base = trimmed
			break
		}
	}
	if base == "" {
		return nil, false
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
	if strings.HasPrefix(s, "v") {
		s = s[1:]
	}
	return s != "" && s[0] >= '0' && s[0] <= '9'
}
