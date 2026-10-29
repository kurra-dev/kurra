package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
)

// serveHTTP serves srv on a loopback listener until the test ends.
func serveHTTP(t *testing.T, srv *http.Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	}()
	t.Cleanup(func() { _ = srv.Close(); <-done })
	return ln.Addr().String()
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
}

func TestNewHTTPServer_LimitsComeFromConfigAndNoTransferIsTimed(t *testing.T) {
	srv := newHTTPServer(":0", okHandler(), config.Config{HTTPIdleTimeout: 90 * time.Second, HTTPMaxHeaderBytes: 64 << 10})
	if srv.IdleTimeout != 90*time.Second || srv.MaxHeaderBytes != 64<<10 || srv.ReadHeaderTimeout != readHeaderTimeout {
		t.Fatalf("IdleTimeout = %v, MaxHeaderBytes = %d, ReadHeaderTimeout = %v", srv.IdleTimeout, srv.MaxHeaderBytes, srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Fatalf("ReadTimeout = %v, WriteTimeout = %v: they would cut long transfers", srv.ReadTimeout, srv.WriteTimeout)
	}
}

func TestNewHTTPServer_ClosesAnIdleKeepAliveConnection(t *testing.T) {
	const idle = 150 * time.Millisecond
	addr := serveHTTP(t, newHTTPServer("", okHandler(), config.Config{HTTPIdleTimeout: idle, HTTPMaxHeaderBytes: config.DefaultHTTPMaxHeaderBytes}))

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: kurra.test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.Close {
		t.Fatal("the first response closed the connection; want it kept alive")
	}

	start := time.Now()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := r.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("read on the idle connection = %v, want EOF from the server closing it", err)
	}
	if took := time.Since(start); took < idle/2 || took > 3*time.Second {
		t.Fatalf("idle connection closed after %v, want about %v", took, idle)
	}
}

func TestNewHTTPServer_RefusesHeadersOverTheLimit(t *testing.T) {
	const limit = 8 << 10
	addr := serveHTTP(t, newHTTPServer("", okHandler(), config.Config{HTTPIdleTimeout: time.Minute, HTTPMaxHeaderBytes: limit}))

	get := func(headerBytes int) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Filler", strings.Repeat("a", headerBytes))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(limit / 2); got != http.StatusOK {
		t.Fatalf("a request under the limit: status %d, want 200", got)
	}
	// net/http allows 4 KiB over MaxHeaderBytes before it refuses.
	if got := get(limit + 8<<10); got != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("a request over the limit: status %d, want %d", got, http.StatusRequestHeaderFieldsTooLarge)
	}
}

func TestDefaultHTTPMaxHeaderBytesTakesALargeRealisticRequest(t *testing.T) {
	addr := serveHTTP(t, newHTTPServer("", okHandler(), config.Config{HTTPIdleTimeout: time.Minute, HTTPMaxHeaderBytes: config.DefaultHTTPMaxHeaderBytes}))
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A 16 KiB bearer token, a cookie jar at the browsers' per-domain size and
	// a long forwarding chain, together about 40 KiB.
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 16<<10))
	for i := range 4 {
		req.AddCookie(&http.Cookie{Name: fmt.Sprintf("c%d", i), Value: strings.Repeat("v", 4000)})
	}
	req.Header.Set("X-Forwarded-For", strings.TrimSuffix(strings.Repeat("203.0.113.7, ", 300), ", "))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.StatusCode)
	}
}
