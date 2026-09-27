package registry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewUpstreamHTTPClient_TunesConnectionPool(t *testing.T) {
	client := NewUpstreamHTTPClient()

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("client.Transport is a %T, want *http.Transport", client.Transport)
	}
	if transport.MaxIdleConnsPerHost != upstreamMaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConnsPerHost = %d, want %d (stdlib default is 2 — see the 2026-09-22 performance audit Finding 2)", transport.MaxIdleConnsPerHost, upstreamMaxIdleConnsPerHost)
	}
	if transport.MaxIdleConns != upstreamMaxIdleConns {
		t.Fatalf("MaxIdleConns = %d, want %d", transport.MaxIdleConns, upstreamMaxIdleConns)
	}
}

func TestNewUpstreamHTTPClient_PreservesOtherDefaultTransportSettings(t *testing.T) {
	client := NewUpstreamHTTPClient()
	got := client.Transport.(*http.Transport)
	want := http.DefaultTransport.(*http.Transport)

	if got.IdleConnTimeout != want.IdleConnTimeout {
		t.Fatalf("IdleConnTimeout = %v, want %v (cloned from http.DefaultTransport, not rebuilt from scratch)", got.IdleConnTimeout, want.IdleConnTimeout)
	}
	if got.TLSHandshakeTimeout != want.TLSHandshakeTimeout {
		t.Fatalf("TLSHandshakeTimeout = %v, want %v", got.TLSHandshakeTimeout, want.TLSHandshakeTimeout)
	}
}

// TestNewUpstreamHTTPClient_SetsSSRFGuards is the regression test for the
// SSRF finding this shared client's CheckRedirect/DialContext close: a
// tenant-configured upstream that passed write-time validation could
// otherwise steer a request at an internal target via a redirect or a
// re-pointed DNS record, since neither was ever re-checked at request
// time before this fix.
func TestNewUpstreamHTTPClient_SetsSSRFGuards(t *testing.T) {
	client := NewUpstreamHTTPClient()
	if client.CheckRedirect == nil {
		t.Fatal("CheckRedirect is nil — a redirect to an internal address would be followed unchecked")
	}
	transport := client.Transport.(*http.Transport)
	if transport.DialContext == nil {
		t.Fatal("DialContext is nil — DNS rebinding to an internal address would go unchecked")
	}
}

func TestSafeCheckRedirect(t *testing.T) {
	req := func(rawURL string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		return r
	}

	t.Run("blocks a redirect to a loopback address", func(t *testing.T) {
		if err := safeCheckRedirect(req("http://127.0.0.1/steal"), nil); err == nil {
			t.Fatal("want an error blocking the redirect, got nil")
		}
	})

	t.Run("blocks a redirect to the cloud metadata endpoint", func(t *testing.T) {
		if err := safeCheckRedirect(req("http://169.254.169.254/latest/meta-data/"), nil); err == nil {
			t.Fatal("want an error blocking the redirect, got nil")
		}
	})

	t.Run("allows a redirect to a public address", func(t *testing.T) {
		if err := safeCheckRedirect(req("http://1.2.3.4/ok"), nil); err != nil {
			t.Fatalf("want no error, got %v", err)
		}
	})

	t.Run("stops after 10 redirects regardless of host", func(t *testing.T) {
		via := make([]*http.Request, 10)
		if err := safeCheckRedirect(req("http://1.2.3.4/ok"), via); err == nil {
			t.Fatal("want the too-many-redirects error, got nil")
		}
	})
}

func TestSafeDialContext(t *testing.T) {
	sentinel := errors.New("base dialer invoked")
	base := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, sentinel
	}
	dial := safeDialContext(base)

	t.Run("blocks a literal loopback IP without ever dialing", func(t *testing.T) {
		_, err := dial(context.Background(), "tcp", "127.0.0.1:9999")
		if err == nil || errors.Is(err, sentinel) {
			t.Fatalf("want a blocked-target error (not the base dialer), got %v", err)
		}
	})

	t.Run("blocks a hostname that resolves to loopback without ever dialing", func(t *testing.T) {
		_, err := dial(context.Background(), "tcp", "localhost:9999")
		if err == nil || errors.Is(err, sentinel) {
			t.Fatalf("want a blocked-target error (not the base dialer), got %v", err)
		}
	})

	t.Run("dials a literal public IP through to base", func(t *testing.T) {
		_, err := dial(context.Background(), "tcp", "1.2.3.4:9999")
		if !errors.Is(err, sentinel) {
			t.Fatalf("want the base dialer to run, got %v", err)
		}
	})
}

// TestSafeDialContext_ViaRealRedirectServer is an end-to-end check with a
// real *http.Client using NewUpstreamHTTPClient: a server that redirects
// to a loopback target must have that redirect rejected, not followed.
func TestSafeDialContext_ViaRealRedirectServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/internal", http.StatusFound)
	}))
	defer srv.Close()

	client := NewUpstreamHTTPClient()
	resp, err := client.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("want the redirect to a loopback target to be rejected, got a followed response")
	}
}
