package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func helmMirrorRegistry() registries.Registry {
	return registries.Registry{
		ID: "33333333-3333-4333-8333-333333333333", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindMirror,
		Slug: "charts", Addressing: registries.AddressingHostname, Hostname: "charts.registry.test", UpstreamURL: "https://ghcr.io",
		Settings: map[string]any{registries.SettingHelmOCI: true},
	}
}

// fakeHelmHosted records what the routes hand to a hosted Helm registry.
type fakeHelmHosted struct {
	fakeOCIHosted
	calls []string
}

func (f *fakeHelmHosted) ServeIndex(c *gin.Context, reg registries.Registry) {
	f.calls = append(f.calls, "index "+reg.Slug)
	c.String(http.StatusOK, "index")
}

func (f *fakeHelmHosted) ServeChart(c *gin.Context, reg registries.Registry, name, version string, prov bool) {
	f.calls = append(f.calls, "chart "+reg.Slug+" "+name+" "+version+" "+map[bool]string{true: "prov", false: "tgz"}[prov])
	c.String(http.StatusOK, "chart")
}

func (f *fakeHelmHosted) HandleUpload(c *gin.Context) {
	f.calls = append(f.calls, "upload "+RegistryFrom(c).Slug)
	c.JSON(http.StatusCreated, gin.H{"saved": true})
}

func (f *fakeHelmHosted) HandleDelete(c *gin.Context, name, version string) {
	f.calls = append(f.calls, "delete "+name+" "+version)
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

// withPermissions makes the test token a member of a role that holds exactly
// the permissions given.
func withPermissions(t *testing.T, deps Deps, perms ...rbac.Permission) Deps {
	t.Helper()
	store := rbactest.NewStore()
	keys := make([]string, len(perms))
	for i, p := range perms {
		keys[i] = string(p)
	}
	role, err := store.CreateRole(context.Background(), "t1", "custom", "custom", keys)
	if err != nil {
		t.Fatal(err)
	}
	deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: role.ID}}
	deps.PermissionResolver = NewPermissionResolver(store, nil)
	return deps
}

func TestOCIHost_HelmMirrorUsesTheRegistryRow(t *testing.T) {
	deps, _, usageStore := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: "chart-layer"}
	stubOCIAdapterFactory(t, adapter)
	reg := helmMirrorRegistry()
	req := ociGet("/v2/bitnami/nginx/blobs/"+ociDigestOf("chart-layer"), "kurra_test")
	req.Host = reg.Hostname

	rec := serveOCIHost(deps, reg, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "chart-layer" {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
	if art := adapter.lastArt; art.Ecosystem != "helm" || art.RegistryID != reg.ID || art.UpstreamID != reg.ID {
		t.Fatalf("artifact = %+v, want a helm artifact scoped to the registry", art)
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "helm" {
		t.Fatalf("usage calls = %v", usageStore.calls)
	}
	// A mirror takes no pushes.
	push := httptest.NewRequest(http.MethodPut, "/v2/bitnami/nginx/manifests/1.0.0", strings.NewReader("x"))
	push.Header.Set("Authorization", "Bearer kurra_test")
	if rec := serveOCIHost(deps, reg, push); rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), "UNSUPPORTED") {
		t.Fatalf("push to a Helm mirror = %d %s", rec.Code, rec.Body)
	}
}

