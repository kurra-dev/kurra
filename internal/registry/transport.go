package registry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/netguard"
)

// upstreamMaxIdleConnsPerHost and upstreamMaxIdleConns tune
// NewUpstreamHTTPClient's *http.Transport well above net/http's own
// defaults (2 and 100 respectively) — see the 2026-09-22 performance audit
// Finding 2 and BenchmarkUpstreamFetch_DefaultClient_ConcurrentSameHost/
// _TunedClient_ConcurrentSameHost (transport_bench_test.go), which
// measured the default's MaxIdleConnsPerHost=2 costing ~93% more latency
// and ~78% more allocation under realistic concurrent same-host fan-out
// — kurra's actual shape when several tenants' cold misses converge on
// one popular upstream (registry.npmjs.org, pypi.org, ...) at once.
const (
	upstreamMaxIdleConnsPerHost = 100
	upstreamMaxIdleConns        = 500
)

// upstreamResponseHeaderTimeout is how long an upstream may take to start
// answering a request.
const upstreamResponseHeaderTimeout = 60 * time.Second

// Connection attempts are bounded per address, so a resolved address that
// never answers costs one attempt's timeout before the next is tried, not the
// kernel's SYN retries. A private bucket endpoint is on a near network.
const (
	upstreamDialTimeout = 10 * time.Second
	privateDialTimeout  = 5 * time.Second
	dialKeepAlive       = 30 * time.Second
)

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// lookupIPAddr and dialTCP are the guarded dialers' resolver and connector;
// variables so tests can stand in for the network.
var (
	lookupIPAddr          = net.DefaultResolver.LookupIPAddr
	dialTCP      dialFunc = (&net.Dialer{KeepAlive: dialKeepAlive, Control: DialControl}).DialContext
)

// NewUpstreamHTTPClient returns an *http.Client tuned for kurra's real
// upstream-fetch shape, for use in place of http.DefaultClient by every
// internal/registry/* adapter. Clones http.DefaultTransport rather than
// building one from scratch, so every other stdlib default (dial/TLS
// timeouts, HTTP/2 support, proxy-from-environment) is preserved —
// MaxIdleConnsPerHost/MaxIdleConns aren't the only settings this changes
// any more: DialContext and CheckRedirect are also overridden, both for
// the same reason — internal/netguard.IsSafeHost is only ever consulted
// once, when a tenant *writes* an upstream_host/upstream_base/upstream
// override (internal/api/ssrf_guard.go), not when this client actually
// dials it. A tenant-controlled upstream that passed that one-time check
// can still steer a real request at an internal address two ways: (a)
// re-pointing its DNS record afterward (closed by re-validating the
// resolved IP right here, at dial time, rather than trusting whatever
// the one-time check saw), or (b) answering with a redirect to an
// internal Location on the very first request (closed by CheckRedirect
// below, since net/http's zero-value behavior is to follow up to 10
// redirects to *any* host with no revalidation at all).
//
// Callers should construct one shared instance and reuse it across every
// adapter — a *http.Transport's connection pool only helps if it's
// actually shared across calls, not rebuilt per request or per adapter.
func NewUpstreamHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = upstreamMaxIdleConnsPerHost
	transport.MaxIdleConns = upstreamMaxIdleConns
	transport.DialContext = safeDialContext(nil, upstreamDialTimeout)
	// An upstream that accepts the request and never answers must not hold a
	// fetch (and everything coalesced behind it) open for ever. The body has
	// no overall limit, since a large artifact legitimately takes a while.
	transport.ResponseHeaderTimeout = upstreamResponseHeaderTimeout
	return &http.Client{
		Transport:     &userAgentTransport{base: transport},
		CheckRedirect: safeCheckRedirect,
	}
}

// UserAgent identifies kurra to upstreams. Go's default (Go-http-client/…)
// is rejected outright by some CDNs, Maven Central's among them.
var UserAgent = buildUserAgent()

func buildUserAgent() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return "kurra/" + info.Main.Version
	}
	return "kurra"
}

// userAgentTransport sets UserAgent on requests that carry none, and applies
// WithBodyIdleTimeout to the response.
type userAgentTransport struct {
	base *http.Transport
}

func (t *userAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", UserAgent)
	}
	resp, err := t.base.RoundTrip(req)
	if err == nil {
		guardBody(req, resp)
	}
	return resp, err
}

// safeCheckRedirect replicates net/http's own zero-value CheckRedirect
// behavior (stop after 10 hops) plus a netguard.IsSafeHostContext check
// on every redirect target — see NewUpstreamHTTPClient's doc for why a
// host that passed write-time validation still needs this at request
// time. IsSafeHostContext (rather than plain IsSafeHost) consults an
// organization's private-network allowlist, if any, using the org ID
// cache.Gateway attaches to the request's own context before the fetch
// that led here — see netguard.ContextWithOrgID's doc for why this has
// to ride on ctx instead of an explicit parameter: this function's own
// signature is fixed by http.Client.CheckRedirect.
func safeCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("registry: stopped after 10 redirects")
	}
	if !netguard.IsSafeHostContext(req.Context(), req.URL.Hostname()) {
		return fmt.Errorf("registry: redirect to %q blocked: not a safe fetch target", req.URL.Hostname())
	}
	// A stored credential belongs to the origin it was sent to. net/http
	// would keep it across a subdomain, another port or a scheme downgrade.
	if len(via) > 0 && via[0] != nil && req.Header.Get("Authorization") != "" && !keepsCredential(via[0].URL, req.URL) {
		req.Header.Del("Authorization")
	}
	return nil
}

