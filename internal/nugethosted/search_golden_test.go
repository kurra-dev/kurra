package nugethosted_test

import (
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
)

// The search and autocomplete responses of a seeded registry are the bytes
// they were before the query was bounded, for every filter and paging case.
func TestSearchGolden(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.NuGet, "golden", nil)
	seedBulk(t, f, reg, 30)
	h := &nugethosted.Handler{Store: nugetpackagepg.New(f.DB)}
	router := hostedbench.Router(func(c *gin.Context) {
		if c.Request.URL.Path == "/autocomplete" {
			h.ServeAutocomplete(c, reg)
			return
		}
		h.ServeSearch(c, reg, "https://kurra.example.com/nuget/golden")
	})
	got := hostedbench.Transcript(router,
		"/query",
		"/query?prerelease=true",
		"/query?semVerLevel=2.0.0",
		"/query?prerelease=true&semVerLevel=2.0.0&take=100",
		"/query?q=package00001",
		"/query?q=PACKAGE00002%20http",
		"/query?q=bench.package000007",
		"/query?q=nomatch",
		"/query?q=100%25",
		"/query?q=package_",
		"/query?packageType=DotnetTool&prerelease=true&semVerLevel=2.0.0",
		"/query?packageType=dotnettool",
		"/query?packageType=Dependency&take=5",
		"/query?packageType=Unknown",
		"/query?skip=5&take=3",
		"/query?skip=28&take=10&prerelease=true",
		"/query?skip=100",
		"/query?take=0&skip=-3",
		"/query?take=abc&skip=xyz",
		"/autocomplete",
		"/autocomplete?q=package00002&prerelease=true&semVerLevel=2.0.0",
		"/autocomplete?packageType=DotnetTool",
		"/autocomplete?skip=25&take=10",
		"/autocomplete?id=Bench.Package000007&prerelease=true&semVerLevel=2.0.0",
	)
	hostedbench.Golden(t, "testdata/search.golden", got)
}
