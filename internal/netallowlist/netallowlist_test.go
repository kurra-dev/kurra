package netallowlist

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/kurra-dev/kurra/internal/netguard"
)

func TestParsePrefix_ValidCIDRsAndBareIPs(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"10.20.0.0/16", "10.20.0.0/16"},
		{"10.20.5.1", "10.20.5.1/32"},
		{"172.16.0.0/12", "172.16.0.0/12"},
		{"192.168.1.0/24", "192.168.1.0/24"},
		{"fd12:3456::/32", "fd12:3456::/32"}, // RFC4193 ULA, doesn't overlap fd00:ec2::254
	}
	for _, c := range cases {
		got, err := ParsePrefix(c.raw)
		if err != nil {
			t.Errorf("ParsePrefix(%q) unexpected error: %v", c.raw, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParsePrefix(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

// TestParsePrefix_RejectsAnythingNotFullyPrivate is the "can only give
// back what the guard takes away, never more" guarantee — the whole
// point of hard-limiting this feature so it can't become a silent
// full SSRF-protection disable via one overly broad entry.
func TestParsePrefix_RejectsAnythingNotFullyPrivate(t *testing.T) {
	cases := []string{
		"0.0.0.0/0",
		"::/0",
		"8.8.8.8/32",    // a real public address
		"8.8.8.8",       // bare public IP
		"1.0.0.0/8",     // entirely public
		"0.0.0.0/4",     // broad enough to straddle private and public space
		"172.0.0.0/8",   // overlaps but is not a subset of 172.16.0.0/12
		"192.168.0.0/8", // broader than the actual 192.168.0.0/16 private block
	}
	for _, raw := range cases {
		if _, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q): want a validation error (not entirely private), got none", raw)
		}
	}
}

// TestParsePrefix_HardBlocksCloudMetadata is the non-negotiable guardrail
// from the design doc: the cloud-metadata address must never be
// allowlistable, even as a sub-range of an otherwise-valid private CIDR.
func TestParsePrefix_HardBlocksCloudMetadata(t *testing.T) {
	cases := []string{
		"169.254.169.254/32",
		"169.254.169.254",
		"169.254.0.0/16",   // otherwise a valid link-local block, but contains the metadata address
		"169.254.128.0/17", // narrower, still contains it
		"100.100.100.200",
		"100.64.0.0/10", // the whole CGNAT range contains the Alibaba metadata address
		"fd00:ec2::254",
		"fd00:ec2::/32",
		"fc00::/7", // the entire RFC4193 ULA range — legitimate on its own, but contains fd00:ec2::254
	}
	for _, raw := range cases {
		if _, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q): want the cloud-metadata address rejected, got none", raw)
		}
	}
}

// TestParsePrefix_RejectsEveryMetadataOverlap: all of 169.254.0.0/16 is
// cloud control plane (ECS and EKS credential endpoints, VPC DNS and time),
// and the neighbours of the named IMDS addresses are not allowlistable.
func TestParsePrefix_RejectsEveryMetadataOverlap(t *testing.T) {
	for _, raw := range []string{
		"169.254.170.0/24", "169.254.170.2", "169.254.170.23", "169.254.169.253", "169.254.0.23",
		"169.254.1.0/24", "169.254.0.0/16", "fd00:ec2::/32", "fd00:ec2::253", "fd20:ce::254", "fd20::/16",
		"168.63.129.16",
	} {
		if got, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q) = %q, want an error", raw, got)
		}
	}
	// Other link-local space and the local-use NAT64 prefix stay approvable.
	for _, raw := range []string{"fe80::/10", "64:ff9b:1::/48", "fd20:ce::1"} {
		if _, err := ParsePrefix(raw); err != nil {
			t.Errorf("ParsePrefix(%q): unexpected error %v", raw, err)
		}
	}
}

