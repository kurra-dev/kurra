package registry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/netguard"
)

func upstreamTransport(t *testing.T, c *http.Client) *http.Transport {
	t.Helper()
	ua, ok := c.Transport.(*userAgentTransport)
	if !ok {
		t.Fatalf("client.Transport is a %T, want *userAgentTransport", c.Transport)
	}
	return ua.base
}

func TestNewUpstreamHTTPClient_SetsUserAgentOnlyWhenAbsent(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("User-Agent"))
	}))
	defer srv.Close()

	client := &http.Client{Transport: &userAgentTransport{base: http.DefaultTransport.(*http.Transport).Clone()}}
	for _, ua := range []string{"", "custom/1"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if ua == "" && req.Header.Get("User-Agent") != "" {
			t.Fatal("the caller's request was mutated")
		}
	}
	if len(got) != 2 || got[0] != UserAgent || got[1] != "custom/1" {
		t.Fatalf("User-Agents = %q, want [%q custom/1]", got, UserAgent)
	}
}

func TestNewUpstreamHTTPClient_TunesConnectionPool(t *testing.T) {
	client := NewUpstreamHTTPClient()

	transport := upstreamTransport(t, client)
	if transport.MaxIdleConnsPerHost != upstreamMaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConnsPerHost = %d, want %d (stdlib default is 2 — see the 2026-09-22 performance audit Finding 2)", transport.MaxIdleConnsPerHost, upstreamMaxIdleConnsPerHost)
	}
	if transport.MaxIdleConns != upstreamMaxIdleConns {
		t.Fatalf("MaxIdleConns = %d, want %d", transport.MaxIdleConns, upstreamMaxIdleConns)
	}
}

func TestNewUpstreamHTTPClient_PreservesOtherDefaultTransportSettings(t *testing.T) {
	client := NewUpstreamHTTPClient()
	got := upstreamTransport(t, client)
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
	transport := upstreamTransport(t, client)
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

func TestSafeCheckRedirect_StripsCredentialAcrossOrigins(t *testing.T) {
	newReq := func(rawURL string, auth bool) *http.Request {
		r, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		if auth {
			r.Header.Set("Authorization", "Bearer secret")
		}
		return r
	}
	for _, tc := range []struct {
		name, from, to string
		keep           bool
	}{
		{"other host", "https://1.2.3.4/a", "https://5.6.7.8/b", false},
		{"subdomain", "https://registry.example.com/a", "https://cdn.registry.example.com/b", false},
		{"other port", "https://registry.example.com/a", "https://registry.example.com:8443/b", false},
		{"https to http downgrade", "https://registry.example.com/a", "http://registry.example.com/b", false},
		{"same origin", "https://registry.example.com/a", "https://registry.example.com/b", true},
		{"same origin, explicit default port", "https://registry.example.com/a", "https://registry.example.com:443/b", true},
		{"http to https upgrade", "http://registry.example.com/a", "https://registry.example.com/b", true},
		{"http to https on custom port", "http://registry.example.com:8080/a", "https://registry.example.com/b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := newReq(tc.to, true)
			if err := safeCheckRedirect(next, []*http.Request{newReq(tc.from, true)}); err != nil {
				t.Fatal(err)
			}
			if got := next.Header.Get("Authorization") != ""; got != tc.keep {
				t.Fatalf("Authorization kept = %v, want %v", got, tc.keep)
			}
		})
	}

	t.Run("no Authorization header is a no-op", func(t *testing.T) {
		next := newReq("https://5.6.7.8/b", false)
		if err := safeCheckRedirect(next, []*http.Request{newReq("https://1.2.3.4/a", false)}); err != nil {
			t.Fatal(err)
		}
		if next.Header.Get("Authorization") != "" {
			t.Fatal("an Authorization header appeared")
		}
	})

	t.Run("a nil first hop does not panic", func(t *testing.T) {
		next := newReq("https://5.6.7.8/b", true)
		if err := safeCheckRedirect(next, []*http.Request{nil}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSafeCheckRedirect_CredentialNotForwardedToAnotherPort(t *testing.T) {
	var gotAuth string
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	defer b.Close()
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, b.URL+"/x", http.StatusFound)
	}))
	defer a.Close()

	netguard.SetAllowPrivate(true)
	t.Cleanup(func() { netguard.SetAllowPrivate(false) })

	req, _ := http.NewRequest(http.MethodGet, a.URL, nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := NewUpstreamHTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if gotAuth != "" {
		t.Fatalf("redirect target received Authorization %q", gotAuth)
	}
}

func TestSafeDialContext_MetadataIsNeverDialed(t *testing.T) {
	sentinel := errors.New("base dialer invoked")
	dial := safeDialContext(func(context.Context, string, string) (net.Conn, error) { return nil, sentinel }, upstreamDialTimeout)

	for _, allowPrivate := range []bool{false, true} {
		netguard.SetAllowPrivate(allowPrivate)
		for _, addr := range []string{
			"168.63.129.16:80", "[fd00:ec2::254]:80", "169.254.169.254:80", "metadata.google.internal:80",
		} {
			if _, err := dial(context.Background(), "tcp", addr); err == nil || errors.Is(err, sentinel) {
				t.Errorf("allowPrivate=%v dial %s: want a blocked-target error, got %v", allowPrivate, addr, err)
			}
		}
	}
	netguard.SetAllowPrivate(false)
}

func TestPrivateAwareClientRefusesMetadata(t *testing.T) {
	tr, ok := NewPrivateAwareHTTPClient().Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport is not an *http.Transport")
	}
	for _, addr := range []string{"168.63.129.16:80", "[fd00:ec2::254]:80", "169.254.169.254:80", "127.0.0.1:80"} {
		_, err := tr.DialContext(context.Background(), "tcp", addr)
		if err == nil || !strings.Contains(err.Error(), "never allowed") {
			t.Errorf("dial %s: want the never-allowed error, got %v", addr, err)
		}
	}
}

func TestSafeDialContext(t *testing.T) {
	sentinel := errors.New("base dialer invoked")
	base := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, sentinel
	}
	dial := safeDialContext(base, upstreamDialTimeout)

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

// The client keeps net/http's proxy-from-environment, so behind HTTP_PROXY or
// HTTPS_PROXY the dial guard validates the proxy's address and never sees the
// upstream's. docs/gateway/controls.md states this limitation.
func TestNewUpstreamHTTPClient_BehindAProxyTheDialGuardSeesTheProxy(t *testing.T) {
	if upstreamTransport(t, NewUpstreamHTTPClient()).Proxy == nil {
		t.Fatal("Proxy is nil: the client no longer honours the environment proxy, update the documented limitation")
	}

	proxyURL, err := url.Parse("http://1.2.3.4:3128")
	if err != nil {
		t.Fatal(err)
	}
	var dialed []string
	record := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, errors.New("not dialing")
	}
	transport := upstreamTransport(t, NewUpstreamHTTPClient()).Clone()
	transport.Proxy = http.ProxyURL(proxyURL)
	transport.DialContext = safeDialContext(record, upstreamDialTimeout)
	client := &http.Client{Transport: transport}

	resp, err := client.Get("http://internal.upstream.test/pkg")
	if err == nil {
		resp.Body.Close()
		t.Fatal("want the recording dialer's error")
	}
	if len(dialed) != 1 || dialed[0] != "1.2.3.4:3128" {
		t.Fatalf("dialed %q, want only the proxy %q: the upstream's address is never checked", dialed, "1.2.3.4:3128")
	}
}
