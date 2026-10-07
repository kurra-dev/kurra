package helmhosted_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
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
	s.tenantSettings = map[string]any{"disabled_ecosystems": []any{registries.Helm}}
	if rec := s.classic(http.MethodGet, url, "member", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("classic chart with helm disabled = %d, want 403", rec.Code)
	}
}
