package api

import (
	"net/http"
	"testing"
)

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
