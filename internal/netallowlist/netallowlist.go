// Package netallowlist is an organization-scoped exception to
// internal/netguard's default private-network SSRF block: a self-hosted
// customer's own internal Artifactory mirror, say, on 10.20.0.0/16. It is
// organization-scoped rather than per-tenant because it widens what the
// kurra process can reach, a property of the deployment's network, and
// Resolver.IsAllowed fails closed on a lookup error.
package netallowlist

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/planlimit"
)

// Resource is the plan-limit resource behind MaxEntriesPerOrganization;
// its scope is the organization id. Store.AddEntry enforces it.
var Resource = planlimit.New("network_allowlist")

// Entry is one organization-configured exception to the default
// private-network SSRF block. Prefix is either a CIDR (normalized to
// include an explicit mask — see ParsePrefix) or a hostname pattern (an
// exact hostname, or "*.<domain>" for that domain and any subdomain). An
// organization with zero entries has no bypass at all: the default posture
// is deny.
type Entry struct {
	ID             string
	OrganizationID string
	Prefix         string
	Description    string
	CreatedBy      string // users.id
	// CreatedByName is the creator's display name (falling back to their
	// email); empty when the entry has no attributed user. Filled by the
	// store on reads for the admin API; the resolver never needs it.
	CreatedByName string
	CreatedAt     time.Time
}

// Limits on what one organization may submit.
const (
	// MaxEntriesPerOrganization bounds the allowlist: the resolver reads
	// every entry on the dial path, and no organization needs hundreds of
	// private ranges.
	MaxEntriesPerOrganization = 100
	// MaxDescriptionLength is the longest description, in characters.
	MaxDescriptionLength = 200
)

// Store.AddEntry returns *planlimit.Error when orgID already holds
// MaxEntriesPerOrganization entries.

// ErrPrefixTaken is returned by Store.AddEntry when orgID already has an
// entry for the exact same normalized prefix.
var ErrPrefixTaken = errors.New("netallowlist: prefix already allowlisted for this organization")

// ErrNotFound is returned by Store.RemoveEntry when entryID doesn't
// exist, or doesn't belong to orgID — deliberately indistinguishable,
// matching upstream.Store.GetUpstream's own "wrong org and nonexistent
// look the same" convention, so a caller never learns whether an id
// belongs to a different organization.
var ErrNotFound = errors.New("netallowlist: entry not found")

// Store persists an organization's private-network allowlist entries.
type Store interface {
	AddEntry(ctx context.Context, orgID, prefix, description, createdBy string) (Entry, error)
	// ListEntries returns the organization's entries oldest first, ties
	// broken by id, so the order is stable.
	ListEntries(ctx context.Context, orgID string) ([]Entry, error)
	// RemoveEntry deletes the entry and returns what it was, so the caller
	// can record it.
	RemoveEntry(ctx context.Context, orgID, entryID string) (Entry, error)
}

// Cloud control-plane addresses and names are never allowlistable,
// regardless of license or entry content: a package registry cache has no
// legitimate reason to reach an instance metadata endpoint, and it's the
// single highest-value SSRF target that exists (cloud credentials). The set
// lives in internal/netguard (IsCloudMetadataIP, OverlapsCloudMetadata,
// IsNeverAllowlistableHostname) so the guard and this validation cannot
// drift apart.

// localhostNets are never allowlistable either: loopback and the
// unspecified address (which connects to the local host). The host holds
// kurra's own listeners, and an organization's exception is for a network
// that organization owns.
var localhostNets = mustParseCIDRs("127.0.0.0/8", "::1/128", "0.0.0.0/32", "::/128")

// blockedRanges mirrors exactly what internal/netguard.isSafeIP blocks —
// loopback, RFC1918/RFC4193 private, link-local unicast, multicast
// (a superset of link-local/interface-local multicast, so listing the
// broader ranges here is sufficient), and unspecified. Cloud control-plane
// ranges inside them (all of 169.254.0.0/16, fd00:ec2::/32) are refused
// separately and never listed. Duplicated here
// (rather than importing internal/netguard's unexported isSafeIP)
// because a submitted CIDR must be validated as a *subset* of these
// ranges — a containment check over whole blocks, not a per-IP
// predicate — and keeping this package's validation self-contained
// means it can be tested against known-good/bad examples independent of
// netguard's own internals. TestParsePrefix_MirrorsNetguard cross-checks
// representative addresses against netguard.IsSafeHost to catch drift.
var blockedRanges = mustParseCIDRs(
	"127.0.0.0/8", "::1/128", // loopback
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7", // RFC1918 / RFC4193 ULA
	"100.64.0.0/10", "64:ff9b:1::/48", // CGNAT / local-use NAT64
	"fe80::/10",               // IPv6 link-local unicast
	"224.0.0.0/4", "ff00::/8", // multicast
	"0.0.0.0/32", "::/128", // unspecified
)

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	nets := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(fmt.Sprintf("netallowlist: invalid built-in CIDR %q: %v", c, err))
		}
		nets[i] = n
	}
	return nets
}

