package registries

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) CNAMELookup {
	return func(_ context.Context, host string) (string, error) {
		if canonical, ok := m[host]; ok {
			return canonical, nil
		}
		return "", errors.New("no such host")
	}
}

func TestDNSVerifier(t *testing.T) {
	const target = "hub.registry.example.com"
	v := NewDNSVerifier(lookupFrom(map[string]string{
		"docker.acme.com":    "hub.registry.example.com.", // a resolver returns the name with a dot
		"upper.acme.com":     "HUB.Registry.Example.COM.",
		"bare.acme.com":      "bare.acme.com.", // no CNAME: the name is its own canonical name
		"elsewhere.acme.com": "other.registry.example.com.",
	}), 0)

	if err := v.Verify(t.Context(), "t1", "docker.acme.com", target); err != nil {
		t.Errorf("a CNAME to the platform hostname: %v", err)
	}
	if err := v.Verify(t.Context(), "t1", "upper.acme.com", target); err != nil {
		t.Errorf("case is ignored: %v", err)
	}

	for host, reason := range map[string]string{
		"bare.acme.com":      "no CNAME record",
		"elsewhere.acme.com": "somewhere else",
		"gone.acme.com":      "could not be resolved",
	} {
		err := v.Verify(t.Context(), "t1", host, target)
		var ve *VerifyError
		if !errors.Is(err, ErrHostnameUnverified) || !errors.As(err, &ve) || !strings.Contains(ve.Reason, reason) {
			t.Errorf("%s: got %v, want an unverified error saying %q", host, err, reason)
			continue
		}
		// The message says what to add, and carries nothing taken from DNS.
		want := host + " CNAME " + target
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "other.registry") {
			t.Errorf("%s: message %q should say %q and not echo DNS data", host, err, want)
		}
	}
}

func TestDNSVerifierLookupIsBounded(t *testing.T) {
	v := NewDNSVerifier(func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}, 0)
	v.timeout = 20 * time.Millisecond

	started := time.Now()
	err := v.Verify(t.Context(), "t1", "slow.acme.com", "hub.registry.example.com")
	if !errors.Is(err, ErrHostnameUnverified) || time.Since(started) > 2*time.Second {
		t.Errorf("a lookup that never answers: %v after %v", err, time.Since(started))
	}
}

func TestDNSVerifierCooldownIsPerTenant(t *testing.T) {
	v := NewDNSVerifier(lookupFrom(map[string]string{"a.acme.com": "hub.registry.example.com"}), time.Hour)
	check := func(tenant string) error {
		return v.Verify(t.Context(), tenant, "a.acme.com", "hub.registry.example.com")
	}

	if err := check("t1"); err != nil {
		t.Fatal(err)
	}
	var limited *RateLimitedError
	if err := check("t1"); !errors.As(err, &limited) || limited.Wait <= 0 || limited.Wait > time.Hour {
		t.Errorf("a second check by the same tenant: %v", err)
	}
	if err := check("t2"); err != nil {
		t.Errorf("another tenant is not held up: %v", err)
	}

	// No cooldown, as the recheck job asks for.
	free := NewDNSVerifier(lookupFrom(map[string]string{"a.acme.com": "hub.registry.example.com"}), 0)
	for range 3 {
		if err := free.Verify(t.Context(), "t1", "a.acme.com", "hub.registry.example.com"); err != nil {
			t.Fatal(err)
		}
	}
}
