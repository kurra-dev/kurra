package rpm

import (
	"compress/bzip2"
	"compress/gzip"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"

	"github.com/kurra-dev/kurra/internal/registry"
)

// MaxMetadataExpanded bounds what a compressed repodata file may expand to
// while it is read, so a hostile upstream cannot make kurra decompress a bomb.
const MaxMetadataExpanded int64 = 1 << 30

// ErrNoPrimary means a repomd.xml names no primary file.
var ErrNoPrimary = errors.New("rpm: repomd.xml names no primary metadata")

// PrimaryLocation returns the repository-relative path of the primary file
// repomd.xml names.
func PrimaryLocation(repomd []byte) (string, error) {
	loc, _, err := primaryFile(repomd)
	return loc, err
}

// primaryFile returns the path of the primary file repomd.xml names and the
// checksum it lists for that file as stored (compressed).
func primaryFile(repomd []byte) (location string, sum checksum, err error) {
	var doc struct {
		Data []struct {
			Type     string `xml:"type,attr"`
			Checksum struct {
				Type  string `xml:"type,attr"`
				Value string `xml:",chardata"`
			} `xml:"checksum"`
			Location struct {
				Href string `xml:"href,attr"`
			} `xml:"location"`
		} `xml:"data"`
	}
	if err := xml.Unmarshal(repomd, &doc); err != nil {
		return "", checksum{}, fmt.Errorf("rpm: parse repomd.xml: %w", err)
	}
	for _, d := range doc.Data {
		if d.Type == "primary" && d.Location.Href != "" {
			if !ValidPath(d.Location.Href) {
				return "", checksum{}, fmt.Errorf("rpm: repomd.xml names an unusable primary path %q", d.Location.Href)
			}
			return d.Location.Href, newChecksum(d.Checksum.Type, d.Checksum.Value), nil
		}
	}
	return "", checksum{}, ErrNoPrimary
}

// OpenMetadata wraps r, the bytes of the repodata file called name, with the
// decompressor its extension names (gz, zst, xz, bz2; anything else is plain
// XML). What comes out is bounded by MaxMetadataExpanded.
func OpenMetadata(r io.Reader, name string) (io.ReadCloser, error) {
	return openMetadata(r, name, MaxMetadataExpanded)
}

func openMetadata(r io.Reader, name string, limit int64) (io.ReadCloser, error) {
	var out io.Reader
	var closeFn func()
	switch {
	case strings.HasSuffix(name, ".gz"):
		zr, err := gzip.NewReader(r)
		if err != nil {
			return nil, err
		}
		out, closeFn = zr, func() { _ = zr.Close() }
	case strings.HasSuffix(name, ".zst"):
		zr, err := zstd.NewReader(r, zstd.WithDecoderMaxMemory(uint64(limit))) //nolint:gosec // limit is a positive constant bound
		if err != nil {
			return nil, err
		}
		out, closeFn = zr, zr.Close
	case strings.HasSuffix(name, ".xz"):
		xr, err := xz.NewReader(r)
		if err != nil {
			return nil, err
		}
		out, closeFn = xr, func() {}
	case strings.HasSuffix(name, ".bz2"):
		out, closeFn = bzip2.NewReader(r), func() {}
	default:
		out, closeFn = r, func() {}
	}
	return &metadataReader{Reader: registry.NewBoundedReader(out, limit), closeFn: closeFn}, nil
}

type metadataReader struct {
	io.Reader
	closeFn func()
}

func (m *metadataReader) Close() error {
	m.closeFn()
	return nil
}

// PrimaryPackage is what the primary file records about one package that a
// name-based refusal needs.
type PrimaryPackage struct {
	Name      string
	Location  string
	Provides  []string
	Obsoletes []string
	// FileTime is the modification time of the package file in the repository
	// (Unix seconds), BuildTime the time the package was built. Zero when the
	// primary file gives none.
	FileTime, BuildTime int64
	// Checksum is the checksum the primary file lists for the package file;
	// the zero value when it lists none.
	Checksum checksum
}

