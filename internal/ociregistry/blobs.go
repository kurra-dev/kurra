package ociregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"slices"
	"time"
)

// StatBlob returns the blob if repo holds it.
func (e *Engine) StatBlob(ctx context.Context, repo, digest string) (Blob, error) {
	if err := e.checkRepo(repo); err != nil {
		return Blob{}, err
	}
	if err := checkDigest(digest); err != nil {
		return Blob{}, err
	}
	b, err := e.meta.FindBlob(ctx, e.scope, repo, digest)
	if errors.Is(err, ErrNotFound) {
		return Blob{}, errBlobUnknown(digest)
	}
	if err == nil {
		// A client that found the blob is about to refer to it, so its
		// grace period restarts once a quarter of it has passed.
		if terr := e.meta.TouchBlob(ctx, e.scope, repo, digest, e.cfg.Now().Add(-e.cfg.GCGrace/4)); terr != nil {
			return Blob{}, terr
		}
	}
	return b, err
}

// DeleteBlob removes repo's link to a blob. It is refused while a manifest of
// repo still names the blob, so a pullable image never loses a layer; delete
// the manifest first. The blob's bytes stay in storage for the registry's
// cleanup, and other repositories keep their links.
func (e *Engine) DeleteBlob(ctx context.Context, repo, digest string) error {
	if err := e.checkRepo(repo); err != nil {
		return err
	}
	if err := checkDigest(digest); err != nil {
		return err
	}
	err := e.meta.UnlinkBlob(ctx, e.scope, repo, digest)
	var held *BlobReferencedError
	switch {
	case errors.Is(err, ErrNotFound):
		return errBlobUnknown(digest)
	case errors.As(err, &held):
		return errBlobReferenced(digest, held.Manifest)
	}
	return err
}

// OpenBlob opens length bytes of a blob from offset; a negative length reads
// to the end. The caller validated the range against the blob's size.
func (e *Engine) OpenBlob(ctx context.Context, b Blob, offset, length int64) (io.ReadCloser, error) {
	return e.blobs.Get(ctx, b.StorageKey, offset, length)
}

// PutBlob stores a blob sent in one request, as a monolithic upload does.
func (e *Engine) PutBlob(ctx context.Context, repo, digest string, body io.Reader) (Blob, error) {
	if err := e.checkRepo(repo); err != nil {
		return Blob{}, err
	}
	if err := checkDigest(digest); err != nil {
		return Blob{}, err
	}
	key := e.blobKey(e.cfg.NewID())
	h := sha256.New()
	n, err := e.blobs.Put(ctx, key, io.TeeReader(&boundedReader{r: body, n: e.cfg.MaxBlobBytes}, h))
	if err != nil {
		e.discard(key)
		if errors.Is(err, errLimit) {
			return Blob{}, errTooLarge("blob", e.cfg.MaxBlobBytes)
		}
		return Blob{}, err
	}
	if got := "sha256:" + hex.EncodeToString(h.Sum(nil)); got != digest {
		e.discard(key)
		return Blob{}, errDigestInvalid("the content hashes to %s, not the digest %s", got, digest)
	}
	stored, err := e.meta.RecordBlob(ctx, e.scope, repo, Blob{Digest: digest, Size: n, StorageKey: key})
	if err != nil {
		e.discardUnlessRecorded(repo, digest, key)
		return Blob{}, err
	}
	if stored.StorageKey != key {
		e.discard(key)
	}
	return stored, nil
}

// MountBlob links a blob the registry already holds into repo. It reports
// false when the blob is not visible to the mount, and the caller starts an
// ordinary upload instead.
func (e *Engine) MountBlob(ctx context.Context, repo, digest, from string) (Blob, bool, error) {
	if err := e.checkRepo(repo); err != nil {
		return Blob{}, false, err
	}
	if err := checkDigest(digest); err != nil {
		return Blob{}, false, err
	}
	if from != "" && !ValidName(from) {
		return Blob{}, false, nil
	}
	ok, err := e.meta.MountBlob(ctx, e.scope, repo, digest, from)
	if err != nil || !ok {
		return Blob{}, false, err
	}
	b, err := e.meta.FindBlob(ctx, e.scope, repo, digest)
	if err != nil {
		return Blob{}, false, err
	}
	return b, true, nil
}