// keepsCredential reports whether a redirect from one URL to another may
// carry the Authorization header: same scheme, host and port, or an
// http-to-https upgrade of the same host with both ports at their defaults.
func keepsCredential(from, to *url.URL) bool {
	if from == nil || to == nil || !strings.EqualFold(from.Hostname(), to.Hostname()) {
		return false
	}
	fp, tp := effectivePort(from), effectivePort(to)
	switch {
	case from.Scheme == to.Scheme:
		return fp == tp
	case from.Scheme == "http" && to.Scheme == "https":
		return fp == "80" && tp == "443"
	}
	return false
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// safeDialContext wraps base (nil means dialTCP) to resolve host itself and
// validate every resolved address with netguard.IsSafeHostContext *before*
// connecting, then dials those exact, already-validated IPs — closing the
// DNS-rebinding gap a resolve-then-separately-dial approach would leave
// between the check and the connection actually made. One unsafe address
// refuses the host outright. The addresses are tried in order, each attempt
// bounded by attemptTimeout. Transparent to TLS: net/http's Transport
// derives the ServerName used for SNI/certificate verification from the
// original request host, not from whatever address the dial function
// actually connects to.
//
// IsSafeHostContext (rather than plain IsSafeHost) is what makes an
// organization's private-network allowlist take effect here — see
// netguard.ContextWithOrgID's doc for why the org ID has to ride on ctx
// (this func's own signature is fixed by http.Transport.DialContext, and
// this one shared client dials for every tenant/organization at once).
func safeDialContext(base dialFunc, attemptTimeout time.Duration) dialFunc {
	base = orDialTCP(base)
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if !netguard.IsSafeHostContext(ctx, host) {
				return nil, fmt.Errorf("registry: dial to %q blocked: not a safe fetch target", host)
			}
			return dialInOrder(ctx, base, network, []net.IPAddr{{IP: ip}}, port, attemptTimeout)
		}
		if netguard.IsCloudMetadataHostname(host) {
			return nil, fmt.Errorf("registry: dial to %q blocked: not a safe fetch target", host)
		}
		ips, err := resolve(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ipAddr := range ips {
			if !netguard.IsSafeHostContext(ctx, ipAddr.IP.String()) {
				return nil, fmt.Errorf("registry: dial to %q (resolved %s) blocked: not a safe fetch target", host, ipAddr.IP)
			}
		}
		return dialInOrder(ctx, base, network, ips, port, attemptTimeout)
	}
}

// privateAwareDialContext is safeDialContext for a private bucket endpoint:
// only netguard.IsHardBlockedIP addresses are refused.
func privateAwareDialContext(base dialFunc, attemptTimeout time.Duration) dialFunc {
	base = orDialTCP(base)
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := resolve(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ipAddr := range ips {
			if netguard.IsHardBlockedIP(ipAddr.IP) {
				return nil, fmt.Errorf("registry: dial to %q (resolved %s) blocked: loopback/link-local/metadata addresses are never allowed", host, ipAddr.IP)
			}
		}
		return dialInOrder(ctx, base, network, ips, port, attemptTimeout)
	}
}

func orDialTCP(base dialFunc) dialFunc {
	if base != nil {
		return base
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialTCP(ctx, network, addr)
	}
}

func resolve(ctx context.Context, host string) ([]net.IPAddr, error) {
	ips, err := lookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("registry: no addresses found for %q", host)
	}
	return ips, nil
}

// dialInOrder connects to the first of ips that accepts, giving each attempt
// at most attemptTimeout of ctx. The caller has already validated every one.
func dialInOrder(ctx context.Context, dial dialFunc, network string, ips []net.IPAddr, port string, attemptTimeout time.Duration) (net.Conn, error) {
	var errs []error
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		conn, err := dial(attemptCtx, network, net.JoinHostPort(ip.IP.String(), port))
		cancel()
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, ctx.Err()
	}
	return nil, errors.Join(errs...)
}

// SafeDialContext is NewUpstreamHTTPClient's dial rule, each connection
// attempt bounded by attemptTimeout, for a client that tunes its own pool.
// Pair it with CheckSafeRedirect.
func SafeDialContext(attemptTimeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return safeDialContext(nil, attemptTimeout)
}

// PrivateAwareDialContext is NewPrivateAwareHTTPClient's dial rule, each
// connection attempt bounded by attemptTimeout. Its client must not follow
// redirects.
func PrivateAwareDialContext(attemptTimeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return privateAwareDialContext(nil, attemptTimeout)
}

// CheckSafeRedirect is NewUpstreamHTTPClient's redirect rule.
func CheckSafeRedirect(req *http.Request, via []*http.Request) error {
	return safeCheckRedirect(req, via)
}

// NewPrivateAwareHTTPClient is NewUpstreamHTTPClient for a bucket endpoint
// an org owner approved as private (bucket.Bucket.AllowPrivateEndpoint):
// same resolve-then-dial-the-validated-IP rebinding protection, but only
// netguard.IsHardBlockedIP addresses are refused, so RFC1918/ULA targets
// (a compose service, in-cluster S3) work. Redirects are refused.
func NewPrivateAwareHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = upstreamMaxIdleConnsPerHost
	transport.MaxIdleConns = upstreamMaxIdleConns
	transport.DialContext = privateAwareDialContext(nil, privateDialTimeout)
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
