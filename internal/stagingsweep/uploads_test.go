package stagingsweep

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// uploadStore is a memstore with incomplete uploads, listed pageSize at a time
// in key and upload-id order, as S3 lists them.
type uploadStore struct {
	*memstore.Store
	pageSize int

	mu        sync.Mutex
	uploads   []storage.IncompleteUpload
	next      int
	failAbort map[string]bool
}

func newUploadStore() *uploadStore {
	return &uploadStore{Store: memstore.New(), pageSize: 100, failAbort: map[string]bool{}}
}

func (s *uploadStore) start(key string, initiated time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	u := storage.IncompleteUpload{Key: key, UploadID: fmt.Sprintf("u%06d", s.next), Initiated: initiated}
	s.uploads = append(s.uploads, u)
	slices.SortFunc(s.uploads, compareUploads)
	return u.UploadID
}

// complete finishes an upload, as CompleteMultipartUpload does: it fails if
// the upload was aborted.
func (s *uploadStore) complete(key, id string) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.uploads, func(u storage.IncompleteUpload) bool { return u.UploadID == id })
	if i >= 0 {
		s.uploads = slices.Delete(s.uploads, i, i+1)
	}
	s.mu.Unlock()
	if i < 0 {
		return errors.New("NoSuchUpload")
	}
	_, err := s.Put(context.Background(), key, strings.NewReader(id))
	return err
}

func (s *uploadStore) open() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, len(s.uploads))
	for i, u := range s.uploads {
		keys[i] = u.Key
	}
	return keys
}

func compareUploads(a, b storage.IncompleteUpload) int {
	return cmp.Or(strings.Compare(a.Key, b.Key), strings.Compare(a.UploadID, b.UploadID))
}

