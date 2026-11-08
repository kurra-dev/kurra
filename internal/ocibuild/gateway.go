package ocibuild

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// quotaRetry is how long a read refused for an exhausted quota waits when the
// quota gives no reset time.
const quotaRetry = 5 * time.Minute

// RegistryLookup resolves a registry of a tenant by id.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// TenantLookup resolves a tenant, for the organization a fetch's quota and
// private-network allowlist are keyed by.
type TenantLookup interface {
	GetTenant(ctx context.Context, id string) (tenancy.Tenant, error)
}

// GatewaySource reads through the cache gateway, with the mirror's credential
// and cache scope, as a pull through the mirror does.
type GatewaySource struct {
	Gateway    *cache.Gateway
	Registries RegistryLookup
	Tenants    TenantLookup
	// Client is the shared upstream client, whose transport applies the
	// private-network guard.
	Client *http.Client
	// Fetched, if set, counts each upstream read by kind ("manifest" or
	// "statement").
	Fetched func(ctx context.Context, kind string)
}

var _ Source = (*GatewaySource)(nil)

// Mirror implements Source.
func (s *GatewaySource) Mirror(ctx context.Context, k Key) (ocimirror.Mirror, error) {
	reg, err := s.Registries.Get(ctx, k.TenantID, k.RegistryID)
	if errors.Is(err, registries.ErrNotFound) {
		return ocimirror.Mirror{}, ErrNoMirror
	}
	if err != nil {
		return ocimirror.Mirror{}, err
	}
	if reg.Kind != registries.KindMirror || reg.Ecosystem != ecosystem.Docker || reg.State != registries.StateActive {
		return ocimirror.Mirror{}, ErrNoMirror
	}
	m, ok := ocimirror.Of(reg)
	if !ok {
		return ocimirror.Mirror{}, ErrNoMirror
	}
	return m, nil
}

// Read implements Source.
func (s *GatewaySource) Read(ctx context.Context, k Key, m ocimirror.Mirror, path string, limit int64, fetch bool) ([]byte, error) {
	tenant, err := s.Tenants.GetTenant(ctx, k.TenantID)
	if err != nil {
		return nil, fmt.Errorf("ocibuild: resolve tenant: %w", err)
	}
	principal := auth.Principal{TenantID: k.TenantID, OrganizationID: tenant.OrganizationID}
	art := m.Scope(registry.Artifact{Ecosystem: string(ecosystem.Docker), Name: k.Name, Path: path, UpstreamID: m.RegistryID})

	exists, err := s.Gateway.ExistsDirect(ctx, principal, art)
	if err != nil {
		return nil, fmt.Errorf("ocibuild: check cache: %w", err)
	}
	if exists {
		rc, err := s.Gateway.GetDirect(ctx, principal, art)
		if err != nil {
			return nil, fmt.Errorf("ocibuild: read cache: %w", err)
		}
		defer func() { _ = rc.Close() }()
		return registry.ReadAllBounded(rc, -1, limit)
	}
	if !fetch {
		return nil, ErrNotCached
	}

	adapter := m.Adapter(s.Client)
	if strings.HasPrefix(path, "manifests/") {
		// Not through the cached path: caching the attestation manifest would
		// record it and offer it for SBOM generation like an image.
		if err := s.Gateway.CheckBlocklist(ctx, principal, art); err != nil {
			return nil, err
		}
		s.fetched(ctx, "manifest")
		res, err := s.Gateway.FetchMetadataLiveThrottled(ctx, principal, art, adapter)
		if err != nil {
			return nil, upstreamError(err)
		}
		switch res.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound:
			return nil, ErrNotFound
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return nil, upstreamError(&registry.ErrUpstreamStatus{Artifact: art, StatusCode: res.StatusCode})
		default:
			return nil, fmt.Errorf("ocibuild: upstream answered %d", res.StatusCode)
		}
		if int64(len(res.Body)) > limit {
			return nil, fmt.Errorf("%w: %d bytes > %d", registry.ErrTooLarge, len(res.Body), limit)
		}
		return res.Body, nil
	}

	_, digest, _ := strings.Cut(path, "/")
	art.ExpectedSHA256 = strings.TrimPrefix(digest, "sha256:")
	s.fetched(ctx, "statement")
	rc, _, err := s.Gateway.FetchWithAdapter(ctx, principal, art, adapter)
	if err != nil {
		return nil, upstreamError(err)
	}
	defer func() { _ = rc.Close() }()
	return registry.ReadAllBounded(rc, -1, limit)
}

func (s *GatewaySource) fetched(ctx context.Context, kind string) {
	if s.Fetched != nil {
		s.Fetched(ctx, kind)
	}
}

// upstreamError turns the gateway's refusals for now into ThrottledError and
// an upstream 404 into ErrNotFound.
func upstreamError(err error) error {
	var (
		backoff *cache.ErrUpstreamBackoff
		quota   *cache.ErrUpstreamQuotaExhausted
		busy    *cache.ErrUpstreamBusy
		status  *registry.ErrUpstreamStatus
	)
	switch {
	case errors.As(err, &backoff):
		return &ThrottledError{Reason: "backoff", RetryAfter: max(backoff.RetryAfter, time.Second), Err: err}
	case errors.As(err, &quota):
		retry := quotaRetry
		if d := time.Until(quota.Quota.ResetAt); d > 0 {
			retry = d
		}
		return &ThrottledError{Reason: "quota", RetryAfter: retry, Err: err}
	case errors.As(err, &busy):
		return &ThrottledError{Reason: "busy", RetryAfter: max(busy.RetryAfter, time.Second), Err: err}
	case errors.As(err, &status) && status.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case errors.As(err, &status) && (status.StatusCode == http.StatusTooManyRequests || status.StatusCode == http.StatusServiceUnavailable):
		retry := status.RetryAfter
		if retry <= 0 {
			retry = time.Minute
		}
		return &ThrottledError{Reason: "throttled", RetryAfter: retry, Err: err}
	}
	return err
}
