package osvingest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestEcosystemURL(t *testing.T) {
	for _, tc := range []struct{ ecosystem, file, want string }{
		{"npm", "all.zip", osvBaseURL + "/npm/all.zip"},
		{"Rocky Linux", "all.zip", osvBaseURL + "/Rocky%20Linux/all.zip"},
		{"Rocky Linux", "RLSA-2019:0975.json", osvBaseURL + "/Rocky%20Linux/RLSA-2019:0975.json"},
		{"crates.io", "modified_id.csv", osvBaseURL + "/crates.io/modified_id.csv"},
	} {
		if got := ecosystemURL(tc.ecosystem, tc.file); got != tc.want {
			t.Errorf("ecosystemURL(%q, %q) = %q, want %q", tc.ecosystem, tc.file, got, tc.want)
		}
	}
}

func TestNewHTTPClient_KeepsProxyAndBoundsHeaders(t *testing.T) {
	c := newHTTPClient()
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", c.Transport)
	}
	if tr.Proxy == nil {
		t.Error("proxy-from-environment was dropped")
	}
	if tr.ResponseHeaderTimeout != responseHeaderTimeout {
		t.Errorf("ResponseHeaderTimeout = %s, want %s", tr.ResponseHeaderTimeout, responseHeaderTimeout)
	}
	if c.Timeout != 0 {
		t.Errorf("client Timeout = %s, want none (each request bounds itself)", c.Timeout)
	}
	if tr == http.DefaultTransport {
		t.Error("the default transport itself was returned, not a clone")
	}
}

// A body that stops delivering bytes is aborted by the watchdog.
func TestOpenStream_AbortsStalledBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	started := time.Now()
	body, err := openStream(context.Background(), srv.Client(), srv.URL, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("openStream: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if !errors.Is(err, errIdleTimeout) {
		t.Fatalf("ReadAll err = %v, want the idle timeout", err)
	}
	if string(got) != "partial" {
		t.Errorf("read %q before the stall, want the bytes that did arrive", got)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("abort took %s, want about the idle timeout", time.Since(started))
	}
}

// A slow download that keeps making progress runs past the idle timeout
// without being aborted.
func TestOpenStream_AllowsSlowSteadyBody(t *testing.T) {
	const chunks = 12
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for range chunks {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(40 * time.Millisecond)
		}
	}))
	defer srv.Close()

	// Total time (about 480ms) is well past the 200ms idle limit.
	body, err := openStream(context.Background(), srv.Client(), srv.URL, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("openStream: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("ReadAll: %v (a steady body must not be aborted)", err)
	}
	if len(got) != chunks {
		t.Errorf("read %d bytes, want %d", len(got), chunks)
	}
}

// Time the consumer spends between reads does not count as idle.
func TestIdleBody_SlowConsumerIsNotIdle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("abcdef"))
	}))
	defer srv.Close()

	body, err := openStream(context.Background(), srv.Client(), srv.URL, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	buf := make([]byte, 3)
	if _, err := io.ReadFull(body, buf); err != nil {
		t.Fatalf("first read: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := io.ReadFull(body, buf); err != nil {
		t.Fatalf("read after a slow consumer pause: %v", err)
	}
}

func TestOpenStream_NonOKIsTypedStatusError(t *testing.T) {
	for status, permanent := range map[int]bool{
		http.StatusNotFound:        true,
		http.StatusForbidden:       true,
		http.StatusTooManyRequests: false,
		http.StatusRequestTimeout:  false,
		http.StatusBadGateway:      false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := openStream(context.Background(), srv.Client(), srv.URL, time.Second)
		srv.Close()
		var se *statusError
		if !errors.As(err, &se) || se.Status != status {
			t.Fatalf("status %d: err = %v, want a *statusError carrying it", status, err)
		}
		if isPermanentStatus(err) != permanent {
			t.Errorf("status %d: permanent = %v, want %v", status, isPermanentStatus(err), permanent)
		}
	}
}

func TestOpenSmall_ReadsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != osvUserAgent {
			http.Error(w, "no user agent", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	body, err := openSmall(context.Background(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatalf("openSmall: %v", err)
	}
	got, _ := io.ReadAll(body)
	_ = body.Close()
	if string(got) != "ok" {
		t.Errorf("body = %q", got)
	}
}
