package ociregistry_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
)

// hookReader yields data's first byte, runs hook on the next read, when the
// object is being written, then yields the rest and err.
type hookReader struct {
	hook    func()
	data    io.Reader
	err     error
	started bool
}

func (h *hookReader) Read(p []byte) (int, error) {
	if !h.started {
		h.started = true
		return h.data.Read(p[:1])
	}
	if h.hook != nil {
		f := h.hook
		h.hook = nil
		f()
	}
	n, err := h.data.Read(p)
	if err == io.EOF && h.err != nil {
		return n, h.err
	}
	return n, err
}

func wantBlob(t *testing.T, f *fixture, repo string, want []byte) {
	t.Helper()
	ctx := context.Background()
	b, err := f.engine(t).StatBlob(ctx, repo, digestOf(want))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	rc, err := f.engine(t).OpenBlob(ctx, b, 0, -1)
	if err != nil {
		t.Fatalf("the blob is listed but its object is gone: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if got, _ := io.ReadAll(rc); !bytes.Equal(got, want) {
		t.Fatalf("the blob reads %q, want %q", got, want)
	}
}

func wantObjects(t *testing.T, f *fixture, n int) {
	t.Helper()
	if got := f.store.Len(); got != n {
		t.Errorf("%d objects in storage, want %d", got, n)
	}
}

func startUpload(t *testing.T, e *ociregistry.Engine) string {
	t.Helper()
	u, err := e.StartUpload(context.Background(), "app")
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// A request that outlives its lease leaves the blob another request finished
// from the same session alone, whether its body ends or breaks off, and
// whether it appends or finishes. It cleans up what it wrote itself.
func TestAStaleUploadRequestLeavesTheFinishedBlobAlone(t *testing.T) {
	good := []byte("the layer every image of the registry shares")
	for name, end := range map[string]error{"body ends": nil, "body breaks off": errors.New("connection reset")} {
		for _, finishing := range []bool{false, true} {
			t.Run(name+map[bool]string{false: ", appending", true: ", finishing"}[finishing], func(t *testing.T) {
				f := newFixture()
				ctx := context.Background()
				e := f.engine(t)
				id := startUpload(t, e)
				body := &hookReader{data: bytes.NewReader([]byte("other bytes")), err: end, hook: func() {
					f.now = f.now.Add(ociregistry.DefaultLeaseTTL + time.Second)
					if _, err := e.FinishUpload(ctx, "app", id, digestOf(good), bytes.NewReader(good)); err != nil {
						t.Fatalf("finish: %v", err)
					}
				}}
				var err error
				if finishing {
					_, err = e.FinishUpload(ctx, "app", id, digestOf([]byte("other bytes")), body)
				} else {
					_, err = e.AppendUpload(ctx, "app", id, body, -1)
				}
				if err == nil {
					t.Fatal("the stale request succeeded")
				}
				wantBlob(t, f, "app", good)
				wantObjects(t, f, 1)
			})
		}
	}
}

// A stale finish whose content does not match its digest is refused without
// leaving its chunk behind.
func TestAStaleFinishWithTheWrongDigestLeavesNothing(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t)
	id := startUpload(t, e)
	good := []byte("good")
	_, err := e.FinishUpload(ctx, "app", id, digestOf([]byte("something else")), &hookReader{data: bytes.NewReader([]byte("bad")), hook: func() {
		f.now = f.now.Add(ociregistry.DefaultLeaseTTL + time.Second)
		if _, err := e.FinishUpload(ctx, "app", id, digestOf(good), bytes.NewReader(good)); err != nil {
			t.Fatalf("finish: %v", err)
		}
	}})
	wantError(t, err, http.StatusBadRequest, ociregistry.CodeDigestInvalid)
	wantBlob(t, f, "app", good)
	wantObjects(t, f, 1)
}

// A cancel while a chunk is being written leaves no object of the session.
func TestCancelDuringAnAppendLeavesNothing(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t)
	id := startUpload(t, e)
	if _, err := e.AppendUpload(ctx, "app", id, bytes.NewReader([]byte("one")), -1); err != nil {
		t.Fatal(err)
	}
	_, err := e.AppendUpload(ctx, "app", id, &hookReader{data: bytes.NewReader([]byte("two")), hook: func() {
		if err := e.CancelUpload(ctx, "app", id); err != nil {
			t.Fatalf("cancel: %v", err)
		}
	}}, -1)
	if err == nil {
		t.Fatal("the append to a cancelled session succeeded")
	}
	wantObjects(t, f, 0)
}

// lostReply is a store whose next change is made, but reported as failed, as
// when the connection drops during a commit.
type lostReply struct {
	*memory.Store
	commit, finish, record bool
}

var errLostReply = errors.New("connection lost")

func (s *lostReply) CommitUpload(ctx context.Context, sc ociregistry.Scope, u ociregistry.Upload, prev int64) error {
	err := s.Store.CommitUpload(ctx, sc, u, prev)
	if s.commit && err == nil {
		s.commit = false
		return errLostReply
	}
	return err
}

func (s *lostReply) FinishUpload(ctx context.Context, sc ociregistry.Scope, repo string, b ociregistry.Blob, id, token string) (ociregistry.Blob, error) {
	stored, err := s.Store.FinishUpload(ctx, sc, repo, b, id, token)
	if s.finish && err == nil {
		return ociregistry.Blob{}, errLostReply
	}
	return stored, err
}

