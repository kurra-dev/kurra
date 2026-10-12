// Package apkfile reads Alpine packages (.apk, apk-tools v2) and package
// indexes (APKINDEX.tar.gz) without reading a package's payload. A v2 file is
// a run of concatenated gzip members, each holding a tar: an optional signature
// segment (.SIGN.RSA.<key>), the control segment (.PKGINFO) and the data
// segment. An index is an optional signature segment followed by one segment
// holding APKINDEX and DESCRIPTION. Everything read is bounded, so a hostile
// upload cannot make the reader allocate or decompress without limit.
package apkfile

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto"
	"crypto/sha1" //nolint:gosec // the apk index identifies packages by SHA-1
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrInvalid wraps every rejection of a malformed or hostile file.
var ErrInvalid = errors.New("invalid apk")

// Bounds on what is read.
const (
	// maxControlRaw bounds the compressed control or signature segment.
	maxControlRaw = 4 << 20
	// maxControlTar bounds a control segment once decompressed.
	maxControlTar = 16 << 20
	// MaxPkgInfoBytes bounds .PKGINFO itself.
	MaxPkgInfoBytes = 1 << 20
	// maxIndexRaw bounds the compressed index content segment.
	maxIndexRaw = 64 << 20
	// maxIndexTar bounds an index segment once decompressed.
	maxIndexTar = 320 << 20
	// MaxIndexTextBytes bounds the APKINDEX text.
	MaxIndexTextBytes = 256 << 20
	maxDescription    = 64 << 10
	maxSignature      = 64 << 10
	maxTarEntries     = 4096
)

// HashAlgo names the digest a signature is made over.
type HashAlgo string

const (
	AlgoSHA1   HashAlgo = "sha1"
	AlgoSHA256 HashAlgo = "sha256"
)

// Hash returns the crypto hash, 0 for an unknown algorithm.
func (a HashAlgo) Hash() crypto.Hash {
	switch a {
	case AlgoSHA1:
		return crypto.SHA1
	case AlgoSHA256:
		return crypto.SHA256
	}
	return 0
}

// Sum digests b with the algorithm, nil for an unknown one.
func (a HashAlgo) Sum(b []byte) []byte {
	switch a {
	case AlgoSHA1:
		s := sha1.Sum(b) //nolint:gosec // signature algorithm defined by the format // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		return s[:]
	case AlgoSHA256:
		s := sha256.Sum256(b)
		return s[:]
	}
	return nil
}

// Signature is a parsed signature segment. The signature covers the raw bytes
// of the segment that follows it.
type Signature struct {
	KeyName string
	Algo    HashAlgo
	Sig     []byte
}

