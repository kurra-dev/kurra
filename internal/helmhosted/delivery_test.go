package helmhosted_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// stackSettings resolves every tenant to the stack's tenant settings.
type stackSettings struct{ s *stack }

func (r stackSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return r.s.tenantSettings, nil
}

type blockAll struct{}

func (blockAll) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"isolated by an admin"}}, nil
}

type blocklistDown struct{}

func (blocklistDown) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{}, errors.New("governance store down")
}

// A blocklist that cannot answer refuses a chart read for a tenant that asked
// for that, over both protocols, and serves it otherwise.
func TestHostedChart_UnavailableBlocklistFollowsThePosture(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, "2026-01-01T00:00:00Z"); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	url := "/helm/" + s.regA.Slug + "/charts/mychart/mychart-1.0.0.tgz"
	s.gateway.Blocklist = blocklistDown{}

	s.tenantSettings = map[string]any{cache.GovernanceFailClosedKey: true}
	rec := s.classic(http.MethodGet, url, "member", nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("classic chart, fail-closed = %d (Retry-After %q), want 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("OCI chart layer, fail-closed = %d, want 503", rec.Code)
	}

	s.tenantSettings = map[string]any{}
	if rec := s.classic(http.MethodGet, url, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("classic chart, default posture = %d, want 200", rec.Code)
	}
}

// A chart pulled over OCI may redirect; the same chart from the classic
// repository always streams, because Helm can't follow that redirect safely.
func TestHostedChart_DeliveryModes(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, "2026-01-01T00:00:00Z"); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	s.tenantSettings = map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect}

	rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil)
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") == "" {
		t.Fatalf("OCI chart layer in redirect mode = %d", rec.Code)
	}
	if s.meter.redirected != int64(len(c.archive)) {
		t.Fatalf("metered %d redirected bytes, want %d", s.meter.redirected, len(c.archive))
	}

	presigns := len(s.bucket.Presigns())
	dl := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil)
	if dl.Code != http.StatusOK || !bytes.Equal(dl.Body.Bytes(), c.archive) {
		t.Fatalf("classic chart in redirect mode = %d", dl.Code)
	}
	if len(s.bucket.Presigns()) != presigns {
		t.Fatal("the classic repository presigned a chart")
	}
}

func TestHostedChart_ClassicHonoursGovernance(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, "2026-01-01T00:00:00Z"); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	url := "/helm/" + s.regA.Slug + "/charts/mychart/mychart-1.0.0.tgz"

	s.gateway.Blocklist = blockAll{}
	if rec := s.classic(http.MethodGet, url, "member", nil); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("blocked classic chart = %d, want 451", rec.Code)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("blocked OCI chart layer = %d, want 451", rec.Code)
	}

	s.gateway.Blocklist = nil
	s.tenantSettings = map[string]any{"disabled_ecosystems": []any{string(ecosystem.Helm)}}
	if rec := s.classic(http.MethodGet, url, "member", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("classic chart with helm disabled = %d, want 403", rec.Code)
	}
}
