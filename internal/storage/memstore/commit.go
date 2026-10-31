package memstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// basePartSize is S3's smallest part, so a caller tested here never relies on
// smaller parts than a real store takes.
const basePartSize = 5 << 20

// Begin implements storage.Committer: parts are held in memory and the object
// is stored whole at Commit.
func (s *Store) Begin(_ context.Context, key string, size int64) (storage.PendingObject, error) {
	return &pending{s: s, key: key, partSize: storage.PartSizeFor(size, basePartSize), parts: map[int][]byte{}}, nil
}

type pending struct {
	s        *Store
	key      string
	partSize int64

	mu        sync.Mutex
	done      bool // committed or aborted
	committed bool
	parts     map[int][]byte
}

func (p *pending) PartSize() int64 { return p.partSize }

func (p *pending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	if err := p.open(); err != nil {
		return err
	}
	if err := storage.CheckPart(n, r, size, p.partSize); err != nil {
		return err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return storage.ErrPendingDone
	}
	p.parts[n] = b
	return nil
}

func (p *pending) open() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return storage.ErrPendingDone
	}
	return nil
}

func (p *pending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return storage.ObjectInfo{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return storage.ObjectInfo{}, fmt.Errorf("memstore: commit %s: %w", p.key, storage.ErrPendingDone)
	}
	sizes := make(map[int]int64, len(p.parts))
	for n, b := range p.parts {
		sizes[n] = int64(len(b))
	}
	total, err := storage.CheckParts(sizes, parts, p.partSize)
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("memstore: commit %s: %w", p.key, err)
	}
	var buf bytes.Buffer
	buf.Grow(int(total))
	for n := 1; n <= parts; n++ {
		buf.Write(p.parts[n])
	}
	b := buf.Bytes()
	p.s.mu.Lock()
	p.s.data[p.key] = b
	p.s.mod[p.key] = time.Now()
	p.s.mu.Unlock()
	p.done, p.committed, p.parts = true, true, nil
	sum := sha256.Sum256(b)
	return storage.ObjectInfo{Size: total, ETag: `"` + hex.EncodeToString(sum[:]) + `"`}, nil
}

func (p *pending) Abort(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.committed {
		p.done, p.parts = true, nil
	}
	return nil
}
