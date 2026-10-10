package nuget

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
)

// The signature of a NuGet package is a file inside it. The hash it covers is
// not of the file as served but of the package as it was before the signature
// was added, so the signature entry has to be taken out again to check it.
// https://learn.microsoft.com/en-us/nuget/reference/signed-packages-reference
const signatureEntry = ".signature.p7s"

// ErrNoSignature is returned for a package that carries no signature file.
var ErrNoSignature = errors.New("nuget: package has no signature")

// errLayout is returned for a zip whose layout the signed hash cannot be
// rebuilt from: zip64, a signature that is not the last entry, or a data
// descriptor.
var errLayout = errors.New("nuget: unsupported package layout")

const (
	sigEOCD  = 0x06054b50
	sigCD    = 0x02014b50
	sigLocal = 0x04034b50

	eocdFixed   = 22
	cdFixed     = 46
	localFixed  = 30
	maxComment  = 0xFFFF
	maxCDBytes  = 64 << 20
	maxSigBytes = 1 << 20
)

// signedPackage is a .nupkg with its signature entry located.
type signedPackage struct {
	r    io.ReaderAt
	size int64

	eocd    []byte // the whole end-of-central-directory record, comment included
	eocdOff int64
	cdOff   int64
	cd      []byte

	// sigHdr and sigLen are where the signature's central-directory header sits
	// within cd; localOff is where its local entry starts.
	sigHdr, sigLen int
	localOff       int64
	signature      []byte
}

func le16(b []byte) int { return int(binary.LittleEndian.Uint16(b)) }
func le32(b []byte) int64 {
	return int64(binary.LittleEndian.Uint32(b))
}

