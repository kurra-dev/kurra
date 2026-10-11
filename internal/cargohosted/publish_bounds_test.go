package cargohosted_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// countingReader records how many body bytes the handler actually pulled.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func newBoundedRouter(t *testing.T, maxCrate int64) (http.Handler, *env) {
	t.Helper()
	e := newEnv(t)
	e.handler.MaxPublishBytes = maxCrate
	return e.router(), e
}

// doCountedPut sends body as a publish; contentLength -1 sends it chunked.
func doCountedPut(router http.Handler, body []byte, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, hostedURL+"/api/v1/crates/new", cr)
	req.ContentLength = contentLength
	req.Header.Set("Authorization", "kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

// allocatedDuring reports the bytes the heap allocated while fn ran.
func allocatedDuring(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func u32(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }

// A forged length prefix is checked against its limit and against the bytes
// the request says it has before anything is allocated.
func TestPublish_LengthPrefixBombDoesNotAllocate(t *testing.T) {
	router, e := newBoundedRouter(t, 1024)
	metaJSON := []byte(`{"name":"bomb","vers":"1.0.0"}`)

	cases := []struct {
		name string
		body []byte
		want int
	}{
		{"metadata length 4 GiB", u32(0xFFFFFFFF), http.StatusRequestEntityTooLarge},
		{"crate length 4 GiB", append(append(u32(uint32(len(metaJSON))), metaJSON...), u32(0xFFFFFFFF)...), http.StatusRequestEntityTooLarge},
		{"metadata length past the body", u32(1 << 20), http.StatusBadRequest},
		{"crate length past the body", append(append(u32(uint32(len(metaJSON))), metaJSON...), u32(1000)...), http.StatusBadRequest},
		{"no lengths at all", nil, http.StatusBadRequest},
		{"half a length prefix", []byte{1, 0}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		for _, length := range []string{"sized", "chunked"} {
			t.Run(tc.name+"/"+length, func(t *testing.T) {
				contentLength := int64(len(tc.body))
				if length == "chunked" {
					contentLength = -1
				}
				var rec *httptest.ResponseRecorder
				alloc := allocatedDuring(func() { rec, _ = doCountedPut(router, tc.body, contentLength) })
				if alloc > 16<<20 {
					t.Fatalf("handler allocated %d bytes for a %d-byte body", alloc, len(tc.body))
				}
				requireCargoError(t, rec, tc.want)
			})
		}
	}
	if e.blobs.Len() != 0 {
		t.Fatal("a rejected publish stored something")
	}
}

func TestPublish_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, _ := newBoundedRouter(t, 1024)
	body := buildPublishBody(t, meta("big", "1.0.0"), make([]byte, 32<<20))

	rec, cr := doCountedPut(router, body, int64(len(body)))
	requireCargoError(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
}

func TestPublish_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, _ := newBoundedRouter(t, 1024)
	body := buildPublishBody(t, meta("big", "1.0.0"), make([]byte, 32<<20))

	rec, cr := doCountedPut(router, body, -1)
	requireCargoError(t, rec, http.StatusRequestEntityTooLarge)
	// The crate length is refused as soon as it is read, so only the
	// metadata frame was consumed.
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want only the metadata frame", cr.n)
	}
}

func TestPublish_CrateJustOverLimitRejected(t *testing.T) {
	router, e := newBoundedRouter(t, 1024)
	body := buildPublishBody(t, meta("big", "1.0.0"), make([]byte, 1025))

	rec, _ := doCountedPut(router, body, int64(len(body)))
	requireCargoError(t, rec, http.StatusRequestEntityTooLarge)
	if e.blobs.Len() != 0 {
		t.Fatal("oversize crate was stored")
	}
	if rec := get(router, hostedURL+"/3/b/big", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("oversize crate was published: status = %d", rec.Code)
	}
}

func TestPublish_CrateAtLimitAccepted(t *testing.T) {
	router, _ := newBoundedRouter(t, 1024)
	crate := bytes.Repeat([]byte("c"), 1024)
	body := buildPublishBody(t, meta("fits", "1.0.0"), crate)

	rec, _ := doCountedPut(router, body, int64(len(body)))
	requireStatus(t, rec, http.StatusOK)
	rec = get(router, hostedURL+"/api/v1/crates/fits/1.0.0/download", "kurra_test")
	if !bytes.Equal(rec.Body.Bytes(), crate) {
		t.Fatalf("stored crate is %d bytes, want 1024", rec.Body.Len())
	}
}

// Anything after the crate frame is refused: it is not a publish payload.
func TestPublish_TrailingDataRejected(t *testing.T) {
	router, e := newBoundedRouter(t, 1024)
	body := append(buildPublishBody(t, meta("trail", "1.0.0"), []byte("crate")), "extra"...)
	for _, contentLength := range []int64{int64(len(body)), -1} {
		rec, _ := doCountedPut(router, body, contentLength)
		if detail := requireCargoError(t, rec, http.StatusBadRequest); detail == "" {
			t.Fatal("empty detail")
		}
	}
	if e.blobs.Len() != 0 {
		t.Fatal("a rejected publish stored something")
	}
}

// The spooled crate's temporary file is removed on every outcome.
func TestPublish_TempFilesAreCleanedUp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	router, e := newBoundedRouter(t, 1024)

	mustPublish(t, router, publishSpec{meta: meta("clean", "1.0.0")})
	requireCargoError(t, publish(t, router, publishSpec{meta: meta("clean", "1.0.0")}), http.StatusConflict)
	requireCargoError(t, publish(t, router, publishSpec{meta: meta("0bad", "1.0.0")}), http.StatusBadRequest)
	requireCargoError(t, publish(t, router, publishSpec{meta: meta("big", "1.0.0"), crate: make([]byte, 2000)}), http.StatusRequestEntityTooLarge)
	e.ent.licensed.Store(false)
	requireCargoError(t, publish(t, router, publishSpec{meta: meta("clean", "2.0.0")}), http.StatusForbidden)

	entries, err := filepath.Glob(filepath.Join(dir, "kurra-cargo-publish-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, p := range entries {
			names[i] = filepath.Base(p)
		}
		t.Fatalf("temporary files left behind: %v", names)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}
