package mavenpackage

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// MetadataFile is the name of the metadata document at the group, artifact
// and version levels of the layout.
const MetadataFile = "maven-metadata.xml"

// Checksum algorithms a sidecar can carry, by file extension.
var checksumExts = []string{".sha1", ".md5", ".sha256", ".sha512"}

// File kinds.
const (
	// KindContent is any file that is not a signature: the jar, the pom,
	// Gradle module metadata, classifier jars.
	KindContent = "content"
	// KindSignature is an armored detached OpenPGP signature (.asc) of
	// another file of the version.
	KindSignature = "signature"
	// KindSigstore is a Sigstore bundle (.sigstore.json) of another file.
	KindSigstore = "sigstore"
)

// PathKind says what a request path addresses.
type PathKind int

const (
	// PathOther is a safe path that is not part of the Maven 2 layout
	// (a directory, .meta/prefixes.txt, archetype-catalog.xml, ...).
	PathOther PathKind = iota
	// PathMetadata is maven-metadata.xml or one of its checksums.
	PathMetadata
	// PathFile is a file of a version, or a checksum of one.
	PathFile
)

// ErrBadPath is returned for a path that cannot be a layout path at all:
// empty, dot or empty segments, or characters that are unsafe in a URL, a
// storage key or a Maven coordinate.
var ErrBadPath = errors.New("mavenpackage: invalid path")

// Path is a parsed repository-relative path.
type Path struct {
	Kind PathKind
	// Checksum is the algorithm ("sha1", "md5", "sha256", "sha512") when
	// the path names a checksum sidecar of the file or metadata document
	// it otherwise addresses; empty for the document itself.
	Checksum string

	// Dirs are the directory segments of a metadata path.
	Dirs []string

	// PathFile fields. Filename is the file the path addresses with any
	// checksum extension removed, and FilePath is the repository-relative
	// path of that file.
	GroupID    string
	ArtifactID string
	Version    string
	Filename   string
	FilePath   string
	FileKind   string
	// Snapshot says Version ends in -SNAPSHOT.
	Snapshot bool
	// BuildTimestamp and BuildNumber identify the timestamped build of a
	// snapshot file (20260101.120000 and 3); empty and zero for a release
	// file and for a snapshot file named with the literal -SNAPSHOT.
	BuildTimestamp string
	BuildNumber    int
}

var (
	groupSegmentRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	artifactIDRE   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	buildStampRE   = regexp.MustCompile(`^(\d{8}\.\d{6})-(\d+)`)
)

// snapshotSuffix is how a snapshot version ends.
const snapshotSuffix = "-SNAPSHOT"

// checksumAlgorithm returns the algorithm and the remaining name when name
// ends in a checksum extension.
func checksumAlgorithm(name string) (algo, rest string) {
	for _, ext := range checksumExts {
		if strings.HasSuffix(name, ext) && len(name) > len(ext) {
			return ext[1:], strings.TrimSuffix(name, ext)
		}
	}
	return "", name
}

// ParsePath classifies a repository-relative path (no leading slash). An
// error means the path is unsafe or malformed; a path that is merely not
// part of the layout is PathOther.
func ParsePath(path string) (Path, error) {
	if path == "" {
		return Path{}, fmt.Errorf("%w: empty", ErrBadPath)
	}
	segs := strings.Split(path, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return Path{}, fmt.Errorf("%w: empty or dot segment", ErrBadPath)
		}
		for _, r := range seg {
			if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(`\:"<>|?*#%`, r) {
				return Path{}, fmt.Errorf("%w: unsafe character %q", ErrBadPath, r)
			}
		}
	}

	last := segs[len(segs)-1]
	algo, doc := checksumAlgorithm(last)
	if doc == MetadataFile {
		dirs := segs[:len(segs)-1]
		if len(dirs) == 0 {
			return Path{Kind: PathOther}, nil
		}
		return Path{Kind: PathMetadata, Checksum: algo, Dirs: dirs}, nil
	}

	if len(segs) < 4 {
		return Path{Kind: PathOther}, nil
	}
	n := len(segs)
	p := Path{
		Kind:       PathFile,
		Checksum:   algo,
		ArtifactID: segs[n-3],
		Version:    segs[n-2],
		Filename:   doc,
	}
	for _, g := range segs[:n-3] {
		if !groupSegmentRE.MatchString(g) {
			return Path{Kind: PathOther}, nil
		}
	}
	p.GroupID = strings.Join(segs[:n-3], ".")
	if !artifactIDRE.MatchString(p.ArtifactID) {
		return Path{Kind: PathOther}, nil
	}
	_, snapshot, err := ParseVersion(p.Version)
	if err != nil {
		return Path{}, fmt.Errorf("%w: %v", ErrBadPath, err)
	}
	p.Snapshot = snapshot
	p.FilePath = strings.Join(segs[:n-1], "/") + "/" + doc

	name := doc
	switch {
	case strings.HasSuffix(name, ".sigstore.json"):
		p.FileKind = KindSigstore
		name = strings.TrimSuffix(name, ".sigstore.json")
	case strings.HasSuffix(name, ".asc"):
		p.FileKind = KindSignature
		name = strings.TrimSuffix(name, ".asc")
	default:
		p.FileKind = KindContent
	}
	if !p.matchLayout(name) {
		return Path{Kind: PathOther}, nil
	}
	return p, nil
}

// matchLayout checks that name (the file name without a signature suffix)
// is named for the artifact and version of its directory, and extracts the
// snapshot build of a timestamped file.
func (p *Path) matchLayout(name string) bool {
	if !p.Snapshot {
		rest, ok := strings.CutPrefix(name, p.ArtifactID+"-"+p.Version)
		return ok && len(rest) > 1 && (rest[0] == '.' || rest[0] == '-')
	}
	base := strings.TrimSuffix(p.Version, snapshotSuffix)
	rest, ok := strings.CutPrefix(name, p.ArtifactID+"-"+base+"-")
	if !ok {
		return false
	}
	if tail, ok := strings.CutPrefix(rest, "SNAPSHOT"); ok {
		return len(tail) > 1 && (tail[0] == '.' || tail[0] == '-')
	}
	m := buildStampRE.FindStringSubmatch(rest)
	if m == nil {
		return false
	}
	tail := rest[len(m[0]):]
	if len(tail) < 2 || (tail[0] != '.' && tail[0] != '-') {
		return false
	}
	number, err := strconv.Atoi(m[2])
	if err != nil || number < 1 {
		return false
	}
	p.BuildTimestamp, p.BuildNumber = m[1], number
	return true
}

// ParseVersion validates a version directory name and returns the canonical
// key versions are unique under. Maven paths carry the literal version, so a
// release's key is the version itself (1.0 and 1.0.0 are different
// coordinates). A snapshot version is mutable by design: it has no canonical
// key to tombstone and its key is the literal version.
func ParseVersion(version string) (key string, snapshot bool, err error) {
	key, err = tombstones.CanonicalVersion(registries.Maven, version)
	switch {
	case err == nil:
		return key, false, nil
	case errors.Is(err, tombstones.ErrNotTombstonable):
		if strings.HasSuffix(version, snapshotSuffix) && len(version) > len(snapshotSuffix) {
			return version, true, nil
		}
		return "", false, fmt.Errorf("version %q: a snapshot version ends in -SNAPSHOT and a timestamped build belongs under its -SNAPSHOT directory", version)
	}
	return "", false, fmt.Errorf("version %q is not a Maven version", version)
}

// SnapshotBase is a snapshot version without its -SNAPSHOT suffix.
func SnapshotBase(version string) string { return strings.TrimSuffix(version, snapshotSuffix) }