// openSignedPackage finds the signature entry of the package in r.
func openSignedPackage(r io.ReaderAt, size int64) (*signedPackage, error) {
	p := &signedPackage{r: r, size: size}
	if err := p.readEOCD(); err != nil {
		return nil, err
	}
	if err := p.readCentralDirectory(); err != nil {
		return nil, err
	}
	if err := p.locateSignature(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *signedPackage) readEOCD() error {
	window := int64(eocdFixed + maxComment)
	if p.size < eocdFixed {
		return fmt.Errorf("%w: too small to be a package", errLayout)
	}
	if window > p.size {
		window = p.size
	}
	buf := make([]byte, window)
	if _, err := p.r.ReadAt(buf, p.size-window); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for i := len(buf) - eocdFixed; i >= 0; i-- {
		if le32(buf[i:]) != sigEOCD {
			continue
		}
		if i+eocdFixed+le16(buf[i+20:]) != len(buf) {
			continue // a signature-looking sequence inside the comment
		}
		p.eocd = buf[i:]
		p.eocdOff = p.size - int64(len(buf)-i)
		return nil
	}
	return fmt.Errorf("%w: no end of central directory", errLayout)
}

func (p *signedPackage) readCentralDirectory() error {
	entries, total := le16(p.eocd[8:]), le16(p.eocd[10:])
	cdSize, cdOff := le32(p.eocd[12:]), le32(p.eocd[16:])
	if entries == 0xFFFF || total == 0xFFFF || cdSize == 0xFFFFFFFF || cdOff == 0xFFFFFFFF {
		return fmt.Errorf("%w: zip64", errLayout)
	}
	if cdSize > maxCDBytes || cdOff+cdSize > p.eocdOff {
		return fmt.Errorf("%w: central directory out of range", errLayout)
	}
	p.cdOff = cdOff
	p.cd = make([]byte, cdSize)
	if _, err := p.r.ReadAt(p.cd, cdOff); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (p *signedPackage) locateSignature() error {
	var (
		found      bool
		compSize   int64
		method     int
		flags      int
		wantName   = []byte(signatureEntry)
		pos        int
		entryCount int
	)
	for pos < len(p.cd) {
		if len(p.cd)-pos < cdFixed || le32(p.cd[pos:]) != sigCD {
			return fmt.Errorf("%w: bad central directory", errLayout)
		}
		n, m, k := le16(p.cd[pos+28:]), le16(p.cd[pos+30:]), le16(p.cd[pos+32:])
		hdrLen := cdFixed + n + m + k
		if pos+hdrLen > len(p.cd) {
			return fmt.Errorf("%w: bad central directory", errLayout)
		}
		entryCount++
		if bytes.Equal(p.cd[pos+cdFixed:pos+cdFixed+n], wantName) {
			if found {
				return fmt.Errorf("%w: more than one signature entry", errLayout)
			}
			found = true
			p.sigHdr, p.sigLen = pos, hdrLen
			flags, method = le16(p.cd[pos+8:]), le16(p.cd[pos+10:])
			compSize = le32(p.cd[pos+20:])
			p.localOff = le32(p.cd[pos+42:])
		}
		pos += hdrLen
	}
	if !found {
		return ErrNoSignature
	}
	if entryCount != le16(p.eocd[10:]) {
		return fmt.Errorf("%w: entry count disagrees with the central directory", errLayout)
	}
	if flags&0x8 != 0 {
		return fmt.Errorf("%w: signature entry has a data descriptor", errLayout)
	}

	// The signature is the last local entry, so removing it leaves the unsigned
	// package's entries exactly as they were.
	var lh [localFixed]byte
	if _, err := p.r.ReadAt(lh[:], p.localOff); err != nil || le32(lh[:]) != sigLocal {
		return fmt.Errorf("%w: bad signature entry", errLayout)
	}
	dataStart := p.localOff + localFixed + int64(le16(lh[26:])) + int64(le16(lh[28:]))
	if dataStart+compSize != p.cdOff {
		return fmt.Errorf("%w: signature is not the last entry", errLayout)
	}

	var src io.Reader = io.NewSectionReader(p.r, dataStart, compSize)
	switch uint16(method) {
	case zip.Store:
	case zip.Deflate:
		src = flate.NewReader(src)
	default:
		return fmt.Errorf("%w: signature entry compression %d", errLayout, method)
	}
	b, err := io.ReadAll(io.LimitReader(src, maxSigBytes+1))
	if err != nil {
		return fmt.Errorf("%w: reading the signature entry: %v", errLayout, err)
	}
	if len(b) > maxSigBytes {
		return fmt.Errorf("%w: signature entry is too large", errLayout)
	}
	p.signature = b
	return nil
}

// writeUnsignedContent writes to h the package as it was before it was signed:
// every byte before the signature entry, the central directory without the
// signature's header, and an end-of-central-directory record that counts one
// entry fewer and puts the directory where the signature entry began.
func (p *signedPackage) writeUnsignedContent(h hash.Hash) error {
	if _, err := io.Copy(h, io.NewSectionReader(p.r, 0, p.localOff)); err != nil {
		return err
	}
	_, _ = h.Write(p.cd[:p.sigHdr])
	_, _ = h.Write(p.cd[p.sigHdr+p.sigLen:])

	// Each value is one read from a 16- or 32-bit field of this record, less a
	// signature entry that was counted in it, so it fits the field it returns to.
	eocd := bytes.Clone(p.eocd)
	binary.LittleEndian.PutUint16(eocd[8:], binary.LittleEndian.Uint16(p.eocd[8:])-1)
	binary.LittleEndian.PutUint16(eocd[10:], binary.LittleEndian.Uint16(p.eocd[10:])-1)
	binary.LittleEndian.PutUint32(eocd[12:], binary.LittleEndian.Uint32(p.eocd[12:])-uint32(p.sigLen)) //nolint:gosec // sigLen is within the central directory read from a 32-bit size
	binary.LittleEndian.PutUint32(eocd[16:], uint32(p.localOff))                                       //nolint:gosec // localOff was read from a 32-bit field
	_, _ = h.Write(eocd)
	return nil
}
