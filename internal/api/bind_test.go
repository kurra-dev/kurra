package api

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type bindReq struct {
	Name string `json:"name" binding:"required"`
	Pad  string `json:"pad"`
}

// bindEngine serves POST /bind through BindJSON and POST /bind-err through
// BindJSONErr, which echoes the classification of the error it got.
func bindEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/bind", func(c *gin.Context) {
		var req bindReq
		if !BindJSON(c, &req) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"name": req.Name})
	})
	r.POST("/bind-err", func(c *gin.Context) {
		var req bindReq
		err := BindJSONErr(c, &req)
		var mbe *http.MaxBytesError
		c.JSON(http.StatusOK, gin.H{
			"nil":       err == nil,
			"tooLarge":  errors.Is(err, ErrBodyTooLarge),
			"maxBytes":  errors.As(err, &mbe),
			"eof":       errors.Is(err, io.EOF),
			"unwrapped": err != nil && !errors.Is(err, ErrBodyTooLarge) && !errors.Is(err, io.EOF),
		})
	})
	return r
}

// bodyOfSize returns valid JSON of exactly n bytes.
func bodyOfSize(t *testing.T, n int) []byte {
	t.Helper()
	const frame = `{"name":"x","pad":""}`
	if n < len(frame) {
		t.Fatalf("size %d below the %d byte frame", n, len(frame))
	}
	b := []byte(`{"name":"x","pad":"` + strings.Repeat("a", n-len(frame)) + `"}`)
	if len(b) != n {
		t.Fatalf("built %d bytes, want %d", len(b), n)
	}
	return b
}

func postBind(t *testing.T, path string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", "application/json")
	bindEngine().ServeHTTP(rec, req)
	return rec
}

func TestBindJSON(t *testing.T) {
	tests := []struct {
		name     string
		body     []byte
		wantCode int
		wantMsg  string
	}{
		{"valid", []byte(`{"name":"a"}`), http.StatusOK, ""},
		{"exactly at the limit", bodyOfSize(t, DefaultJSONBodyLimit), http.StatusOK, ""},
		{"one byte over the limit", bodyOfSize(t, DefaultJSONBodyLimit+1), http.StatusRequestEntityTooLarge, "request body too large"},
		{"far over the limit", bodyOfSize(t, 4*DefaultJSONBodyLimit), http.StatusRequestEntityTooLarge, "request body too large"},
		{"malformed", []byte(`{"name":`), http.StatusBadRequest, "invalid request body"},
		{"empty", nil, http.StatusBadRequest, "invalid request body"},
		{"wrong type", []byte(`{"name":5}`), http.StatusBadRequest, "invalid request body"},
		{"validation failure", []byte(`{}`), http.StatusBadRequest, "invalid request body"},
		{"not an object", []byte(`[1]`), http.StatusBadRequest, "invalid request body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := postBind(t, "/bind", bytes.NewReader(tt.body))
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %.200s)", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.wantMsg == "" {
				return
			}
			var env ErrorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decoding error envelope: %v", err)
			}
			if env.Error.Code != CodeBadRequest || env.Error.Message != tt.wantMsg {
				t.Fatalf("error = %+v, want code %q message %q", env.Error, CodeBadRequest, tt.wantMsg)
			}
		})
	}
}

// A request built without a body (Body == nil) is a 400, as it was when
// c.ShouldBindJSON saw the nil body itself.
func TestBindJSON_NilBodyIsBadRequest(t *testing.T) {
	rec := httptest.NewRecorder()
	req, err := http.NewRequest(http.MethodPost, "/bind", nil)
	if err != nil {
		t.Fatal(err)
	}
	bindEngine().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestBindJSONErr(t *testing.T) {
	tests := []struct {
		name string
		body []byte
		want map[string]bool
	}{
		{"valid", []byte(`{"name":"a"}`), map[string]bool{"nil": true}},
		{"over the limit", bodyOfSize(t, DefaultJSONBodyLimit+1), map[string]bool{"tooLarge": true, "maxBytes": true}},
		{"empty is io.EOF", nil, map[string]bool{"eof": true}},
		{"malformed passes through", []byte(`{"name":`), map[string]bool{"unwrapped": true}},
		{"validation passes through", []byte(`{}`), map[string]bool{"unwrapped": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := postBind(t, "/bind-err", bytes.NewReader(tt.body))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			var got map[string]bool
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"nil", "tooLarge", "maxBytes", "eof", "unwrapped"} {
				if got[k] != tt.want[k] {
					t.Errorf("%s = %v, want %v (all: %v)", k, got[k], tt.want[k], got)
				}
			}
		})
	}
}

