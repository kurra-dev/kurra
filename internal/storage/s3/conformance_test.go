package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// noRedirects is a client for presigned URLs: a redirect is a result to
// inspect, not to follow.
func noRedirects(c *http.Client) *http.Client {
	out := *c
	out.Timeout = 30 * time.Second
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &out
}

// publicProxy is a reverse proxy to upstream standing in for an ingress in
// front of storage. preserveHost keeps the Host header the client sent, as a
// correctly configured ingress does; without it the proxy sets Host to the
// upstream's, as one that rewrites Host would.
func publicProxy(t *testing.T, upstream string, tls, preserveHost bool) *httptest.Server {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatalf("parse upstream %q: %v", upstream, err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target) // also sets Out.Host to the target's
		if preserveHost {
			r.Out.Host = r.In.Host
		}
	}}
	var srv *httptest.Server
	if tls {
		srv = httptest.NewTLSServer(proxy)
	} else {
		srv = httptest.NewServer(proxy)
	}
	t.Cleanup(srv.Close)
	return srv
}

// rustfsBackend is the live RustFS (or other S3-compatible server) from
// KURRA_TEST_S3_*: one store connecting to it directly, plus stores whose
// public endpoint is an in-process proxy in front of it.
func rustfsBackend(t *testing.T) storagetest.Backend {
	t.Helper()
	cfg := liveConfig(t)
	newStore := func(cfg Config) func(*testing.T) storage.Store {
		return func(t *testing.T) storage.Store {
			s, err := New(context.Background(), cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			return s
		}
	}
	public := func(name string, tls, preserveHost bool) storagetest.PublicVariant {
		return storagetest.PublicVariant{
			Name:          name,
			PreservesHost: preserveHost,
			NewStore: func(t *testing.T) (storage.Store, *http.Client) {
				srv := publicProxy(t, cfg.Endpoint, tls, preserveHost)
				pub := cfg
				pub.PublicEndpoint = srv.URL
				// srv.Client trusts the TLS proxy's certificate.
				return newStore(pub)(t), noRedirects(srv.Client())
			},
		}
	}
	return storagetest.Backend{
		Name:     "rustfs",
		NewStore: newStore(cfg),
		Caps: storagetest.Capabilities{
			ServesURLs:                   true,
			ContentTypeFromKey:           true,
			ResponseOverrides:            true,
			Range:                        true,
			HeadRejected:                 true,
			Expiry:                       true,
			HostBinding:                  true,
			HostMismatchIsSignatureError: true,
		},
		Public: []storagetest.PublicVariant{
			public("http proxy preserving Host", false, true),
			public("https proxy preserving Host", true, true),
			public("http proxy rewriting Host", false, false),
			public("https proxy rewriting Host", true, false),
		},
	}
}

func TestConformance_RustFS(t *testing.T) {
	storagetest.RunConformance(t, rustfsBackend(t))
}
