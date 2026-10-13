package rpm

import (
	"compress/bzip2"
	"compress/gzip"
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
	var doc struct {
		Data []struct {
			Type     string `xml:"type,attr"`
			Location struct {
				Href string `xml:"href,attr"`
			} `xml:"location"`
		} `xml:"data"`
	}
	if err := xml.Unmarshal(repomd, &doc); err != nil {
		return "", fmt.Errorf("rpm: parse repomd.xml: %w", err)
	}
	for _, d := range doc.Data {
		if d.Type == "primary" && d.Location.Href != "" {
			if !ValidPath(d.Location.Href) {
				return "", fmt.Errorf("rpm: repomd.xml names an unusable primary path %q", d.Location.Href)
			}
			return d.Location.Href, nil
		}
	}
	return "", ErrNoPrimary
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
		pkg := PrimaryPackage{Name: p.Name, Location: p.Location.Href, FileTime: p.Time.File, BuildTime: p.Time.Build}
		for _, e := range p.Format.Provides.Entry {
			pkg.Provides = append(pkg.Provides, e.Name)
		}
		for _, e := range p.Format.Obsoletes.Entry {
			pkg.Obsoletes = append(pkg.Obsoletes, e.Name)
		}
		visit(pkg)
	}
}
