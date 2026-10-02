package memstore

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
)

func TestStore_Stat(t *testing.T) {
	s := New()
	ctx := context.Background()

	if _, err := s.Stat(ctx, "k"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat(missing) err = %v, want ErrNotFound", err)
	}
	if _, err := s.Put(ctx, "k", bytes.NewBufferString("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	a, err := s.Stat(ctx, "k")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if a.Size != 5 || a.ETag == "" || a.LastModified.IsZero() {
		t.Fatalf("Stat = %+v, want size 5 with ETag and LastModified", a)
	}
	if _, err := s.Put(ctx, "k", bytes.NewBufferString("world")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if b, _ := s.Stat(ctx, "k"); b.ETag == a.ETag {
		t.Fatal("ETag must change with the content")
	}
	_ = s.Delete(ctx, "k")
	if _, err := s.Stat(ctx, "k"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat after Delete err = %v, want ErrNotFound", err)
	}
}
