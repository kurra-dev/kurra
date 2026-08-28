package localfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/therealgambo/cachegate/internal/storage"
)

func TestStore_PutGetExists_RoundTrip(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	if exists, _ := s.Exists(ctx, "a/b/c"); exists {
		t.Fatal("expected key to not exist yet")
	}

	n, err := s.Put(ctx, "a/b/c", bytes.NewBufferString("hello"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if n != 5 {
		t.Fatalf("Put returned %d bytes, want 5", n)
	}

	if exists, err := s.Exists(ctx, "a/b/c"); err != nil || !exists {
		t.Fatalf("Exists: %v, %v", exists, err)
	}

	rc, err := s.Get(ctx, "a/b/c")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "hello" {
		t.Fatalf("unexpected body: %q", body)
	}

	if err := s.Delete(ctx, "a/b/c"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if exists, _ := s.Exists(ctx, "a/b/c"); exists {
		t.Fatal("expected key to be gone after Delete")
	}
}

func TestStore_Get_NotFound(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := s.Get(context.Background(), "missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("got %v, want storage.ErrNotFound", err)
	}
}

func TestStore_Delete_AbsentKeyIsNotAnError(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Delete(context.Background(), "never-existed"); err != nil {
		t.Fatalf("Delete of an absent key: %v", err)
	}
}

// TestStore_Put_NotVisibleUntilComplete is the fix this test guards:
// Put used to os.Create the destination file immediately, so a concurrent
// Exists/Get could observe a partially-written file while Put was still
// copying. Put now writes to a temp file and renames it into place only
// once the copy has fully succeeded.
func TestStore_Put_NotVisibleUntilComplete(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	pr, pw := io.Pipe()
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := s.Put(ctx, "slow-key", pr); err != nil {
			t.Errorf("Put: %v", err)
		}
	})

	if _, err := pw.Write([]byte("partial-")); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}

	// Put is blocked mid-copy (io.Pipe has no buffer, so the write above
	// only returns once Put has read it) — the key must not exist yet.
	if exists, _ := s.Exists(ctx, "slow-key"); exists {
		t.Fatal("expected the key to not exist while Put is still in progress")
	}

	if _, err := pw.Write([]byte("rest")); err != nil {
		t.Fatalf("write second chunk: %v", err)
	}
	pw.Close()
	wg.Wait()

	rc, err := s.Get(ctx, "slow-key")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "partial-rest" {
		t.Fatalf("unexpected body: %q", body)
	}
}
