package advisory

import (
	"regexp"
	"strings"
)

// pypiRecognizedExtensions is every package-file extension
// VersionFromPyPIFilename knows how to strip, checked in this order —
// see registry/pypi's adapter for the real wire shapes these come from:
// a wheel (PEP 427/491, ".whl") or one of sdist's three historical
// archive formats (PEP 625 standardizes ".tar.gz" going forward, but
// ".tar.bz2"/".zip" sdists still exist on PyPI from before that).
var pypiRecognizedExtensions = []string{".whl", ".tar.gz", ".tar.bz2", ".zip"}

// pypiSeparator reports whether b is one of PEP 427/503's three
// interchangeable name/version separator bytes.
func pypiSeparator(b byte) bool {
	return b == '-' || b == '_' || b == '.'
}

// pypiNameSeparatorPattern builds a regexp fragment that matches name
// itself, but with every run of "-"/"_"/"." collapsed to the literal
// alternation "[-_.]+" — PEP 427/503's own convention that these three
// separators are interchangeable and collapsible in a distribution name.
//
// This walks the original (unescaped) name to find run boundaries and
// quotes only the non-separator runs with regexp.QuoteMeta, rather than
// quoting the whole name first and then trying to replace separator runs
// in the escaped result: QuoteMeta doesn't add a backslash to "-" or "_"
// (confirmed with a throwaway `go run` — only "." comes back escaped, as
// "\."), so a run of literal "."s in name becomes an alternating "\."
// "\." sequence after quoting, not a clean run of "." characters a
// naive string-replace could find again.
func pypiNameSeparatorPattern(name string) string {
	var b strings.Builder
	i := 0
	for i < len(name) {
		if pypiSeparator(name[i]) {
			for i < len(name) && pypiSeparator(name[i]) {
				i++
			}
			b.WriteString(`[-_.]+`)
			continue
		}
		start := i
		for i < len(name) && !pypiSeparator(name[i]) {
			i++
		}
		b.WriteString(regexp.QuoteMeta(name[start:i]))
	}
	return b.String()
}

// VersionFromPyPIFilename recovers the exact version a PyPI package
// file's path (registry.Artifact.Path, e.g.
// ".../requests-2.31.0-py3-none-any.whl" or ".../requests-2.31.0.tar.gz"
// — only the final "/"-separated segment matters, same as
// internal/api/pypi.go's own Path handling) encodes, given the package's
// requested name.
//
// pypi never sets registry.Artifact.Version on the wire (see that
// field's own doc) — the version lives only in the file's own name,
// per the naming convention a wheel (PEP 427/491) or an sdist (PEP 625
// for the ".tar.gz" case; ".tar.bz2"/".zip" predate that PEP but follow
// the same "<name>-<version>[-<rest>].<ext>" shape) both use.
//
// name is whatever the client originally requested in the URL — not
// guaranteed to already be PEP 503-normalized, or to match the
// filename's own casing/separator choice (see pypiFileHandler's own
// doc) — so the match is case-insensitive and treats any run of
// "-"/"_"/"." on either side as equivalent (pypiNameSeparatorPattern).
//
// The version itself is the first "-"-delimited token after the
// matched name: a wheel's own version field can never contain "-" (PEP
// 427), so that's always exactly right there; an sdist's remainder
// should already just be the version with nothing following it, but
// splitting on "-" defensively costs nothing and keeps both cases
// sharing one code path.
//
// Returns ok=false for anything that doesn't match this shape at all —
// an unrecognized extension, a filename that doesn't start with name
// under the separator-collapsing match, or an empty path (a metadata-
// fetch checkpoint has no specific file, and thus no version, at all).
// Like VersionFromNPMTarballPath, this is a fail-open contract: callers
// must treat ok=false as "couldn't determine," never as any specific
// version.
//
// enterprise/advisoryquarantine's own versionFromPyPIFilename delegates
// here rather than keeping a second copy — this package (OSS-tier) is
// where every non-enterprise caller of the same logic already lives,
// mirroring VersionFromNPMTarballPath's own delegate.
func VersionFromPyPIFilename(name, path string) (version string, ok bool) {
	filename := path
	if idx := strings.LastIndex(path, "/"); idx != -1 {
		filename = path[idx+1:]
	}
	if filename == "" {
		return "", false
	}

	var stem string
	matched := false
	for _, ext := range pypiRecognizedExtensions {
		if s, found := strings.CutSuffix(filename, ext); found {
			stem = s
			matched = true
			break
		}
	}
	if !matched {
		return "", false
	}

	pattern := "(?i)^" + pypiNameSeparatorPattern(name) + "[-_.]+(.+)$"
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", false
	}
	m := re.FindStringSubmatch(stem)
	if m == nil {
		return "", false
	}

	version, _, _ = strings.Cut(m[1], "-")
	if version == "" {
		return "", false
	}
	return version, true
}
