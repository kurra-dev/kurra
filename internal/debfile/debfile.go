// Package debfile reads the control data of a binary Debian package (.deb)
// without reading its payload. A .deb is an ar archive of three members: the
// format marker debian-binary, a compressed tar holding the control file, and a
// compressed tar holding the files. Everything read is bounded, so a hostile
// upload cannot make the reader allocate or decompress without limit.
// https://manpages.debian.org/deb.5 describes the format.
package debfile

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// ErrInvalid wraps every rejection of a malformed or hostile package.
var ErrInvalid = errors.New("invalid deb")

// ErrUnsupportedType is returned for an installer or debug-symbol package
// (udeb, ddeb), which kurra does not host.
var ErrUnsupportedType = errors.New("unsupported package type")

// Bounds on what is read from an upload.
const (
	// maxControlArchive bounds the compressed control tar member.
	maxControlArchive = 4 << 20
	// maxControlTar bounds the control tar once decompressed.
	maxControlTar = 16 << 20
	// MaxControlBytes bounds the control file itself.
	MaxControlBytes = 1 << 20
	maxMembers      = 16
	maxTarEntries   = 1024
	maxFields       = 128
	arHeaderSize    = 60
)

// Field is one control field. Value is the text after the colon, with any
// continuation lines kept after a newline (each starting with a space), and
// no trailing whitespace.
type Field struct {
	Name  string
	Value string
}

// Package is what is read from a .deb.
type Package struct {
	Name         string
	Architecture string
	// Version is the Version field as written, epoch included.
	Version string
	// Epoch is the epoch of Version, 0 when it has none.
	Epoch int
	// FileVersion is Version without the epoch, the form a .deb's file name
	// carries.
	FileVersion string
	// Source is the name of the source package: the Source field's name, or
	// the package's own name when the field is absent.
	Source string
	// Fields is the control paragraph in its original order, without the
	// fields a repository index computes itself (Filename, Size and the
	// checksums).
	Fields []Field
}

// Control renders Fields as one control paragraph, ending in a newline.
func (p *Package) Control() string {
	var b strings.Builder
	for _, f := range p.Fields {
		b.WriteString(f.Name)
		b.WriteString(": ")
		b.WriteString(f.Value)
		b.WriteByte('\n')
	}
	return b.String()
}

// computedFields are filled in by a repository index and so are never taken
// from the package's own control file.
var computedFields = map[string]bool{
	"filename": true, "size": true, "md5sum": true, "sha1": true, "sha256": true, "sha512": true,
}