// StartUpload opens a resumable upload session for repo.
func (e *Engine) StartUpload(ctx context.Context, repo string) (Upload, error) {
	if err := e.checkRepo(repo); err != nil {
		return Upload{}, err
	}
	now := e.cfg.Now()
	u := Upload{ID: e.cfg.NewID(), Repo: repo, Actor: actorFrom(ctx), CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(e.cfg.UploadTTL)}
	if err := e.meta.CreateUpload(ctx, e.scope, u); err != nil {
		return Upload{}, err
	}
	return u, nil
}

// UploadStatus returns a live upload session.
func (e *Engine) UploadStatus(ctx context.Context, repo, id string) (Upload, error) {
	if err := e.checkRepo(repo); err != nil {
		return Upload{}, err
	}
	u, err := e.meta.GetUpload(ctx, e.scope, repo, id, e.cfg.Now())
	if errors.Is(err, ErrUploadNotFound) {
		return Upload{}, errUploadUnknown(id)
	}
	return u, err
}

// lease takes the session's lease, mapping store errors to registry errors.
func (e *Engine) lease(ctx context.Context, repo, id string) (Upload, error) {
	if err := e.checkRepo(repo); err != nil {
		return Upload{}, err
	}
	u, err := e.meta.LeaseUpload(ctx, e.scope, repo, id, e.cfg.Now(), e.cfg.LeaseTTL)
	switch {
	case errors.Is(err, ErrUploadNotFound):
		return Upload{}, errUploadUnknown(id)
	case errors.Is(err, ErrUploadBusy):
		return Upload{}, errRange(u.Offset, "another request is writing to this upload")
	}
	return u, err
}

// keyedState prefixes the hash state of a session whose chunks are in its
// ChunkKeys. A version that does not know them cannot read the state, and so
// refuses to continue the session rather than look for its chunks elsewhere.
var keyedState = []byte("keyed:")

// loadHash returns the sha256 state saved in state, or a fresh one.
func loadHash(state []byte) (hash.Hash, error) {
	h := sha256.New()
	if len(state) == 0 {
		return h, nil
	}
	return h, h.(encoding.BinaryUnmarshaler).UnmarshalBinary(bytes.TrimPrefix(state, keyedState))
}

func saveHash(h hash.Hash) ([]byte, error) {
	b, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	return append(slices.Clone(keyedState), b...), err
}

// cleanupCtx is for cleanup that must run even when the request's context is
// already cancelled.
func cleanupCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func (e *Engine) release(u Upload) {
	ctx, cancel := cleanupCtx()
	defer cancel()
	_ = e.meta.ReleaseUpload(ctx, e.scope, u.ID, u.LeaseToken)
}

// reserve records key as one the session is about to write.
func (e *Engine) reserve(ctx context.Context, u *Upload, key string) error {
	err := e.meta.ReserveObject(ctx, e.scope, u.ID, u.LeaseToken, key)
	if errors.Is(err, ErrLeaseLost) {
		return errRange(u.Offset, "the upload changed while this request was being served")
	}
	if err == nil {
		u.ObjectKeys = append(slices.Clone(u.ObjectKeys), key)
	}
	return err
}

// appendChunk streams body into an object of its own and returns the session
// advanced by it, without committing. A body with no bytes adds no chunk.
func (e *Engine) appendChunk(ctx context.Context, u Upload, body io.Reader) (Upload, error) {
	h, err := loadHash(u.HashState)
	if err != nil {
		return u, err
	}
	if body == nil {
		return u, nil
	}
	br := &peekReader{r: body}
	if !br.hasData() {
		return u, br.err
	}
	key := e.newChunkKey(u.ID, u.Chunks)
	if err := e.reserve(ctx, &u, key); err != nil {
		return u, err
	}
	n, err := e.blobs.Put(ctx, key, io.TeeReader(&boundedReader{r: br, n: e.cfg.MaxBlobBytes - u.Offset}, h))
	if err != nil {
		e.discard(key)
		if errors.Is(err, errLimit) {
			return u, errTooLarge("blob", e.cfg.MaxBlobBytes)
		}
		return u, err
	}
	state, err := saveHash(h)
	if err != nil {
		e.discard(key)
		return u, err
	}
	u.ChunkKeys = append(slices.Clone(e.chunkKeys(u)), key)
	u.Offset += n
	u.Chunks++
	u.HashState = state
	return u, nil
}

