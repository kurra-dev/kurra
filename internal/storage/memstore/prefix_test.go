package memstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
)

func putAll(t *testing.T, s *Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, err := s.Put(context.Background(), k, bytes.NewBufferString("data-"+k)); err != nil {
			t.Fatalf("Put %s: %v", k, err)
		}
	}
}

func TestStore_ListPrefix_Paginates(t *testing.T) {
	s := New()
	ctx := context.Background()
	var want []string
	for i := 0; i < 7; i++ {
		want = append(want, fmt.Sprintf("reg1/obj%d", i))
	}
	putAll(t, s, want...)
	putAll(t, s, "reg10/other", "reg2/other")

	var got []string
	cursor := ""
	pages := 0
	for {
		page, err := s.ListPrefix(ctx, "reg1/", cursor, 3)
		if err != nil {
			t.Fatalf("ListPrefix: %v", err)
		}
		pages++
		for _, o := range page.Objects {
			got = append(got, o.Key)
			if o.Size != int64(len("data-"+o.Key)) {
				t.Errorf("%s: size %d", o.Key, o.Size)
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

func TestStore_ListPrefix_ExactMultipleHasNoExtraPage(t *testing.T) {
	s := New()
	putAll(t, s, "p/a", "p/b")
	page, err := s.ListPrefix(context.Background(), "p/", "", 2)
	if err != nil || len(page.Objects) != 2 || page.NextCursor != "" {
		t.Fatalf("page = %+v, %v", page, err)
	}
}

func TestStore_DeletePrefix(t *testing.T) {
	s := New()
	ctx := context.Background()
	putAll(t, s, "reg1/a", "reg1/sub/b", "reg10/c", "reg2/d")

	n, err := s.DeletePrefix(ctx, "reg1/")
	if err != nil || n != 2 {
		t.Fatalf("DeletePrefix = %d, %v; want 2", n, err)
	}
	for _, k := range []string{"reg1/a", "reg1/sub/b"} {
		if ok, _ := s.Exists(ctx, k); ok {
			t.Errorf("%s still exists", k)
		}
	}
	for _, k := range []string{"reg10/c", "reg2/d"} {
		if ok, _ := s.Exists(ctx, k); !ok {
			t.Errorf("%s was deleted but is outside the prefix", k)
		}
	}
	if n, err := s.DeletePrefix(ctx, "reg1/"); err != nil || n != 0 {
		t.Fatalf("second DeletePrefix = %d, %v; want 0, nil", n, err)
	}
}

func TestStore_PrefixEmptyRejected(t *testing.T) {
	s := New()
	putAll(t, s, "a")
	if _, err := s.ListPrefix(context.Background(), "", "", 10); !errors.Is(err, storage.ErrEmptyPrefix) {
		t.Fatalf("ListPrefix(\"\") err = %v", err)
	}
	if _, err := s.DeletePrefix(context.Background(), ""); !errors.Is(err, storage.ErrEmptyPrefix) {
		t.Fatalf("DeletePrefix(\"\") err = %v", err)
	}
	if s.Len() != 1 {
		t.Fatal("empty-prefix delete removed data")
	}
}