const (
	sigPrefix       = ".SIGN."
	sigPrefixRSA    = ".SIGN.RSA."
	sigPrefixRSA256 = ".SIGN.RSA256."
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// parseSignatureEntry builds a Signature from a tar entry name and body.
func parseSignatureEntry(name string, body []byte) (*Signature, error) {
	var s Signature
	switch {
	case strings.HasPrefix(name, sigPrefixRSA256):
		s.Algo, s.KeyName = AlgoSHA256, name[len(sigPrefixRSA256):]
	case strings.HasPrefix(name, sigPrefixRSA):
		s.Algo, s.KeyName = AlgoSHA1, name[len(sigPrefixRSA):]
	default:
		return nil, invalid("unsupported signature type %q", name)
	}
	if !validKeyName(s.KeyName) {
		return nil, invalid("bad signature key name %q", s.KeyName)
	}
	if len(body) == 0 {
		return nil, invalid("empty signature")
	}
	s.Sig = body
	return &s, nil
}

func validKeyName(k string) bool {
	if k == "" || len(k) > 200 || strings.ContainsAny(k, "/\\") {
		return false
	}
	for _, r := range k {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

type file struct {
	Name string
	Data []byte
}

type segment struct {
	raw   []byte
	files []file
}

func (s *segment) signature() (*Signature, error) {
	var sig *Signature
	for _, f := range s.files {
		if !strings.HasPrefix(f.Name, sigPrefix) {
			continue
		}
		if sig != nil {
			return nil, invalid("more than one signature")
		}
		var err error
		if sig, err = parseSignatureEntry(f.Name, f.Data); err != nil {
			return nil, err
		}
	}
	return sig, nil
}

func (s *segment) file(name string) ([]byte, bool) {
	for _, f := range s.files {
		if f.Name == name {
			return f.Data, true
		}
	}
	return nil, false
}

type limits struct {
	raw, tar int64
	// file returns the size cap for a wanted entry, 0 to skip it.
	file func(name string) int64
}

var errTooLarge = errors.New("segment too large")

// segReader reads gzip members from a stream without over-reading, and can
// record the raw bytes of the member being read.
type segReader struct {
	br  *bufio.Reader
	n   int64
	rec bool
	buf []byte
	max int64
	big bool
}

func newSegReader(r io.Reader) *segReader {
	return &segReader{br: bufio.NewReaderSize(r, 64<<10)}
}

func (s *segReader) add(p []byte) bool {
	s.n += int64(len(p))
	if !s.rec {
		return true
	}
	if int64(len(s.buf))+int64(len(p)) > s.max {
		s.big = true
		return false
	}
	s.buf = append(s.buf, p...)
	return true
}

func (s *segReader) Read(p []byte) (int, error) {
	n, err := s.br.Read(p)
	if !s.add(p[:n]) {
		return 0, errTooLarge
	}
	return n, err
}

func (s *segReader) ReadByte() (byte, error) {
	b, err := s.br.ReadByte()
	if err == nil && !s.add([]byte{b}) {
		return 0, errTooLarge
	}
	return b, err
}

// capReader fails once more than n bytes have been read.
type capReader struct {
	r io.Reader
	n int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.n <= 0 {
		return 0, errTooLarge
	}
	if int64(len(p)) > c.n {
		p = p[:c.n]
	}
	n, err := c.r.Read(p)
	c.n -= int64(n)
	return n, err
}

// next reads the next gzip member as a tar and returns its raw bytes and the
// wanted entries. It returns io.EOF when the stream has no more members.
func (s *segReader) next(l limits) (*segment, error) {
	s.buf, s.rec, s.big, s.max = nil, true, false, l.raw
	defer func() { s.rec = false }()

	zr, err := gzip.NewReader(s)
	if err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		return nil, invalid("gzip: %v", err)
	}
	defer func() { _ = zr.Close() }()
	zr.Multistream(false)

	body := &capReader{r: zr, n: l.tar}
	tr := tar.NewReader(body)
	seg := &segment{}
	for i := 0; ; i++ {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalid("tar: %v", err)
		}
		if i >= maxTarEntries {
			return nil, invalid("too many tar entries")
		}
		limit := l.file(h.Name)
		if limit == 0 || (h.Typeflag != tar.TypeReg) {
			continue
		}
		if h.Size > limit {
			return nil, invalid("%s is too large", h.Name)
		}
		data := make([]byte, h.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return nil, invalid("tar: %v", err)
		}
		seg.files = append(seg.files, file{Name: h.Name, Data: data})
	}
	// Finish the member so its checksum is verified and the next one starts clean.
	if _, err := io.Copy(io.Discard, body); err != nil {
		return nil, invalid("gzip: %v", err)
	}
	if s.big {
		return nil, invalid("segment too large")
	}
	seg.raw = s.buf
	return seg, nil
}

// Package is what is read from a .apk.
type Package struct {
	Info PkgInfo
	// Signature is nil for an unsigned package.
	Signature *Signature
	// ControlRaw is the exact compressed bytes of the control segment.
	ControlRaw    []byte
	ControlSHA1   [sha1.Size]byte
	ControlSHA256 [sha256.Size]byte
	// ControlEnd is the offset in the file where the data segment begins.
	ControlEnd int64
}

// SignedBytes returns the bytes a package signature covers.
func (p *Package) SignedBytes() []byte { return p.ControlRaw }

// IndexChecksum returns the C: value of the package's index entry:
// "Q1" and the base64 SHA-1 of the control segment.
func (p *Package) IndexChecksum() string {
	return "Q1" + base64.StdEncoding.EncodeToString(p.ControlSHA1[:])
}

func controlLimits() limits {
	return limits{raw: maxControlRaw, tar: maxControlTar, file: func(name string) int64 {
		switch {
		case name == ".PKGINFO":
			return MaxPkgInfoBytes
		case strings.HasPrefix(name, sigPrefix):
			return maxSignature
		}
		return 0
	}}
}

// Parse reads the signature and control segments of a .apk. It stops after the
// control segment, so the data segment is neither read nor validated.
func Parse(r io.Reader) (*Package, error) {
	sr := newSegReader(r)
	seg, err := sr.next(controlLimits())
	if err == io.EOF {
		return nil, invalid("empty file")
	}
	if err != nil {
		return nil, err
	}
	sig, err := seg.signature()
	if err != nil {
		return nil, err
	}
	if sig != nil {
		if seg, err = sr.next(controlLimits()); err != nil {
			if err == io.EOF {
				return nil, invalid("no control segment after the signature")
			}
			return nil, err
		}
		if again, err := seg.signature(); err != nil || again != nil {
			return nil, invalid("control segment holds a signature")
		}
	}
	pkginfo, ok := seg.file(".PKGINFO")
	if !ok {
		return nil, invalid("no .PKGINFO in the control segment")
	}
	info, err := ParsePkgInfo(pkginfo)
	if err != nil {
		return nil, err
	}
	return &Package{
		Info:          *info,
		Signature:     sig,
		ControlRaw:    seg.raw,
		ControlSHA1:   sha1.Sum(seg.raw), //nolint:gosec // C: field is SHA-1 by definition // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		ControlSHA256: sha256.Sum256(seg.raw),
		ControlEnd:    sr.n,
	}, nil
}
