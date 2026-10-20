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

var metadataHosts = []string{
	"169.254.169.254", "169.254.170.2", "168.63.129.16", "100.100.100.200",
	"fd00:ec2::254", "fd20:ce::254", "::ffff:0:a9fe:a9fe", "[fd00:ec2::254]",
	"metadata.google.internal", "metadata.google.internal.", "METADATA.GOOGLE.INTERNAL",
	"foo.metadata.google.internal", "metadata.goog", "instance-data.ec2.internal",
	"instance-data.us-east-1.compute.internal",
}

func TestIsSafeHost_AllowPrivateStillRefusesMetadata(t *testing.T) {
	SetAllowPrivate(true)
	defer SetAllowPrivate(false)

	for _, h := range []string{"127.0.0.1", "10.0.0.5", "localhost"} {
		if !IsSafeHost(h) {
			t.Errorf("IsSafeHost(%s) = false, want true under allow-private", h)
		}
	}
	for _, h := range metadataHosts {
		if IsSafeHost(h) {
			t.Errorf("IsSafeHost(%s) = true under allow-private, want false", h)
		}
	}
}

func TestIsSafeHostForOrg_MetadataNeverReachesResolver(t *testing.T) {
	fr := &fakeResolver{allowed: true}
	SetPrivateNetworkAllowlistResolver(fr)
	defer SetPrivateNetworkAllowlistResolver(nil)

	for _, h := range metadataHosts {
		if IsSafeHostForOrg(context.Background(), "org-1", h) {
			t.Errorf("IsSafeHostForOrg(%s) = true, want false", h)
		}
	}
	if len(fr.calls) != 0 {
		t.Errorf("resolver consulted %d times for metadata hosts, want 0", len(fr.calls))
	}
	if !IsSafeHostForOrg(context.Background(), "org-1", "10.0.0.5") || len(fr.calls) != 1 {
		t.Errorf("a private address still reaches the resolver once, calls=%d", len(fr.calls))
	}
}

func TestHostClass_NumericSpellings(t *testing.T) {
	for _, h := range []string{
		"2130706433", "0x7f.1", "0177.0.0.1", "127.1", "0xa9fea9fe", "169.254.43518", "010.0.0.1",
	} {
		if got := hostClass(h); got < ipHard {
			t.Errorf("hostClass(%s) = %d, want at least ipHard", h, got)
		}
	}
	for _, h := range []string{"1e100.net", "0x.com", "127.example.com", "3com.com", "1password.com", "instance-data.example.com", "metadata", "instance-data"} {
		if got := nameClass(normHost(h)); got != ipSafe {
			t.Errorf("nameClass(%s) = %d, want ipSafe", h, got)
		}
		if looksNumeric(normHost(h)) {
			t.Errorf("looksNumeric(%s) = true, want false", h)
		}
	}
}

func TestIsSafeHostPort_Brackets(t *testing.T) {
	for _, h := range []string{"[::1]", "[::1]:80", "::1", "[fe80::1]", "169.254.169.254.:80"} {
		if IsSafeHostPort(h) {
			t.Errorf("IsSafeHostPort(%s) = true, want false", h)
		}
	}
}

func TestIsBlockedHostname(t *testing.T) {
	for name, want := range map[string]bool{
		"metadata.google.internal":                 true,
		"metadata.google.internal.":                true,
		"Metadata.Google.Internal":                 true,
		"foo.metadata.google.internal":             true,
		"metadata.goog":                            true,
		"metadata.tencentyun.com":                  true,
		"instance-data.ec2.internal":               true,
		"instance-data.eu-west-1.compute.internal": true,
		"localhost":                                true,
		"app.localhost":                            true,
		"host.docker.internal":                     true,
		"notmetadata.example":                      false,
		"metadata.example.com":                     false,
		"metadata":                                 false,
		"instance-data":                            false,
		"instance-data.example.com":                false,
		"registry.example.com":                     false,
	} {
		if got := IsBlockedHostname(name); got != want {
			t.Errorf("IsBlockedHostname(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestIsBlockedHostname_AllowPrivateAdmitsLocalAliasesOnly(t *testing.T) {
	SetAllowPrivate(true)
	defer SetAllowPrivate(false)

	if IsBlockedHostname("localhost") || IsBlockedHostname("host.docker.internal") {
		t.Error("allow-private should admit local aliases")
	}
	if !IsBlockedHostname("metadata.google.internal") {
		t.Error("metadata names stay blocked under allow-private")
	}
	if !IsNeverAllowlistableHostname("localhost") || !IsNeverAllowlistableHostname("metadata.google.internal") {
		t.Error("never-allowlistable must not depend on the allow-private switch")
	}
	if IsNeverAllowlistableHostname("foo.internal") {
		t.Error("ordinary internal names are allowlistable")
	}
}

func TestIsPrivateApprovableHost_NamesAndAliases(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": false, "app.localhost": false, "metadata.google.internal": false,
		"169.254.169.254": false, "168.63.129.16": false, "fd00:ec2::254": false,
		"[::1]": false, "10.0.0.1": true,
	} {
		if got := IsPrivateApprovableHost(host); got != want {
			t.Errorf("IsPrivateApprovableHost(%s) = %v, want %v", host, got, want)
		}
	}
	// host.docker.internal is approvable by name; only what it resolves to
	// decides.
	if got, want := IsPrivateApprovableHost("host.docker.internal"), addrClass("host.docker.internal") < ipHard; got != want {
		t.Errorf("host.docker.internal approvable = %v, want %v", got, want)
	}
}

func TestOverlapsCloudMetadata(t *testing.T) {
	for cidr, want := range map[string]bool{
		"169.254.0.0/16": true, "169.254.170.0/24": true, "169.254.170.2/32": true, "169.254.0.0/15": true,
		"100.64.0.0/10": true, "fd00::/8": true, "fd00:ec2::/32": true, "fd20::/16": true, "fd20:ce::254/128": true,
		"10.0.0.0/8": false, "fd20:ce::1/128": false, "64:ff9b:1::/48": false, "2002::/16": false, "fe80::/10": false,
	} {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		if got := OverlapsCloudMetadata(n); got != want {
			t.Errorf("OverlapsCloudMetadata(%s) = %v, want %v", cidr, got, want)
		}
	}
}

func TestIsHardBlockedIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"168.63.129.16": true, "fd00:ec2::254": true, "fd20:ce::254": true,
		"127.0.0.1": true, "169.254.169.254": true, "0.0.0.0": true, "::1": true,
		"10.0.0.5": false, "192.168.65.254": false, "172.18.0.3": false, "8.8.8.8": false,
	} {
		if got := IsHardBlockedIP(net.ParseIP(ip)); got != want {
			t.Errorf("IsHardBlockedIP(%s) = %v, want %v", ip, got, want)
		}
	}
}
