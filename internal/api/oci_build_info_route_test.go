package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type listBuildStore struct {
	ocibuild.Store
	recs []ocibuild.Record
	err  error
}

func (s *listBuildStore) List(_ context.Context, tenantID, name, digest string) ([]ocibuild.Record, error) {
	var out []ocibuild.Record
	for _, r := range s.recs {
		if r.TenantID == tenantID && r.Name == name && r.Digest == digest {
			out = append(out, r)
		}
	}
	return out, s.err
}

type buildInfoEnv struct {
	deps            Deps
	hub, ghcr, helm string
}

func newBuildInfoEnv(t *testing.T) buildInfoEnv {
	t.Helper()
	regs := newFakeRegistryStore()
	create := func(slug, url string, eco ecosystem.Ecosystem, settings map[string]any) string {
		r, err := regs.Create(context.Background(), registries.Registry{
			TenantID: "t1", Ecosystem: eco, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: url, Settings: settings,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	env := buildInfoEnv{
		hub:  create("hub", "https://registry-1.docker.io", ecosystem.Docker, nil),
		ghcr: create("ghcr", "https://ghcr.io", ecosystem.Docker, map[string]any{registries.SettingBuildInfo: registries.BuildInfoOff}),
		helm: create("charts", "https://charts.example.com", ecosystem.Helm, nil),
	}
	rec := func(registryID string) ocibuild.Record {
		return ocibuild.Record{Key: ocibuild.Key{TenantID: "t1", RegistryID: registryID, Name: "library/nginx", Digest: buildAmd64}, State: ocibuild.StatePending}
	}
	fetched := rec(env.hub)
	fetched.State, fetched.CheckedAt = ocibuild.StateFetched, time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	fetched.Ann = ocibuild.Annotations{BaseName: "debian:trixie-slim", BaseDigest: buildBase}
	fetched.Att = &ocibuild.Attestation{
		ManifestDigest: buildAtt, StatementDigest: buildArm64, PredicateType: ocibuild.PredicateSLSAv02,
		SourceRepository: "https://github.com/nginx/docker-nginx", Dockerfile: "FROM debian:trixie-slim\n",
		Materials: []ocibuild.Material{{Ref: "tianon/buildkit:0.16", Frontend: true}}, SubjectMatches: true,
	}
	other := rec("gone")
	otherTenant := rec(env.hub)
	otherTenant.TenantID = "t2"
	env.deps = Deps{
		Registries:   regs,
		OCIBuildInfo: &listBuildStore{recs: []ocibuild.Record{fetched, rec(env.ghcr), rec(env.helm), other, otherTenant}},
	}
	return env
}

func getBuildInfo(t *testing.T, deps Deps, principal auth.Principal, query string) (int, []ociBuildInfoSummary) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/oci-images/build-info?"+query, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, principal)
	getOCIBuildInfoHandler(deps)(c)
	var body struct {
		Data []ociBuildInfoSummary `json:"data"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Data == nil {
			t.Fatalf("body %s: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, body.Data
}

var buildInfoReader = auth.Principal{TenantID: "t1", Role: tenancy.RoleReader}

func TestGetOCIBuildInfo_OneEntryPerReachableMirror(t *testing.T) {
	env := newBuildInfoEnv(t)
	code, data := getBuildInfo(t, env.deps, buildInfoReader, "name=library/nginx&digest="+buildAmd64)
	if code != http.StatusOK || len(data) != 2 {
		t.Fatalf("status %d, data %+v; want the two Docker mirrors only", code, data)
	}
	byID := map[string]ociBuildInfoSummary{}
	for _, d := range data {
		byID[d.RegistryID] = d
	}
	hub := byID[env.hub]
	if hub.ReportedBy != "registry-1.docker.io" || hub.Mode != "cache" || hub.State != "fetched" || hub.CheckedAt == nil {
		t.Errorf("hub entry = %+v", hub)
	}
	if hub.Annotations.BaseName != "debian:trixie-slim" || hub.Attestation == nil || hub.Attestation.Dockerfile == "" ||
		len(hub.Attestation.Materials) != 1 || !hub.Attestation.Materials[0].Frontend || hub.Attestation.AttestationDigest != buildAtt {
		t.Errorf("hub details = %+v / %+v", hub.Annotations, hub.Attestation)
	}
	if g := byID[env.ghcr]; g.Mode != "off" || g.State != "pending" || g.Attestation != nil || g.CheckedAt != nil {
		t.Errorf("ghcr entry = %+v", g)
	}

	if _, data := getBuildInfo(t, env.deps, buildInfoReader, "name=library/nginx&digest="+buildAmd64+"&registry_id="+env.ghcr); len(data) != 1 || data[0].RegistryID != env.ghcr {
		t.Errorf("registry_id filter: %+v", data)
	}
	if _, data := getBuildInfo(t, env.deps, buildInfoReader, "name=library/other&digest="+buildAmd64); len(data) != 0 {
		t.Errorf("unknown image: %+v, want an empty list", data)
	}
}

func TestGetOCIBuildInfo_LeavesOutWhatTheCallerMayNotReach(t *testing.T) {
	env := newBuildInfoEnv(t)
	query := "name=library/nginx&digest=" + buildAmd64

	scoped := buildInfoReader
	scoped.RegistryScope, scoped.RegistryIDs = auth.RegistryScopeSelected, map[string]struct{}{env.ghcr: {}}
	if _, data := getBuildInfo(t, env.deps, scoped, query); len(data) != 1 || data[0].RegistryID != env.ghcr {
		t.Errorf("registry-scoped token: %+v, want its one registry", data)
	}

	deps := env.deps
	deps.UpstreamAccess = &fakeUpstreamAccessChecker{allow: false}
	if _, data := getBuildInfo(t, deps, buildInfoReader, query); len(data) != 0 {
		t.Errorf("upstream access denied: %+v, want nothing", data)
	}

	deps = env.deps
	denier := &fakeMirrorDenier{denied: map[string]bool{"library/nginx": true}}
	deps.MirrorDenier = denier
	if _, data := getBuildInfo(t, deps, buildInfoReader, query); len(data) != 0 {
		t.Errorf("reserved name: %+v, want nothing", data)
	}
	if len(denier.calls) == 0 || denier.calls[0].ecosystem != "docker" || denier.calls[0].addressing != registries.AddressingHostname {
		t.Errorf("deny lookups = %+v", denier.calls)
	}
}

func TestGetOCIBuildInfo_Errors(t *testing.T) {
	env := newBuildInfoEnv(t)
	for _, q := range []string{"digest=" + buildAmd64, "name=library/nginx", "name=library/nginx&digest=sha256:../../x"} {
		if code, _ := getBuildInfo(t, env.deps, buildInfoReader, q); code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", q, code)
		}
	}
	deps := env.deps
	deps.OCIBuildInfo = &listBuildStore{err: errors.New("db down")}
	if code, _ := getBuildInfo(t, deps, buildInfoReader, "name=library/nginx&digest="+buildAmd64); code != http.StatusInternalServerError {
		t.Errorf("store failure: status %d, want 500", code)
	}
	deps = env.deps
	deps.UpstreamAccess = &fakeUpstreamAccessChecker{err: errors.New("lookup failed")}
	if code, _ := getBuildInfo(t, deps, buildInfoReader, "name=library/nginx&digest="+buildAmd64); code != http.StatusInternalServerError {
		t.Errorf("access check failure: status %d, want 500 (fail closed)", code)
	}
	if code, data := getBuildInfo(t, Deps{}, buildInfoReader, "name=library/nginx&digest="+buildAmd64); code != http.StatusOK || len(data) != 0 {
		t.Errorf("no store: %d %+v", code, data)
	}
	other := auth.Principal{TenantID: "t2", Role: tenancy.RoleReader}
	if code, _ := getBuildInfo(t, env.deps, other, "name=library/nginx&digest="+buildAmd64); code == http.StatusOK {
		t.Errorf("another tenant's principal: status %d", code)
	}
}
