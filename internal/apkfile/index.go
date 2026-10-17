package apkfile

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kurra-dev/kurra/internal/apkversion"
)

const (
	maxIndexEntries = 1_000_000
	maxIndexLine    = 4 << 20
)

// IndexEntry is one package stanza of an APKINDEX.
type IndexEntry struct {
	Checksum         string   // C: "Q1" + base64(sha1(control segment))
	Name             string   // P
	Version          string   // V
	Arch             string   // A
	Size             int64    // S: size of the .apk file
	InstalledSize    int64    // I
	Description      string   // T
	URL              string   // U
	License          string   // L
	Origin           string   // o
	Maintainer       string   // m
	BuildTime        int64    // t
	Commit           string   // c
	Depends          []string // D
	Provides         []string // p
	InstallIf        []string // i
	ProviderPriority int      // k
}

// IndexEntry derives the index stanza of the package. fileSize is the size of
// the whole .apk file.
func (p *Package) IndexEntry(fileSize int64) IndexEntry {
	var installIf []string
	for _, l := range p.Info.InstallIf {
		installIf = append(installIf, strings.Fields(l)...)
	}
	return IndexEntry{
		Checksum:         p.IndexChecksum(),
		Name:             p.Info.Name,
		Version:          p.Info.Version,
		Arch:             p.Info.Arch,
		Size:             fileSize,
		InstalledSize:    p.Info.Size,
		Description:      p.Info.Description,
		URL:              p.Info.URL,
		License:          p.Info.License,
		Origin:           p.Info.Origin,
		Maintainer:       p.Info.Maintainer,
		BuildTime:        p.Info.BuildDate,
		Commit:           p.Info.Commit,
		Depends:          p.Info.Depends,
		Provides:         p.Info.Provides,
		InstallIf:        installIf,
		ProviderPriority: p.Info.ProviderPriority,
	}
}

// Index is a parsed APKINDEX.tar.gz.
type Index struct {
	Entries     []IndexEntry
	Description string
	// Signature is nil for an unsigned index.
	Signature *Signature
	// ContentRaw is the exact compressed bytes of the content segment, which
	// the signature covers.
	ContentRaw []byte
}

// SignedBytes returns the bytes the index signature covers.
func (x *Index) SignedBytes() []byte { return x.ContentRaw }

func indexLimits() limits {
	return limits{raw: maxIndexRaw, tar: maxIndexTar, file: func(name string) int64 {
		switch {
		case name == "APKINDEX":
			return MaxIndexTextBytes
		case name == "DESCRIPTION":
			return maxDescription
		case strings.HasPrefix(name, sigPrefix):
			return maxSignature
		}
		return 0
	}}
}

// IndexSegments is an APKINDEX.tar.gz split into its signature and its content
// segment, with the entries of the index left unparsed.
type IndexSegments struct {
	// Signature is nil for an unsigned index.
	Signature *Signature
	// ContentRaw is the exact compressed bytes of the content segment, which
	// the signature covers.
	ContentRaw []byte
	// Text is the APKINDEX file of the content segment; Description is its
	// DESCRIPTION file, empty if it has none.
	Text        []byte
	Description string
}

// SignedBytes returns the bytes the index signature covers.
func (s *IndexSegments) SignedBytes() []byte { return s.ContentRaw }

// ReadIndexSegments reads the structure of an APKINDEX.tar.gz without judging
// its entries, so it serves an index a mirror relays as well as one kurra
// writes: a real repository's index holds entries ParseIndexText refuses.
func ReadIndexSegments(r io.Reader) (*IndexSegments, error) {
	sr := newSegReader(r)
	seg, err := sr.next(indexLimits())
	if err == io.EOF {
		return nil, invalid("empty index")
	}
	if err != nil {
		return nil, err
	}
	sig, err := seg.signature()
	if err != nil {
		return nil, err
	}
	if sig != nil {
		if seg, err = sr.next(indexLimits()); err != nil {
			if err == io.EOF {
				return nil, invalid("no content segment after the signature")
			}
			return nil, err
		}
		if again, err := seg.signature(); err != nil || again != nil {
			return nil, invalid("content segment holds a signature")
		}
	}
	if _, err := sr.next(indexLimits()); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, invalid("unexpected segment after the index")
	}
	text, ok := seg.file("APKINDEX")
	if !ok {
		return nil, invalid("no APKINDEX in the index")
	}
	desc, _ := seg.file("DESCRIPTION")
	return &IndexSegments{
		Signature:   sig,
		ContentRaw:  seg.raw,
		Text:        text,
		Description: strings.TrimRight(string(desc), "\n"),
	}, nil
}

