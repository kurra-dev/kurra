package cache

import (
	"bytes"
	"os"
	"testing"
)

// A stream written in pieces of every size, larger in all than the write
// buffer, is the spooled file byte for byte once the spool is ready, and
// readying it twice changes nothing.
func TestContentSpool_HoldsTheWholeStream(t *testing.T) {
	s := newContentSpool("", nil, defaultSpoolMaxFileBytes)
	if s == nil {
		t.Skip("no temp directory")
	}
	defer s.Close()
	var want bytes.Buffer
	for i := 0; want.Len() < 3*spoolBufferBytes; i++ {
		chunk := bytes.Repeat([]byte{byte(i)}, i%(spoolBufferBytes/2)+1)
		want.Write(chunk)
		if n, err := s.Write(chunk); n != len(chunk) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	for range 2 {
		path, ok := s.ready()
		if !ok {
			t.Fatal("spool not ready")
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("spool holds %d bytes, want the %d written", len(got), want.Len())
		}
	}
}

// Writes that do not fill the buffer still reach the file when it is read.
func TestContentSpool_FlushesAShortStream(t *testing.T) {
	s := newContentSpool("", nil, defaultSpoolMaxFileBytes)
	if s == nil {
		t.Skip("no temp directory")
	}
	defer s.Close()
	_, _ = s.Write([]byte("short"))
	if info, err := s.f.Stat(); err != nil || info.Size() != 0 {
		t.Fatalf("before ready the file holds %v bytes (%v): writes are buffered", info.Size(), err)
	}
	path, ok := s.ready()
	if got, _ := os.ReadFile(path); !ok || string(got) != "short" {
		t.Fatalf("spool holds %q", got)
	}
}
