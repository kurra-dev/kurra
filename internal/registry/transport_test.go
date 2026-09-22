package registry

import (
	"net/http"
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
