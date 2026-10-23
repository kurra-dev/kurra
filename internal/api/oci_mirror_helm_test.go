package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// helmDenyDeps wires a real reservations.Denier over in-memory stores holding
// one hosted Helm registry of tenant t1, the given ever-hosted chart names and
// the given reserved chart-name prefixes.
func helmDenyDeps(t *testing.T, ever []string, reserved ...string) (Deps, *reservationstest.Reservations, string) {
	t.Helper()
	deps, _, _ := newOCITestDeps(t)
	store := newFakeRegistryStore()
	hosted, err := store.Create(t.Context(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindHosted, Slug: "team", Hostname: "team.registry.test"})
	if err != nil {
		t.Fatal(err)
	}
	rs := &reservationstest.Reservations{Regs: store}
	for _, pattern := range reserved {
		if _, err := rs.Add(t.Context(), "t1", hosted.ID, pattern, "u"); err != nil {
			t.Fatal(err)
		}
	}
	eh := &reservationstest.EverHosted{}
	for _, name := range ever {
		if _, _, err := eh.RecordPublish(t.Context(), "t1", ecosystem.Helm, name, hosted.ID); err != nil {
			t.Fatal(err)
		}
	}
	deps.MirrorDenier = reservations.NewDenier(rs, eh, reservations.WithDenyTTL(0))
	return deps, rs, hosted.ID
}

func helmOCIMirror() registries.Registry {
	reg := helmMirrorRegistry()
	reg.UpstreamCredentialID = ""
	return reg
}

// A chart name is the last segment of the repository path, so a reserved
// chart is refused under any path prefix, on every route, before the cache or
// the upstream is touched, cached copies included. A name that only looks like
// the reservation is served.
func TestOCIMirror_HelmReservedChartNamesAreDeniedUnderAnyPath(t *testing.T) {
	deps, rs, hostedID := helmDenyDeps(t, nil)
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: "chart-layer"}
	stubOCIAdapterFactory(t, adapter)
	digest := ociDigestOf("chart-layer")
	reg := helmOCIMirror()

	blob := "/v2/bitnamicharts/acme-db/blobs/" + digest
	if rec := serveOCIHost(deps, reg, ociGetReq(blob)); rec.Code != http.StatusOK {
		t.Fatalf("before the reservation: %d", rec.Code)
	}
	if _, err := rs.Add(t.Context(), "t1", hostedID, "acme-", "u"); err != nil {
		t.Fatal(err)
	}

	calls := adapter.calls
	for _, repo := range []string{"bitnamicharts/acme-db", "acme-db", "a/b/c/acme-x"} {
		for _, suffix := range []string{"/blobs/" + digest, "/manifests/1.0.0", "/manifests/" + digest, "/tags/list", "/referrers/" + digest} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req := ociGetReq("/v2/" + repo + suffix)
				req.Method = method
				rec := serveOCIHost(deps, reg, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s%s = %d, want 403", method, repo, suffix, rec.Code)
				}
				if method == http.MethodGet {
					body := rec.Body.String()
					if !strings.Contains(body, `"DENIED"`) || !strings.Contains(body, "reserved by a hosted registry") || strings.Contains(body, "team.registry.test") {
						t.Fatalf("%s%s: body %s", repo, suffix, body)
					}
				}
			}
		}
	}
	if adapter.calls != calls {
		t.Fatal("a reserved chart reached the upstream")
	}
	for _, repo := range []string{"bitnamicharts/notacme", "bitnamicharts/acme", "acme-db/other"} {
		if rec := serveOCIHost(deps, reg, ociGetReq("/v2/"+repo+"/blobs/"+digest)); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", repo, rec.Code)
		}
	}
}

// Helm charts are referred to by the host they are pulled from, so a chart
// name once published to a hosted registry of the tenant is still served by
// its Helm OCI mirror: only an explicit reservation refuses.
func TestOCIMirror_HelmEverHostedChartIsNotDenied(t *testing.T) {
	deps, _, _ := helmDenyDeps(t, []string{"mychart"})
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: "chart-layer"}
	stubOCIAdapterFactory(t, adapter)
	reg := helmOCIMirror()

	for _, path := range []string{"/v2/mychart/blobs/" + ociDigestOf("chart-layer"), "/v2/bitnamicharts/mychart/manifests/1.0.0"} {
		if rec := serveOCIHost(deps, reg, ociGetReq(path)); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}

func TestOCIMirror_HelmDenyLookupFailureRefuses(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	deps.MirrorDenier = erroringDenier{}
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: "x"}
	stubOCIAdapterFactory(t, adapter)

	rec := serveOCIHost(deps, helmOCIMirror(), ociGetReq("/v2/bitnamicharts/nginx/manifests/1.0.0"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "UNAVAILABLE") || adapter.calls != 0 {
		t.Fatalf("status = %d, body = %s, upstream calls = %d", rec.Code, rec.Body, adapter.calls)
	}
}
