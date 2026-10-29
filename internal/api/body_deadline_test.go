package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/registries"
)

// stallingBody sends first and then nothing, until the test ends or, should
// the server never give up on it, a few seconds pass.
func stallingBody(t *testing.T, first []byte) io.Reader {
	t.Helper()
	pr, pw := io.Pipe()
	stop := time.AfterFunc(5*time.Second, func() { _ = pw.CloseWithError(errors.New("the server never gave up on the body")) })
	t.Cleanup(func() {
		stop.Stop()
		_ = pw.Close()
	})
	go func() { _, _ = pw.Write(first) }()
	return pr
}

// trickle sends data chunk bytes at a time, pausing every between chunks.
type trickle struct {
	data  []byte
	chunk int
	every time.Duration
}

func (r *trickle) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	time.Sleep(r.every)
	n := copy(p[:min(len(p), r.chunk)], r.data)
	r.data = r.data[n:]
	return n, nil
}

// lockedBuffer is a log sink the server's goroutines may write to while the
// test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// records returns the JSON log records with message msg.
func (b *lockedBuffer) records(msg string) []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for line := range strings.SplitSeq(b.buf.String(), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

// captureJSONLogs routes slog's default logger into a buffer the server's
// goroutines may write to while the test reads it.
func captureJSONLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// servedOCIHosted is wireOCIHosted that reports each request it finished.
type servedOCIHosted struct {
	*wireOCIHosted
	returned chan struct{}
}

func (h servedOCIHosted) Serve(c *gin.Context, reg registries.Registry) {
	defer func() { h.returned <- struct{}{} }()
	h.wireOCIHosted.Serve(c, reg)
}

func newServedOCIHosted() servedOCIHosted {
	return servedOCIHosted{wireOCIHosted: newWireOCIHosted(), returned: make(chan struct{}, 16)}
}

// waitReturned fails the test unless the hosted handler returned a request.
func waitReturned(t *testing.T, h servedOCIHosted) {
	t.Helper()
	select {
	case <-h.returned:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler is still holding the request")
	}
}

func uploadServer(t *testing.T, idle time.Duration, minRate int64) (servedOCIHosted, *httptest.Server, *http.Client) {
	t.Helper()
	return uploadServerOver(t, idle, minRate, false)
}

// uploadServerOver is uploadServer over TLS with HTTP/2 when h2 is set.
func uploadServerOver(t *testing.T, idle time.Duration, minRate int64, h2 bool) (servedOCIHosted, *httptest.Server, *http.Client) {
	t.Helper()
	hosted := newServedOCIHosted()
	deps := uploadTestDeps(hosted)
	deps.BodyIdleTimeout, deps.BodyMinRate = idle, minRate
	var srv *httptest.Server
	if h2 {
		h, reg := NewOCIHostHandler(deps), ociHostedRegistry()
		srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r.WithContext(registries.NewContext(r.Context(), reg)))
		}))
		srv.EnableHTTP2 = true
		srv.StartTLS()
		t.Cleanup(srv.Close)
	} else {
		srv = startOCIUploadServer(t, deps, ociHostedRegistry())
	}
	client := srv.Client()
	client.Timeout = 10 * time.Second
	return hosted, srv, client
}

func ociErrorCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body struct {
		Errors []struct{ Code string } `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Errors) == 0 {
		t.Fatalf("error body: %v %+v", err, body)
	}
	return body.Errors[0].Code
}

// A blob upload that stops partway fails once nothing has arrived for the
// idle timeout: the client gets a 408, the handler returns, nothing is left
// in storage, and one warning says how much arrived. The same holds over
// HTTP/1.1 and over TLS with HTTP/2.
func TestBodyDeadline_StalledBlobUploadFailsAfterIdleTimeout(t *testing.T) {
	for _, tt := range []struct {
		name      string
		h2        bool
		wantMajor int
	}{
		{"http1", false, 1},
		{"http2 over tls", true, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureJSONLogs(t)
			hosted, srv, client := uploadServerOver(t, 300*time.Millisecond, 0, tt.h2)

			blob := bytes.Repeat([]byte("b"), 64<<10)
			req, err := newBlobUpload(t.Context(), srv.URL, "library/app", stallingBody(t, blob[:10<<10]), sha256Digest(blob), int64(len(blob)))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			elapsed := time.Since(start)
			if resp.ProtoMajor != tt.wantMajor {
				t.Fatalf("protocol = %s, want major version %d", resp.Proto, tt.wantMajor)
			}
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("status = %d, want 408", resp.StatusCode)
			}
			if code := ociErrorCode(t, resp); code != "BLOB_UPLOAD_INVALID" {
				t.Fatalf("code = %s, want BLOB_UPLOAD_INVALID", code)
			}
			if elapsed < 200*time.Millisecond || elapsed > 3*time.Second {
				t.Fatalf("answered after %v, want about the 300ms idle timeout", elapsed)
			}
			waitReturned(t, hosted)
			if n := hosted.store.Len(); n != 0 {
				t.Fatalf("%d objects left in storage", n)
			}
			warns := logs.records("request body stalled")
			if len(warns) != 1 {
				t.Fatalf("stall warnings = %d, want 1", len(warns))
			}
			if w := warns[0]; w["level"] != "WARN" || w["reason"] != "idle" || w["bytes"] != float64(10<<10) {
				t.Fatalf("warning = %v, want WARN, reason idle and the 10240 bytes received", w)
			}
		})
	}
}

// An upload that keeps moving may take many times the idle timeout in total.
// A rate floor below its pace does not stop it either.
func TestBodyDeadline_SlowButSteadyUploadSucceeds(t *testing.T) {
	for _, minRate := range []int64{0, 1024} {
		hosted, srv, client := uploadServer(t, 300*time.Millisecond, minRate)
		blob := bytes.Repeat([]byte("s"), 48<<10)
		body := &trickle{data: blob, chunk: 4 << 10, every: 100 * time.Millisecond} // about 1.2s in all
		req, err := newBlobUpload(t.Context(), srv.URL, "library/app", body, sha256Digest(blob), int64(len(blob)))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("min rate %d: request: %v", minRate, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("min rate %d: status = %d, want 201", minRate, resp.StatusCode)
		}
		if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
			t.Fatalf("min rate %d: upload took %v, want it to outlast the idle timeout several times over", minRate, elapsed)
		}
		waitReturned(t, hosted)
	}
}

// A chunked upload whose PATCH stalls loses only that chunk: the session
// stays, and the client can send the chunk again and finish.
func TestBodyDeadline_StalledChunkKeepsTheUploadSession(t *testing.T) {
	hosted, srv, client := uploadServer(t, 300*time.Millisecond, 0)
	do := func(method, url string, body io.Reader, size int64) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = size
		req.Header.Set("Authorization", "Bearer kurra_test")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, url, err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	start := do(http.MethodPost, srv.URL+"/v2/library/app/blobs/uploads/", nil, 0)
	if start.StatusCode != http.StatusAccepted {
		t.Fatalf("start = %d, want 202", start.StatusCode)
	}
	waitReturned(t, hosted)
	location := srv.URL + start.Header.Get("Location")

	blob := bytes.Repeat([]byte("c"), 32<<10)
	stalled := do(http.MethodPatch, location, stallingBody(t, blob[:1<<10]), int64(len(blob)))
	if stalled.StatusCode != http.StatusRequestTimeout || ociErrorCode(t, stalled) != "BLOB_UPLOAD_INVALID" {
		t.Fatalf("stalled chunk = %d, want 408 BLOB_UPLOAD_INVALID", stalled.StatusCode)
	}
	waitReturned(t, hosted)
	if n := hosted.store.Len(); n != 0 {
		t.Fatalf("%d objects left in storage after the stalled chunk", n)
	}

	chunk := do(http.MethodPatch, location, bytes.NewReader(blob), int64(len(blob)))
	if chunk.StatusCode != http.StatusAccepted || chunk.Header.Get("Range") != "0-32767" {
		t.Fatalf("chunk sent again = %d range %q, want 202 0-32767", chunk.StatusCode, chunk.Header.Get("Range"))
	}
	waitReturned(t, hosted)
	done := do(http.MethodPut, srv.URL+chunk.Header.Get("Location")+"?digest="+sha256Digest(blob), nil, 0)
	if done.StatusCode != http.StatusCreated {
		t.Fatalf("finish = %d, want 201", done.StatusCode)
	}
}

// A body that keeps sending just enough to beat the idle timeout fails the
// rate floor, measured over a window of the idle timeout.
func TestBodyDeadline_DripFeedFailsTheRateFloor(t *testing.T) {
	logs := captureJSONLogs(t)
	hosted, srv, client := uploadServer(t, 400*time.Millisecond, 64<<10)
	blob := bytes.Repeat([]byte("d"), 64<<10)
	body := &trickle{data: blob, chunk: 512, every: 100 * time.Millisecond} // 5 KiB/s
	req, err := newBlobUpload(t.Context(), srv.URL, "library/app", body, sha256Digest(blob), int64(len(blob)))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("answered after %v, want about one 400ms window", elapsed)
	}
	waitReturned(t, hosted)
	if warns := logs.records("request body stalled"); len(warns) != 1 || warns[0]["reason"] != "slow" {
		t.Fatalf("stall warnings = %v, want one with reason slow", warns)
	}
}

// bindDeadlineEngine serves BindJSON behind bodyReadDeadline, then keeps
// working for work before it answers.
func bindDeadlineEngine(idle time.Duration, work time.Duration) *gin.Engine {
	r := gin.New()
	r.Use(bodyReadDeadline(Deps{BodyIdleTimeout: idle}))
	r.POST("/bind", func(c *gin.Context) {
		var req bindReq
		if !BindJSON(c, &req) {
			return
		}
		time.Sleep(work)
		if err := c.Request.Context().Err(); err != nil {
			c.String(http.StatusInternalServerError, "request cancelled while working: %v", err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"name": req.Name})
	})
	// Reads the body again after its end, as a parser checking for trailing
	// data does, once the deadline would be due to move.
	r.POST("/read-twice", func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			c.String(http.StatusBadRequest, "read: %v", err)
			return
		}
		time.Sleep(idle / 2)
		_, _ = c.Request.Body.Read(make([]byte, 1))
		time.Sleep(work)
		if err := c.Request.Context().Err(); err != nil {
			c.String(http.StatusInternalServerError, "request cancelled while working: %v", err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	return r
}

func postJSON(t *testing.T, srv *httptest.Server, path string, body io.Reader) (int, time.Duration) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := srv.Client()
	client.Timeout = 10 * time.Second
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, time.Since(start)
}

// A JSON body keeps LimitBody's deadline for the whole body under the idle
// timeout, and the shorter of the two applies.
func TestBodyDeadline_LimitBodyKeepsItsDeadline(t *testing.T) {
	for _, tc := range []struct {
		name          string
		idle, whole   time.Duration
		wantAtLeast   time.Duration
		wantAtMost    time.Duration
		wantStatusFor int
	}{
		{"whole-body deadline shorter", 10 * time.Second, 300 * time.Millisecond, 250 * time.Millisecond, 3 * time.Second, http.StatusRequestTimeout},
		{"idle timeout shorter", 300 * time.Millisecond, 10 * time.Second, 250 * time.Millisecond, 3 * time.Second, http.StatusRequestTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setBodyReadTimeout(t, tc.whole)
			srv := httptest.NewServer(bindDeadlineEngine(tc.idle, 0))
			t.Cleanup(srv.Close)
			status, elapsed := postJSON(t, srv, "/bind", stallingBody(t, []byte(`{"name":`)))
			if status != tc.wantStatusFor || elapsed < tc.wantAtLeast || elapsed > tc.wantAtMost {
				t.Fatalf("status %d after %v, want %d within [%v, %v]", status, elapsed, tc.wantStatusFor, tc.wantAtLeast, tc.wantAtMost)
			}
		})
	}

	// A body that trickles in keeps beating the idle timeout but not the
	// deadline for the whole body.
	t.Run("trickle past the whole-body deadline", func(t *testing.T) {
		setBodyReadTimeout(t, 400*time.Millisecond)
		srv := httptest.NewServer(bindDeadlineEngine(10*time.Second, 0))
		t.Cleanup(srv.Close)
		body := &trickle{data: []byte(`{"name":"` + strings.Repeat("x", 40) + `"}`), chunk: 4, every: 50 * time.Millisecond}
		if status, elapsed := postJSON(t, srv, "/bind", body); status != http.StatusRequestTimeout || elapsed > 3*time.Second {
			t.Fatalf("status %d after %v, want 408 at about 400ms", status, elapsed)
		}
	})
}

// Once a body is read to its end its deadline no longer applies: a handler
// that works on past it is not cancelled.
func TestBodyDeadline_ClearedOnceTheBodyIsRead(t *testing.T) {
	for _, tc := range []struct {
		name        string
		idle, whole time.Duration
	}{
		{"idle timeout", 200 * time.Millisecond, 10 * time.Second},
		{"whole-body deadline", 10 * time.Second, 200 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setBodyReadTimeout(t, tc.whole)
			srv := httptest.NewServer(bindDeadlineEngine(tc.idle, 600*time.Millisecond))
			t.Cleanup(srv.Close)
			if status, _ := postJSON(t, srv, "/bind", strings.NewReader(`{"name":"a"}`)); status != http.StatusOK {
				t.Fatalf("status = %d, want 200", status)
			}
		})
	}
	t.Run("read again after the end", func(t *testing.T) {
		srv := httptest.NewServer(bindDeadlineEngine(200*time.Millisecond, 600*time.Millisecond))
		t.Cleanup(srv.Close)
		if status, _ := postJSON(t, srv, "/read-twice", strings.NewReader(`{"name":"a"}`)); status != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", status)
		}
	})
}

// Without a connection that takes deadlines (a recorder) the body is left
// as it is.
func TestBodyDeadline_RecorderLeavesTheBodyAlone(t *testing.T) {
	r := gin.New()
	r.Use(bodyReadDeadline(Deps{}))
	var wrapped bool
	r.POST("/", func(c *gin.Context) {
		_, wrapped = c.Request.Body.(*deadlineBody)
		c.Status(http.StatusNoContent)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader("x")))
	if wrapped {
		t.Fatal("the body was wrapped although the writer takes no deadline")
	}
}