// ParseIndex reads an APKINDEX.tar.gz.
func ParseIndex(r io.Reader) (*Index, error) {
	segs, err := ReadIndexSegments(r)
	if err != nil {
		return nil, err
	}
	entries, err := ParseIndexText(segs.Text)
	if err != nil {
		return nil, err
	}
	return &Index{
		Entries:     entries,
		Description: segs.Description,
		Signature:   segs.Signature,
		ContentRaw:  segs.ContentRaw,
	}, nil
}

// ParseIndexText parses the APKINDEX file: stanzas of "X:value" lines
// separated by blank lines. Fields kurra does not model are dropped.
func ParseIndexText(b []byte) ([]IndexEntry, error) {
	if !utf8.Valid(b) {
		return nil, invalid("APKINDEX is not text")
	}
	var (
		entries []IndexEntry
		cur     IndexEntry
		have    bool
	)
	flush := func() error {
		if !have {
			return nil
		}
		if !ValidName(cur.Name) || !apkversion.Valid(cur.Version) || (cur.Arch != "" && !ValidArch(cur.Arch)) {
			return invalid("bad index entry %q %q %q", cur.Name, cur.Version, cur.Arch)
		}
		if len(entries) >= maxIndexEntries {
			return invalid("too many index entries")
		}
		entries = append(entries, cur)
		cur, have = IndexEntry{}, false
		return nil
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), maxIndexLine)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		if len(line) < 2 || line[1] != ':' {
			return nil, invalid("malformed index line %q", truncate(line))
		}
		have = true
		v := line[2:]
		var err error
		switch line[0] {
		case 'C':
			cur.Checksum = v
		case 'P':
			cur.Name = v
		case 'V':
			cur.Version = v
		case 'A':
			cur.Arch = v
		case 'S':
			cur.Size, err = parseNonNeg(v)
		case 'I':
			cur.InstalledSize, err = parseNonNeg(v)
		case 'T':
			cur.Description = v
		case 'U':
			cur.URL = v
		case 'L':
			cur.License = v
		case 'o':
			cur.Origin = v
		case 'm':
			cur.Maintainer = v
		case 't':
			cur.BuildTime, err = parseNonNeg(v)
		case 'c':
			cur.Commit = v
		case 'D':
			cur.Depends = strings.Fields(v)
		case 'p':
			cur.Provides = strings.Fields(v)
		case 'i':
			cur.InstallIf = strings.Fields(v)
		case 'k':
			var n int64
			n, err = strconv.ParseInt(v, 10, 32)
			cur.ProviderPriority = int(n)
		}
		if err != nil {
			return nil, invalid("bad index field %c: %q", line[0], truncate(v))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, invalid("APKINDEX: %v", err)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return entries, nil
}

func parseNonNeg(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err == nil && n < 0 {
		err = strconv.ErrRange
	}
	return n, err
}

