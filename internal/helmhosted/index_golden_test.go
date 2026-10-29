package helmhosted_test

import (
	"regexp"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
)

// generatedLine is index.yaml's generation time, the one part of it that is
// not derived from the registry.
var generatedLine = regexp.MustCompile(`(?m)^generated: .*$`)

// index.yaml of a seeded registry, and of an empty one, is the bytes it was
// before the document was cached, apart from its generation time.
func TestClassicIndexGolden(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Helm, "golden", nil)
	seedBulk(t, f, reg, 60)
	empty := f.Registry(t, ecosystem.Helm, "empty", nil)
	h := helmhosted.New(helmhosted.Config{Meta: ocipg.New(f.DB), Charts: helmpg.New(f.DB)})

	got := hostedbench.Transcript(hostedbench.Router(func(c *gin.Context) { h.ServeIndex(c, reg) }), "/index.yaml")
	got = append(got, hostedbench.Transcript(hostedbench.Router(func(c *gin.Context) { h.ServeIndex(c, empty) }), "/index.yaml")...)
	hostedbench.Golden(t, "testdata/classic_index.golden", generatedLine.ReplaceAll(got, []byte("generated: <time>")))
}
