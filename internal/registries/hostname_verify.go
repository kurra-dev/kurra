package registries

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// ErrHostnameUnverified is wrapped by every verification failure: the name's
// DNS does not show that it belongs to the registry.
var ErrHostnameUnverified = errors.New("registries: hostname is not verified")

const (
	// HostnameChallengeLabel is the label, in front of a custom hostname,
	// whose TXT record shows which tenant is claiming it.
	HostnameChallengeLabel = "_kurra-challenge"
	hostnameChallengeValue = "kurra-verify="
)

// HostnameChallengeRecord is the content of the TXT record for a tenant's
// challenge token.
func HostnameChallengeRecord(token string) string { return hostnameChallengeValue + token }

// VerifyError says why a hostname could not be verified, in words an admin
// can act on.
type VerifyError struct {
	Hostname, Target string
	// Challenge is the TXT record's content, when one is needed too.
	Challenge string
	// Reason is a fixed sentence; it carries no text taken from DNS.
	Reason string
}

func (e *VerifyError) Error() string {
	if e.Challenge != "" {
		return fmt.Sprintf("%s: add the DNS records %s CNAME %s and %s.%s TXT %s, then retry",
			e.Reason, e.Hostname, e.Target, HostnameChallengeLabel, e.Hostname, e.Challenge)
	}
	return fmt.Sprintf("%s: add a DNS record %s CNAME %s, then retry", e.Reason, e.Hostname, e.Target)
}

func (e *VerifyError) Is(target error) bool { return target == ErrHostnameUnverified }

// RateLimitedError is returned by a verifier asked too often by one tenant.
type RateLimitedError struct{ Wait time.Duration }

func (e *RateLimitedError) Error() string {
	return "registries: hostname verification repeated too fast"
}

// HostnameClaim is a tenant asking for a custom hostname.
type HostnameClaim struct {
	TenantID, Hostname string
	// Target is the platform hostname of the registry it is for.
	Target string
	// Token is the tenant's challenge token (HostnameStore.HostnameChallenge).
	Token string
}

// HostnameClaimVerifier decides whether a tenant may claim a custom hostname.
type HostnameClaimVerifier interface {
	// VerifyClaim returns nil when DNS shows the hostname pointing at the
	// target and carrying the tenant's token. Its errors are Verify's.
	VerifyClaim(ctx context.Context, claim HostnameClaim) error
}

// HostnameVerifier checks that a hostname already claimed still points at its
// registry.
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

// TXTLookup returns the TXT records of name. net.Resolver.LookupTXT is the
// usual one.
type TXTLookup func(ctx context.Context, name string) ([]string, error)

// DefaultVerifyTimeout bounds the DNS lookups of one check.
const DefaultVerifyTimeout = 3 * time.Second

// DNSVerifier verifies a hostname by its CNAME: the name has to resolve, by a
// chain of CNAME records, to the registry's platform hostname. Only whoever
// controls the name's DNS can create that record, and the platform hostname
// never goes to another organization. A CNAME does not say who asked for it
// though, so a claim also needs a TXT record with the tenant's own token:
// another tenant cannot claim a name by taking the platform hostname it points
// at first. It only looks DNS records up; it never connects to the name.
type DNSVerifier struct {
	lookup   CNAMELookup
	txt      TXTLookup
	timeout  time.Duration
	cooldown time.Duration

	mu   sync.Mutex
	last map[string]time.Time
}

// NewDNSVerifier returns a verifier using lookup and txt (the system resolver
// when nil). cooldown is the least time between two lookups for one tenant; zero
// asks for none, as the recheck job does.
func NewDNSVerifier(lookup CNAMELookup, txt TXTLookup, cooldown time.Duration) *DNSVerifier {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupCNAME
	}
	if txt == nil {
		txt = net.DefaultResolver.LookupTXT
	}
	return &DNSVerifier{lookup: lookup, txt: txt, timeout: DefaultVerifyTimeout, cooldown: cooldown, last: map[string]time.Time{}}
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
	ctx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	if reason := v.checkCNAME(ctx, hostname, target); reason != "" {
		return &VerifyError{Hostname: hostname, Target: target, Reason: reason}
	}
	return nil
}

func (v *DNSVerifier) VerifyClaim(ctx context.Context, c HostnameClaim) error {
	if c.Token == "" {
		return errors.New("registries: a hostname claim needs the tenant's challenge token")
	}
	if ok, wait := v.admit(c.TenantID, time.Now()); !ok {
		return &RateLimitedError{Wait: wait}
	}
	ctx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	reason := v.checkCNAME(ctx, c.Hostname, c.Target)
	if reason == "" {
		reason = v.checkTXT(ctx, c.Hostname, HostnameChallengeRecord(c.Token))
	}
	if reason != "" {
		return &VerifyError{Hostname: c.Hostname, Target: c.Target, Challenge: HostnameChallengeRecord(c.Token), Reason: reason}
	}
	return nil
}

// checkCNAME returns why hostname does not point at target, or "".
func (v *DNSVerifier) checkCNAME(ctx context.Context, hostname, target string) string {
	canonical, err := v.lookup(ctx, hostname)
	if err != nil {
		return "the name could not be resolved"
	}
	canonical = NormalizeHostname(canonical)
	switch {
	case canonical == NormalizeHostname(target):
		return ""
	case canonical == NormalizeHostname(hostname):
		return "the name has no CNAME record"
	default:
		return "the name's CNAME points somewhere else"
	}
}

// checkTXT returns why hostname does not carry the challenge record, or "".
// Other records beside it are fine: another tenant may be claiming too.
func (v *DNSVerifier) checkTXT(ctx context.Context, hostname, want string) string {
	records, err := v.txt(ctx, HostnameChallengeLabel+"."+hostname)
	if err != nil || len(records) == 0 {
		return "the name's TXT record was not found"
	}
	for _, r := range records {
		if strings.TrimSpace(r) == want {
			return ""
		}
	}
	return "the name's TXT record has another value"
}

var (
	_ HostnameVerifier      = (*DNSVerifier)(nil)
	_ HostnameClaimVerifier = (*DNSVerifier)(nil)
)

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
