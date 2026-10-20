// Package fileversion says which version a package file belongs to, for the
// ecosystems that state it nowhere but in the file's name: npm, PyPI and
// RubyGems. registry.Artifact.Version is left empty for them so the storage
// key does not change, so every check that judges a version (advisories,
// manual decisions, licenses, the catalog) recovers it here, and only here.
package fileversion

import (
	"path"
	"regexp"
	"strings"
)

// Of is the version of the package file at filePath, which belongs to the
// package called name, in ecosystem. ok is false for an ecosystem that
// carries its version some other way, and for anything that is not a package
// file of the named package (a metadata request's empty path, say): callers
// must treat that as "could not tell", never as a particular version.
func Of(ecosystem, name, filePath string) (version string, ok bool) {
	switch ecosystem {
	case "npm":
		return NPM(name, filePath)
	case "pypi":
		return PyPI(name, filePath)
	case "rubygems":
		return RubyGems(name, filePath)
	}
	return "", false
}

// NPM is the version of an npm tarball, "<unscoped-name>-<version>.tgz"; a
// scoped package's file name drops its "@scope/" ("@babel/core" is
// "core-7.24.0.tgz"). Only the last segment of filePath is read, so both the
// bare file name and the registry's "name/-/file.tgz" work. A prerelease or
// build suffix is part of the version.
func NPM(name, filePath string) (string, bool) {
	file, ok := strings.CutSuffix(path.Base(filePath), ".tgz")
	if !ok {
		return "", false
	}
	unscoped := name
	if i := strings.LastIndex(unscoped, "/"); i >= 0 {
		unscoped = unscoped[i+1:]
	}
	if unscoped == "" {
		return "", false
	}
	version, ok := strings.CutPrefix(file, unscoped+"-")
	if !ok || version == "" {
		return "", false
	}
	return version, true
}

// pypiExtensions are the distribution file types whose version a name states:
// a wheel (PEP 427), the sdist archives (PEP 625 settled on ".tar.gz"; the
// others exist from before it or come from other indexes) and an egg.
var pypiExtensions = []string{".whl", ".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".zip", ".egg"}

// pypiSiblings are the files that describe a distribution and belong to its
// version: its PEP 658 core metadata and a detached signature.
var pypiSiblings = []string{".metadata", ".asc"}

// PyPIStem is filename without a ".metadata" or ".asc" sibling suffix and
// without its distribution extension. wheel reports a ".whl". ok is false for
// a name that is not a distribution file of a type PyPI can read a version
// from.
func PyPIStem(filename string) (stem string, wheel, ok bool) {
	for _, sibling := range pypiSiblings {
		if s, found := strings.CutSuffix(filename, sibling); found {
			filename = s
			break
		}
	}
	for _, ext := range pypiExtensions {
		if s, found := strings.CutSuffix(filename, ext); found && s != "" {
			return s, ext == ".whl", true
		}
	}
	return "", false, false
}

// PyPI is the version of a distribution, "<name>-<version>[-<tags>].<ext>", or
// of a sibling file that carries its name plus ".metadata" or ".asc". name is
// what the client asked for, which need not be normalized or spelled as the
// file is, so the match ignores case and treats every run of "-", "_" and "."
// as one separator (PEP 503). The version is the first "-" delimited field
// after the name: a wheel's cannot contain "-", and an sdist's has nothing
// after it. Only the last segment of filePath is read.
func PyPI(name, filePath string) (string, bool) {
	if name == "" {
		return "", false
	}
	stem, _, ok := PyPIStem(path.Base(filePath))
	if !ok {
		return "", false
	}
	re, err := regexp.Compile("(?i)^" + pypiNamePattern(name) + "[-_.]+(.+)$")
	if err != nil {
		return "", false
	}
	m := re.FindStringSubmatch(stem)
	if m == nil {
		return "", false
	}
	version, _, _ := strings.Cut(m[1], "-")
	return version, version != ""
}

func pypiSeparator(b byte) bool { return b == '-' || b == '_' || b == '.' }

// pypiNamePattern is a regexp fragment that matches name with every run of
// separators read as any run of separators. It quotes the runs between
// separators itself, because QuoteMeta escapes "." but not "-" or "_", so a run
// could not be found again after quoting.
func pypiNamePattern(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); {
		start := i
		if pypiSeparator(name[i]) {
			for i < len(name) && pypiSeparator(name[i]) {
				i++
			}
			b.WriteString(`[-_.]+`)
			continue
		}
		for i < len(name) && !pypiSeparator(name[i]) {
			i++
		}
		b.WriteString(regexp.QuoteMeta(name[start:i]))
	}
	return b.String()
}

// RubyGemsRelease is a gem's version as it is keyed in the compact index,
// platform included: "nokogiri-1.16.0-x86_64-linux.gem" is
// "1.16.0-x86_64-linux". A file name is "<name>-<version>[-<platform>].gem".
func RubyGemsRelease(name, filePath string) (string, bool) {
	if name == "" {
		return "", false
	}
	rest, ok := strings.CutPrefix(path.Base(filePath), name+"-")
	if !ok {
		return "", false
	}
	version, ok := strings.CutSuffix(rest, ".gem")
	return version, ok && version != ""
}

// RubyGems is a gem's version without its platform. A gem version never
// contains a hyphen, so a platform gem's version stops at the first one.
func RubyGems(name, filePath string) (string, bool) {
	release, ok := RubyGemsRelease(name, filePath)
	if !ok {
		return "", false
	}
	version, _, _ := strings.Cut(release, "-")
	return version, version != ""
}