// ParsePrefix validates and normalizes a user-submitted allowlist
// prefix. Two accepted shapes, auto-detected:
//
//   - CIDR: a bare IP ("10.20.5.1") is normalized to an explicit /32
//     (or /128 for IPv6) so a customer entering a single host doesn't
//     need to know CIDR notation; the resulting range must be entirely
//     contained within one of blockedRanges (rejecting 0.0.0.0/0, or
//     anything else that includes a publicly-routable address — this is
//     what stops the feature from becoming "disable SSRF protection
//     entirely" via one overly broad entry: it can only give back
//     exactly what the guard takes, never more) and must not overlap
//     any cloud control-plane range (netguard.OverlapsCloudMetadata,
//     which includes all of 169.254.0.0/16), even as a sub-range of an
//     otherwise-valid CIDR.
//   - Hostname pattern: anything that doesn't parse as an IP/CIDR —
//     either an exact hostname or a "*.<domain>" wildcard covering that
//     domain and its subdomains. Not resolved or otherwise validated
//     against DNS here (matchHostnamePattern matches the literal string
//     at enforcement time) since DNS may not even be reachable from
//     wherever the admin API runs at write time.
//
// Returns the normalized form to persist (so "10.20.5.1" is stored as
// "10.20.5.1/32") and a human-readable error naming the specific
// problem, suitable for a 422 response's message.
func ParsePrefix(raw string) (string, error) {
	// A trailing dot is a valid way to write a host ("10.0.0.1." is the
	// address); settle it before deciding which shape this is, or an IP
	// written that way skips the CIDR checks below.
	raw = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if raw == "" {
		return "", errors.New("prefix is required")
	}

	if cidr, ok := normalizeToCIDR(raw); ok {
		_, candidate, err := net.ParseCIDR(cidr)
		if err != nil {
			return "", fmt.Errorf("prefix %q is not a valid CIDR: %w", raw, err)
		}
		if netguard.OverlapsCloudMetadata(candidate) {
			return "", fmt.Errorf("prefix %q overlaps a cloud-metadata address range, which can never be allowlisted", raw)
		}
		for _, local := range localhostNets {
			if candidate.Contains(local.IP) || local.Contains(candidate.IP) {
				return "", fmt.Errorf("prefix %q overlaps the local host (loopback or unspecified address), which can never be allowlisted", raw)
			}
		}
		if !isSubsetOfAny(candidate, blockedRanges) {
			return "", fmt.Errorf("prefix %q is not entirely within a private/loopback/link-local address range — this allowlist can only except addresses the default SSRF guard would otherwise block, never widen beyond that", raw)
		}
		return candidate.String(), nil
	}

	if err := validateHostnamePattern(raw); err != nil {
		return "", err
	}
	return raw, nil
}

// normalizeToCIDR reports whether raw looks like an IP/CIDR at all (as
// opposed to a hostname pattern), normalizing a bare IP to an explicit
// mask first. Returns ok=false for anything that isn't IP-shaped, so the
// caller falls through to hostname-pattern validation instead of
// treating a typo'd IP as a hostname.
func normalizeToCIDR(raw string) (string, bool) {
	if _, _, err := net.ParseCIDR(raw); err == nil {
		return raw, true
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return "", false
	}
	if ip.To4() != nil {
		return raw + "/32", true
	}
	return raw + "/128", true
}

// isSubsetOfAny reports whether every address in candidate falls within
// at least one of ranges — the standard CIDR-subset test: candidate's
// network address must fall within the range, and candidate must be at
// least as specific (mask no shorter) — correct because both are
// aligned, power-of-2 blocks.
func isSubsetOfAny(candidate *net.IPNet, ranges []*net.IPNet) bool {
	candOnes, candBits := candidate.Mask.Size()
	for _, r := range ranges {
		rOnes, rBits := r.Mask.Size()
		if candBits != rBits {
			continue // different IP version
		}
		if candOnes >= rOnes && r.Contains(candidate.IP) {
			return true
		}
	}
	return false
}

