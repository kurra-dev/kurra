package helmhosted_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
)

// liveCharts is how many chart versions the registry's index lists.
func (s *stack) liveCharts(reg registries.Registry) int {
	live, err := s.charts.Live(context.Background(), s.tenantID, reg.ID)
	if err != nil {
		s.t.Fatalf("live charts: %v", err)
	}
	return len(live)
}

// A hosted Helm registry asks governance once per accepted manifest push, and
// honours the answer. The blobs and the manifest by digest go in first.
func TestHostedPublishParity_NativePush(t *testing.T) {
	var fx *hostedparity.Fixture
	var gov *hostedparity.RecordingGovernance
	s := newStackWith(t, func(s *stack, cfg *helmhosted.Config) {
		fx = &hostedparity.Fixture{Store: s.bucket, Usage: &hostedparity.Usage{}, Audit: &hostedparity.Audit{}}
		gov = hostedparity.NewRecordingGovernance(fx.Governance())
		cfg.Governance = gov
	})
	const created = "2026-01-01T00:00:00Z"
	charts := map[int]chart{}
	chartOf := func(t *testing.T, n int) chart {
		if _, ok := charts[n]; !ok {
			charts[n] = newChart(t, "mychart", "1.0."+strconv.Itoa(n), strconv.Itoa(n))
		}
		return charts[n]
	}

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:   fx,
		Ecosystem: ecosystem.Helm,
		Gov:       gov,
		Stored:    func() int { return s.liveCharts(s.regA) },
		Prepare: func(t *testing.T, n int) {
			if rec := s.pushBeforeTag(s.regA.Hostname, "member", "mychart", chartOf(t, n), created); rec != nil {
				t.Fatalf("push before the tag = %d %s", rec.Code, rec.Body)
			}
		},
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			c := chartOf(t, n)
			tag := helmhosted.TagFor(c.version)
			return hostedparity.PublishResult{
				Rec: s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+tag, "member", c.manifest(created),
					"Content-Type", ociregistry.MediaTypeOCIManifest),
				Want: hostedparity.PublishWant{Name: "mychart", Version: tag},
			}
		},
	})
}

// A hosted Helm registry asks governance once per accepted chart upload and
// honours the answer.
func TestHostedPublishParity_Upload(t *testing.T) {
	var fx *hostedparity.Fixture
	var gov *hostedparity.RecordingGovernance
	s := newStackWith(t, func(s *stack, cfg *helmhosted.Config) {
		fx = &hostedparity.Fixture{Store: s.bucket, Usage: &hostedparity.Usage{}, Audit: &hostedparity.Audit{}}
		gov = hostedparity.NewRecordingGovernance(fx.Governance())
		cfg.Governance = gov
	})

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:   fx,
		Ecosystem: ecosystem.Helm,
		Gov:       gov,
		Stored:    func() int { return s.liveCharts(s.regA) },
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			c := newChart(t, "mychart", version, strconv.Itoa(n))
			sum := sha256.Sum256(c.archive)
			return hostedparity.PublishResult{
				Rec: s.adminUpload(s.regA, "admin", c.archive, nil),
				Want: hostedparity.PublishWant{
					Name: "mychart", Version: version, Size: int64(len(c.archive)), Digest: hex.EncodeToString(sum[:]),
				},
			}
		},
	})
}