var (
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	archPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	fieldName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	upstreamRE     = regexp.MustCompile(`^[0-9][0-9A-Za-z.+~-]*$`)
	revisionRE     = regexp.MustCompile(`^[0-9A-Za-z.+~]+$`)
	epochRE        = regexp.MustCompile(`^[0-9]{1,9}$`)
	requiredFields = []string{"Package", "Version", "Architecture", "Maintainer", "Description"}
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Parse reads the control data of the .deb of the given size.
func Parse(r io.ReaderAt, size int64) (*Package, error) {
	control, err := readControlFile(r, size)
	if err != nil {
		return nil, err
	}
	return ParseControl(control)
}

// ParseControl reads one control paragraph, as found in a .deb's control
// file, and checks the fields a binary package needs.
func ParseControl(data []byte) (*Package, error) {
	fields, err := parseFields(data)
	if err != nil {
		return nil, err
	}
	get := func(name string) (string, bool) {
		for _, f := range fields {
			if strings.EqualFold(f.Name, name) {
				return f.Value, true
			}
		}
		return "", false
	}
	for _, name := range requiredFields {
		if v, ok := get(name); !ok || strings.TrimSpace(v) == "" {
			return nil, invalid("the control file has no %s field", name)
		}
	}
	if t, _ := get("Package-Type"); t != "" {
		switch strings.ToLower(t) {
		case "deb":
		case "udeb", "ddeb":
			return nil, fmt.Errorf("%w: %s packages are not hosted", ErrUnsupportedType, t)
		default:
			return nil, invalid("unknown Package-Type %q", t)
		}
	}

	p := &Package{}
	p.Name, _ = get("Package")
	p.Version, _ = get("Version")
	p.Architecture, _ = get("Architecture")
	if !namePattern.MatchString(p.Name) || len(p.Name) > 100 {
		return nil, invalid("package name %s is not valid", quote(p.Name))
	}
	if !archPattern.MatchString(p.Architecture) || p.Architecture == "any" || p.Architecture == "source" {
		return nil, invalid("architecture %s is not valid for a binary package", quote(p.Architecture))
	}
	if p.Epoch, p.FileVersion, err = splitVersion(p.Version); err != nil {
		return nil, err
	}
	p.Source = p.Name
	if s, ok := get("Source"); ok {
		name, _, _ := strings.Cut(strings.TrimSpace(s), " ")
		if !namePattern.MatchString(name) {
			return nil, invalid("source package name %s is not valid", quote(name))
		}
		p.Source = name
	}
	for _, f := range fields {
		if !computedFields[strings.ToLower(f.Name)] {
			p.Fields = append(p.Fields, f)
		}
	}
	return p, nil
}

func quote(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strconv.Quote(s)
}

// splitVersion checks a Debian version and returns its epoch and the rest.
// https://www.debian.org/doc/debian-policy/ch-controlfields.html#version
func splitVersion(v string) (epoch int, rest string, err error) {
	if len(v) > 128 {
		return 0, "", invalid("version is too long")
	}
	rest = v
	if e, after, ok := strings.Cut(v, ":"); ok {
		if !epochRE.MatchString(e) {
			return 0, "", invalid("version %s has an invalid epoch", quote(v))
		}
		epoch, _ = strconv.Atoi(e)
		rest = after
	}
	upstream := rest
	if i := strings.LastIndex(rest, "-"); i >= 0 {
		upstream = rest[:i]
		if !revisionRE.MatchString(rest[i+1:]) {
			return 0, "", invalid("version %s has an invalid revision", quote(v))
		}
	}
	// Policy allows a colon inside the upstream version only after an epoch;
	// kurra refuses it altogether, since a file name cannot carry it.
	if !upstreamRE.MatchString(upstream) {
		return 0, "", invalid("version %s is not a Debian version", quote(v))
	}
	return epoch, rest, nil
}

// parseFields reads one control paragraph.
func parseFields(data []byte) ([]Field, error) {
	if len(data) > MaxControlBytes {
		return nil, invalid("control file is larger than %d bytes", MaxControlBytes)
	}
	if !utf8.Valid(data) || bytes.ContainsAny(data, "\x00\r") {
		return nil, invalid("control file is not UTF-8 text with Unix line endings")
	}
	text := strings.TrimRight(string(data), "\n")
	var fields []Field
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case line == "" || strings.TrimSpace(line) == "":
			return nil, invalid("the control file has a blank line: it must be a single paragraph")
		case line[0] == ' ' || line[0] == '\t':
			if len(fields) == 0 {
				return nil, invalid("the control file starts with a continuation line")
			}
			last := &fields[len(fields)-1]
			last.Value += "\n" + strings.TrimRight(line, " \t")
		case line[0] == '#':
			return nil, invalid("the control file has a comment line")
		default:
			name, value, ok := strings.Cut(line, ":")
			if !ok || !fieldName.MatchString(name) {
				return nil, invalid("control line %s is not a field", quote(line))
			}
			key := strings.ToLower(name)
			if seen[key] {
				return nil, invalid("the control file repeats the %s field", name)
			}
			seen[key] = true
			if len(fields) == maxFields {
				return nil, invalid("the control file has more than %d fields", maxFields)
			}
			fields = append(fields, Field{Name: name, Value: strings.TrimSpace(value)})
		}
	}
	if len(fields) == 0 {
		return nil, invalid("the control file is empty")
	}
	// A continuation line that begins with a tab is written back with a space,
	// so every continuation line of the rendered paragraph starts the same way.
	for i := range fields {
		lines := strings.Split(fields[i].Value, "\n")
		for j := 1; j < len(lines); j++ {
			if lines[j][0] == '\t' {
				lines[j] = " " + lines[j][1:]
			}
		}
		fields[i].Value = strings.Join(lines, "\n")
	}
	return fields, nil
}

