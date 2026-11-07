package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// anyPackageVersionBlocklist blocks the named versions of any package.
type anyPackageVersionBlocklist map[string]bool

func (b anyPackageVersionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Version != "" && b[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func listingGateway(b anyPackageVersionBlocklist) *cache.Gateway {
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Blocklist = b
	return gw
}

func TestCargoYankBlocked(t *testing.T) {
	body := []byte(`{"name":"foo","vers":"1.0.0","cksum":"a","yanked":false}` + "\n" +
		`{"name":"foo","vers":"1.1.0","cksum":"b","yanked":false}` + "\n")
	gw := listingGateway(anyPackageVersionBlocklist{"1.1.0": true})
	art := registry.Artifact{Ecosystem: "cargo", Name: "foo"}
	out := cargoYankBlocked(t.Context(), gw, auth.Principal{TenantID: "t1"}, art, body)
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 || lines[0] != `{"name":"foo","vers":"1.0.0","cksum":"a","yanked":false}` {
		t.Fatalf("unblocked line changed: %q", out)
	}
	if !strings.Contains(lines[1], `"yanked":true`) || !strings.Contains(lines[1], `"cksum":"b"`) {
		t.Fatalf("blocked line not yanked: %q", lines[1])
	}
	if !strings.HasSuffix(string(out), "\n") {
		t.Fatalf("trailing newline lost: %q", out)
	}
	if got := cargoIndexCksum(out, "1.1.0"); got != "b" {
		t.Fatalf("cksum of a yanked version = %q, want b", got)
	}
	gw = listingGateway(anyPackageVersionBlocklist{"9.9.9": true})
	if out := cargoYankBlocked(t.Context(), gw, auth.Principal{TenantID: "t1"}, art, body); string(out) != string(body) {
		t.Fatalf("nothing blocked but body changed: %q", out)
	}
}

func TestCargoMirror_IndexYanksBlockedVersion(t *testing.T) {
	env := newCargoMirrorEnv(t)
	plain := env.get("/cargo/mirror-a/3/f/foo")
	if plain.Code != http.StatusOK || !strings.Contains(plain.Body.String(), `"yanked":false`) {
		t.Fatalf("plain index: %d %s", plain.Code, plain.Body.String())
	}

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"9.9.9": true}
	same := env.get("/cargo/mirror-a/3/f/foo")
	if same.Body.String() != plain.Body.String() || same.Header().Get("ETag") != plain.Header().Get("ETag") {
		t.Fatalf("nothing blocked but the index changed: %s", same.Body.String())
	}

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"1.0.0": true}
	rec := env.get("/cargo/mirror-a/3/f/foo")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"yanked":true`) {
		t.Fatalf("blocked version not yanked: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Fatal("ETag did not move with the marks")
	}
}

func TestGoHideBlocked(t *testing.T) {
	gw := listingGateway(anyPackageVersionBlocklist{"v1.1.0": true})
	art := registry.Artifact{Ecosystem: "go", Name: "example.com/m", Path: "@v/list"}
	p := auth.Principal{TenantID: "t1"}

	res, hidden := goHideBlocked(t.Context(), gw, p, art, "@v/list", cache.MetadataResponse{StatusCode: 200, Body: []byte("v1.0.0\nv1.1.0\nv1.2.0\n")})
	if hidden || string(res.Body) != "v1.0.0\nv1.2.0\n" {
		t.Fatalf("list = %q hidden=%v", res.Body, hidden)
	}
	info := func(v string) cache.MetadataResponse {
		return cache.MetadataResponse{StatusCode: 200, Body: []byte(`{"Version":"` + v + `"}`)}
	}
	if _, hidden := goHideBlocked(t.Context(), gw, p, art, "@latest", info("v1.1.0")); !hidden {
		t.Fatal("@latest answering a blocked version was served")
	}
	if _, hidden := goHideBlocked(t.Context(), gw, p, art, "@v/master.info", info("v1.2.0")); hidden {
		t.Fatal("a query answering an allowed version was hidden")
	}
}

func TestGoMirror_ListingHidesBlockedVersion(t *testing.T) {
	env := newGoMirrorEnv(t)
	base := "/go/mirror-a/example.com/m/"
	plainList, plainLatest := env.get(base+"@v/list"), env.get(base+"@latest")
	if plainList.Body.String() != "v1.0.0\n" || plainLatest.Code != http.StatusOK {
		t.Fatalf("plain: %q %d", plainList.Body.String(), plainLatest.Code)
	}

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"v9.9.9": true}
	if rec := env.get(base + "@v/list"); rec.Body.String() != plainList.Body.String() {
		t.Fatalf("nothing blocked but the list changed: %q", rec.Body.String())
	}
	if rec := env.get(base + "@latest"); rec.Body.String() != plainLatest.Body.String() {
		t.Fatalf("nothing blocked but @latest changed: %q", rec.Body.String())
	}

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"v1.0.0": true}
	if rec := env.get(base + "@v/list"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "" {
		t.Fatalf("blocked version still listed: %d %q", rec.Code, rec.Body.String())
	}
	if rec := env.get(base + "@latest"); rec.Code != http.StatusNotFound {
		t.Fatalf("@latest of a blocked version: %d", rec.Code)
	}
}

func TestTerraformMirror_VersionsHideBlocked(t *testing.T) {
	env := newTFMirrorEnv(t)
	provider, module := "/terraform/providers/v1/acme/widget/versions", "/terraform/modules/v1/acme/vpc/aws/versions"
	plainP, plainM := env.get(tfHostA, provider), env.get(tfHostA, module)

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"9.9.9": true}
	if rec := env.get(tfHostA, provider); rec.Body.String() != plainP.Body.String() {
		t.Fatalf("nothing blocked but provider versions changed: %s", rec.Body.String())
	}
	if rec := env.get(tfHostA, module); rec.Body.String() != plainM.Body.String() {
		t.Fatalf("nothing blocked but module versions changed: %s", rec.Body.String())
	}

	env.deps.Gateway.Blocklist = anyPackageVersionBlocklist{"1.0.0": true}
	for _, path := range []string{provider, module} {
		rec := env.get(tfHostA, path)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"version":"1.0.0"`) {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestTerraformHideBlocked_KeepsOtherVersions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
	hide := terraformHideBlocked(c, Deps{Gateway: listingGateway(anyPackageVersionBlocklist{"1.1.0": true})})
	doc := map[string]any{"modules": []any{map[string]any{"versions": []any{
		map[string]any{"version": "1.0.0"}, map[string]any{"version": "1.1.0"}, map[string]any{"version": "1.2.0"},
	}}}}
	if err := hide(nil, registry.Artifact{Ecosystem: "terraform", Name: "acme/vpc/aws"}, doc); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(doc)
	if got := string(out); got != `{"modules":[{"versions":[{"version":"1.0.0"},{"version":"1.2.0"}]}]}` {
		t.Fatalf("got %s", got)
	}
	if terraformHideBlocked(c, Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()})}) != nil {
		t.Fatal("rewrite installed without a blocklist")
	}
}
