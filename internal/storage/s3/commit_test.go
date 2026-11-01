package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/kurra-dev/kurra/internal/storage"
)

// commitFake records the multipart calls a pending object sends. UploadPart
// waits on gate when it is set, until the gate closes or its context ends.
type commitFake struct {
	manager.UploadAPIClient
	gate chan struct{}

	mu        sync.Mutex
	ops       []string
	inflight  int
	peak      int
	completed []types.CompletedPart
	partETags int
	abortErr  error // the abort context's error when it was sent
	abortResp error
	deadline  bool // Complete had a deadline
}

func (f *commitFake) op(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, name)
}

func (f *commitFake) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ops)
}

func (f *commitFake) PutObject(_ context.Context, in *awss3.PutObjectInput, _ ...func(*awss3.Options)) (*awss3.PutObjectOutput, error) {
	f.op(fmt.Sprintf("PutObject %d", aws.ToInt64(in.ContentLength)))
	return &awss3.PutObjectOutput{ETag: aws.String(`"put"`)}, nil
}

func (f *commitFake) CreateMultipartUpload(context.Context, *awss3.CreateMultipartUploadInput, ...func(*awss3.Options)) (*awss3.CreateMultipartUploadOutput, error) {
	f.op("Create")
	return &awss3.CreateMultipartUploadOutput{UploadId: aws.String("upload-1")}, nil
}

func (f *commitFake) UploadPart(ctx context.Context, in *awss3.UploadPartInput, _ ...func(*awss3.Options)) (*awss3.UploadPartOutput, error) {
	f.mu.Lock()
	f.ops = append(f.ops, fmt.Sprintf("UploadPart %d", aws.ToInt32(in.PartNumber)))
	f.inflight++
	f.peak = max(f.peak, f.inflight)
	f.partETags++
	etag := fmt.Sprintf(`"p%d-%d"`, aws.ToInt32(in.PartNumber), f.partETags)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inflight--
		f.mu.Unlock()
	}()
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &awss3.UploadPartOutput{ETag: aws.String(etag)}, nil
}

func (f *commitFake) CompleteMultipartUpload(ctx context.Context, in *awss3.CompleteMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.CompleteMultipartUploadOutput, error) {
	_, hasDeadline := ctx.Deadline()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "Complete")
	f.completed = in.MultipartUpload.Parts
	f.deadline = hasDeadline
	return &awss3.CompleteMultipartUploadOutput{ETag: aws.String(`"multi-3"`)}, nil
}

func (f *commitFake) AbortMultipartUpload(ctx context.Context, _ *awss3.AbortMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.AbortMultipartUploadOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "Abort")
	f.abortErr = ctx.Err()
	return &awss3.AbortMultipartUploadOutput{}, f.abortResp
}

func fakeCommitStore(f *commitFake) *Store {
	return &Store{multipart: abortDetached{f}, bucket: "b"}
}

// zeros backs every part in these tests.
var zeros = make([]byte, commitPartSize)

func part(size int64) io.ReadSeeker { return io.NewSectionReader(bytes.NewReader(zeros), 0, size) }

func begin(t *testing.T, s *Store, size int64) storage.PendingObject {
	t.Helper()
	p, err := s.Begin(t.Context(), "k", size)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCommit_OnePartIsOnePut(t *testing.T) {
	f := &commitFake{}
	p := begin(t, fakeCommitStore(f), 1000)
	if err := p.Part(t.Context(), 1, part(1000), 1000); err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("Part 1 sent %v, want nothing before Commit", calls)
	}
	info, err := p.Commit(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); !slices.Equal(calls, []string{"PutObject 1000"}) {
		t.Fatalf("calls %v, want one PutObject", calls)
	}
	if info.Size != 1000 || info.ETag != `"put"` {
		t.Fatalf("Commit = %+v", info)
	}
	if err := p.Abort(t.Context()); err != nil || len(f.calls()) != 1 {
		t.Fatalf("Abort after Commit = %v, calls %v; want a no-op", err, f.calls())
	}
}

// The configured part size is used, kept at or above S3's minimum, and still
// grown for an object that needs larger parts to fit.
func TestCommit_PartSizeFromConfig(t *testing.T) {
	for _, tc := range []struct {
		configured, size, want int64
	}{
		{0, 1000, commitPartSize},
		{8 << 20, 1000, 8 << 20},
		{1 << 20, 1000, minCommitPartSize},
		{8 << 20, 200 << 30, (200<<30 + storage.MaxParts - 1) / storage.MaxParts},
	} {
		s := fakeCommitStore(&commitFake{})
		s.commitPartSize = tc.configured
		if got := begin(t, s, tc.size).PartSize(); got != tc.want {
			t.Errorf("configured %d, size %d: part size %d, want %d", tc.configured, tc.size, got, tc.want)
		}
	}
}

func TestCommit_MultipartListsThePartsInOrder(t *testing.T) {
	f := &commitFake{}
	p := begin(t, fakeCommitStore(f), 2*commitPartSize+5)
	// Out of order, and part 1 last: it is held until part 2 creates the upload.
	for _, n := range []int{3, 2, 1} {
		size := int64(commitPartSize)
		if n == 3 {
			size = 5
		}
		if err := p.Part(t.Context(), n, part(size), size); err != nil {
			t.Fatalf("Part %d: %v", n, err)
		}
	}
	info, err := p.Commit(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); calls[0] != "Create" || calls[len(calls)-1] != "Complete" || len(calls) != 5 {
		t.Fatalf("calls %v, want Create, three parts, Complete", calls)
	}
	var nums []int32
	for _, cp := range f.completed {
		nums = append(nums, aws.ToInt32(cp.PartNumber))
	}
	if !slices.Equal(nums, []int32{1, 2, 3}) {
		t.Fatalf("completed parts %v, want 1 2 3", nums)
	}
	if !f.deadline {
		t.Fatal("Complete was sent without a deadline")
	}
	if info.Size != 2*commitPartSize+5 || info.ETag != `"multi-3"` {
		t.Fatalf("Commit = %+v", info)
	}
}