// AppendUpload adds a chunk to the session. start is the chunk's first byte
// from Content-Range, or -1 when the client sent none and the chunk simply
// follows what is stored. It returns the session as committed.
func (e *Engine) AppendUpload(ctx context.Context, repo, id string, body io.Reader, start int64) (Upload, error) {
	u, err := e.lease(ctx, repo, id)
	if err != nil {
		return Upload{}, err
	}
	if start >= 0 && start != u.Offset {
		e.release(u)
		return u, errRange(u.Offset, "chunk starts at %d but the upload has %d bytes", start, u.Offset)
	}
	next, err := e.appendChunk(ctx, u, body)
	if err != nil {
		e.release(u)
		return u, err
	}
	now := e.cfg.Now()
	next.UpdatedAt = now
	next.ExpiresAt = now.Add(e.cfg.UploadTTL)
	if err := e.meta.CommitUpload(ctx, e.scope, next, u.Offset); err != nil {
		// Any other failure may hide a commit that went through. The chunk is
		// then the session's, and goes when the session does if it is not.
		if errors.Is(err, ErrLeaseLost) {
			if next.Chunks != u.Chunks {
				e.discard(next.ChunkKeys[u.Chunks])
			}
			return u, errRange(u.Offset, "the upload changed while this chunk was written")
		}
		return u, err
	}
	next.LeaseToken = ""
	return next, nil
}

// FinishUpload appends an optional final chunk, verifies the whole upload
// against digest and turns it into a blob of repo.
func (e *Engine) FinishUpload(ctx context.Context, repo, id, digest string, body io.Reader) (Blob, error) {
	if err := e.checkRepo(repo); err != nil {
		return Blob{}, err
	}
	if err := checkDigest(digest); err != nil {
		return Blob{}, err
	}
	u, err := e.lease(ctx, repo, id)
	if err != nil {
		return Blob{}, err
	}
	u2, err := e.appendChunk(ctx, u, body)
	if err != nil {
		e.release(u)
		return Blob{}, err
	}
	h, err := loadHash(u2.HashState)
	if err != nil {
		e.release(u)
		return Blob{}, err
	}
	if got := "sha256:" + hex.EncodeToString(h.Sum(nil)); got != digest {
		e.abort(ctx, u2.ID)
		e.discardOwn(u, u2) // the session may have been gone already
		return Blob{}, errDigestInvalid("the upload hashes to %s, not the digest %s", got, digest)
	}

	chunks := e.chunkKeys(u2)
	var key string
	if len(chunks) == 1 {
		key = chunks[0]
	} else {
		key = e.blobKey(e.cfg.NewID())
		err := e.reserve(ctx, &u2, key)
		if err == nil {
			if _, err = e.blobs.Put(ctx, key, &chunkReader{ctx: ctx, e: e, keys: chunks}); err != nil {
				e.discard(key)
			}
		}
		if err != nil {
			e.release(u)
			return Blob{}, err
		}
	}
	stored, err := e.meta.FinishUpload(ctx, e.scope, repo, Blob{Digest: digest, Size: u2.Offset, StorageKey: key}, u2.ID, u.LeaseToken)
	if err != nil {
		if errors.Is(err, ErrLeaseLost) {
			e.discardOwn(u, u2)
			return Blob{}, errRange(u.Offset, "the upload changed while it was being completed")
		}
		// The failure may hide a commit that went through, and key is then the
		// blob. If not, the objects go when the session does.
		e.release(u)
		return Blob{}, err
	}
	// The session is gone, and its objects are leftovers unless one of them
	// became the blob.
	for _, k := range e.objectKeys(u2) {
		if k != stored.StorageKey {
			e.discard(k)
		}
	}
	return stored, nil
}

