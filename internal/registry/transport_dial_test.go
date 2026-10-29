package registry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/netguard"
)

// fakeNetwork stands in for DNS and TCP: hosts resolve to the listed
// addresses, and a dial to an address in live succeeds while any other is
// refused. Every dial attempt is recorded.
type fakeNetwork struct {
	hosts map[string][]string
	live  map[string]bool

	mu       sync.Mutex
	dialed   []string
	deadline []time.Duration
}

func useFakeNetwork(t *testing.T, n *fakeNetwork) *fakeNetwork {
	t.Helper()
	netguard.SetAllowPrivate(false)
	netguard.SetPrivateNetworkAllowlistResolver(nil)
	prevLookup, prevDial := lookupIPAddr, dialTCP
	lookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		var out []net.IPAddr
		for _, s := range n.hosts[host] {
			out = append(out, net.IPAddr{IP: net.ParseIP(s)})
		}
		return out, nil
	}
	dialTCP = func(ctx context.Context, _, addr string) (net.Conn, error) {
		n.mu.Lock()
		n.dialed = append(n.dialed, addr)
		if dl, ok := ctx.Deadline(); ok {
			n.deadline = append(n.deadline, time.Until(dl))
		}
		n.mu.Unlock()
		if !n.live[addr] {
			return nil, errors.New("connection refused")
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	t.Cleanup(func() { lookupIPAddr, dialTCP = prevLookup, prevDial })
	return n
}

func privateAwareDial(t *testing.T) dialFunc {
	t.Helper()
	tr, ok := NewPrivateAwareHTTPClient().Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport is not an *http.Transport")
	}
	return tr.DialContext
}

// A host whose first address does not answer is reached at its next one.
func TestGuardedDial_FallsBackFromADeadAddress(t *testing.T) {
	for _, tc := range []struct {
		name string
		dial func(*testing.T) dialFunc
		ips  []string
	}{
		{"upstream", func(t *testing.T) dialFunc { return upstreamTransport(t, NewUpstreamHTTPClient()).DialContext }, []string{"8.8.8.8", "1.1.1.1"}},
		{"private bucket", privateAwareDial, []string{"10.0.0.1", "10.0.0.2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := useFakeNetwork(t, &fakeNetwork{
				hosts: map[string][]string{"storage.test": tc.ips},
				live:  map[string]bool{tc.ips[1] + ":443": true},
			})
			conn, err := tc.dial(t)(context.Background(), "tcp", "storage.test:443")
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			_ = conn.Close()
			if want := []string{tc.ips[0] + ":443", tc.ips[1] + ":443"}; !slices.Equal(n.dialed, want) {
				t.Fatalf("dialed %q, want %q", n.dialed, want)
			}
		})
	}
}

// A host with any address the rule refuses is refused whole: no address of
// it is dialed, not even an allowed one, and not as a fallback.
func TestGuardedDial_NeverDialsADisallowedAddress(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dial    func(*testing.T) dialFunc
		ips     []string
		wantErr string
	}{
		{"upstream: loopback after a dead public address", func(t *testing.T) dialFunc { return upstreamTransport(t, NewUpstreamHTTPClient()).DialContext }, []string{"8.8.8.8", "127.0.0.1"}, "not a safe fetch target"},
		{"upstream: private before a public address", func(t *testing.T) dialFunc { return upstreamTransport(t, NewUpstreamHTTPClient()).DialContext }, []string{"10.0.0.5", "8.8.8.8"}, "not a safe fetch target"},
		{"upstream: metadata before a public address", func(t *testing.T) dialFunc { return upstreamTransport(t, NewUpstreamHTTPClient()).DialContext }, []string{"169.254.169.254", "8.8.8.8"}, "not a safe fetch target"},
		{"private bucket: loopback after a dead private address", privateAwareDial, []string{"10.0.0.1", "127.0.0.1"}, "never allowed"},
		{"private bucket: metadata before a private address", privateAwareDial, []string{"169.254.169.254", "10.0.0.2"}, "never allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := map[string]bool{}
			for _, ip := range tc.ips {
				live[net.JoinHostPort(ip, "443")] = ip != tc.ips[0]
			}
			n := useFakeNetwork(t, &fakeNetwork{hosts: map[string][]string{"storage.test": tc.ips}, live: live})
			_, err := tc.dial(t)(context.Background(), "tcp", "storage.test:443")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("dial: want a %q refusal, got %v", tc.wantErr, err)
			}
			if len(n.dialed) != 0 {
				t.Fatalf("dialed %q, want nothing", n.dialed)
			}
		})
	}
}

// Each connection attempt carries its own bound: 10s to an upstream, 5s to a
// private bucket endpoint.
func TestGuardedDial_BoundsEachAttempt(t *testing.T) {
	for _, tc := range []struct {
		name string
		dial func(*testing.T) dialFunc
		ips  []string
		want time.Duration
	}{
		{"upstream", func(t *testing.T) dialFunc { return upstreamTransport(t, NewUpstreamHTTPClient()).DialContext }, []string{"8.8.8.8", "1.1.1.1"}, upstreamDialTimeout},
		{"private bucket", privateAwareDial, []string{"10.0.0.1", "10.0.0.2"}, privateDialTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := useFakeNetwork(t, &fakeNetwork{hosts: map[string][]string{"storage.test": tc.ips}})
			if _, err := tc.dial(t)(context.Background(), "tcp", "storage.test:443"); err == nil {
				t.Fatal("dial: want the refusals")
			}
			if len(n.deadline) != 2 {
				t.Fatalf("%d attempts carried a deadline, want 2", len(n.deadline))
			}
			for _, d := range n.deadline {
				if d > tc.want || d < tc.want-time.Second {
					t.Fatalf("attempt deadline %v away, want about %v", d, tc.want)
				}
			}
		})
	}
	t.Run("literal address", func(t *testing.T) {
		n := useFakeNetwork(t, &fakeNetwork{})
		_, _ = upstreamTransport(t, NewUpstreamHTTPClient()).DialContext(context.Background(), "tcp", "8.8.8.8:443")
		if len(n.deadline) != 1 || n.deadline[0] > upstreamDialTimeout {
			t.Fatalf("attempt deadlines %v, want one within %v", n.deadline, upstreamDialTimeout)
		}
	})
}

// An address that never answers costs one attempt's timeout, then the next
// is tried; the caller's context bounds the whole dial.
func TestDialInOrder(t *testing.T) {
	ips := []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("1.1.1.1")}}
	hang := func(ctx context.Context, _, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "8.8.8.8") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}

	t.Run("a hanging address falls through after its timeout", func(t *testing.T) {
		start := time.Now()
		conn, err := dialInOrder(context.Background(), hang, "tcp", ips, "443", 50*time.Millisecond)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		_ = conn.Close()
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("took %v", took)
		}
	})

	t.Run("the caller's context ends the dial", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		var attempts []string
		_, err := dialInOrder(ctx, func(ctx context.Context, n, addr string) (net.Conn, error) {
			attempts = append(attempts, addr)
			<-ctx.Done()
			return nil, ctx.Err()
		}, "tcp", ips, "443", time.Minute)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want the deadline", err)
		}
		if len(attempts) != 1 {
			t.Fatalf("attempts %q, want only the first once the context ended", attempts)
		}
	})

	t.Run("a cancelled context dials nothing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := dialInOrder(ctx, func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("dialed")
			return nil, nil
		}, "tcp", ips, "443", time.Minute)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
}