// Helm registries read with helm:pull and Docker registries with oci:pull;
// neither permission grants the other's.
func TestOCIHost_ReadPermissionFollowsTheEcosystem(t *testing.T) {
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	helm, docker := helmMirrorRegistry(), ociMirrorRegistry()
	helm.UpstreamCredentialID, docker.UpstreamCredentialID = "", ""

	for _, tc := range []struct {
		name       string
		perms      []rbac.Permission
		helm, dock int
	}{
		{"OCI pull only", []rbac.Permission{rbac.PermissionOCIPull}, http.StatusForbidden, http.StatusOK},
		{"Helm pull only", []rbac.Permission{rbac.PermissionHelmPull}, http.StatusOK, http.StatusForbidden},
		{"both", []rbac.Permission{rbac.PermissionOCIPull, rbac.PermissionHelmPull}, http.StatusOK, http.StatusOK},
		{"pushing only", []rbac.Permission{rbac.PermissionHelmPublish, rbac.PermissionOCIPublish}, http.StatusForbidden, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, _, _ := newOCITestDeps(t)
			deps = withPermissions(t, deps, tc.perms...)
			for _, c := range []struct {
				reg  registries.Registry
				want int
				perm string
			}{{helm, tc.helm, string(rbac.PermissionHelmPull)}, {docker, tc.dock, string(rbac.PermissionOCIPull)}} {
				rec := serveOCIHost(deps, c.reg, ociGet("/v2/library/alpine/manifests/latest", "kurra_test"))
				if rec.Code != c.want {
					t.Errorf("%s registry = %d %s, want %d", c.reg.Ecosystem, rec.Code, rec.Body, c.want)
				}
				if c.want == http.StatusForbidden && (!strings.Contains(rec.Body.String(), "DENIED") || !strings.Contains(rec.Body.String(), c.perm)) {
					t.Errorf("%s refusal does not name %s: %s", c.reg.Ecosystem, c.perm, rec.Body)
				}
			}
			// Logging in needs only a valid token.
			if rec := serveOCIHost(deps, helm, ociGet("/v2/", "kurra_test")); rec.Code != http.StatusOK {
				t.Errorf("version probe = %d", rec.Code)
			}
		})
	}
}

func TestOCIHost_HostedHelmAndDockerAreServedByTheirOwnHandlers(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	helmHosted, dockerHosted := helmMirrorRegistry(), ociMirrorRegistry()
	helmHosted.Kind, helmHosted.UpstreamURL = registries.KindHosted, ""
	dockerHosted.Kind, dockerHosted.UpstreamURL, dockerHosted.UpstreamCredentialID = registries.KindHosted, "", ""

	// Without an implementation a hosted registry is a 404.
	if rec := serveOCIHost(deps, helmHosted, ociGet("/v2/team/chart/manifests/1.0.0", "kurra_test")); rec.Code != http.StatusNotFound {
		t.Fatalf("hosted Helm without a handler = %d", rec.Code)
	}
	helmFake, dockerFake := &fakeHelmHosted{}, &fakeOCIHosted{}
	deps.HelmHosted, deps.OCIHosted = helmFake, dockerFake
	if rec := serveOCIHost(deps, helmHosted, ociGet("/v2/team/chart/manifests/1.0.0", "kurra_test")); rec.Code != http.StatusTeapot {
		t.Fatalf("hosted Helm = %d", rec.Code)
	}
	if rec := serveOCIHost(deps, dockerHosted, ociGet("/v2/team/app/manifests/v1", "kurra_test")); rec.Code != http.StatusTeapot {
		t.Fatalf("hosted Docker = %d", rec.Code)
	}
	if len(helmFake.served) != 1 || helmFake.served[0].Ecosystem != ecosystem.Helm || len(dockerFake.served) != 1 || dockerFake.served[0].Ecosystem != ecosystem.Docker {
		t.Fatalf("served: helm %v, docker %v", helmFake.served, dockerFake.served)
	}
}

// helmResolver resolves the given registries as the real resolver does.
func helmResolver(rows ...registries.Registry) *registries.Resolver {
	store := newFakeRegistryStore()
	for _, r := range rows {
		store.rows[r.ID] = r
	}
	return registries.NewResolver(store)
}

func helmRouteDeps(t *testing.T, perms ...rbac.Permission) (http.Handler, *fakeHelmHosted) {
	t.Helper()
	deps, _, _ := newOCITestDeps(t)
	if perms != nil {
		deps = withPermissions(t, deps, perms...)
	}
	mirror := helmMirrorRegistry()
	hostedOCI := registries.Registry{ID: "44444444-4444-4444-8444-444444444444", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindHosted,
		Slug: "team", Addressing: registries.AddressingHostname, Hostname: "team.registry.test"}
	classicOnly := registries.Registry{ID: "55555555-5555-4555-8555-555555555555", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindHosted,
		Slug: "path", Addressing: registries.AddressingPath}
	removed := classicOnly
	removed.ID, removed.Slug, removed.State = "66666666-6666-4666-8666-666666666666", "gone", registries.StateRemoved
	otherTenant := classicOnly
	otherTenant.ID, otherTenant.TenantID, otherTenant.Slug = "77777777-7777-4777-8777-777777777777", "t2", "theirs"
	for _, r := range []*registries.Registry{&mirror, &hostedOCI, &classicOnly, &otherTenant} {
		r.State = registries.StateActive
	}
	deps.RegistryResolver = helmResolver(mirror, hostedOCI, classicOnly, removed, otherTenant)
	fake := &fakeHelmHosted{}
	deps.HelmHosted = fake
	return NewRouter(deps), fake
}