// TestParsePrefix_MirrorsNetguard keeps this package's approvable-space
// list from drifting from the guard: nothing netguard treats as a cloud
// control-plane address is ever accepted, and ordinary private space that
// netguard does not hard-block is.
func TestParsePrefix_MirrorsNetguard(t *testing.T) {
	for _, tc := range []struct {
		addr string
		ok   bool
	}{
		{"10.0.0.5", true}, {"192.168.1.1", true}, {"172.16.5.5", true}, {"100.64.0.1", true},
		{"fd12:3456::1", true}, {"64:ff9b:1:a00:0:100:0:0", true},
		{"169.254.169.254", false}, {"169.254.170.2", false}, {"100.100.100.200", false},
		{"fd00:ec2::254", false}, {"fd20:ce::254", false}, {"168.63.129.16", false},
		{"::ffff:0:a9fe:a9fe", false},
		{"127.0.0.1", false}, {"8.8.8.8", false},
	} {
		_, err := ParsePrefix(tc.addr)
		if (err == nil) != tc.ok {
			t.Errorf("ParsePrefix(%q) err = %v, want ok=%v", tc.addr, err, tc.ok)
		}
		if ip := net.ParseIP(tc.addr); ip != nil && netguard.IsCloudMetadataIP(ip) && err == nil {
			t.Errorf("ParsePrefix(%q) accepted a cloud-metadata address", tc.addr)
		}
	}
}

// The metadata fence does not depend on the dev allow-private switch.
func TestParsePrefix_HostnameMetadataNamesRejectedRegardlessOfAllowPrivate(t *testing.T) {
	for _, allow := range []bool{false, true} {
		netguard.SetAllowPrivate(allow)
		for raw, wantErr := range map[string]bool{
			"metadata.google.internal":   true,
			"*.metadata.google.internal": true,
			"instance-data.ec2.internal": true,
			"*.localhost":                true,
			"*.internal":                 false,
			"registry.internal.corp":     false,
		} {
			if _, err := ParsePrefix(raw); (err != nil) != wantErr {
				t.Errorf("allowPrivate=%v ParsePrefix(%q): err = %v, wantErr %v", allow, raw, err, wantErr)
			}
		}
	}
	netguard.SetAllowPrivate(false)
}

func TestMatchesAny_NAT64EmbeddedMetadataNeverApproved(t *testing.T) {
	entries := []Entry{{Prefix: "64:ff9b:1::/48"}}
	if matchesAny(entries, "64:ff9b:1:a9fe:0:a900:fe00:0") {
		t.Error("a local-use NAT64 embedding 169.254.169.254 must not be approved")
	}
	if !matchesAny(entries, "64:ff9b:1:a00:0:100:0:0") {
		t.Error("a local-use NAT64 embedding 10.0.0.1 should still match its entry")
	}
}

// With the real resolver wired into netguard, no stored entry (including rows
// created before the fence) can approve a metadata address or name.
func TestIsSafeHostForOrg_RealResolverCannotApproveMetadata(t *testing.T) {
	r := &Resolver{
		Store: &stubStore{entries: []Entry{
			{Prefix: "169.254.0.0/16"}, {Prefix: "*.internal"}, {Prefix: "fd00::/8"}, {Prefix: "metadata.google.internal"},
		}},
	}
	netguard.SetPrivateNetworkAllowlistResolver(r)
	defer netguard.SetPrivateNetworkAllowlistResolver(nil)

	for _, host := range []string{
		"169.254.169.254", "169.254.170.2", "fd00:ec2::254", "fd00:ec2::253", "::ffff:0:a9fe:a9fe",
		"metadata.google.internal", "instance-data.ec2.internal",
	} {
		if netguard.IsSafeHostForOrg(context.Background(), "org-1", host) {
			t.Errorf("IsSafeHostForOrg(%q) = true, want false", host)
		}
	}
}

func TestParsePrefix_HostnamePatterns(t *testing.T) {
	cases := []struct {
		raw     string
		wantErr bool
	}{
		{"artifactory.internal.corp", false},
		{"*.internal.corp", false},
		{"ARTIFACTORY.INTERNAL.CORP", false}, // normalized to lowercase
		{"", true},
		{"*.", true},
		{"has space.example.com", true},
		{"bad_char!.example.com", true},
		{"a..b", true},
		{"-lead.example.com", true},
		{"a*.example.com", true},
		{"localhost", true},            // hard-excluded in v1
		{"host.docker.internal", true}, // hard-excluded in v1
	}
	for _, c := range cases {
		_, err := ParsePrefix(c.raw)
		if (err != nil) != c.wantErr {
			t.Errorf("ParsePrefix(%q): err = %v, wantErr %v", c.raw, err, c.wantErr)
		}
	}
}

