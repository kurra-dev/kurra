package apk

import (
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/apkversion"
)

// Kind is what a repository-relative path is.
type Kind int

const (
	// KindUnknown is a path no apk client asks for: it is refused rather than
	// passed to the upstream.
	KindUnknown Kind = iota
	// KindIndex is a repository's APKINDEX.tar.gz: mutable, live-proxied.
	KindIndex
	// KindPackage is a .apk file: immutable once published, cached.
	KindPackage
)

// IndexFile is the name of a repository's package index.
const IndexFile = "APKINDEX.tar.gz"

// maxFileNameLen bounds a package file name.
const maxFileNameLen = 255

var (
	branchRe  = regexp.MustCompile(`^(v[0-9]{1,4}\.[0-9]{1,4}|edge|latest-stable)$`)
	segmentRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
)

// Path is a parsed repository-relative path:
// {branch}/{repository}/{architecture}/{file}.
type Path struct {
	Kind         Kind
	Branch       string
	Repository   string
	Architecture string
	File         string
	// Name and Version are those of the package a KindPackage path names,
	// the version including its revision ("1.2.3-r0").
	Name, Version string
}

// ParsePath classifies p. Anything that is not exactly an index or a package
// of a well-formed branch, repository and architecture is KindUnknown, so a
// mirror serves only the files a client has a reason to ask for.
func ParsePath(p string) Path {
	segs := strings.Split(p, "/")
	if len(segs) != 4 {
		return Path{}
	}
	out := Path{Branch: segs[0], Repository: segs[1], Architecture: segs[2], File: segs[3]}
	if !branchRe.MatchString(out.Branch) || !segmentRe.MatchString(out.Repository) || !segmentRe.MatchString(out.Architecture) {
		return Path{}
	}
	switch {
	case out.File == IndexFile:
		out.Kind = KindIndex
	case len(out.File) <= maxFileNameLen && strings.HasSuffix(out.File, ".apk"):
		name, version, err := apkversion.SplitFilename(out.File)
		if err != nil {
			return Path{}
		}
		out.Kind, out.Name, out.Version = KindPackage, name, version
	default:
		return Path{}
	}
	return out
}

// Classify says what a repository-relative path is.
func Classify(p string) Kind { return ParsePath(p).Kind }
