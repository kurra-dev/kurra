package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
)

// runCommitChecks holds a storage.Committer to its contract: nothing is
// readable before Commit, Commit publishes exactly the parts it names, and
// Abort discards.
func runCommitChecks(t *testing.T, b Backend) {
	s := newSuite(t, b, b.NewStore(t), nil)
	committer, ok := storage.CommitterOf(s.store)
	if !ok {
		t.Skip("the store is not a storage.Committer")
	}
	ctx := context.Background()
	stater, hasStat := s.store.(storage.Stater)

	begin := func(t *testing.T, name string, size int64) (string, storage.PendingObject) {
		t.Helper()
		key := s.prefix + name
		p, err := committer.Begin(ctx, key, size)
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		t.Cleanup(func() {
			_ = p.Abort(context.Background())
			_ = s.store.Delete(context.Background(), key)
		})
		return key, p
	}
	// sendAll sends data as parts of p's part size, and returns how many.
	sendAll := func(t *testing.T, p storage.PendingObject, data []byte) int {
		t.Helper()
		ps := p.PartSize()
		n := 0
		for off := int64(0); off < int64(len(data)) || n == 0; off += ps {
			size := min(ps, int64(len(data))-off)
			n++
			if err := p.Part(ctx, n, section(data, off, size), size); err != nil {
				t.Fatalf("Part %d: %v", n, err)
			}
		}
		return n
	}
	absent := func(t *testing.T, key, when string) {
		t.Helper()
		if ok, err := s.store.Exists(ctx, key); err != nil || ok {
			t.Fatalf("%s: Exists = %v, %v; want false", when, ok, err)
		}
		if _, err := s.store.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("%s: Get err = %v, want storage.ErrNotFound", when, err)
		}
		if hasStat {
			if _, err := stater.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("%s: Stat err = %v, want storage.ErrNotFound", when, err)
			}
		}
	}
	holds := func(t *testing.T, key string, info storage.ObjectInfo, want []byte) {
		t.Helper()
		rc, err := s.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get after Commit: %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("Get returned %d bytes (err %v), want the %d bytes committed", len(got), err, len(want))
		}
		if info.Size != int64(len(want)) || info.ETag == "" {
			t.Fatalf("Commit = %+v, want size %d and an ETag", info, len(want))
		}
		if hasStat {
			st, err := stater.Stat(ctx, key)
			if err != nil {
				t.Fatalf("Stat after Commit: %v", err)
			}
			if st.Size != info.Size || st.ETag != info.ETag {
				t.Fatalf("Stat = %d %s, Commit said %d %s", st.Size, st.ETag, info.Size, info.ETag)
			}
		}
	}

	t.Run("one part is readable only after Commit", func(t *testing.T) {
		data := randomBytes(t, 64<<10)
		key, p := begin(t, "small.bin", int64(len(data)))
		parts := sendAll(t, p, data)
		absent(t, key, "before Commit")
		info, err := p.Commit(ctx, parts)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		holds(t, key, info, data)
		if err := p.Abort(ctx); err != nil {
			t.Fatalf("Abort after Commit: %v", err)
		}
		holds(t, key, info, data)
		if _, err := p.Commit(ctx, parts); !errors.Is(err, storage.ErrPendingDone) {
			t.Fatalf("second Commit = %v, want ErrPendingDone", err)
		}
	})

	t.Run("an empty object", func(t *testing.T) {
		key, p := begin(t, "empty.bin", 0)
		info, err := p.Commit(ctx, 0)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		holds(t, key, info, nil)
	})

	t.Run("parts are readable only after Commit", func(t *testing.T) {
		_, probe := begin(t, "probe", -1)
		data := randomBytes(t, int(2*probe.PartSize()+1234))
		key, p := begin(t, "multi.bin", int64(len(data)))
		parts := sendAll(t, p, data)
		if parts != 3 {
			t.Fatalf("sent %d parts, want 3", parts)
		}
		absent(t, key, "before Commit")
		info, err := p.Commit(ctx, parts)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		holds(t, key, info, data)
	})

	t.Run("a restart replaces the parts and drops the rest", func(t *testing.T) {
		_, probe := begin(t, "probe", -1)
		ps := probe.PartSize()
		first := randomBytes(t, int(2*ps+10))
		second := randomBytes(t, int(ps+20))
		key, p := begin(t, "restart.bin", -1)
		sendAll(t, p, first)
		parts := sendAll(t, p, second)
		absent(t, key, "before Commit")
		info, err := p.Commit(ctx, parts)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		holds(t, key, info, second)
	})

	t.Run("a restart of a single held part", func(t *testing.T) {
		first, second := randomBytes(t, 100), randomBytes(t, 50)
		key, p := begin(t, "restart-small.bin", -1)
		sendAll(t, p, first)
		sendAll(t, p, second)
		info, err := p.Commit(ctx, 1)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		holds(t, key, info, second)
	})

	t.Run("Abort discards and ends the object", func(t *testing.T) {
		_, probe := begin(t, "probe", -1)
		data := randomBytes(t, int(probe.PartSize()+10))
		key, p := begin(t, "aborted.bin", int64(len(data)))
		parts := sendAll(t, p, data)
		if err := p.Abort(ctx); err != nil {
			t.Fatalf("Abort: %v", err)
		}
		if err := p.Abort(ctx); err != nil {
			t.Fatalf("second Abort: %v", err)
		}
		if _, err := p.Commit(ctx, parts); !errors.Is(err, storage.ErrPendingDone) {
			t.Fatalf("Commit after Abort = %v, want ErrPendingDone", err)
		}
		if err := p.Part(ctx, 1, section(data, 0, 1), 1); !errors.Is(err, storage.ErrPendingDone) {
			t.Fatalf("Part after Abort = %v, want ErrPendingDone", err)
		}
		absent(t, key, "after Abort")
	})

	t.Run("Abort during concurrent Parts", func(t *testing.T) {
		_, probe := begin(t, "probe", -1)
		ps := probe.PartSize()
		data := randomBytes(t, int(4*ps))
		key, p := begin(t, "abort-race.bin", int64(len(data)))
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range 4 {
			wg.Go(func() { errs[i] = p.Part(ctx, i+1, section(data, int64(i)*ps, ps), ps) })
		}
		wg.Go(func() {
			if err := p.Abort(ctx); err != nil {
				t.Errorf("Abort: %v", err)
			}
		})
		wg.Wait()
		for i, err := range errs {
			if err != nil && !errors.Is(err, storage.ErrPendingDone) {
				t.Errorf("Part %d = %v, want nil or ErrPendingDone", i+1, err)
			}
		}
		if _, err := p.Commit(ctx, 4); !errors.Is(err, storage.ErrPendingDone) {
			t.Fatalf("Commit after Abort = %v, want ErrPendingDone", err)
		}
		absent(t, key, "after Abort")
	})

	t.Run("parts outside the rules are refused", func(t *testing.T) {
		_, p := begin(t, "invalid.bin", -1)
		ps := p.PartSize()
		data := randomBytes(t, int(ps+1))
		for _, c := range []struct {
			name string
			n    int
			r    io.ReadSeeker
			size int64
		}{
			{"part 0", 0, section(data, 0, 1), 1},
			{"over MaxParts", storage.MaxParts + 1, section(data, 0, 1), 1},
			{"over the part size", 1, section(data, 0, ps+1), ps + 1},
			{"a size unlike the reader's", 1, section(data, 0, 10), 9},
		} {
			if err := p.Part(ctx, c.n, c.r, c.size); !errors.Is(err, storage.ErrInvalidPart) {
				t.Errorf("Part with %s = %v, want ErrInvalidPart", c.name, err)
			}
		}
		if err := p.Part(ctx, 2, section(data, 0, 10), 10); err != nil {
			t.Fatalf("Part 2: %v", err)
		}
		if _, err := p.Commit(ctx, 2); !errors.Is(err, storage.ErrInvalidPart) {
			t.Fatalf("Commit without part 1 = %v, want ErrInvalidPart", err)
		}
		if err := p.Part(ctx, 1, section(data, 0, 10), 10); err != nil {
			t.Fatalf("Part 1: %v", err)
		}
		if _, err := p.Commit(ctx, 2); !errors.Is(err, storage.ErrInvalidPart) {
			t.Fatalf("Commit with a short part 1 = %v, want ErrInvalidPart", err)
		}
		// A refused Commit leaves the object open.
		if err := p.Part(ctx, 1, section(data, 0, ps), ps); err != nil {
			t.Fatalf("Part 1 again: %v", err)
		}
		info, err := p.Commit(ctx, 2)
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		if info.Size != ps+10 {
			t.Fatalf("Commit size %d, want %d", info.Size, ps+10)
		}
	})
}

func section(data []byte, off, size int64) io.ReadSeeker {
	return io.NewSectionReader(bytes.NewReader(data), off, size)
}