// An address written as a hostname must meet the same rules as one written
// as an address: a trailing dot or a numeric last label is not a way round
// the cloud-metadata and subset checks.
func TestParsePrefix_IPShapedHostnamesAreNotHostnames(t *testing.T) {
	for _, raw := range []string{
		"169.254.169.254.", "100.100.100.200.", "fd00:ec2::254.", // metadata with a trailing dot
		"8.8.8.8.",                         // public IP with a trailing dot
		"*.254", "*.169.254", "10.0.0.1.1", // numeric last label
		"2852039166", // an address as one decimal number
	} {
		if got, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q) = %q, want an error", raw, got)
		}
	}
	// The trailing dot on a permitted address is the same address.
	if got, err := ParsePrefix("10.20.5.1."); err != nil || got != "10.20.5.1/32" {
		t.Errorf("ParsePrefix(10.20.5.1.) = %q, %v; want 10.20.5.1/32", got, err)
	}
}

func TestParsePrefix_RefusesTheLocalHost(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "127.0.0.1.", "127.0.0.0/8", "127.1.2.0/24", "::1", "::1/128",
		"0.0.0.0", "::", "::ffff:127.0.0.1",
	} {
		if got, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q) = %q, want the local host refused", raw, got)
		}
	}
}

func TestMatchesAny_LocalHostNeverApproved(t *testing.T) {
	// Entries stored before loopback was refused, as a CIDR and as a name.
	entries := []Entry{{Prefix: "127.0.0.0/8"}, {Prefix: "::1/128"}, {Prefix: "0.0.0.0/32"}, {Prefix: "127.0.0.1"}}
	for _, host := range []string{"127.0.0.1", "127.0.0.1.", "127.1.2.3", "::1", "0.0.0.0", "::ffff:127.0.0.1"} {
		if matchesAny(entries, host) {
			t.Errorf("matchesAny(%q) = true, want false: the local host is never allowlistable", host)
		}
	}
}

func TestMatchesAny_HostnameEntryNeverApprovesAnAddress(t *testing.T) {
	// Entries stored before ParsePrefix refused them.
	entries := []Entry{{Prefix: "169.254.169.254"}, {Prefix: "127.0.0.1"}, {Prefix: "*.254"}}
	for _, host := range []string{"169.254.169.254", "127.0.0.1", "10.1.2.254"} {
		if matchesAny(entries, host) {
			t.Errorf("matchesAny(%q) = true, want false: a hostname entry must not approve an address", host)
		}
	}
}

// A hostname-pattern entry must not approve a host that resolves to a
// never-allowlistable address: the metadata/loopback fence runs before the
// pattern match can grant approval. localhost resolves to loopback.
func TestMatchesAny_HostnamePatternStillFencesResolvedAddress(t *testing.T) {
	entries := []Entry{{Prefix: "*.localhost"}}
	if matchesAny(entries, "localhost") {
		t.Error("matchesAny(*.localhost, localhost) = true, want false: localhost resolves to loopback, which no entry can approve")
	}
}

func TestMatchesAny_CloudMetadataNeverApproved(t *testing.T) {
	entries := []Entry{{Prefix: "169.254.0.0/16"}, {Prefix: "100.64.0.0/10"}, {Prefix: "fd00::/8"}}
	for _, host := range []string{"169.254.169.254", "169.254.169.254.", "100.100.100.200", "fd00:ec2::254", "::ffff:169.254.169.254"} {
		if matchesAny(entries, host) {
			t.Errorf("matchesAny(%q) = true, want false: cloud metadata is never allowlistable", host)
		}
	}
	if !matchesAny(entries, "100.64.1.1") {
		t.Error("addresses next to the metadata ones should still match their CIDR")
	}
}

func TestParsePrefix_EmptyAndMalformed(t *testing.T) {
	cases := []string{"", "   "}
	for _, raw := range cases {
		if _, err := ParsePrefix(raw); err == nil {
			t.Errorf("ParsePrefix(%q): want an error, got none", raw)
		}
	}
}

