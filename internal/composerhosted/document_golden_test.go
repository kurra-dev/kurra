package composerhosted_test

import (
	"regexp"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/composerhosted"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/registries"
)

func rootRouter(h *composerhosted.Handler, reg registries.Registry) *gin.Engine {
	return hostedbench.Router(func(c *gin.Context) {
		if !h.ServePath(c, reg, c.Request.URL.Path[1:]) {
			c.Status(404)
		}
	})
}

// packages.json and the package list of a seeded registry, and of an empty
// one, are the bytes they were before the documents were cached.
func TestRootDocumentsGolden(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Composer, "golden", nil)
	seedBulk(t, f, reg, 120)
	empty := f.Registry(t, ecosystem.Composer, "empty", nil)
	h := &composerhosted.Handler{Store: composerpackagepg.New(f.DB), BaseURL: "https://kurra.example.com"}

	targets := []string{"/packages.json", "/packages/list.json", "/packages/list.json?filter=vendor0001/*",
		"/packages/list.json?filter=*00004*", "/packages/list.json?filter=VENDOR0002/PACKAGE000100", "/packages/list.json?filter=none"}
	got := hostedbench.Transcript(rootRouter(h, reg), targets...)
	got = append(got, hostedbench.Transcript(rootRouter(h, empty), "/packages.json", "/packages/list.json")...)
	// The slugs carry a suffix of the run, and the ETags hash the URLs.
	got = regexp.MustCompile(`(golden|empty)-[0-9a-z]+/`).ReplaceAll(got, []byte("$1/"))
	got = regexp.MustCompile(`(?m)^ETag: .*\n`).ReplaceAll(got, nil)
	hostedbench.Golden(t, "testdata/root_documents.golden", got)
}
