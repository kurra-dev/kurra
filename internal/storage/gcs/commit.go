package gcs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// minCommitPartSize is GCS's smallest multipart part but the last.
	minCommitPartSize = 5 << 20
	// partsInFlight bounds the parts one pending object sends at once.
	partsInFlight = 4
	// abortTimeout bounds the abort of a failed upload.
	abortTimeout = 30 * time.Second
)

func commitPartSizeOr(n int64) int64 {
	return max(n, minCommitPartSize)
}

// commitTimeout bounds the completion of an upload by how many parts it
// assembles.
func commitTimeout(parts int) time.Duration {
	return 2*time.Minute + time.Duration(parts/100)*time.Second
}

// Begin implements storage.Committer. It sends nothing: part 1 is held back
// until a second part arrives, so an object of one part is a single upload
// at Commit, and a larger one a multipart upload completed at Commit.
func (s *Store) Begin(_ context.Context, key string, size int64) (storage.PendingObject, error) {
	stop, cancel := context.WithCancel(context.Background())
	return &pending{
		store:    s,
		key:      key,
		partSize: storage.PartSizeFor(size, s.commitPartSize),
		sem:      make(chan struct{}, partsInFlight),
		stop:     stop,
		cancel:   cancel,
		etags:    map[int]string{},
		sizes:    map[int]int64{},
	}, nil
}

type pendingState int

const (
	pendingOpen pendingState = iota
	pendingCommitting
	pendingCommitted
	pendingAborted
)

type heldPart struct {
	r    io.ReadSeeker
	size int64
}

type pending struct {
	store    *Store
	key      string
	partSize int64
	sem      chan struct{}
	stop     context.Context
	cancel   context.CancelFunc

	create   sync.Mutex
	inflight sync.WaitGroup

	mu       sync.Mutex
	state    pendingState
	uploadID string
	first    *heldPart
	etags    map[int]string
	sizes    map[int]int64
}

func (p *pending) PartSize() int64 { return p.partSize }

func (p *pending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	if err := storage.CheckPart(n, r, size, p.partSize); err != nil {
		return err
	}
	p.mu.Lock()
	if p.state != pendingOpen {
		p.mu.Unlock()
		return fmt.Errorf("storage/gcs: part %d of %s: %w", n, p.key, storage.ErrPendingDone)
	}
	if n == 1 && p.uploadID == "" {
		p.first = &heldPart{r: r, size: size}
		p.mu.Unlock()
		return nil
	}
	p.inflight.Add(1)
	p.mu.Unlock()
	defer p.inflight.Done()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(p.stop, cancel)()
	err := p.upload(ctx, n, r, size)
	if err != nil && p.stop.Err() != nil {
		return fmt.Errorf("storage/gcs: part %d of %s: %w", n, p.key, storage.ErrPendingDone)
	}
	return err
}

func (p *pending) upload(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	held, err := p.ensureUpload(ctx)
	if err != nil {
		return err
	}
	if held != nil {
		if err := p.send(ctx, 1, held.r, held.size); err != nil {
			return err
		}
	}
	return p.send(ctx, n, r, size)
}

func (p *pending) ensureUpload(ctx context.Context) (*heldPart, error) {
	p.create.Lock()
	defer p.create.Unlock()
	p.mu.Lock()
	created := p.uploadID != ""
	p.mu.Unlock()
	if created {
		return nil, nil
	}
	id, err := p.store.xml.initiate(ctx, p.key)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: begin upload of %s: %w", p.key, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.uploadID = id
	held := p.first
	p.first = nil
	return held, nil
}

func (p *pending) send(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.sem }()
	p.mu.Lock()
	id := p.uploadID
	p.mu.Unlock()
	etag, err := p.store.xml.uploadPart(ctx, p.key, id, n, r, size)
	if err != nil {
		return fmt.Errorf("storage/gcs: upload part %d of %s: %w", n, p.key, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.etags[n] = etag
	p.sizes[n] = size
	return nil
}

func (p *pending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	if p.state != pendingOpen {
		p.mu.Unlock()
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, storage.ErrPendingDone)
	}
	p.state = pendingCommitting
	p.mu.Unlock()
	p.inflight.Wait()

	info, err := p.commit(ctx, parts)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case err == nil:
		p.state, p.first = pendingCommitted, nil
		p.cancel()
	case p.state == pendingCommitting:
		p.state = pendingOpen
	}
	return info, err
}