func (s *uploadStore) ListIncompleteUploads(_ context.Context, prefix, cursor string, olderThan time.Time) (storage.UploadPage, error) {
	if prefix == "" {
		return storage.UploadPage{}, storage.ErrEmptyPrefix
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key, id, _ := strings.Cut(cursor, "\x00")
	after := storage.IncompleteUpload{Key: key, UploadID: id}
	var page storage.UploadPage
	scanned := 0
	for _, u := range s.uploads {
		if !strings.HasPrefix(u.Key, prefix) || (cursor != "" && compareUploads(u, after) <= 0) {
			continue
		}
		if scanned == s.pageSize {
			page.NextCursor = after.Key + "\x00" + after.UploadID
			break
		}
		scanned++
		after = u
		if u.Initiated.Before(olderThan) {
			page.Uploads = append(page.Uploads, u)
		}
	}
	return page, nil
}

func (s *uploadStore) AbortUpload(_ context.Context, _, uploadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failAbort[uploadID] {
		return errors.New("access denied")
	}
	s.uploads = slices.DeleteFunc(s.uploads, func(u storage.IncompleteUpload) bool { return u.UploadID == uploadID })
	return nil
}

func uploadFixture(t *testing.T) (*Job, *uploadStore) {
	t.Helper()
	store := newUploadStore()
	return &Job{
		Tenants:    fakeTenants{"t1", "t2"},
		Registries: fakeRegistries{"t1": {{ID: "reg-1"}, {ID: "reg-2"}}},
		Stores:     fakeStores{"t1": storage.NewInstrumentedStore(store, sdktrace.NewTracerProvider(), noop.NewMeterProvider())},
	}, store
}

// Old uploads under the tenant's and each registry's prefix are aborted, over
// many pages; nothing outside those prefixes is touched, nor anything younger
// than the bound.
func TestAbortUploads_AbortsOldUploadsUnderTheTenantsPrefixesOnly(t *testing.T) {
	job, store := uploadFixture(t)
	old := time.Now().Add(-25 * time.Hour)
	for i := range 1200 {
		store.start(fmt.Sprintf("reg-1/u0123456789ab/npm/x/pkg-%d.tgz", i), old)
	}
	store.start("reg-1/.pending/aaaa/npm/x/pkg-1.0.0.tgz", old)
	store.start("reg-2/oci/blobs/sha256:abc", old)
	store.start("t1/npm/x/pkg-1.0.0.tgz", old)
	kept := []string{
		"reg-1/young.tgz",
		"reg-1x/old.tgz",
		"reg-3/old.tgz",
		"t2/old.tgz",
		"other/old.tgz",
		".kurra/old",
	}
	store.start(kept[0], time.Now())
	for _, k := range kept[1:] {
		store.start(k, old)
	}

	res, err := job.AbortUploads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Aborted != 1203 || res.Failed != 0 || res.Tenants != 2 {
		t.Fatalf("result %+v, want 1203 aborted over 2 tenants", res)
	}
	got := store.open()
	slices.Sort(kept)
	if !slices.Equal(got, kept) {
		t.Fatalf("open uploads %v, want %v", got, kept)
	}
}

// An upload that cannot be aborted does not stop the rest of the pass, and the
// tenant is counted as failed so the next run tries again.
func TestAbortUploads_AnAbortErrorDoesNotStopThePass(t *testing.T) {
	job, store := uploadFixture(t)
	old := time.Now().Add(-25 * time.Hour)
	var ids []string
	for i := range 250 {
		ids = append(ids, store.start(fmt.Sprintf("reg-1/k%04d", i), old))
	}
	store.start("reg-2/k", old)
	store.start("t1/k", old)
	store.failAbort[ids[0]], store.failAbort[ids[120]] = true, true

	res, err := job.AbortUploads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Aborted != 250 || res.Failed != 1 {
		t.Fatalf("result %+v, want 250 aborted and the tenant failed", res)
	}
	if got := store.open(); len(got) != 2 {
		t.Fatalf("open uploads %v, want only the two that failed", got)
	}

	clear(store.failAbort)
	if res, err := job.AbortUploads(context.Background()); err != nil || res.Aborted != 2 || res.Failed != 0 {
		t.Fatalf("the next run: %+v, %v; want the two left aborted", res, err)
	}
}

// A store with no notion of an open upload has nothing to sweep.
func TestAbortUploads_AStoreWithoutUploadsIsSkipped(t *testing.T) {
	job, _ := fixture(t)
	res, err := job.AbortUploads(context.Background())
	if err != nil || res.Aborted != 0 || res.Failed != 0 || res.Tenants != 2 {
		t.Fatalf("result %+v, err %v", res, err)
	}
}

// Sweeps that run while uploads are being written abort only the old ones:
// each upload started during the sweeps is younger than the bound, is left
// open, and completes afterwards.
func TestAbortUploads_ConcurrentWithYoungUploads(t *testing.T) {
	job, store := uploadFixture(t)
	old := time.Now().Add(-25 * time.Hour)
	for i := range 500 {
		store.start(fmt.Sprintf("reg-1/old/%04d", i), old)
	}

	var wg sync.WaitGroup
	results := make(chan Result, 4)
	for range 4 {
		wg.Go(func() {
			res, err := job.AbortUploads(context.Background())
			if err != nil {
				t.Error(err)
			}
			results <- res
		})
	}
	type started struct{ key, id string }
	young := make(chan started, 200)
	wg.Go(func() {
		for i := range 200 {
			key := fmt.Sprintf("reg-1/young/%04d", i)
			young <- started{key, store.start(key, time.Now())}
		}
		close(young)
	})
	wg.Wait()
	close(results)

	// Two sweeps can both abort one upload, so this is a floor.
	total := 0
	for r := range results {
		total += r.Aborted
	}
	if total < 500 {
		t.Fatalf("the sweeps aborted %d uploads between them, want the 500 old ones", total)
	}
	for u := range young {
		if err := store.complete(u.key, u.id); err != nil {
			t.Fatalf("%s could not complete after the sweeps: %v", u.key, err)
		}
		if !exists(t, store, u.key) {
			t.Fatalf("%s is not readable after completing", u.key)
		}
	}
	if left := store.open(); len(left) != 0 {
		t.Fatalf("uploads left open: %v", left)
	}
}

// pausedBody sends n bytes, waiting at half for release to close.
type pausedBody struct {
	n, sent  int64
	reached  chan struct{}
	release  chan struct{}
	signaled bool
}

func (b *pausedBody) Read(p []byte) (int, error) {
	if b.sent == b.n {
		return 0, io.EOF
	}
	if b.sent >= b.n/2 && !b.signaled {
		b.signaled = true
		close(b.reached)
		<-b.release
	}
	limit := b.n - b.sent
	if !b.signaled {
		limit = b.n/2 - b.sent
	}
	n := int(min(int64(len(p)), limit))
	clear(p[:n])
	b.sent += int64(n)
	return n, nil
}

// Against a real S3-compatible store: sweeps that run while a large write is
// halfway through its multipart upload leave it alone, and the write then
// completes.
func TestAbortUploads_LiveUploadInProgressCompletes(t *testing.T) {
	job, l, _, reg := liveFixture(t)
	key := registries.StoragePrefix(reg) + "npm/x/pkg-1.0.0.tgz"
	t.Cleanup(func() { _ = l.store.Delete(context.Background(), key) })
	body := &pausedBody{n: 3 * manager.DefaultUploadPartSize, reached: make(chan struct{}), release: make(chan struct{})}

	put := make(chan error, 1)
	go func() {
		_, err := l.store.Put(context.Background(), key, body)
		put <- err
	}()
	select {
	case <-body.reached:
	case err := <-put:
		t.Fatalf("the write ended before it was paused: %v", err)
	case <-time.After(time.Minute):
		t.Fatal("the write never reached its pause")
	}
	if open := l.open(t, registries.StoragePrefix(reg)); len(open) != 1 {
		close(body.release)
		t.Fatalf("open uploads %v, want the write in progress", open)
	}

	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if res, err := job.AbortUploads(context.Background()); err != nil || res.Aborted != 0 {
				t.Errorf("sweep: %+v, %v; want nothing aborted", res, err)
			}
		})
	}
	wg.Wait()
	close(body.release)

	if err := <-put; err != nil {
		t.Fatalf("the write failed after the sweeps: %v", err)
	}
	rc, err := l.store.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := io.Copy(io.Discard, rc)
	_ = rc.Close()
	if n != body.n {
		t.Fatalf("stored %d bytes, want %d", n, body.n)
	}
}

// Against a real S3-compatible store: more open uploads than one listing
// returns are all aborted.
func TestAbortUploads_LivePagesPastOneListing(t *testing.T) {
	job, l, tenant, reg := liveFixture(t)
	job.Now = everythingOld
	const n = 1005
	keys := make(chan string, n)
	for i := range n {
		owner := registries.StoragePrefix(reg)
		if i < 4 {
			owner = tenant + "/"
		}
		keys <- fmt.Sprintf("%sk%05d", owner, i)
	}
	close(keys)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for k := range keys {
				if _, err := l.client.CreateMultipartUpload(t.Context(), &awss3.CreateMultipartUploadInput{Bucket: aws.String(l.bucket), Key: aws.String(k)}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}

	res, err := job.AbortUploads(context.Background())
	if err != nil || res.Aborted != n || res.Failed != 0 {
		t.Fatalf("result %+v, %v; want all %d aborted", res, err, n)
	}
	if left := len(l.open(t, registries.StoragePrefix(reg))) + len(l.open(t, tenant+"/")); left != 0 {
		t.Fatalf("%d uploads left open", left)
	}
}
