package fakeup

import (
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"sync"
)

// A blob of size n and seed s is the first n-32 bytes of one stream every
// blob shares, followed by sha256("kindfq:"+s). The shared stream's hash
// state is kept every midstateStep bytes, so a blob's digest costs at most
// one step of hashing however large the blob is, and no blob is stored.
const (
	chunkSize    = 1 << 20
	midstateStep = 64 << 10
	tailSize     = sha256.Size
)

var baseChunk = func() []byte {
	b := make([]byte, chunkSize)
	var ctr [8]byte
	for off := 0; off < chunkSize; off += sha256.Size {
		binary.BigEndian.PutUint64(ctr[:], uint64(off))
		sum := sha256.Sum256(append([]byte("kindfq-stream:"), ctr[:]...))
		copy(b[off:], sum[:])
	}
	return b
}()

// streamAt copies the shared stream from off into p. Each 1 MiB chunk is
// baseChunk with its index in the first 8 bytes, so no two chunks repeat.
func streamAt(p []byte, off int64) {
	n := 0
	for n < len(p) {
		chunk := (off + int64(n)) / chunkSize
		in := int((off + int64(n)) % chunkSize)
		c := copy(p[n:], baseChunk[in:])
		if in < 8 {
			var idx [8]byte
			binary.BigEndian.PutUint64(idx[:], uint64(chunk)) //nolint:gosec // offsets are never negative
			end := min(8, in+c)
			copy(p[n:n+end-in], idx[in:end])
		}
		n += c
	}
}

// midstates holds the hash state of the shared stream at every multiple of
// midstateStep, extended on demand.
type midstates struct {
	mu     sync.Mutex
	h      hash.Hash
	states [][]byte // states[i] is the state after i*midstateStep bytes
}

func newMidstates() *midstates {
	m := &midstates{h: sha256.New()}
	m.states = [][]byte{m.snapshot()}
	return m
}

func (m *midstates) snapshot() []byte {
	b, err := m.h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		panic(err)
	}
	return b
}

// at returns a hash that has consumed the shared stream's first k*midstateStep
// bytes.
func (m *midstates) at(k int) hash.Hash {
	m.mu.Lock()
	buf := make([]byte, midstateStep)
	for len(m.states) <= k {
		off := int64(len(m.states)-1) * midstateStep
		streamAt(buf, off)
		m.h.Write(buf)
		m.states = append(m.states, m.snapshot())
	}
	st := m.states[k]
	m.mu.Unlock()
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(st); err != nil {
		panic(err)
	}
	return h
}

var shared = newMidstates()

// Blob is a generated blob: the shared stream then a seed-derived tail.
type Blob struct {
	Seed string
	Size int64
	tail [tailSize]byte
}

// MaxBlobSize bounds a generated blob, so a typo can't make the server hash
// terabytes.
const MaxBlobSize = 8 << 30

// NewBlob describes the blob of seed and size.
func NewBlob(seed string, size int64) (*Blob, error) {
	if size < 0 || size > MaxBlobSize {
		return nil, fmt.Errorf("blob size %d out of range", size)
	}
	b := &Blob{Seed: seed, Size: size}
	b.tail = sha256.Sum256([]byte("kindfq:" + seed))
	return b, nil
}

func (b *Blob) prefixLen() int64 { return max(0, b.Size-tailSize) }

// ReadAt reads the blob's bytes at off.
func (b *Blob) ReadAt(p []byte, off int64) (int, error) {
	if off >= b.Size {
		return 0, io.EOF
	}
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	want := min(int64(len(p)), b.Size-off)
	p = p[:want]
	n := 0
	pre := b.prefixLen()
	if off < pre {
		c := int(min(int64(len(p)), pre-off))
		streamAt(p[:c], off)
		n = c
	}
	if n < len(p) {
		n += copy(p[n:], b.tail[off+int64(n)-pre:])
	}
	if int64(n) < int64(len(p)) || off+int64(n) >= b.Size {
		return n, io.EOF
	}
	return n, nil
}

// Digest is the blob's sha256 digest, "sha256:<hex>".
func (b *Blob) Digest() string {
	pre := b.prefixLen()
	k := int(pre / midstateStep)
	h := shared.at(k)
	rest := pre - int64(k)*midstateStep
	if rest > 0 {
		buf := make([]byte, rest)
		streamAt(buf, int64(k)*midstateStep)
		h.Write(buf)
	}
	if b.Size < tailSize {
		h.Write(b.tail[:b.Size])
	} else {
		h.Write(b.tail[:])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Reader returns a ReadSeeker over the blob, for http.ServeContent.
func (b *Blob) Reader() io.ReadSeeker { return io.NewSectionReader(b, 0, b.Size) }
