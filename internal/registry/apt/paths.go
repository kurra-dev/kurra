package apt

import (
	"path"
	"regexp"
	"strings"
)

// Kind is what a repository-relative path is.
type Kind int

const (
	// KindUnknown is a path no apt client asks for: it is refused rather than
	// passed to the upstream.
	KindUnknown Kind = iota
	// KindMetadata is a mutable file: Release, InRelease, Release.gpg, the
	// Packages, Sources, Contents and Translation indexes and the other files
	// of dists/. Live-proxied.
	KindMetadata
	// KindByHash is an index file named by its own checksum:
	// .../by-hash/{algorithm}/{hex}.
	KindByHash
	// KindBinary is a .deb, .udeb or .ddeb.
	KindBinary
	// KindSource is a source package file or a build record.
	KindSource
)

var sourceSuffixes = []string{
	".dsc", ".diff.gz", ".buildinfo", ".changes",
	".tar.gz", ".tar.xz", ".tar.bz2", ".tar.zst", ".tar.lzma",
}

// Classify says what a cleaned, valid repository-relative path is. It looks
// only at the path: the first segment dists/ is metadata, pool/ and flat
// repository roots are told apart by file name. Anything else is
// KindUnknown, so a mirror serves exactly the files a client has a reason to
// ask for.
func Classify(p string) Kind {
	segs := strings.Split(p, "/")
	base := segs[len(segs)-1]
	for i, s := range segs {
		if s != "by-hash" {
			continue
		}
		if len(segs)-i == 3 {
			return KindByHash
		}
		return KindUnknown
	}
	if segs[0] == "dists" {
		if len(segs) < 3 {
			return KindUnknown
		}
		return KindMetadata
	}
	if isPackageFile(base) {
		return KindBinary
	}
	if isSourceFile(base) {
		return KindSource
	}
	if segs[0] == "pool" {
		return KindUnknown
	}
	if isFlatMetadata(segs) {
		return KindMetadata
	}
	return KindUnknown
}

func isPackageFile(base string) bool {
	return strings.HasSuffix(base, ".deb") || strings.HasSuffix(base, ".udeb") || strings.HasSuffix(base, ".ddeb")
}

func isSourceFile(base string) bool {
	for _, s := range sourceSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

// isFlatMetadata reports whether the path ends in a file a flat repository
// serves next to its packages: the Release files, the Packages, Sources and
// Contents indexes with any compression, and the files of a .diff directory.
func isFlatMetadata(segs []string) bool {
	base := segs[len(segs)-1]
	switch base {
	case "Release", "InRelease", "Release.gpg":
		return true
	}
	for _, prefix := range []string{"Packages", "Sources", "Contents-", "Translation-"} {
		if base == prefix || strings.HasPrefix(base, prefix+".") || (strings.HasSuffix(prefix, "-") && strings.HasPrefix(base, prefix)) {
			return true
		}
	}
	if len(segs) >= 2 {
		parent := segs[len(segs)-2]
		if strings.HasSuffix(parent, ".diff") && (strings.HasPrefix(parent, "Packages.") || strings.HasPrefix(parent, "Sources.")) {
			return true
		}
	}
	return false
}

// IsTrustRoot reports whether the path is a Release, InRelease or Release.gpg
// file: the small, signed files every other file is checked against.
func IsTrustRoot(p string) bool {
	switch p[strings.LastIndex(p, "/")+1:] {
	case "Release", "InRelease", "Release.gpg":
		return true
	}
	return false
}

var (
	hexSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hexSHA512 = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

// ByHash splits a by-hash path into the algorithm directory and the hex
// digest. ok is false when the path is not one.
func ByHash(p string) (algorithm, digest string, ok bool) {
	if Classify(p) != KindByHash {
		return "", "", false
	}
	segs := strings.Split(p, "/")
	return segs[len(segs)-2], segs[len(segs)-1], true
}

// VerifiableByHash returns the digest a by-hash path promises, as a sha256 or
// a sha512 hex string, and which. Other algorithm directories (SHA1, MD5Sum)
// and digests that are not lowercase hex of the right length are not
// verifiable: ok is false.
func VerifiableByHash(p string) (sha256, sha512 string, ok bool) {
	algorithm, digest, isByHash := ByHash(p)
	if !isByHash {
		return "", "", false
	}
	switch {
	case algorithm == "SHA256" && hexSHA256.MatchString(digest):
		return digest, "", true
	case algorithm == "SHA512" && hexSHA512.MatchString(digest):
		return "", digest, true
	}
	return "", "", false
}

// PackageFilename splits the file name of a binary package,
// name_version_architecture.deb (or .udeb, .ddeb), into its name and version.
// Debian policy forbids "_" in all three, so splitting on it is unambiguous.
// The version has no epoch: the file name does not carry it.
func PackageFilename(p string) (name, version string, ok bool) {
	base := path.Base(p)
	for _, ext := range []string{".deb", ".udeb", ".ddeb"} {
		if trimmed, found := strings.CutSuffix(base, ext); found {
			parts := strings.SplitN(trimmed, "_", 3)
			if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
				return "", "", false
			}
			return parts[0], parts[1], true
		}
	}
	return "", "", false
}

// SourceName returns the source package a source file belongs to: the file
// name up to its first "_". It is empty for a file name without one.
func SourceName(p string) string {
	base := path.Base(p)
	name, _, ok := strings.Cut(base, "_")
	if !ok {
		return ""
	}
	return name
}