// validateHostnamePattern accepts an exact hostname or a "*.<domain>"
// wildcard — a bare "*" or a wildcard with no domain after it is
// rejected as meaningless. Cloud metadata names and local aliases
// (localhost, host.docker.internal, ...) are never exceptable
// (netguard.IsNeverAllowlistableHostname).
func validateHostnamePattern(raw string) error {
	host := raw
	if strings.HasPrefix(raw, "*.") {
		host = strings.TrimPrefix(raw, "*.")
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || len(host) > 253 {
		return fmt.Errorf("prefix %q is not a valid CIDR or hostname pattern", raw)
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !validHostLabel(label) {
			return fmt.Errorf("prefix %q is not a valid CIDR or hostname pattern", raw)
		}
	}
	// A top-level label is never all digits, so an all-digit one is an IP
	// in disguise ("10.0.0.1", "*.254"), which belongs on the CIDR path.
	if !strings.ContainsFunc(labels[len(labels)-1], unicode.IsLetter) {
		return fmt.Errorf("prefix %q is not a valid CIDR or hostname pattern", raw)
	}
	if netguard.IsNeverAllowlistableHostname(host) {
		return fmt.Errorf("prefix %q cannot be allowlisted", raw)
	}
	return nil
}

// validHostLabel reports whether label is a 1 to 63 character run of
// letters, digits, hyphens and underscores that does not start or end
// with a hyphen.
func validHostLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// matchesAny reports whether host is covered by any of entries — a
// hostname-pattern entry is checked against the literal host string
// first (cheap, no DNS); a CIDR entry is checked against host parsed as
// a literal IP, or (if host is itself a hostname) a fresh DNS lookup. A
// second lookup beyond whatever netguard.IsSafeHost already did on the
// same call — an accepted inefficiency for now (see the design doc's
// testing/follow-up notes), since it only runs on the already-blocked
// path.
func matchesAny(entries []Entry, host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")

	// An address literal is approved only by a CIDR entry, never by a hostname
	// pattern, and never when it is itself never-allowlistable.
	if ip := net.ParseIP(host); ip != nil {
		if neverAllowlistable(ip) {
			return false
		}
		for _, e := range entries {
			if _, candidate, err := net.ParseCIDR(e.Prefix); err == nil && candidate.Contains(ip) {
				return true
			}
		}
		return false
	}

	// A hostname is resolved so the fence and any CIDR entry can see its
	// addresses. The metadata/loopback fence runs over the resolved addresses
	// BEFORE a hostname pattern can approve the host, so a `*.example` entry
	// whose host resolves to a metadata or loopback address is still refused
	// (rows stored before ParsePrefix refused them included). A hostname
	// pattern still approves by name when the host does not resolve to such an
	// address, so a legitimate private host an admin named is not forced to
	// also be listed by CIDR.
	var ips []net.IP
	if resolved, err := net.LookupIP(host); err == nil {
		ips = resolved
	}
	for _, ip := range ips {
		if neverAllowlistable(ip) {
			return false
		}
	}
	for _, e := range entries {
		if isHostnamePattern(e.Prefix) {
			if hostnameMatches(e.Prefix, host) {
				return true
			}
			continue
		}
		if _, candidate, err := net.ParseCIDR(e.Prefix); err == nil {
			for _, ip := range ips {
				if candidate.Contains(ip) {
					return true
				}
			}
		}
	}
	return false
}

// neverAllowlistable reports whether ip is a cloud-metadata address or the
// local host, which no entry can approve.
func neverAllowlistable(ip net.IP) bool {
	return netguard.IsCloudMetadataIP(ip) || ip.IsLoopback() || ip.IsUnspecified()
}

func isHostnamePattern(prefix string) bool {
	_, _, err := net.ParseCIDR(prefix)
	return err != nil
}

func hostnameMatches(pattern, host string) bool {
	if strings.HasPrefix(pattern, "*.") {
		domain := strings.TrimPrefix(pattern, "*.")
		return host == domain || strings.HasSuffix(host, "."+domain)
	}
	return host == pattern
}

// Resolver implements netguard.PrivateNetworkAllowlistResolver.
type Resolver struct {
	Store Store

	mu      sync.Mutex
	entries map[string]cachedEntries
}

type cachedEntries struct {
	entries   []Entry
	expiresAt time.Time
}

// entriesCacheTTL mirrors internal/api's upstreamCacheTTL / internal/
// tenancy's settingsCacheTTL: this is on the hot dial-time path (every
// blocked dial/redirect consults it via netguard.IsSafeHostContext), so an
// uncached DB round trip per dial would be a real regression.
const entriesCacheTTL = 30 * time.Second

// IsAllowed reports whether host is covered by orgID's allowlist. This
// grants a bypass of a security control, so a store error returns
// (false, err): the guard then keeps its full block.
func (r *Resolver) IsAllowed(ctx context.Context, orgID, host string) (bool, error) {
	entries, err := r.cachedEntriesFor(ctx, orgID)
	if err != nil {
		return false, err
	}
	return matchesAny(entries, host), nil
}

func (r *Resolver) cachedEntriesFor(ctx context.Context, orgID string) ([]Entry, error) {
	r.mu.Lock()
	if r.entries == nil {
		r.entries = make(map[string]cachedEntries)
	}
	cached, ok := r.entries[orgID]
	r.mu.Unlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cached.entries, nil
	}

	entries, err := r.Store.ListEntries(ctx, orgID)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.entries[orgID] = cachedEntries{entries: entries, expiresAt: time.Now().Add(entriesCacheTTL)}
	r.mu.Unlock()
	return entries, nil
}

// Invalidate drops orgID's cached entries immediately, so a create/
// remove takes effect on the very next dial instead of waiting out
// entriesCacheTTL — same reasoning as cache.CachedBlocklistChecker's own
// Invalidate. Called by the admin routes right after a successful
// Store.AddEntry/RemoveEntry.
func (r *Resolver) Invalidate(orgID string) {
	r.mu.Lock()
	delete(r.entries, orgID)
	r.mu.Unlock()
}
