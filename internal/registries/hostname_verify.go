package registries

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// ErrHostnameUnverified is wrapped by every verification failure: the name's
// DNS does not show that it belongs to the registry.
var ErrHostnameUnverified = errors.New("registries: hostname is not verified")

// VerifyError says why a hostname could not be verified, in words an admin
// can act on.
type VerifyError struct {
	Hostname, Target string
	// Reason is a fixed sentence; it carries no text taken from DNS.
	Reason string
}

func (e *VerifyError) Error() string {
	return fmt.Sprintf("%s: add a DNS record %s CNAME %s, then retry", e.Reason, e.Hostname, e.Target)
}

func (e *VerifyError) Is(target error) bool { return target == ErrHostnameUnverified }

// RateLimitedError is returned by a verifier asked too often by one tenant.
type RateLimitedError struct{ Wait time.Duration }

func (e *RateLimitedError) Error() string {
	return "registries: hostname verification repeated too fast"
}

// HostnameVerifier proves a custom hostname belongs to a registry.
type HostnameVerifier interface {
	// Verify returns nil when DNS shows hostname pointing at target, the
	// registry's platform hostname. A *VerifyError (wrapping
	// ErrHostnameUnverified) says it does not; *RateLimitedError that
	// tenantID asked too soon after its last lookup.
	Verify(ctx context.Context, tenantID, hostname, target string) error
}

// CNAMELookup returns the canonical name of host, which is host itself when
// it has no CNAME record. net.Resolver.LookupCNAME is the usual one.
type CNAMELookup func(ctx context.Context, host string) (string, error)

// DefaultVerifyTimeout bounds one DNS lookup.
const DefaultVerifyTimeout = 3 * time.Second

// DNSVerifier verifies a hostname by its CNAME: the name has to resolve, by a
// chain of CNAME records, to the registry's platform hostname. Only whoever
// controls the name's DNS can create that record, and the platform hostname
// is never reused, so a record left behind by a removed registry cannot be
// taken over. It only looks DNS records up; it never connects to the name.
type DNSVerifier struct {
	lookup   CNAMELookup
	timeout  time.Duration
	cooldown time.Duration

	mu   sync.Mutex
	last map[string]time.Time
}

// NewDNSVerifier returns a verifier using lookup (the system resolver when
// nil). cooldown is the least time between two lookups for one tenant; zero
// asks for none, as the recheck job does.
func NewDNSVerifier(lookup CNAMELookup, cooldown time.Duration) *DNSVerifier {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupCNAME
	}
	return &DNSVerifier{lookup: lookup, timeout: DefaultVerifyTimeout, cooldown: cooldown, last: map[string]time.Time{}}
}

func (v *DNSVerifier) admit(tenantID string, now time.Time) (bool, time.Duration) {
	if v.cooldown <= 0 {
		return true, 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if prev, ok := v.last[tenantID]; ok {
		if wait := v.cooldown - now.Sub(prev); wait > 0 {
			return false, wait
		}
	}
	if len(v.last) > 1024 {
		for k, t := range v.last {
			if now.Sub(t) >= v.cooldown {
				delete(v.last, k)
			}
		}
	}
	v.last[tenantID] = now
	return true, 0
}

func (v *DNSVerifier) Verify(ctx context.Context, tenantID, hostname, target string) error {
	if ok, wait := v.admit(tenantID, time.Now()); !ok {
		return &RateLimitedError{Wait: wait}
	}
	fail := func(reason string) error {
		return &VerifyError{Hostname: hostname, Target: target, Reason: reason}
	}

	ctx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	canonical, err := v.lookup(ctx, hostname)
	if err != nil {
		return fail("the name could not be resolved")
	}
	canonical = NormalizeHostname(canonical)
	switch {
	case canonical == NormalizeHostname(target):
		return nil
	case canonical == NormalizeHostname(hostname):
		return fail("the name has no CNAME record")
	default:
		return fail("the name's CNAME points somewhere else")
	}
}

var _ HostnameVerifier = (*DNSVerifier)(nil)

// VerifiedHostname is a custom hostname that was verified, with what a
// recheck needs.
type VerifiedHostname struct {
	Hostname   string
	RegistryID string
	TenantID   string
	// Platform is the registry's platform hostname, the CNAME target.
	Platform string
	// FailingSince is when a recheck first failed; nil while it passes.
	FailingSince *time.Time
}

// HostnameCheckOutcome is what recording a recheck did.
type HostnameCheckOutcome string

const (
	// HostnameCheckPassed: the name still points at the registry.
	HostnameCheckPassed HostnameCheckOutcome = "passed"
	// HostnameCheckFailing: it does not, and the grace period has not ended.
	HostnameCheckFailing HostnameCheckOutcome = "failing"
	// HostnameCheckReleased: it did not for the whole grace period, so the
	// name was released.
	HostnameCheckReleased HostnameCheckOutcome = "released"
	// HostnameCheckGone: the name is no longer a verified custom hostname
	// (released or removed in the meantime).
	HostnameCheckGone HostnameCheckOutcome = "gone"
)

// HostnameCheckResult is the outcome of RecordHostnameCheck.
type HostnameCheckResult struct {
	Outcome HostnameCheckOutcome
	// NewlyFailing is true for the first failing check after passing ones.
	NewlyFailing bool
	// Registry is the registry the name belonged to.
	Registry Registry
	// Primary is true when the released name was the registry's primary,
	// which falls back to its platform hostname.
	Primary bool
}

// HostnameCheckStore is what the recheck job needs from the store.
type HostnameCheckStore interface {
	// ListVerifiedHostnames returns up to limit verified custom hostnames,
	// the least recently confirmed first, so ones that fail come back every
	// run.
	ListVerifiedHostnames(ctx context.Context, limit int) ([]VerifiedHostname, error)

	// RecordHostnameCheck records one recheck of hostname made at now. A pass
	// stamps verified_at and clears the failure. A failure starts the clock
	// if it is not running; once grace has passed since it started the name
	// is released, and when it was the primary the registry falls back to its
	// platform hostname.
	RecordHostnameCheck(ctx context.Context, hostname string, passed bool, now time.Time, grace time.Duration) (HostnameCheckResult, error)
}
