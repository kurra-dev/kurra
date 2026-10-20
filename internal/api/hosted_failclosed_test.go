package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
)

// With governance_fail_closed=true and a blocklist that cannot answer, a
// hosted file read must be refused (a mirror fetch already is, 503).
func TestHostedReadFailsClosedWhenBlocklistUnavailable(t *testing.T) {
	r := newHostedRig(t)
	r.tenantSettings(map[string]any{cache.GovernanceFailClosedKey: true})
	r.gw.Blocklist = &fakeBlocklistChecker{err: errors.New("governance store down")}

	// Control: the gateway's own check does refuse in this configuration.
	var unavailable *cache.ErrBlocklistUnavailable
	ctlErr := r.gw.CheckBlocklist(t.Context(), auth.Principal{TenantID: "t1"}, r.file.Artifact)
	if !errors.As(ctlErr, &unavailable) {
		t.Fatalf("control: CheckBlocklist err = %v, want ErrBlocklistUnavailable", ctlErr)
	}

	rec := r.do(http.MethodGet, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("a 503 for an unavailable check carries no Retry-After")
	}
	if !strings.Contains(rec.Body.String(), "could not check policy") {
		t.Errorf("body = %q, want the unavailable message", rec.Body.String())
	}
	if len(r.store.Presigns()) != 0 || len(r.meters) != 0 {
		t.Fatalf("a refusal presigned %v and metered %+v", r.store.Presigns(), r.meters)
	}
}

func TestHostedReadWhenBlocklistUnavailable(t *testing.T) {
	down := &fakeBlocklistChecker{err: errors.New("governance store down")}
	failClosed := map[string]any{cache.GovernanceFailClosedKey: true}

	t.Run("a HEAD is refused too", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(failClosed)
		r.gw.Blocklist = down
		if rec := r.do(http.MethodHead, nil); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("HEAD status = %d, want 503", rec.Code)
		}
	})
	t.Run("a redirect is not issued", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(map[string]any{cache.GovernanceFailClosedKey: true, registries.SettingDeliveryMode: registries.DeliveryRedirect})
		r.gw.Blocklist = down
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Location") != "" || len(r.store.Presigns()) != 0 {
			t.Fatalf("status = %d, Location %q, presigns %v; want a 503 and no URL", rec.Code, rec.Header().Get("Location"), r.store.Presigns())
		}
	})
	t.Run("a tenant that did not ask is served", func(t *testing.T) {
		r := newHostedRig(t)
		r.gw.Blocklist = down
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("an ecosystem with its own policy is served", func(t *testing.T) {
		r := newHostedRig(t)
		r.ownBlocklist = true
		r.tenantSettings(failClosed)
		r.gw.Blocklist = down
		r.wantStream(r.do(http.MethodGet, nil))
	})
}