func helmDo(router http.Handler, method, path string, basic bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if basic {
		req.SetBasicAuth("helm", "kurra_test")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestHelmRoutes_ServeHostedRegistriesOfEitherAddressing(t *testing.T) {
	router, fake := helmRouteDeps(t)

	// The classic repository of a hostname registry and of a path registry.
	for _, slug := range []string{"team", "path"} {
		if rec := helmDo(router, http.MethodGet, "/helm/"+slug+"/index.yaml", true); rec.Code != http.StatusOK || rec.Body.String() != "index" {
			t.Fatalf("index of %s = %d %s", slug, rec.Code, rec.Body)
		}
	}
	if rec := helmDo(router, http.MethodGet, "/helm/team/charts/nginx/nginx-1.2.3+b.1.tgz", true); rec.Code != http.StatusOK {
		t.Fatalf("chart = %d", rec.Code)
	}
	if rec := helmDo(router, http.MethodGet, "/helm/team/charts/nginx/nginx-1.2.3.tgz.prov", true); rec.Code != http.StatusOK {
		t.Fatalf("provenance = %d", rec.Code)
	}
	// A hyphenated chart name does not confuse the split of name and version.
	if rec := helmDo(router, http.MethodGet, "/helm/team/charts/my-app/my-app-1.0.0-rc.1.tgz", true); rec.Code != http.StatusOK {
		t.Fatalf("hyphenated chart = %d", rec.Code)
	}
	// What is not <name>-<version>.tgz of the chart in the directory is not found.
	for _, path := range []string{"/helm/team/charts/nginx/nginx-1.2.3.zip", "/helm/team/charts/nginx/1.2.3.tgz", "/helm/team/charts/nginx/other-1.2.3.tgz", "/helm/team/charts/nginx/nginx-.tgz"} {
		if rec := helmDo(router, http.MethodGet, path, true); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if rec := helmDo(router, http.MethodPost, "/helm/team/api/charts", true); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d", rec.Code)
	}
	if rec := helmDo(router, http.MethodDelete, "/helm/team/api/charts/nginx/1.2.3", true); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d", rec.Code)
	}
	want := []string{"index team", "index path", "chart team nginx 1.2.3+b.1 tgz", "chart team nginx 1.2.3 prov", "chart team my-app 1.0.0-rc.1 tgz", "upload team", "delete nginx 1.2.3"}
	if strings.Join(fake.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", fake.calls, want)
	}
}

func TestHelmRoutes_RefuseWhatIsNotAHostedRegistryOfTheTenant(t *testing.T) {
	router, fake := helmRouteDeps(t)
	// A mirror has no classic repository; unknown, removed and other tenants'
	// slugs are not found, whatever they are.
	for _, slug := range []string{"charts", "nosuch", "gone", "theirs"} {
		if rec := helmDo(router, http.MethodGet, "/helm/"+slug+"/index.yaml", true); rec.Code != http.StatusNotFound {
			t.Errorf("index of %s = %d, want 404", slug, rec.Code)
		}
	}
	if len(fake.calls) != 0 {
		t.Fatalf("calls = %v", fake.calls)
	}
	// No token is a Basic challenge, and Helm sends the token as the password.
	rec := helmDo(router, http.MethodGet, "/helm/team/index.yaml", false)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("anonymous = %d %v", rec.Code, rec.Header())
	}
	// Without a handler a hosted registry is a 404.
	deps, _, _ := newOCITestDeps(t)
	deps.RegistryResolver = helmResolver(registries.Registry{ID: "x", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindHosted,
		Slug: "team", Addressing: registries.AddressingPath, State: registries.StateActive})
	if rec := helmDo(NewRouter(deps), http.MethodGet, "/helm/team/index.yaml", true); rec.Code != http.StatusNotFound {
		t.Fatalf("hosted Helm without a handler = %d", rec.Code)
	}
}

