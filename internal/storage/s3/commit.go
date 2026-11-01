package s3

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// commitPartSize is a Committer upload's part size when Config sets none,
	// unless the object needs larger parts to fit in storage.MaxParts. S3's
	// smallest part leaves the least to send once the checks pass, so a cold
	// miss's first byte comes soonest.
	commitPartSize = minCommitPartSize
	// minCommitPartSize is S3's smallest part but the last.
	minCommitPartSize = 5 << 20
	// partsInFlight bounds the UploadParts one pending object sends at once.
	partsInFlight = 4
)

// commitPartSizeOr is n as a part size: commitPartSize for 0, and at least
// minCommitPartSize.
func commitPartSizeOr(n int64) int64 {
	if n == 0 {
		return commitPartSize
	}
	return max(n, minCommitPartSize)
}

// commitTimeout bounds CompleteMultipartUpload, which has no header timeout
// (slowHeaderOps), by how many parts it assembles.
func commitTimeout(parts int) time.Duration {
	return 2*time.Minute + time.Duration(parts/100)*time.Second
}

// Begin implements storage.Committer. It sends nothing: part 1 is held back
// until a second part arrives, so an object of one part is a single PutObject
// at Commit, and a larger one a multipart upload completed at Commit.
func (s *Store) Begin(_ context.Context, key string, size int64) (storage.PendingObject, error) {
	stop, cancel := context.WithCancel(context.Background())
	return &pending{
		api:      s.multipart,
		bucket:   s.bucket,
		key:      key,
		partSize: storage.PartSizeFor(size, commitPartSizeOr(s.commitPartSize)),
		sem:      make(chan struct{}, partsInFlight),
		stop:     stop,
		cancel:   cancel,
		parts:    map[int]types.CompletedPart{},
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
	api         manager.UploadAPIClient
	bucket, key string
	partSize    int64
	sem         chan struct{}
	// stop ends the Parts in flight when the upload is aborted.
	stop   context.Context
	cancel context.CancelFunc

	create   sync.Mutex // held while the multipart upload is created
	inflight sync.WaitGroup

	mu       sync.Mutex
	state    pendingState
	uploadID string
	first    *heldPart // part 1 while no multipart upload exists
	parts    map[int]types.CompletedPart
	sizes    map[int]int64 // of the uploaded parts
}

func (p *pending) PartSize() int64 { return p.partSize }

func (p *pending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	if err := storage.CheckPart(n, r, size, p.partSize); err != nil {
		return err
	}
	p.mu.Lock()
	if p.state != pendingOpen {
		p.mu.Unlock()
		return fmt.Errorf("storage/s3: part %d of %s: %w", n, p.key, storage.ErrPendingDone)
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
		return fmt.Errorf("storage/s3: part %d of %s: %w", n, p.key, storage.ErrPendingDone)
	}
	return err
}

// upload sends part n, creating the multipart upload first if there is none
// yet, and then sending the part 1 held back for it.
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
	// The checksum the uploader asks for, so parts are sent as Put sends them.
	out, err := p.api.CreateMultipartUpload(ctx, &awss3.CreateMultipartUploadInput{
		Bucket:            aws.String(p.bucket),
		Key:               aws.String(p.key),
		ContentType:       aws.String(storage.ContentTypeFor(p.key)),
		ChecksumAlgorithm: types.ChecksumAlgorithmCrc32,
	})
	if err != nil {
		return nil, fmt.Errorf("storage/s3: begin upload of %s: %w", p.key, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.uploadID = aws.ToString(out.UploadId)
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
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	p.mu.Lock()
	id := p.uploadID
	p.mu.Unlock()
	num := aws.Int32(int32(n)) //nolint:gosec // CheckPart keeps n within storage.MaxParts
	out, err := p.api.UploadPart(ctx, &awss3.UploadPartInput{
		Bucket:            aws.String(p.bucket),
		Key:               aws.String(p.key),
		UploadId:          aws.String(id),
		PartNumber:        num,
		Body:              r,
		ContentLength:     aws.Int64(size),
		ChecksumAlgorithm: types.ChecksumAlgorithmCrc32,
	})
	if err != nil {
		return fmt.Errorf("storage/s3: upload part %d of %s: %w", n, p.key, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.parts[n] = types.CompletedPart{
		PartNumber:        num,
		ETag:              out.ETag,
		ChecksumCRC32:     out.ChecksumCRC32,
		ChecksumCRC32C:    out.ChecksumCRC32C,
		ChecksumCRC64NVME: out.ChecksumCRC64NVME,
		ChecksumSHA1:      out.ChecksumSHA1,
		ChecksumSHA256:    out.ChecksumSHA256,
	}
	p.sizes[n] = size
	return nil
}

func (p *pending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	if p.state != pendingOpen {
		p.mu.Unlock()
		return storage.ObjectInfo{}, fmt.Errorf("storage/s3: commit %s: %w", p.key, storage.ErrPendingDone)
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
	sizes, completed := maps.Clone(p.sizes), maps.Clone(p.parts)
	p.mu.Unlock()

	if id == "" {
		held := map[int]int64{}
		if first != nil {
			held[1] = first.size
		}
		if _, err := storage.CheckParts(held, parts, p.partSize); err != nil {
			return storage.ObjectInfo{}, fmt.Errorf("storage/s3: commit %s: %w", p.key, err)
		}
		if parts == 0 {
			return p.put(ctx, bytes.NewReader(nil), 0)
		}
		return p.put(ctx, first.r, first.size)
	}
	if parts == 0 {
		info, err := p.put(ctx, bytes.NewReader(nil), 0)
		if err == nil {
			_ = p.abortUpload(ctx, id)
		}
		return info, err
	}
	total, err := storage.CheckParts(sizes, parts, p.partSize)
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/s3: commit %s: %w", p.key, err)
	}
	list := make([]types.CompletedPart, parts)
	for n := 1; n <= parts; n++ {
		list[n-1] = completed[n]
	}
	ctx, cancel := context.WithTimeout(ctx, commitTimeout(parts))
	defer cancel()
	out, err := p.api.CompleteMultipartUpload(ctx, &awss3.CompleteMultipartUploadInput{
		Bucket:          aws.String(p.bucket),
		Key:             aws.String(p.key),
		UploadId:        aws.String(id),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: list},
	})
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/s3: commit %s: %w", p.key, err)
	}
	return storage.ObjectInfo{Size: total, ETag: aws.ToString(out.ETag)}, nil
}

func (p *pending) put(ctx context.Context, r io.ReadSeeker, size int64) (storage.ObjectInfo, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return storage.ObjectInfo{}, err
	}
	out, err := p.api.PutObject(ctx, &awss3.PutObjectInput{
		Bucket:        aws.String(p.bucket),
		Key:           aws.String(p.key),
		Body:          r,
		ContentLength: aws.Int64(size),
		ContentType:   aws.String(storage.ContentTypeFor(p.key)),
	})
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("storage/s3: commit %s: %w", p.key, err)
	}
	return storage.ObjectInfo{Size: size, ETag: aws.ToString(out.ETag)}, nil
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

// abortUpload aborts the multipart upload id; one already gone is not an
// error. The abort is sent on a context the caller's end does not cancel
// (abortDetached).
func (p *pending) abortUpload(ctx context.Context, id string) error {
	_, err := p.api.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{
		Bucket:   aws.String(p.bucket),
		Key:      aws.String(p.key),
		UploadId: aws.String(id),
	})
	if err != nil && !isNoSuchUpload(err) {
		return fmt.Errorf("storage/s3: abort upload of %s: %w", p.key, err)
	}
	return nil
}
