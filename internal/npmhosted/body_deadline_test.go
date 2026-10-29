package npmhosted_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
)

// slowReader sends data chunk bytes at a time, pausing every between chunks,
// and then, when stall is set, nothing more until closed.
type slowReader struct {
	data   []byte
	chunk  int
	every  time.Duration
	stall  bool
	closed chan struct{}
}

func (r *slowReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		if !r.stall {
			return 0, io.EOF
		}
		select {
		case <-r.closed:
		case <-time.After(5 * time.Second):
		}
		return 0, errors.New("the server never gave up on the body")
	}
	time.Sleep(r.every)
	n := copy(p[:min(len(p), r.chunk)], r.data)
	r.data = r.data[n:]
	return n, nil
}

func (r *slowReader) Close() error {
	select {
	case <-r.closed:
	default:
		close(r.closed)
	}
	return nil
}

func publishThrough(t *testing.T, srv *httptest.Server, body *slowReader, size int) (int, time.Duration) {
	t.Helper()
	t.Cleanup(func() { _ = body.Close() })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+"/npm/main/left-pad", body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(size)
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Content-Type", "application/json")
	client := srv.Client()
	client.Timeout = 10 * time.Second
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, time.Since(start)
}

// A publish whose body stops arriving fails at the idle timeout with a client
// error, and nothing is published.
func TestNpmPublish_StalledBodyFailsAtTheIdleTimeout(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.BodyIdleTimeout = 300 * time.Millisecond
	srv := httptest.NewServer(api.NewRouter(deps))
	t.Cleanup(srv.Close)

	full := buildNpmPublishBody("left-pad", "1.0.0", "tarball-bytes")
	body := &slowReader{data: full[:len(full)/2], chunk: len(full), stall: true, closed: make(chan struct{})}
	status, elapsed := publishThrough(t, srv, body, len(full))
	if status != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", status)
	}
	if elapsed < 250*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("answered after %v, want about the 300ms idle timeout", elapsed)
	}
	router := api.NewRouter(deps)
	if rec := doNpmRequest(router, http.MethodGet, "/npm/main/left-pad", "kurra_test", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("packument after the stalled publish = %d, want 404", rec.Code)
	}
}

// A publish that keeps moving succeeds however long it takes in total.
func TestNpmPublish_SlowBodyThatKeepsMovingSucceeds(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.BodyIdleTimeout = 300 * time.Millisecond
	srv := httptest.NewServer(api.NewRouter(deps))
	t.Cleanup(srv.Close)

	full := buildNpmPublishBody("left-pad", "1.0.0", string(bytes.Repeat([]byte("t"), 2048)))
	body := &slowReader{data: full, chunk: len(full)/10 + 1, every: 100 * time.Millisecond, closed: make(chan struct{})}
	status, elapsed := publishThrough(t, srv, body, len(full))
	if status != http.StatusCreated {
		t.Fatalf("status = %d, want 201", status)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("publish took %v, want it to outlast the idle timeout several times over", elapsed)
	}
}
