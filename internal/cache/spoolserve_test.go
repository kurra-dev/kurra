package cache

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

// readSlowly reads rc in small reads, pausing after the first.
func readSlowly(t *testing.T, rc io.ReadCloser, pause time.Duration) []byte {
	t.Helper()
	var out bytes.Buffer
	buf := make([]byte, 1<<10)
	for first := true; ; first = false {
		n, err := rc.Read(buf)
		out.Write(buf[:n])
		if first {
			time.Sleep(pause)
		}
		if err == io.EOF {
			return out.Bytes()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func fillOf(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i/251)
	}
	return b
}

// A reader that keeps a committed file's spool past its time reads the rest
// from storage, from where it was, and gives the spool back.
func TestFill_ASlowReaderMovesToStorageFromWhereItWas(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	gw.spoolServeFor = 30 * time.Millisecond
	body := fillOf(200 << 10)
	adapter := &heldBodyAdapter{body: body}

	noGoroutineLeak(t, group, func() {
		d, err := gw.Deliver(context.Background(), robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := d.Body.(*spoolReader)
		if !ok {
			t.Fatalf("delivery = %T, want the spool", d.Body)
		}
		got := readSlowly(t, r, 50*time.Millisecond)
		if r.rc == nil {
			t.Fatal("the reader never moved to storage")
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("read %d bytes that differ from the file", len(got))
		}
		if n := gw.serveBudget.inUse(); n != 0 {
			t.Fatalf("the moved reader still holds %d of the spool", n)
		}
		_ = r.Close()
	})
	spoolLeft(t, gw, dir)
}

// While the spool of committed files is nearly full, a reader reads from
// storage, and a file with no room on it is served from storage outright.
func TestFill_ReadersLeaveASpoolShortOfRoom(t *testing.T) {
	t.Run("nearly full", func(t *testing.T) {
		gw, group, dir := fillGateway(t, newCommitStore(), WithSpoolServeBudget(36<<10))
		adapter := &heldBodyAdapter{body: fillOf(16 << 10)}
		noGoroutineLeak(t, group, func() {
			d, err := gw.Deliver(context.Background(), robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(d.Body)
			if err != nil || !bytes.Equal(got, adapter.body) {
				t.Fatalf("read %d bytes, err %v", len(got), err)
			}
			if r, ok := d.Body.(*spoolReader); !ok || r.rc == nil {
				t.Fatal("the reader did not move to storage")
			}
			_ = d.Body.Close()
		})
		spoolLeft(t, gw, dir)
	})
	t.Run("no room", func(t *testing.T) {
		gw, group, dir := fillGateway(t, newCommitStore(), WithSpoolServeBudget(1))
		adapter := &heldBodyAdapter{body: fillOf(16 << 10)}
		noGoroutineLeak(t, group, func() {
			r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
			if r.err != nil || !bytes.Equal(r.body, adapter.body) {
				t.Fatalf("read %d bytes, err %v", len(r.body), r.err)
			}
			if _, fromSpool := r.d.Body.(*spoolReader); fromSpool {
				t.Fatal("served from a spool with no room for it")
			}
		})
		spoolLeft(t, gw, dir)
	})
}

// A reader stays on the spool when the object in storage is no longer the
// one committed: it never mixes the bytes of two objects.
func TestFill_AReaderStaysWhenTheStoredObjectChanged(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	gw.spoolServeFor = time.Millisecond
	body := fillOf(64 << 10)
	adapter := &heldBodyAdapter{body: body}

	noGoroutineLeak(t, group, func() {
		d, err := gw.Deliver(context.Background(), robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Put(context.Background(), storageKey(robustnessPrincipal, fillArtifact), bytes.NewReader(fillOf(64<<10+1))); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		got := readSlowly(t, d.Body, 0)
		if !bytes.Equal(got, body) {
			t.Fatalf("read %d bytes that are not the committed file", len(got))
		}
		if r := d.Body.(*spoolReader); r.rc != nil {
			t.Fatal("moved to an object that is not the one committed")
		}
		_ = d.Body.Close()
	})
	spoolLeft(t, gw, dir)
}
