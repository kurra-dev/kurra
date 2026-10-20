package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// fakeOrgSettingsResolver also reports what the organization itself sets.
type fakeOrgSettingsResolver struct {
	fakeSettingsResolver
	org    map[string]any
	orgErr error
}

func (f fakeOrgSettingsResolver) OrgSettings(context.Context, string) (map[string]any, error) {
	return f.org, f.orgErr
}

// An organization's fetch mode for docker applies to a mirror whatever the
// mirror's own blob_fetch_mode says, in both directions; a pin for another
// ecosystem, or none, leaves the mirror's choice in force.
func TestOCIMirror_OrgFetchModePinBeatsRegistryBlobFetchMode(t *testing.T) {
	const (
		cacheFirst = http.StatusUnavailableForLegalReasons
		direct     = http.StatusOK
	)
	cases := []struct {
		name       string
		mirrorMode string
		org        map[string]any
		orgErr     error
		wantStatus int
	}{
		{"org fetch_mode cache_first beats mirror direct", "direct", map[string]any{"fetch_mode": "cache_first"}, nil, cacheFirst},
		{"org docker override cache_first beats mirror direct", "direct", map[string]any{"fetch_mode_overrides": map[string]any{"docker": "cache_first"}}, nil, cacheFirst},
		{"org fetch_mode direct beats mirror cache_first", "cache_first", map[string]any{"fetch_mode": "direct"}, nil, direct},
		{"org npm override leaves mirror direct in force", "direct", map[string]any{"fetch_mode_overrides": map[string]any{"npm": "cache_first"}}, nil, direct},
		{"no org pin leaves mirror direct in force", "direct", map[string]any{}, nil, direct},
		{"org lookup error holds the layer", "direct", nil, errors.New("settings unavailable"), cacheFirst},
	}
	digest := ociDigestOf("layer-bytes")
	for _, tc := range cases {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
				deps := scanBlockedDeps(t)
				// The organization's keys are part of the tenant's effective settings.
				deps.Gateway.Settings = fakeOrgSettingsResolver{fakeSettingsResolver: fakeSettingsResolver{settings: tc.org}, org: tc.org, orgErr: tc.orgErr}
				reg := ociMirrorRegistry()
				reg.UpstreamCredentialID = ""
				reg.Settings = map[string]any{"blob_fetch_mode": tc.mirrorMode}

				req := ociGetReq("/v2/library/alpine/blobs/" + digest)
				req.Method = method
				rec := serveOCIHost(deps, reg, req)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
			})
		}
	}
}

// A Docker mirror's own blob_fetch_mode decides how a missed layer is
// fetched, in both directions, over the tenant's fetch_mode; a mirror that
// sets none follows the tenant. The scanning gate refuses a layer fetched
// cache-first (451) and is skipped when the layer streams directly (200).
func TestOCIMirror_BlobFetchModeOverridesTenantFetchMode(t *testing.T) {
	const (
		cacheFirst = http.StatusUnavailableForLegalReasons
		direct     = http.StatusOK
	)
	cases := []struct {
		name         string
		mirrorMode   string // empty: the mirror sets none
		tenantFetch  string // empty: the tenant sets none
		wantStatus   int
		wantBodyOnOK bool
	}{
		{"explicit cache_first beats tenant direct", "cache_first", "direct", cacheFirst, false},
		{"explicit direct beats tenant cache_first", "direct", "cache_first", direct, true},
		{"explicit direct beats a tenant that sets nothing", "direct", "", direct, true},
		{"explicit cache_first beats a tenant that sets nothing", "cache_first", "", cacheFirst, false},
		{"unset follows tenant direct", "", "direct", direct, true},
		{"unset follows tenant cache_first", "", "cache_first", cacheFirst, false},
		{"unset with no tenant setting is cache_first", "", "", cacheFirst, false},
	}
	digest := ociDigestOf("layer-bytes")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
			deps := scanBlockedDeps(t)
			if tc.tenantFetch != "" {
				deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"fetch_mode": tc.tenantFetch}}
			}
			reg := ociMirrorRegistry()
			reg.UpstreamCredentialID = ""
			if tc.mirrorMode != "" {
				reg.Settings = map[string]any{"blob_fetch_mode": tc.mirrorMode}
			}

			rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantBodyOnOK && rec.Body.String() != "layer-bytes" {
				t.Fatalf("body = %q, want the layer streamed", rec.Body.String())
			}
		})
	}
}
