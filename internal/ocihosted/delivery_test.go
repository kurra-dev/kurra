package ocihosted_test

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
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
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

// A blocklist that cannot answer refuses a manifest or blob read for a tenant
// that asked for that, in both delivery modes, and serves it otherwise.
func TestHostedReads_UnavailableBlocklistFollowsThePosture(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	s.gateway.Blocklist = blocklistDown{}
	paths := []string{"/v2/team/app/blobs/" + sum(img.layer), "/v2/team/app/manifests/v1"}

	for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
		s.tenantSettings = map[string]any{registries.SettingDeliveryMode: mode, cache.GovernanceFailClosedKey: true}
		for _, path := range paths {
			rec := s.do(s.hostA, http.MethodGet, path, "member", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
				t.Fatalf("%s %s fail-closed = %d (Retry-After %q), want 503", mode, path, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
	}
	if n := len(s.bucket.Presigns()); n != 0 {
		t.Fatalf("presigns for a read that could not be checked = %d", n)
	}

	s.tenantSettings = map[string]any{}
	if rec := s.do(s.hostA, http.MethodGet, paths[1], "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest, default posture = %d, want 200", rec.Code)
	}
}

func TestHostedBlob_DeliveryModes(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	layer := "/v2/team/app/blobs/" + sum(img.layer)

	// Proxy is the default: the blob streams.
	if rec := s.do(s.hostA, http.MethodGet, layer, "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), img.layer) {
		t.Fatalf("proxy GET = %d %q", rec.Code, rec.Body)
	}
	if n := len(s.bucket.Presigns()); n != 0 {
		t.Fatalf("presigns in proxy mode = %d", n)
	}

	// Redirect, inherited from the tenant.
	s.tenantSettings = map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect}
	before := s.meter.redirected
	rec := s.do(s.hostA, http.MethodGet, layer, "member", nil)
	if rec.Code != http.StatusTemporaryRedirect || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("redirect GET = %d %q, Cache-Control %q", rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
	}
	presigns := s.bucket.Presigns()
	if len(presigns) != 1 || rec.Header().Get("Location") != storagetest.URLFor(presigns[0].Key) {
		t.Fatalf("Location %q, presigns %+v", rec.Header().Get("Location"), presigns)
	}
	if got := s.meter.redirected - before; got != int64(len(img.layer)) {
		t.Fatalf("metered %d redirected bytes, want the layer's size %d", got, len(img.layer))
	}

	// HEAD, manifests and small blobs never redirect.
	if rec := s.do(s.hostA, http.MethodHead, layer, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("HEAD = %d", rec.Code)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest GET = %d", rec.Code)
	}
	s.gateway.Delivery.RedirectMinBytes = int64(len(img.layer)) + 1
	if rec := s.do(s.hostA, http.MethodGet, layer, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET of a blob under the minimum = %d", rec.Code)
	}
	s.gateway.Delivery.RedirectMinBytes = 1

	// A registry's own proxy setting wins over the tenant's redirect.
	proxy := registries.DeliveryProxy
	updated, err := s.regs.Update(context.Background(), s.tenantID, s.regA.ID, registries.Update{Settings: map[string]any{registries.SettingDeliveryMode: proxy}})
	if err != nil {
		t.Fatal(err)
	}
	s.resolver.Invalidate(updated)
	if rec := s.do(s.hostA, http.MethodGet, layer, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET with the registry set to proxy = %d", rec.Code)
	}
}

func TestHostedBlob_RangeIsMeteredAndServed(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	before := s.meter.bytes
	rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/blobs/"+sum(img.layer), "member", nil, "Range", "bytes=2-5")
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), img.layer[2:6]) {
		t.Fatalf("range GET = %d %q", rec.Code, rec.Body)
	}
	if got := s.meter.bytes - before; got != 4 {
		t.Fatalf("metered %d bytes for a 206, want 4", got)
	}
}

// A repository's tag list and a digest's referrers are governed like its
// manifests and blobs.
func TestHostedListings_HonourGovernance(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	paths := []string{"/v2/team/app/tags/list", "/v2/team/app/referrers/" + sum(img.manifest)}
	for _, path := range paths {
		if rec := s.do(s.hostA, http.MethodGet, path, "member", nil); rec.Code != http.StatusOK {
			t.Fatalf("control %s = %d, want 200", path, rec.Code)
		}
	}

	s.gateway.Blocklist = blockAll{}
	for _, path := range paths {
		if rec := s.do(s.hostA, http.MethodGet, path, "member", nil); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("blocked %s = %d, want 451", path, rec.Code)
		}
	}

	s.gateway.Blocklist = nil
	s.tenantSettings = map[string]any{"disabled_ecosystems": []any{string(ecosystem.Docker)}}
	for _, path := range paths {
		if rec := s.do(s.hostA, http.MethodGet, path, "member", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("disabled %s = %d, want 403", path, rec.Code)
		}
	}
}

func TestHostedReads_HonourGovernanceInBothModes(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	s.gateway.Blocklist = blockAll{}
	for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
		s.tenantSettings = map[string]any{registries.SettingDeliveryMode: mode}
		for _, path := range []string{"/v2/team/app/blobs/" + sum(img.layer), "/v2/team/app/manifests/v1"} {
			if rec := s.do(s.hostA, http.MethodGet, path, "member", nil); rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("%s %s = %d, want 451", mode, path, rec.Code)
			}
		}
	}
	if n := len(s.bucket.Presigns()); n != 0 {
		t.Fatalf("presigns for a blocked artifact = %d", n)
	}

	s.gateway.Blocklist = nil
	s.tenantSettings = map[string]any{"disabled_ecosystems": []any{string(ecosystem.Docker)}}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("read with docker disabled = %d, want 403", rec.Code)
	}
}
