package cargohosted_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cargohosted"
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

func newBoundedCargoRouter(t *testing.T, maxCrate int64) (http.Handler, *cargohosted.Handler) {
	t.Helper()
	deps := newCargoPublishTestDeps(t, true)
	ext := deps.CargoHosted.(*cargohosted.Handler)
	ext.MaxPublishBytes = maxCrate
	return api.NewRouter(deps), ext
}

func doCountedCargoPut(router http.Handler, body []byte, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, "/cargo/api/v1/crates/new", cr)
	req.ContentLength = contentLength
	req.Header.Set("Authorization", "cg_test")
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

func assertCargoStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
	var body struct {
		Errors []struct {
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Errors) == 0 || body.Errors[0].Detail == "" {
		t.Fatalf("error body = %q, want cargo {\"errors\":[{\"detail\"}]}", rec.Body.String())
	}
}

func u32(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }

func TestCargoPublish_LengthPrefixBombDoesNotAllocate(t *testing.T) {
	router, _ := newBoundedCargoRouter(t, 1024)
	meta := []byte(`{"name":"bomb","vers":"1.0.0"}`)

	cases := []struct {
		name string
		body []byte
		want int
	}{
		{"metadata length 4 GiB", u32(0xFFFFFFFF), http.StatusRequestEntityTooLarge},
		{"crate length 4 GiB", append(append(u32(uint32(len(meta))), meta...), u32(0xFFFFFFFF)...), http.StatusRequestEntityTooLarge},
		{"metadata length past the body", u32(1 << 20), http.StatusBadRequest},
		{"crate length past the body", append(append(u32(uint32(len(meta))), meta...), u32(1000)...), http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			alloc := allocatedDuring(func() { rec, _ = doCountedCargoPut(router, tc.body, int64(len(tc.body))) })
			if alloc > 16<<20 {
				t.Fatalf("handler allocated %d bytes for a %d-byte body", alloc, len(tc.body))
			}
			assertCargoStatus(t, rec, tc.want)
		})
	}
}

func TestCargoPublish_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, _ := newBoundedCargoRouter(t, 1024)
	body := buildPublishBody(t, map[string]any{"name": "big", "vers": "1.0.0"}, make([]byte, 32<<20))

	rec, cr := doCountedCargoPut(router, body, int64(len(body)))
	assertCargoStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
}

func TestCargoPublish_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, _ := newBoundedCargoRouter(t, 1024)
	body := buildPublishBody(t, map[string]any{"name": "big", "vers": "1.0.0"}, make([]byte, 32<<20))

	rec, cr := doCountedCargoPut(router, body, -1)
	assertCargoStatus(t, rec, http.StatusRequestEntityTooLarge)
	// Body limit is 8 + the 8 MiB metadata cap + the 1 KiB crate limit.
	if cr.n > 9<<20 {
		t.Fatalf("handler read %d body bytes, want at most 9 MiB", cr.n)
	}
}

func TestCargoPublish_CrateJustOverLimitRejected(t *testing.T) {
	router, ext := newBoundedCargoRouter(t, 1024)
	body := buildPublishBody(t, map[string]any{"name": "big", "vers": "1.0.0"}, make([]byte, 1025))

	rec, _ := doCountedCargoPut(router, body, int64(len(body)))
	assertCargoStatus(t, rec, http.StatusRequestEntityTooLarge)
	if _, err := ext.Store.GetVersion(t.Context(), "t1", "big", "1.0.0"); err == nil {
		t.Fatal("oversize crate was published")
	}
}

func TestCargoPublish_CrateAtLimitAccepted(t *testing.T) {
	router, _ := newBoundedCargoRouter(t, 1024)
	crate := bytes.Repeat([]byte("c"), 1024)
	body := buildPublishBody(t, map[string]any{"name": "fits", "vers": "1.0.0"}, crate)

	rec, _ := doCountedCargoPut(router, body, int64(len(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	rec = doCargoRequest(router, http.MethodGet, "/cargo/api/v1/crates/fits/1.0.0/download", "cg_test", nil)
	if !bytes.Equal(rec.Body.Bytes(), crate) {
		t.Fatalf("stored crate is %d bytes, want 1024", rec.Body.Len())
	}
}