func truncate(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

func sortEntries(in []IndexEntry) []IndexEntry {
	out := append([]IndexEntry(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if c := apkversion.Compare(a.Version, b.Version); c != 0 {
			return c < 0
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		if a.Arch != b.Arch {
			return a.Arch < b.Arch
		}
		return a.Checksum < b.Checksum
	})
	return out
}

func (e *IndexEntry) validate() error {
	if !ValidName(e.Name) || !apkversion.Valid(e.Version) || (e.Arch != "" && !ValidArch(e.Arch)) {
		return invalid("bad index entry %q %q %q", e.Name, e.Version, e.Arch)
	}
	if e.Checksum == "" {
		return invalid("index entry %s-%s has no checksum", e.Name, e.Version)
	}
	return e.validateFields()
}

// Validate reports whether the entry can be written to an index.
func (e *IndexEntry) Validate() error { return e.validate() }

// validateFields checks the free-text fields and dependency lists, the part
// of an entry that comes from a package's metadata. Upload and index
// generation share it, so a package accepted at upload always indexes.
func (e *IndexEntry) validateFields() error {
	for _, s := range e.textFields() {
		if strings.ContainsAny(s, "\r\n") {
			return invalid("package %s-%s has a line break in a field", e.Name, e.Version)
		}
	}
	for _, l := range [][]string{e.Depends, e.Provides, e.InstallIf} {
		for _, s := range l {
			if s == "" || strings.ContainsAny(s, " \t\r\n") {
				return invalid("package %s-%s has a bad dependency item %q", e.Name, e.Version, s)
			}
		}
	}
	return nil
}

func (e *IndexEntry) textFields() []string {
	return []string{e.Checksum, e.Description, e.URL, e.License, e.Origin, e.Maintainer, e.Commit}
}

func writeEntry(b *strings.Builder, e IndexEntry) {
	put := func(k byte, v string) {
		if v != "" {
			b.WriteByte(k)
			b.WriteByte(':')
			b.WriteString(v)
			b.WriteByte('\n')
		}
	}
	num := func(k byte, n int64) {
		if n > 0 {
			put(k, strconv.FormatInt(n, 10))
		}
	}
	put('C', e.Checksum)
	put('P', e.Name)
	put('V', e.Version)
	put('A', e.Arch)
	num('S', e.Size)
	num('I', e.InstalledSize)
	put('T', e.Description)
	put('U', e.URL)
	put('L', e.License)
	put('o', e.Origin)
	put('m', e.Maintainer)
	num('t', e.BuildTime)
	put('c', e.Commit)
	put('D', strings.Join(e.Depends, " "))
	put('p', strings.Join(e.Provides, " "))
	put('i', strings.Join(e.InstallIf, " "))
	num('k', int64(e.ProviderPriority))
	b.WriteByte('\n')
}

// gzipTar writes files as one gzip member holding a tar, byte-for-byte
// reproducible for the same input. A tar left open (end blocks omitted) is how
// signature segments are written so they concatenate with what follows.
func gzipTar(files []file, closeTar bool) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(zw)
	for _, f := range files {
		h := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     f.Name,
			Mode:     0o644,
			Size:     int64(len(f.Data)),
			ModTime:  time.Unix(0, 0),
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if closeTar {
		err = tw.Close()
	} else {
		err = tw.Flush()
	}
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteIndex renders the unsigned content segment of an APKINDEX.tar.gz:
// entries sorted by name, version, arch, then APKINDEX and DESCRIPTION.
// The output is deterministic, so a signature over it stays valid.
func WriteIndex(entries []IndexEntry, description string) ([]byte, error) {
	var b strings.Builder
	for _, e := range sortEntries(entries) {
		if err := e.validate(); err != nil {
			return nil, err
		}
		writeEntry(&b, e)
	}
	if strings.ContainsRune(description, 0) || !utf8.ValidString(description) || len(description) > maxDescription {
		return nil, invalid("bad index description")
	}
	files := []file{{Name: "APKINDEX", Data: []byte(b.String())}}
	if description != "" {
		files = append(files, file{Name: "DESCRIPTION", Data: []byte(description + "\n")})
	}
	return gzipTar(files, true)
}

// BuildSignatureSegment renders a signature segment holding sig as
// .SIGN.RSA.<keyName> (sha1) or .SIGN.RSA256.<keyName> (sha256).
func BuildSignatureSegment(keyName string, algo HashAlgo, sig []byte) ([]byte, error) {
	if !validKeyName(keyName) {
		return nil, invalid("bad signature key name %q", keyName)
	}
	if len(sig) == 0 || len(sig) > maxSignature {
		return nil, invalid("bad signature length %d", len(sig))
	}
	var name string
	switch algo {
	case AlgoSHA1:
		name = sigPrefixRSA + keyName
	case AlgoSHA256:
		name = sigPrefixRSA256 + keyName
	default:
		return nil, invalid("unsupported signature algorithm %q", algo)
	}
	return gzipTar([]file{{Name: name, Data: sig}}, false)
}

// AssembleSignedIndex joins a signature segment and a content segment into an
// APKINDEX.tar.gz.
func AssembleSignedIndex(sigSegment, contentSegment []byte) []byte {
	out := make([]byte, 0, len(sigSegment)+len(contentSegment))
	out = append(out, sigSegment...)
	return append(out, contentSegment...)
}
