package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

func putMany(t *testing.T, s *Store, keys []string) {
	t.Helper()
	sem := make(chan struct{}, 16)
	var wg sync.WaitGroup
	errs := make(chan error, len(keys))
	for _, k := range keys {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if _, err := s.Put(context.Background(), k, bytes.NewBufferString("x")); err != nil {
				errs <- fmt.Errorf("put %s: %w", k, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestStore_ListPrefix_Paginates(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	root := "prefixtest-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	var want []string
	for i := 0; i < 7; i++ {
		want = append(want, fmt.Sprintf("%s/a/obj%d", root, i))
	}
	sibling := root + "0/sibling"
	putMany(t, s, append(append([]string{}, want...), sibling))
	t.Cleanup(func() {
		_, _ = s.DeletePrefix(ctx, root+"/")
		_ = s.Delete(ctx, sibling)
	})

	var got []string
	cursor, pages := "", 0
	for {
		page, err := s.ListPrefix(ctx, root+"/", cursor, 3)
		if err != nil {
			t.Fatalf("ListPrefix: %v", err)
		}
		pages++
		for _, o := range page.Objects {
			got = append(got, o.Key)
			if o.Size != 1 {
				t.Errorf("%s: size %d, want 1", o.Key, o.Size)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if pages != 3 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pages=%d got=%v, want %v in 3 pages", pages, got, want)
	}
}

// More keys than one DeleteObjects call can take, plus a sibling prefix
// that must survive.
func TestStore_DeletePrefix_BatchesAndScopes(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	root := "prefixtest-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	var keys []string
	for i := 0; i < maxKeysPerRequest+25; i++ {
		keys = append(keys, fmt.Sprintf("%s/k%04d", root, i))
	}
	sibling := root + "0/keep"
	putMany(t, s, append(keys, sibling))
	t.Cleanup(func() { _ = s.Delete(ctx, sibling) })

	n, err := s.DeletePrefix(ctx, root+"/")
	if err != nil || n != len(keys) {
		t.Fatalf("DeletePrefix = %d, %v; want %d", n, err, len(keys))
	}
	page, err := s.ListPrefix(ctx, root+"/", "", 10)
	if err != nil || len(page.Objects) != 0 {
		t.Fatalf("after delete: %+v, %v", page, err)
	}
	if ok, err := s.Exists(ctx, sibling); err != nil || !ok {
		t.Fatalf("sibling prefix key was deleted: %v, %v", ok, err)
	}
	if n, err := s.DeletePrefix(ctx, root+"/"); err != nil || n != 0 {
		t.Fatalf("second DeletePrefix = %d, %v; want 0, nil", n, err)
	}
}

func TestStore_PrefixEmptyRejected(t *testing.T) {
	s := liveStore(t)
	if _, err := s.ListPrefix(context.Background(), "", "", 10); !errors.Is(err, storage.ErrEmptyPrefix) {
		t.Fatalf("ListPrefix(\"\") err = %v", err)
	}
	if _, err := s.DeletePrefix(context.Background(), ""); !errors.Is(err, storage.ErrEmptyPrefix) {
		t.Fatalf("DeletePrefix(\"\") err = %v", err)
	}
}