// readControlFile finds the control tar member of the ar archive and returns
// the control file inside it.
func readControlFile(r io.ReaderAt, size int64) ([]byte, error) {
	const magic = "!<arch>\n"
	if size < int64(len(magic)+arHeaderSize) {
		return nil, invalid("not an ar archive")
	}
	head := make([]byte, len(magic))
	if _, err := r.ReadAt(head, 0); err != nil || string(head) != magic {
		return nil, invalid("not an ar archive")
	}

	var (
		controlName      string
		controlOff       int64
		controlSize      int64
		haveData, haveBF bool
	)
	off := int64(len(magic))
	for n := 0; off < size; n++ {
		if n >= maxMembers {
			return nil, invalid("the archive has more than %d members", maxMembers)
		}
		if size-off < arHeaderSize {
			return nil, invalid("the archive ends inside a member header")
		}
		hdr := make([]byte, arHeaderSize)
		if _, err := r.ReadAt(hdr, off); err != nil {
			return nil, invalid("the archive cannot be read")
		}
		if hdr[58] != '`' || hdr[59] != '\n' {
			return nil, invalid("bad member header")
		}
		name := strings.TrimRight(strings.TrimRight(string(hdr[:16]), " "), "/")
		memberSize, err := strconv.ParseInt(strings.TrimSpace(string(hdr[48:58])), 10, 64)
		if err != nil || memberSize < 0 {
			return nil, invalid("bad member size")
		}
		dataOff := off + arHeaderSize
		if memberSize > size-dataOff {
			return nil, invalid("member %s is larger than the archive", quote(name))
		}

		switch {
		case n == 0:
			if name != "debian-binary" {
				return nil, invalid("the first member is %s, not debian-binary", quote(name))
			}
			if memberSize > 16 {
				return nil, invalid("debian-binary is too large")
			}
			marker := make([]byte, memberSize)
			if _, err := r.ReadAt(marker, dataOff); err != nil && !errors.Is(err, io.EOF) {
				return nil, invalid("the archive cannot be read")
			}
			if !bytes.HasPrefix(marker, []byte("2.")) {
				return nil, invalid("unsupported package format version %s", quote(strings.TrimSpace(string(marker))))
			}
			haveBF = true
		case strings.HasPrefix(name, "control.tar"):
			if controlName != "" {
				return nil, invalid("the archive has two control members")
			}
			controlName, controlOff, controlSize = name, dataOff, memberSize
		case strings.HasPrefix(name, "data.tar"):
			if haveData {
				return nil, invalid("the archive has two data members")
			}
			haveData = true
		}
		off = dataOff + memberSize
		if memberSize%2 == 1 {
			off++
		}
	}
	switch {
	case !haveBF:
		return nil, invalid("no debian-binary member")
	case controlName == "":
		return nil, invalid("no control archive")
	case !haveData:
		return nil, invalid("no data archive")
	case controlSize > maxControlArchive:
		return nil, invalid("the control archive is larger than %d bytes", maxControlArchive)
	}

	raw := io.NewSectionReader(r, controlOff, controlSize)
	dec, err := decompressor(controlName, raw)
	if err != nil {
		return nil, invalid("the control archive cannot be decompressed: %v", err)
	}
	if c, ok := dec.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	return controlFromTar(&boundedReader{r: dec, left: maxControlTar})
}

// boundedReader fails, rather than ends, once more than left bytes are read.
type boundedReader struct {
	r    io.Reader
	left int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.left <= 0 {
		// A reader at its natural end reports that at the next read.
		var one [1]byte
		if n, _ := b.r.Read(one[:]); n > 0 {
			return 0, invalid("the control archive expands to more than %d bytes", maxControlTar)
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

func decompressor(member string, r io.Reader) (io.Reader, error) {
	switch strings.TrimPrefix(member, "control.tar") {
	case "":
		return r, nil
	case ".gz":
		return gzip.NewReader(r)
	case ".xz":
		return xz.NewReader(r)
	case ".bz2":
		return bzip2.NewReader(r), nil
	case ".zst":
		d, err := zstd.NewReader(r, zstd.WithDecoderMaxMemory(256<<20), zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		return zstdCloser{d}, nil
	}
	return nil, fmt.Errorf("unsupported compression %s", quote(member))
}

type zstdCloser struct{ *zstd.Decoder }

func (z zstdCloser) Close() error { z.Decoder.Close(); return nil }

// controlFromTar returns the file named control from a tar stream. dpkg
// unpacks the whole archive and reads the file left on disk, so the archive is
// read to its end: a second control file, or a link something could be
// written through, would let dpkg read another file than this one.
func controlFromTar(r io.Reader) ([]byte, error) {
	tr := tar.NewReader(r)
	var control []byte
	found := false
	for n := 0; ; n++ {
		if n >= maxTarEntries {
			return nil, invalid("the control archive has more than %d entries", maxTarEntries)
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if !found {
				return nil, invalid("the control archive has no control file")
			}
			return control, nil
		}
		if err != nil {
			var inv error
			if errors.Is(err, ErrInvalid) {
				inv = err
			} else {
				inv = invalid("the control archive cannot be read: %v", err)
			}
			return nil, inv
		}
		if h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink {
			return nil, invalid("the control archive has a link")
		}
		// Unpacking drops a leading slash.
		if path.Clean("/"+h.Name) != "/control" {
			continue
		}
		if found {
			return nil, invalid("the control archive has two control files")
		}
		if h.Typeflag != tar.TypeReg {
			return nil, invalid("control is not a regular file")
		}
		if h.Size > MaxControlBytes {
			return nil, invalid("control file is larger than %d bytes", MaxControlBytes)
		}
		control, err = io.ReadAll(io.LimitReader(tr, MaxControlBytes+1))
		if err != nil {
			return nil, invalid("the control file cannot be read: %v", err)
		}
		found = true
	}
}