func (s *lostReply) RecordBlob(ctx context.Context, sc ociregistry.Scope, repo string, b ociregistry.Blob) (ociregistry.Blob, error) {
	stored, err := s.Store.RecordBlob(ctx, sc, repo, b)
	if s.record && err == nil {
		return ociregistry.Blob{}, errLostReply
	}
	return stored, err
}

// A change whose outcome is unknown may have been made, so what it names is
// kept.
func TestAnUnknownCommitOutcomeKeepsTheBytes(t *testing.T) {
	ctx := context.Background()
	data := []byte("onetwo")

	t.Run("append", func(t *testing.T) {
		f := newFixture()
		e := f.engine(t, func(c *ociregistry.Config) { c.Meta = &lostReply{Store: f.meta, commit: true} })
		id := startUpload(t, e)
		if _, err := e.AppendUpload(ctx, "app", id, bytes.NewReader(data[:3]), -1); !errors.Is(err, errLostReply) {
			t.Fatalf("append = %v, want the store's error", err)
		}
		if _, err := e.FinishUpload(ctx, "app", id, digestOf(data), bytes.NewReader(data[3:])); err != nil {
			t.Fatalf("finish: %v", err)
		}
		wantBlob(t, f, "app", data)
		wantObjects(t, f, 1)
	})
	for name, chunks := range map[string][][]byte{"finish one chunk": {data}, "finish two chunks": {data[:3], data[3:]}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			e := f.engine(t, func(c *ociregistry.Config) { c.Meta = &lostReply{Store: f.meta, finish: true} })
			id := startUpload(t, e)
			for _, c := range chunks {
				if _, err := e.AppendUpload(ctx, "app", id, bytes.NewReader(c), -1); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.FinishUpload(ctx, "app", id, digestOf(data), nil); !errors.Is(err, errLostReply) {
				t.Fatalf("finish = %v, want the store's error", err)
			}
			wantBlob(t, f, "app", data)
		})
	}
	t.Run("monolithic", func(t *testing.T) {
		f := newFixture()
		e := f.engine(t, func(c *ociregistry.Config) { c.Meta = &lostReply{Store: f.meta, record: true} })
		if _, err := e.PutBlob(ctx, "app", digestOf(data), bytes.NewReader(data)); !errors.Is(err, errLostReply) {
			t.Fatalf("put = %v, want the store's error", err)
		}
		wantBlob(t, f, "app", data)
	})
}

// An object a replica wrote before it died is removed with its session.
func TestAnAbandonedObjectGoesWithItsSession(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t)
	id := startUpload(t, e)
	leased, err := f.meta.LeaseUpload(ctx, f.scope, "app", id, f.now, ociregistry.DefaultLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	key := f.scope.RegistryID + "/oci/blobs/" + uuid.NewString()
	if err := f.meta.ReserveObject(ctx, f.scope, id, leased.LeaseToken, key); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Put(ctx, key, bytes.NewReader([]byte("half"))); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(30 * 24 * time.Hour)
	if n, err := e.ReapUploads(ctx); err != nil || n != 1 {
		t.Fatalf("reaped %d, %v", n, err)
	}
	wantObjects(t, f, 0)
}

// A session the previous version started, whose chunks are stored under keys
// derived from its id, is continued, finished and cancelled.
func TestASessionOfThePreviousVersionIsContinued(t *testing.T) {
	ctx := context.Background()
	data := []byte("onetwothree")
	for _, n := range []int{1, 2} { // chunks the previous version stored
		for _, cancel := range []bool{false, true} {
			f := newFixture()
			e := f.engine(t)
			id := startUpload(t, e)
			leased, err := f.meta.LeaseUpload(ctx, f.scope, "app", id, f.now, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			for i, key := range []string{"/oci/blobs/" + id, "/oci/uploads/" + id + "/1"}[:n] {
				chunk := data[3*i : 3*i+3]
				h.Write(chunk)
				if _, err := f.store.Put(ctx, f.scope.RegistryID+key, bytes.NewReader(chunk)); err != nil {
					t.Fatal(err)
				}
			}
			old := leased
			old.Offset, old.Chunks = int64(3*n), n
			if old.HashState, err = h.(encoding.BinaryMarshaler).MarshalBinary(); err != nil {
				t.Fatal(err)
			}
			if err := f.meta.CommitUpload(ctx, f.scope, old, 0); err != nil {
				t.Fatal(err)
			}

			next, err := e.AppendUpload(ctx, "app", id, bytes.NewReader(data[3*n:3*n+1]), int64(3*n))
			if err != nil {
				t.Fatalf("%d chunks: append: %v", n, err)
			}
			// The previous version cannot read the state any more, so it does
			// not finish the session without the chunk it cannot find.
			if err := sha256.New().(encoding.BinaryUnmarshaler).UnmarshalBinary(next.HashState); err == nil {
				t.Error("the previous version can still continue the session")
			}
			if cancel {
				if err := e.CancelUpload(ctx, "app", id); err != nil {
					t.Fatal(err)
				}
				wantObjects(t, f, 0)
				continue
			}
			if _, err := e.FinishUpload(ctx, "app", id, digestOf(data), bytes.NewReader(data[3*n+1:])); err != nil {
				t.Fatalf("%d chunks: finish: %v", n, err)
			}
			wantBlob(t, f, "app", data)
			wantObjects(t, f, 1)
		}
	}
}