// A chunked empty body (the optional-body shape) also reads as io.EOF.
func TestBindJSONErr_EmptyChunkedBodyIsEOF(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/bind-err", io.NopCloser(strings.NewReader("")))
	req.ContentLength = -1
	bindEngine().ServeHTTP(rec, req)
	var got map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got["eof"] {
		t.Fatalf("eof = false, want true (all: %v)", got)
	}
}

// A writer that cannot take a deadline (a recorder) must not break the call.
func TestLimitBody_RecorderHasNoDeadlineSupport(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("abc"))
	if err := http.NewResponseController(c.Writer).SetReadDeadline(time.Time{}); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("recorder deadline error = %v, want ErrNotSupported", err)
	}
	LimitBody(c, 2)
	if _, err := io.ReadAll(c.Request.Body); err == nil {
		t.Fatal("read past the limit succeeded")
	} else if mbe := new(http.MaxBytesError); !errors.As(err, &mbe) || mbe.Limit != 2 {
		t.Fatalf("error = %v, want a MaxBytesError with limit 2", err)
	}
}

// setBodyReadTimeout shortens the read deadline for the test. It must be
// called before the server starts so no handler goroutine races the write.
func setBodyReadTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := bodyReadTimeout
	bodyReadTimeout = d
	t.Cleanup(func() { bodyReadTimeout = old })
}

// startBindServer starts the engine on a real listener, over TLS with HTTP/2
// when h2 is set.
func startBindServer(t *testing.T, h2 bool) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(bindEngine())
	srv.EnableHTTP2 = h2
	if h2 {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Timeout = 10 * time.Second // a missing server deadline fails the test instead of hanging it
	if h2 {
		client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // loopback test server with a throwaway certificate
	}
	return srv, client
}

// The read deadline reaches the connection through gin's writer, so a client
// that opens a body and stalls gets the 400 instead of holding the handler.
// The same assertion runs over HTTP/1.1 and over TLS with HTTP/2.
func TestBindJSON_StalledBodyHitsReadDeadline(t *testing.T) {
	for _, tt := range []struct {
		name      string
		h2        bool
		wantMajor int
	}{
		{"http1", false, 1},
		{"http2 over tls", true, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setBodyReadTimeout(t, 300*time.Millisecond)
			srv, client := startBindServer(t, tt.h2)

			pr, pw := io.Pipe()
			t.Cleanup(func() { _ = pw.Close() })
			// Unblocks the client's body writer if the server never gives up,
			// so a regression fails the test instead of hanging it.
			stop := time.AfterFunc(5*time.Second, func() { _ = pw.CloseWithError(errors.New("server never applied a read deadline")) })
			t.Cleanup(func() { stop.Stop() })
			go func() { _, _ = pw.Write([]byte(`{"name":`)) }() // then stall

			req, err := http.NewRequest(http.MethodPost, srv.URL+"/bind", pr)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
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
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (a stall is a read error, not a 408)", resp.StatusCode)
			}
			if elapsed < 250*time.Millisecond || elapsed > 5*time.Second {
				t.Fatalf("answered after %v, want about the 300ms deadline", elapsed)
			}
		})
	}
}

// The deadline of one request does not leak into the next on the same
// keep-alive connection: net/http resets it between requests.
func TestBindJSON_DeadlineDoesNotLeakAcrossKeepAliveRequests(t *testing.T) {
	setBodyReadTimeout(t, 300*time.Millisecond)
	srv, client := startBindServer(t, false)

	post := func() (status int, reused bool) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/bind", strings.NewReader(`{"name":"a"}`))
		if err != nil {
			t.Fatal(err)
		}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused },
		}))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, reused
	}
	if status, _ := post(); status != http.StatusOK {
		t.Fatalf("first status = %d, want 200", status)
	}
	time.Sleep(500 * time.Millisecond) // past the first request's deadline
	status, reused := post()
	if status != http.StatusOK || !reused {
		t.Fatalf("second request: status = %d, reused connection = %v, want 200 on the same connection", status, reused)
	}
}

// http.NewResponseController must reach the connection through gin's writer.
func TestLimitBody_DeadlineIsSupportedThroughGinWriter(t *testing.T) {
	var got error
	called := make(chan struct{})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/", func(c *gin.Context) {
		got = http.NewResponseController(c.Writer).SetReadDeadline(time.Now().Add(time.Minute))
		close(called)
		c.Status(http.StatusNoContent)
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	resp, err := srv.Client().Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	<-called
	if got != nil {
		t.Fatalf("SetReadDeadline through gin's writer = %v, want nil", got)
	}
}