func TestMatchesAny_CIDREntry(t *testing.T) {
	entries := []Entry{{Prefix: "10.20.0.0/16"}}
	if !matchesAny(entries, "10.20.5.1") {
		t.Error("want 10.20.5.1 matched by 10.20.0.0/16")
	}
	if matchesAny(entries, "10.21.5.1") {
		t.Error("want 10.21.5.1 NOT matched by 10.20.0.0/16")
	}
}

func TestMatchesAny_HostnameEntry(t *testing.T) {
	entries := []Entry{{Prefix: "artifactory.internal.corp"}}
	if !matchesAny(entries, "artifactory.internal.corp") {
		t.Error("want an exact hostname match")
	}
	if !matchesAny(entries, "Artifactory.Internal.Corp.") {
		t.Error("want case-insensitive, trailing-dot-tolerant matching")
	}
	if matchesAny(entries, "other.internal.corp") {
		t.Error("want a different hostname NOT matched by an exact-hostname entry")
	}
}

func TestMatchesAny_WildcardHostnameEntry(t *testing.T) {
	entries := []Entry{{Prefix: "*.internal.corp"}}
	if !matchesAny(entries, "artifactory.internal.corp") {
		t.Error("want a subdomain matched by a wildcard entry")
	}
	if !matchesAny(entries, "internal.corp") {
		t.Error("want the bare domain itself matched by its own wildcard entry")
	}
	if matchesAny(entries, "internal.corp.evil.com") {
		t.Error("want a suffix-only lookalike NOT matched by the wildcard")
	}
}

func TestMatchesAny_NoEntriesNeverMatches(t *testing.T) {
	if matchesAny(nil, "10.0.0.5") {
		t.Error("want no entries to never match anything")
	}
}

// stubStore backs the resolver tests below.
type stubStore struct {
	entries []Entry
	err     error
}

func (f *stubStore) AddEntry(ctx context.Context, orgID, prefix, description, createdBy string) (Entry, error) {
	return Entry{}, errors.New("not implemented")
}
func (f *stubStore) ListEntries(ctx context.Context, orgID string) ([]Entry, error) {
	return f.entries, f.err
}
func (f *stubStore) RemoveEntry(ctx context.Context, orgID, entryID string) (Entry, error) {
	return Entry{}, errors.New("not implemented")
}

// A store error is the load-bearing case for this package: the resolver
// grants a bypass of a security control, so it must deny, never allow.
func TestResolver_IsAllowed_StoreErrorFailsClosed(t *testing.T) {
	r := &Resolver{Store: &stubStore{entries: []Entry{{Prefix: "10.0.0.0/8"}}, err: errors.New("boom")}}
	allowed, err := r.IsAllowed(context.Background(), "org-1", "10.0.0.5")
	if err == nil {
		t.Fatal("want the store error propagated")
	}
	if allowed {
		t.Error("want denied on a store error")
	}
}

func TestResolver_IsAllowed_Matching(t *testing.T) {
	r := &Resolver{Store: &stubStore{entries: []Entry{{Prefix: "10.0.0.0/8"}}}}
	allowed, err := r.IsAllowed(context.Background(), "org-1", "10.0.0.5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !allowed {
		t.Error("want allowed with a matching entry")
	}
}

func TestResolver_IsAllowed_NoMatch(t *testing.T) {
	r := &Resolver{Store: &stubStore{entries: []Entry{{Prefix: "10.0.0.0/8"}}}}
	allowed, err := r.IsAllowed(context.Background(), "org-1", "172.16.0.5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if allowed {
		t.Error("want denied when no entry matches")
	}
}

func TestResolver_Invalidate(t *testing.T) {
	store := &stubStore{entries: []Entry{{Prefix: "10.0.0.0/8"}}}
	r := &Resolver{Store: store}

	if _, err := r.IsAllowed(context.Background(), "org-1", "10.0.0.5"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Mutate the underlying store without going through the resolver —
	// the cached copy should still be served until Invalidate is called.
	store.entries = nil
	allowed, _ := r.IsAllowed(context.Background(), "org-1", "10.0.0.5")
	if !allowed {
		t.Fatal("want the cached entries still served before Invalidate")
	}

	r.Invalidate("org-1")
	allowed, _ = r.IsAllowed(context.Background(), "org-1", "10.0.0.5")
	if allowed {
		t.Error("want Invalidate to force a fresh Store.ListEntries call reflecting the now-empty store")
	}
}
