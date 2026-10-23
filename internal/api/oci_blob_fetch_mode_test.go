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
// ecosystem, or none, leaves the mirror's choice in force. The layer's bytes do
// not match the digest it is requested by: cache-first refuses it before the
// first byte (502), direct mode cuts the connection at the end of the stream
// (status 0). A HEAD drains the stream before it answers, so a direct-mode
// mismatch is a 502 there too; only GET tells the modes apart.
func TestOCIMirror_OrgFetchModePinBeatsRegistryBlobFetchMode(t *testing.T) {
	const (
		cacheFirst = http.StatusBadGateway
		direct     = 0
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
	digest := ociDigestOf("not-the-layer-bytes")
	for _, tc := range cases {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
				deps, _, _ := newOCITestDeps(t)
				// The organization's keys are part of the tenant's effective settings.
				deps.Gateway.Settings = fakeOrgSettingsResolver{fakeSettingsResolver: fakeSettingsResolver{settings: tc.org}, org: tc.org, orgErr: tc.orgErr}
				reg := ociMirrorRegistry()
				reg.UpstreamCredentialID = ""
				reg.Settings = map[string]any{"blob_fetch_mode": tc.mirrorMode}

				req := ociGetReq("/v2/library/alpine/blobs/" + digest)
				req.Method = method
				want := tc.wantStatus
				if method == http.MethodHead {
					want = cacheFirst
				}
				rec, aborted := serveOCIHostAborting(deps, reg, req)
				if got := refusalOf(rec, aborted); got != want {
					t.Fatalf("status = %d, want %d (body: %s)", got, want, rec.Body.String())
				}
			})
		}
	}
}

// A Docker mirror's own blob_fetch_mode decides how a missed layer is
// fetched, in both directions, over the tenant's fetch_mode; a mirror that
// sets none follows the tenant. The layer's bytes do not match its digest:
// fetched cache-first it is refused before the first byte (502), streamed
// directly the connection is cut at the end of the stream (status 0).
func TestOCIMirror_BlobFetchModeOverridesTenantFetchMode(t *testing.T) {
	const (
		cacheFirst = http.StatusBadGateway
		direct     = 0
	)
	cases := []struct {
		name        string
		mirrorMode  string // empty: the mirror sets none
		tenantFetch string // empty: the tenant sets none
		wantStatus  int
	}{
		{"explicit cache_first beats tenant direct", "cache_first", "direct", cacheFirst},
		{"explicit direct beats tenant cache_first", "direct", "cache_first", direct},
		{"explicit direct beats a tenant that sets nothing", "direct", "", direct},
		{"explicit cache_first beats a tenant that sets nothing", "cache_first", "", cacheFirst},
		{"unset follows tenant direct", "", "direct", direct},
		{"unset follows tenant cache_first", "", "cache_first", cacheFirst},
		{"unset with no tenant setting is cache_first", "", "", cacheFirst},
	}
	digest := ociDigestOf("not-the-layer-bytes")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
			deps, _, _ := newOCITestDeps(t)
			if tc.tenantFetch != "" {
				deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"fetch_mode": tc.tenantFetch}}
			}
			reg := ociMirrorRegistry()
			reg.UpstreamCredentialID = ""
			if tc.mirrorMode != "" {
				reg.Settings = map[string]any{"blob_fetch_mode": tc.mirrorMode}
			}

			rec, aborted := serveOCIHostAborting(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest))
			if got := refusalOf(rec, aborted); got != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", got, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
