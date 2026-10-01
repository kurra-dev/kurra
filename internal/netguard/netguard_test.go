package netguard

import (
	"context"
	"errors"
	"net"
	"testing"
)

type fakeResolver struct {
	allowed bool
	err     error
	calls   []struct{ orgID, host string }
}

func (f *fakeResolver) IsAllowed(ctx context.Context, orgID, host string) (bool, error) {
	f.calls = append(f.calls, struct{ orgID, host string }{orgID, host})
	return f.allowed, f.err
}

func TestIsSafeHostForOrg_NoResolverRegistered(t *testing.T) {
	SetPrivateNetworkAllowlistResolver(nil)

	if IsSafeHostForOrg(context.Background(), "org-1", "10.0.0.5") {
		t.Error("want a private address blocked with no resolver registered, got allowed")
	}
	if !IsSafeHostForOrg(context.Background(), "org-1", "registry-1.docker.io") {
		t.Error("want a public address allowed regardless of resolver state")
	}
}

func TestIsSafeHostForOrg_EmptyOrgIDNeverBypasses(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if IsSafeHostForOrg(context.Background(), "", "10.0.0.5") {
		t.Error("want a private address blocked when no orgID is available, even with a resolver that would allow it")
	}
	if len(fr.calls) != 0 {
		t.Errorf("want the resolver never consulted with an empty orgID, got %d calls", len(fr.calls))
	}
}

func TestIsSafeHostForOrg_ResolverAllows(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if !IsSafeHostForOrg(context.Background(), "org-1", "10.0.0.5") {
		t.Error("want the private address allowed once the resolver says so")
	}
	if len(fr.calls) != 1 || fr.calls[0].orgID != "org-1" || fr.calls[0].host != "10.0.0.5" {
		t.Errorf("resolver called with unexpected args: %+v", fr.calls)
	}
}

func TestIsSafeHostForOrg_ResolverDenies(t *testing.T) {
	fr := &fakeResolver{allowed: false}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if IsSafeHostForOrg(context.Background(), "org-1", "10.0.0.5") {
		t.Error("want the private address still blocked when the resolver denies it")
	}
}

// TestIsSafeHostForOrg_FailsClosedOnResolverError is the load-bearing
// assertion for this whole feature: an allowlist-lookup error must never
// silently grant an SSRF bypass, unlike IsSafeHost's own fail-open
// posture on a DNS lookup error. Getting this backwards would turn a
// transient DB error into a security hole.
func TestIsSafeHostForOrg_FailsClosedOnResolverError(t *testing.T) {
	fr := &fakeResolver{allowed: true, err: errors.New("boom")}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if IsSafeHostForOrg(context.Background(), "org-1", "10.0.0.5") {
		t.Error("want a resolver error to fail closed (blocked), not silently allow")
	}
}

func TestIsSafeHostForOrg_DoesNotBypassGlobalAllowPrivate(t *testing.T) {
	// The global operator toggle short-circuits before the resolver is
	// even consulted — unrelated knobs, but worth confirming neither
	// interferes with the other.
	SetAllowPrivate(true)
	defer SetAllowPrivate(false)
	SetPrivateNetworkAllowlistResolver(nil)

	if !IsSafeHostForOrg(context.Background(), "", "10.0.0.5") {
		t.Error("want SetAllowPrivate(true) to still allow a private address with no org context at all")
	}
}

func TestContextWithOrgID_RoundTrip(t *testing.T) {
	ctx := ContextWithOrgID(context.Background(), "org-42")
	if got := OrgIDFromContext(ctx); got != "org-42" {
		t.Errorf("OrgIDFromContext = %q, want %q", got, "org-42")
	}
}

func TestContextWithOrgID_EmptyOrgIDIsNoop(t *testing.T) {
	ctx := ContextWithOrgID(context.Background(), "")
	if got := OrgIDFromContext(ctx); got != "" {
		t.Errorf("OrgIDFromContext = %q, want empty", got)
	}
}

func TestOrgIDFromContext_NoValueAttached(t *testing.T) {
	if got := OrgIDFromContext(context.Background()); got != "" {
		t.Errorf("OrgIDFromContext = %q, want empty for a plain context", got)
	}
}

func TestIsSafeHostContext_UsesAttachedOrgID(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	ctx := ContextWithOrgID(context.Background(), "org-7")
	if !IsSafeHostContext(ctx, "10.0.0.5") {
		t.Error("want IsSafeHostContext to consult the resolver using ctx's attached orgID")
	}
	if len(fr.calls) != 1 || fr.calls[0].orgID != "org-7" {
		t.Errorf("resolver called with unexpected args: %+v", fr.calls)
	}
}

func TestIsSafeHostContext_NoOrgIDAttachedBehavesLikeIsSafeHost(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if IsSafeHostContext(context.Background(), "10.0.0.5") {
		t.Error("want a private address blocked when ctx carries no orgID, regardless of a permissive resolver")
	}
	if len(fr.calls) != 0 {
		t.Errorf("want the resolver never consulted with no orgID on ctx, got %d calls", len(fr.calls))
	}
}

func TestIsSafeHostPortForOrg_AndIsSafeURLForOrg(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	if !IsSafeHostPortForOrg(context.Background(), "org-1", "10.0.0.5:8080") {
		t.Error("want IsSafeHostPortForOrg to strip the port and consult the resolver")
	}
	if !IsSafeURLForOrg(context.Background(), "org-1", "http://10.0.0.5/path") {
		t.Error("want IsSafeURLForOrg to extract the hostname and consult the resolver")
	}
	if IsSafeURLForOrg(context.Background(), "org-1", "not a url at all") {
		t.Error("want a malformed URL rejected regardless of resolver state")
	}
}

func TestIsHardBlockedIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "169.254.169.254": true, "0.0.0.0": true, "::1": true,
		"10.0.0.5": false, "192.168.65.254": false, "172.18.0.3": false, "8.8.8.8": false,
	} {
		if got := IsHardBlockedIP(net.ParseIP(ip)); got != want {
			t.Errorf("IsHardBlockedIP(%s) = %v, want %v", ip, got, want)
		}
	}
}
