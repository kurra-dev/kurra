package apt

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/ulikunitz/xz"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxIndexBytes bounds the uncompressed size of a Packages index that is read
// for its package names, so a compressed bomb cannot exhaust memory or time.
const maxIndexBytes int64 = 1 << 30

// ErrIndexTooLarge is returned for an index that exceeds maxIndexBytes once
// uncompressed.
var ErrIndexTooLarge = errors.New("apt: package index too large")

// MirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key, stored under the registry's prefix and carrying
// the registry's own upstream credential.
func MirrorArtifact(reg registries.Registry, name, version, p string) registry.Artifact {
	art := registry.Artifact{
		Ecosystem: "apt", Name: name, Version: version, Path: p,
		RegistryID: reg.ID, UpstreamCredentialID: reg.UpstreamCredentialID,
		Release: registries.OSVRelease(reg.Settings),
	}
	art.StorageKey = registries.MirrorPrefix(reg) + art.CacheKey()
	return art
}

// IsPackagesIndex reports whether p, a cleaned repository-relative path, is a
// Packages index of binary packages: Packages with no compression or with gz,
// xz or bz2 compression, in a binary-<arch> directory of dists/ or anywhere in
// a flat repository. Diff and by-hash files are not.
func IsPackagesIndex(p string) bool {
	if Classify(p) != KindMetadata {
		return false
	}
	switch path.Base(p) {
	case "Packages", "Packages.gz", "Packages.xz", "Packages.bz2":
	default:
		return false
	}
	segs := strings.Split(p, "/")
	if segs[0] == "dists" {
		return len(segs) >= 5 && strings.HasPrefix(segs[len(segs)-2], "binary-")
	}
	return true
}

// IsPackagesByHash reports whether p is a by-hash file of the binary-<arch>
// directory of a suite, which holds a Packages index under its checksum.
func IsPackagesByHash(p string) bool {
	if _, _, ok := ByHash(p); !ok {
		return false
	}
	segs := strings.Split(p, "/")
	return segs[0] == "dists" && len(segs) >= 7 && strings.HasPrefix(segs[len(segs)-4], "binary-")
}

// ReleaseDir is the directory whose Release and InRelease files describe the
// index at p: dists/<suite> for a suite's file, the directory of the index in
// a flat repository ("" for its root).
func ReleaseDir(p string) string {
	segs := strings.Split(p, "/")
	if segs[0] == "dists" && len(segs) >= 2 {
		return "dists/" + segs[1]
	}
	dir := path.Dir(p)
	if dir == "." {
		return ""
	}
	return dir
}

// OpenIndex returns r decompressed by the magic number of its first bytes, so
// it also reads a by-hash file, whose name says nothing of its compression.
// Nothing needs closing: the result reads from r.
func OpenIndex(r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(6)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var plain io.Reader
	switch {
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		plain, err = gzip.NewReader(br)
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}):
		plain, err = xz.NewReader(br)
	case bytes.HasPrefix(magic, []byte("BZh")):
		plain = bzip2.NewReader(br)
	default:
		plain = br
	}
	if err != nil {
		return nil, fmt.Errorf("apt: open package index: %w", err)
	}
	return &cappedReader{r: plain, left: maxIndexBytes}, nil
}

type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, ErrIndexTooLarge
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// HasPackage reports whether the uncompressed Packages index in r has a stanza
// whose Package field is name. Names are compared exactly; Provides entries do
// not count.
func HasPackage(r io.Reader, name string) (bool, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	const field = "Package:"
	lineStart := true
	for {
		line, isPrefix, err := br.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return false, nil
			}
			return false, err
		}
		// Only the start of a line is inspected; the rest of a very long line
		// arrives as further fragments.
		if lineStart && bytes.HasPrefix(line, []byte(field)) && strings.TrimSpace(string(line[len(field):])) == name {
			return true, nil
		}
		lineStart = !isPrefix
	}
}
