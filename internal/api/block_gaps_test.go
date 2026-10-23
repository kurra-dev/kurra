package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// namedBlocklist blocks exactly the (name, version) pairs in blocked, and
// records every artifact it was asked about.
type namedBlocklist struct {
	blocked map[[2]string]bool
	asked   [][2]string
}

func (b *namedBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	key := [2]string{art.Name, art.Version}
	b.asked = append(b.asked, key)
	if b.blocked[key] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func blockedGateway(b *namedBlocklist) *cache.Gateway {
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.Blocklist = b
	return gw
}

// A RubyGems file has no name of its own (the file name does not give one), so
// the cache's blocklist check never saw it. Every (name, version) the file can
// be is now checked, the platform left out of the version.
func TestRubyGemsMirrorGem_BlocklistIsApplied(t *testing.T) {
	list := &namedBlocklist{blocked: map[[2]string]bool{{"colorize", "0.8.1"}: true}}
	deps := Deps{Gateway: blockedGateway(list)}
	reg := registries.Registry{}

	run := func(base string, names []string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/rubygems/x/gems/"+base+".gem", nil)
		if checkRubyGemsMirrorBlocked(c, deps, auth.Principal{TenantID: "t1"}, reg, names, base) {
			c.Status(http.StatusOK)
		}
		return rec
	}

	rec := run("colorize-0.8.1", []string{"colorize"})
	if rec.Code != http.StatusUnavailableForLegalReasons || !strings.Contains(rec.Body.String(), "colorize 0.8.1 is blocked by kurra policy") {
		t.Fatalf("blocked gem: %d %q", rec.Code, rec.Body.String())
	}
	if rec := run("colorize-0.8.0", []string{"colorize"}); rec.Code != http.StatusOK {
		t.Fatalf("another version of the gem is allowed, got %d", rec.Code)
	}

	list.asked = nil
	run("nokogiri-1.13.0-x86_64-linux", []string{"nokogiri"})
	if len(list.asked) != 1 || list.asked[0] != [2]string{"nokogiri", "1.13.0"} {
		t.Fatalf("asked %v, want nokogiri 1.13.0 without the platform", list.asked)
	}

	list.asked = nil
	run("a-1-2.0", []string{"a", "a-1"})
	if len(list.asked) != 2 {
		t.Fatalf("every candidate name is checked, asked %v", list.asked)
	}
}

// A Terraform module whose source is not a cacheable archive is fetched by the
// client from its own host, so the download metadata is where it is refused.
func TestTerraformModuleDownload_BlocklistIsApplied(t *testing.T) {
	list := &namedBlocklist{blocked: map[[2]string]bool{{"modules/acme/vpc/aws", "1.2.0"}: true}}
	deps := Deps{Gateway: blockedGateway(list)}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		c.Set(registryContextKey, registries.Registry{Ecosystem: ecosystem.Terraform})
	})
	r.GET("/terraform/modules/v1/:namespace/:name/:system/:version/download", terraformModuleDownloadMetaHandler(deps))

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/acme/vpc/aws/1.2.0/download", nil))
	if rec.Code != http.StatusUnavailableForLegalReasons || !strings.Contains(rec.Body.String(), "modules/acme/vpc/aws 1.2.0 is blocked by kurra policy") {
		t.Fatalf("a blocked module version must be refused: %d %q", rec.Code, rec.Body.String())
	}
	if len(list.asked) == 0 {
		t.Fatal("the blocklist was never asked")
	}
}