func (p *pending) commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	id, first := p.uploadID, p.first
	sizes, etags := maps.Clone(p.sizes), maps.Clone(p.etags)
	p.mu.Unlock()

	if id == "" {
		held := map[int]int64{}
		if first != nil {
			held[1] = first.size
		}
		if _, err := storage.CheckParts(held, parts, p.partSize); err != nil {
			return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
		}
		if parts == 0 {
			return p.put(ctx, bytes.NewReader(nil))
		}
		return p.put(ctx, first.r)
	}
	if parts == 0 {
		info, err := p.put(ctx, bytes.NewReader(nil))
		if err == nil {
			_ = p.abortUpload(ctx, id)
		}
		return info, err
	}
	total, err := storage.CheckParts(sizes, parts, p.partSize)
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
	}
	list := make([]completePart, parts)
	for n := 1; n <= parts; n++ {
		list[n-1] = completePart{PartNumber: n, ETag: etags[n]}
	}
	cctx, cancel := context.WithTimeout(ctx, commitTimeout(parts))
	defer cancel()
	if err := p.store.xml.complete(cctx, p.key, id, list); err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
	}
	info, err := p.store.Stat(ctx, p.key)
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
	}
	return storage.ObjectInfo{Size: total, ETag: info.ETag}, nil
}

func (p *pending) put(ctx context.Context, r io.ReadSeeker) (storage.ObjectInfo, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return storage.ObjectInfo{}, err
	}
	w := p.store.bucket.Object(p.key).NewWriter(ctx)
	w.ContentType = storage.ContentTypeFor(p.key)
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
	}
	if err := w.Close(); err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/gcs: commit %s: %w", p.key, err)
	}
	a := w.Attrs()
	return storage.ObjectInfo{Size: a.Size, ETag: etagOf(a.Generation)}, nil
}

func (p *pending) Abort(ctx context.Context) error {
	p.mu.Lock()
	if p.state == pendingCommitted || p.state == pendingAborted {
		p.mu.Unlock()
		return nil
	}
	p.state, p.first = pendingAborted, nil
	p.mu.Unlock()
	p.cancel()
	p.inflight.Wait()

	p.mu.Lock()
	id := p.uploadID
	p.mu.Unlock()
	if id == "" {
		return nil
	}
	return p.abortUpload(ctx, id)
}

// abortUpload aborts upload id on a context the caller's end does not
// cancel: a write fails most often because its context ended.
func (p *pending) abortUpload(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
	defer cancel()
	if err := p.store.xml.abort(ctx, p.key, id); err != nil {
		return fmt.Errorf("storage/gcs: abort upload of %s: %w", p.key, err)
	}
	return nil
}

// uploadCursorSep joins the key and upload-id markers in an upload cursor.
const uploadCursorSep = "\x00"

// ListIncompleteUploads implements storage.UploadSweeper.
func (s *Store) ListIncompleteUploads(ctx context.Context, prefix, cursor string, olderThan time.Time) (storage.UploadPage, error) {
	if prefix == "" {
		return storage.UploadPage{}, storage.ErrEmptyPrefix
	}
	key, id, _ := strings.Cut(cursor, uploadCursorSep)
	out, err := s.xml.listUploads(ctx, prefix, key, id)
	if err != nil {
		return storage.UploadPage{}, fmt.Errorf("storage/gcs: list uploads under %s: %w", prefix, err)
	}
	var page storage.UploadPage
	for _, u := range out.Uploads {
		if !strings.HasPrefix(u.Key, prefix) || u.Initiated.IsZero() || !u.Initiated.Before(olderThan) {
			continue
		}
		page.Uploads = append(page.Uploads, storage.IncompleteUpload{Key: u.Key, UploadID: u.UploadID, Initiated: u.Initiated})
	}
	if out.IsTruncated {
		nextKey, nextID := out.NextKeyMarker, out.NextUploadIDMarker
		if nextKey == "" && len(out.Uploads) > 0 {
			last := out.Uploads[len(out.Uploads)-1]
			nextKey, nextID = last.Key, last.UploadID
		}
		if next := nextKey + uploadCursorSep + nextID; nextKey != "" && next != cursor {
			page.NextCursor = next
		}
	}
	return page, nil
}

// AbortUpload implements storage.UploadSweeper.
func (s *Store) AbortUpload(ctx context.Context, key, uploadID string) error {
	err := s.xml.abort(ctx, key, uploadID)
	if err != nil && !errors.Is(err, errNoSuchUpload) {
		return fmt.Errorf("storage/gcs: abort upload of %s: %w", key, err)
	}
	return nil
}