// Part 1 sent before part 2 is held, then uploaded with part 2.
func TestCommit_HeldFirstPartGoesUpWithTheSecond(t *testing.T) {
	f := &commitFake{}
	p := begin(t, fakeCommitStore(f), -1)
	for n := 1; n <= 2; n++ {
		if err := p.Part(t.Context(), n, part(commitPartSize), commitPartSize); err != nil {
			t.Fatal(err)
		}
	}
	if calls := f.calls(); !slices.Equal(calls, []string{"Create", "UploadPart 1", "UploadPart 2"}) {
		t.Fatalf("calls %v", calls)
	}
}

// A restart sends part numbers from 1 again; Commit lists only the parts of
// the last attempt, with their own ETags.
func TestCommit_RestartListsTheLastAttempt(t *testing.T) {
	f := &commitFake{}
	p := begin(t, fakeCommitStore(f), -1)
	for n := 1; n <= 3; n++ {
		if err := p.Part(t.Context(), n, part(commitPartSize), commitPartSize); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Part(t.Context(), 1, part(commitPartSize), commitPartSize); err != nil {
		t.Fatal(err)
	}
	if err := p.Part(t.Context(), 2, part(7), 7); err != nil {
		t.Fatal(err)
	}
	info, err := p.Commit(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.completed) != 2 || aws.ToString(f.completed[0].ETag) != `"p1-4"` || aws.ToString(f.completed[1].ETag) != `"p2-5"` {
		t.Fatalf("completed %+v, want the second sends of parts 1 and 2", f.completed)
	}
	if info.Size != commitPartSize+7 {
		t.Fatalf("size %d", info.Size)
	}
}

func TestCommit_AtMostFourPartsInFlight(t *testing.T) {
	f := &commitFake{gate: make(chan struct{})}
	p := begin(t, fakeCommitStore(f), -1)
	var wg sync.WaitGroup
	for n := 2; n <= 13; n++ {
		wg.Go(func() {
			if err := p.Part(t.Context(), n, part(commitPartSize), commitPartSize); err != nil {
				t.Errorf("Part %d: %v", n, err)
			}
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		in := f.inflight
		f.mu.Unlock()
		if in == partsInFlight || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	if f.peak != partsInFlight {
		t.Fatalf("peak %d parts in flight, want %d", f.peak, partsInFlight)
	}
}

// Abort stops the parts in flight, aborts the upload once on a live context
// even when the caller's has ended, and is safe to repeat at once.
func TestAbort_StopsPartsInFlight(t *testing.T) {
	f := &commitFake{gate: make(chan struct{})}
	p := begin(t, fakeCommitStore(f), -1)
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() { errs[i] = p.Part(t.Context(), i+2, part(commitPartSize), commitPartSize) })
	}
	for {
		f.mu.Lock()
		in := f.inflight
		f.mu.Unlock()
		if in > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 3 {
		wg.Go(func() {
			if err := p.Abort(ctx); err != nil {
				t.Errorf("Abort: %v", err)
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, storage.ErrPendingDone) {
			t.Errorf("Part %d = %v, want nil or ErrPendingDone", i+2, err)
		}
	}
	aborts := 0
	for _, c := range f.calls() {
		if c == "Abort" {
			aborts++
		}
	}
	if aborts != 1 || f.abortErr != nil {
		t.Fatalf("%d aborts, context error %v; want one on a live context", aborts, f.abortErr)
	}
	if _, err := p.Commit(t.Context(), 1); !errors.Is(err, storage.ErrPendingDone) {
		t.Fatalf("Commit after Abort = %v", err)
	}
}

func TestAbort_WithoutAnUploadSendsNothing(t *testing.T) {
	f := &commitFake{}
	p := begin(t, fakeCommitStore(f), -1)
	if err := p.Part(t.Context(), 1, part(10), 10); err != nil {
		t.Fatal(err)
	}
	if err := p.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("calls %v, want none", calls)
	}
}

func TestAbort_UploadAlreadyGoneIsNotAnError(t *testing.T) {
	f := &commitFake{abortResp: &smithy.GenericAPIError{Code: "NoSuchUpload"}}
	p := begin(t, fakeCommitStore(f), -1)
	if err := p.Part(t.Context(), 2, part(10), 10); err != nil {
		t.Fatal(err)
	}
	if err := p.Abort(t.Context()); err != nil {
		t.Fatalf("Abort = %v, want nil for an upload already gone", err)
	}
}

// A known size that would need more than MaxParts parts gets larger parts.
func TestBegin_PartSizeFitsTheObject(t *testing.T) {
	s := fakeCommitStore(&commitFake{})
	if got := begin(t, s, 1<<30).PartSize(); got != commitPartSize {
		t.Fatalf("1 GiB: part size %d, want %d", got, commitPartSize)
	}
	const huge = 400 << 30
	if got := begin(t, s, huge).PartSize(); got*storage.MaxParts < huge || got <= commitPartSize {
		t.Fatalf("400 GiB: part size %d does not fit in %d parts", got, storage.MaxParts)
	}
}