// checksum is a checksum a repository lists: sha256 and sha512 are the ones the
// cache holds a file to. The sum is kept as the raw bytes, a third the size of
// its hex, because a repository's primary metadata lists tens of thousands.
type checksum struct {
	alg uint8 // sumSHA256, sumSHA512, or 0 for none
	sum string
}

const (
	sumSHA256 uint8 = 1
	sumSHA512 uint8 = 2
)

// newChecksum reads a <checksum type="..."> value. A type the cache does not
// hold a file to (sha, sha1, md5), or a value that is not a hash of its length,
// is the zero checksum.
func newChecksum(typ, value string) checksum {
	raw, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return checksum{}
	}
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "sha256":
		if len(raw) == 32 {
			return checksum{sumSHA256, string(raw)}
		}
	case "sha512":
		if len(raw) == 64 {
			return checksum{sumSHA512, string(raw)}
		}
	}
	return checksum{}
}

// hexes returns the checksum as hex, in the return value of its algorithm; the
// other is empty.
func (c checksum) hexes() (sha256Hex, sha512Hex string) {
	switch c.alg {
	case sumSHA256:
		return hex.EncodeToString([]byte(c.sum)), ""
	case sumSHA512:
		return "", hex.EncodeToString([]byte(c.sum))
	}
	return "", ""
}

// matches reports whether the file whose raw SHA-256 and SHA-512 are given is
// the one c lists. A zero checksum lists nothing to hold the file to, so it
// matches.
func (c checksum) matches(sha256Sum, sha512Sum []byte) bool {
	switch c.alg {
	case sumSHA256:
		return string(sha256Sum) == c.sum
	case sumSHA512:
		return string(sha512Sum) == c.sum
	}
	return true
}

// Names returns the package's own name, then what it provides, then what it
// obsoletes: every name a client can ask for and be given this package.
func (p PrimaryPackage) Names() []string {
	names := make([]string, 0, 1+len(p.Provides)+len(p.Obsoletes))
	names = append(names, p.Name)
	names = append(names, p.Provides...)
	return append(names, p.Obsoletes...)
}

type primaryEntry struct {
	Name string `xml:"name,attr"`
}

type primaryXML struct {
	Name     string `xml:"name"`
	Location struct {
		Href string `xml:"href,attr"`
	} `xml:"location"`
	Time struct {
		File  int64 `xml:"file,attr"`
		Build int64 `xml:"build,attr"`
	} `xml:"time"`
	Checksum struct {
		Type  string `xml:"type,attr"`
		Value string `xml:",chardata"`
	} `xml:"checksum"`
	Format struct {
		Provides struct {
			Entry []primaryEntry `xml:"entry"`
		} `xml:"provides"`
		Obsoletes struct {
			Entry []primaryEntry `xml:"entry"`
		} `xml:"obsoletes"`
	} `xml:"format"`
}

// ParsePrimary streams the primary.xml in r and calls visit for each package.
// It holds one package at a time, so a repository of any size parses in
// bounded memory.
func ParsePrimary(r io.Reader, visit func(PrimaryPackage)) error {
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("rpm: parse primary.xml: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "package" {
			continue
		}
		var p primaryXML
		if err := dec.DecodeElement(&p, &start); err != nil {
			return fmt.Errorf("rpm: parse primary.xml: %w", err)
		}
		pkg := PrimaryPackage{Name: p.Name, Location: p.Location.Href, FileTime: p.Time.File, BuildTime: p.Time.Build, Checksum: newChecksum(p.Checksum.Type, p.Checksum.Value)}
		for _, e := range p.Format.Provides.Entry {
			pkg.Provides = append(pkg.Provides, e.Name)
		}
		for _, e := range p.Format.Obsoletes.Entry {
			pkg.Obsoletes = append(pkg.Obsoletes, e.Name)
		}
		visit(pkg)
	}
}