func TestHelmRoutes_ReadsNeedHelmReadAndWritesAreLeftToTheHandler(t *testing.T) {
	// A token that can only push cannot read the repository, but reaches the
	// upload handler, which checks helm:publish itself.
	router, fake := helmRouteDeps(t, rbac.PermissionHelmPublish)
	if rec := helmDo(router, http.MethodGet, "/helm/team/index.yaml", true); rec.Code != http.StatusForbidden {
		t.Fatalf("index without Helm pull = %d", rec.Code)
	}
	if rec := helmDo(router, http.MethodGet, "/helm/team/charts/nginx/nginx-1.2.3.tgz", true); rec.Code != http.StatusForbidden {
		t.Fatalf("chart without Helm pull = %d", rec.Code)
	}
	if rec := helmDo(router, http.MethodPost, "/helm/team/api/charts", true); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d", rec.Code)
	}
	// oci:pull grants nothing on Helm.
	router, _ = helmRouteDeps(t, rbac.PermissionOCIPull)
	if rec := helmDo(router, http.MethodGet, "/helm/team/index.yaml", true); rec.Code != http.StatusForbidden {
		t.Fatalf("index with only OCI pull = %d", rec.Code)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %v", fake.calls)
	}
}

// A write to a classic mirror is checked for its permission (helm:publish to
// upload, helm:delete to delete) before it is refused as unsupported, so a
// token without it cannot tell a mirror from a hosted registry.
func TestHelmRoutes_MirrorWriteChecksPushBeforeRefusing(t *testing.T) {
	mirror := registries.Registry{ID: "88888888-8888-4888-8888-888888888888", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindMirror,
		Slug: "classic", Addressing: registries.AddressingPath, UpstreamURL: "https://charts.example.com", State: registries.StateActive}
	const upload, remove = "/helm/classic/api/charts", "/helm/classic/api/charts/nginx/1.0.0"
	for _, tc := range []struct {
		name               string
		perms              []rbac.Permission
		wantUpload, wantRm int
	}{
		{"pull only", []rbac.Permission{rbac.PermissionHelmPull}, http.StatusForbidden, http.StatusForbidden},
		{"publish without delete", []rbac.Permission{rbac.PermissionHelmPull, rbac.PermissionHelmPublish}, http.StatusMethodNotAllowed, http.StatusForbidden},
		{"delete without publish", []rbac.Permission{rbac.PermissionHelmPull, rbac.PermissionHelmDelete}, http.StatusForbidden, http.StatusMethodNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, _, _ := newOCITestDeps(t)
			deps = withPermissions(t, deps, tc.perms...)
			deps.RegistryResolver = helmResolver(mirror)
			deps.HelmHosted = &fakeHelmHosted{}
			router := NewRouter(deps)
			if rec := helmDo(router, http.MethodPost, upload, true); rec.Code != tc.wantUpload {
				t.Errorf("POST %s = %d, want %d", upload, rec.Code, tc.wantUpload)
			}
			if rec := helmDo(router, http.MethodDelete, remove, true); rec.Code != tc.wantRm {
				t.Errorf("DELETE %s = %d, want %d", remove, rec.Code, tc.wantRm)
			}
		})
	}
}

func TestHelmRoutes_MethodsTheyDoNotHaveAreRefused(t *testing.T) {
	router, _ := helmRouteDeps(t)
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, "/helm/team/index.yaml", "GET"},
		{http.MethodDelete, "/helm/team/charts/nginx/nginx-1.0.0.tgz", "GET"},
		{http.MethodGet, "/helm/team/api/charts", "POST"},
		{http.MethodPost, "/helm/team/api/charts/nginx/1.0.0", "DELETE"},
	} {
		rec := helmDo(router, tc.method, tc.path, true)
		if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), tc.allow) {
			t.Errorf("%s %s = %d %v", tc.method, tc.path, rec.Code, rec.Header())
		}
	}
}