// CancelUpload deletes a session and its chunks.
func (e *Engine) CancelUpload(ctx context.Context, repo, id string) error {
	u, err := e.UploadStatus(ctx, repo, id)
	if err != nil {
		return err
	}
	e.abort(ctx, u.ID)
	return nil
}

// ReapUploads deletes sessions that expired without finishing, with their
// chunks, and returns how many it removed.
func (e *Engine) ReapUploads(ctx context.Context) (int, error) {
	total := 0
	for {
		expired, err := e.meta.ExpiredUploads(ctx, e.scope, e.cfg.Now(), 100)
		if err != nil || len(expired) == 0 {
			return total, err
		}
		for _, u := range expired {
			e.abort(ctx, u.ID)
			total++
		}
	}
}

// abort deletes the session row, then the objects the deleted row names. When
// the row was already gone the session finished (or another abort won), and a
// single-chunk upload's chunk is then the blob itself: only the request that
// removed the row may remove what it pointed at.
func (e *Engine) abort(ctx context.Context, id string) {
	u, err := e.meta.DeleteUpload(ctx, e.scope, id)
	if err != nil {
		return
	}
	for _, k := range e.objectKeys(u) {
		e.discard(k)
	}
}

// discardOwn deletes the objects a request wrote between leasing a session as
// leased and reaching now. Nobody else's are its to delete.
func (e *Engine) discardOwn(leased, now Upload) {
	for _, k := range now.ObjectKeys[len(leased.ObjectKeys):] {
		e.discard(k)
	}
}

// objectKeys are all the objects that may exist for an upload.
func (e *Engine) objectKeys(u Upload) []string {
	keys := append(slices.Clone(e.chunkKeys(u)), u.ObjectKeys...)
	slices.Sort(keys)
	return slices.Compact(keys)
}

// discardUnlessRecorded deletes key after recording it as repo's blob failed,
// unless the failure hid a commit that went through.
func (e *Engine) discardUnlessRecorded(repo, digest, key string) {
	ctx, cancel := cleanupCtx()
	defer cancel()
	b, err := e.meta.FindBlob(ctx, e.scope, repo, digest)
	if errors.Is(err, ErrNotFound) || err == nil && b.StorageKey != key {
		e.discard(key)
	}
}

// discard deletes an object nothing refers to. Failures are ignored: the
// object is unreferenced either way.
func (e *Engine) discard(key string) {
	ctx, cancel := cleanupCtx()
	defer cancel()
	_ = e.blobs.Delete(ctx, key)
}

// peekReader tells whether a body has any bytes before an object is created
// for it.
type peekReader struct {
	r     io.Reader
	first []byte
	err   error
}

func (p *peekReader) hasData() bool {
	var b [1]byte
	for {
		n, err := p.r.Read(b[:])
		if n > 0 {
			p.first = append([]byte(nil), b[:n]...)
			return true
		}
		if err != nil {
			if err != io.EOF {
				p.err = err
			}
			return false
		}
	}
}

func (p *peekReader) Read(b []byte) (int, error) {
	if len(p.first) > 0 {
		n := copy(b, p.first)
		p.first = p.first[n:]
		return n, nil
	}
	return p.r.Read(b)
}

// chunkReader reads an upload's chunks back to back.
type chunkReader struct {
	ctx  context.Context
	e    *Engine
	keys []string
	cur  io.ReadCloser
}

func (c *chunkReader) Read(p []byte) (int, error) {
	for {
		if c.cur == nil {
			if len(c.keys) == 0 {
				return 0, io.EOF
			}
			rc, err := c.e.blobs.Get(c.ctx, c.keys[0], 0, -1)
			if err != nil {
				return 0, err
			}
			c.cur = rc
			c.keys = c.keys[1:]
		}
		n, err := c.cur.Read(p)
		if err == io.EOF {
			_ = c.cur.Close()
			c.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}
