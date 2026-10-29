package rubygemshosted_test

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
)

// indexRouter serves the compact index of reg the way the API routes it.
func indexRouter(h *rubygemshosted.Handler, reg registries.Registry) *gin.Engine {
	return hostedbench.Router(func(c *gin.Context) {
		switch path := c.Request.URL.Path; {
		case path == "/versions":
			h.ServeVersions(c, reg)
		case path == "/names":
			h.ServeNames(c, reg)
		case strings.HasPrefix(path, "/info/"):
			h.ServeInfo(c, reg, strings.TrimPrefix(path, "/info/"))
		default:
			h.ServeLegacy(c, reg)
		}
	})
}

// The compact index of a seeded registry, and of an empty one, is the bytes
// it was before the documents were cached.
func TestCompactIndexGolden(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.RubyGems, "golden", nil)
	seedBulk(t, f, reg, 40)
	empty := f.Registry(t, ecosystem.RubyGems, "empty", nil)
	h := &rubygemshosted.Handler{Store: rubygemspackagepg.New(f.DB)}

	got := hostedbench.Transcript(indexRouter(h, reg),
		"/versions", "/names", "/info/bench-gem000005", "/info/bench-gem000011", "/info/bench-gem000040", "/specs.4.8.gz")
	got = append(got, hostedbench.Transcript(indexRouter(h, empty), "/versions", "/names", "/specs.4.8.gz")...)
	hostedbench.Golden(t, "testdata/compact_index.golden", got)
}
