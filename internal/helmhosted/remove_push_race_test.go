package helmhosted_test

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// A version an administrator removed must not stay served because a push of
// the same version was in flight: removal reads the version's manifests,
// removes them, then tombstones the version, each in its own transaction,
// and the push's tombstone check runs outside them.
func TestRemoveVersion_RacingPushNeverLeavesTheVersionServed(t *testing.T) {
	s := newStack(t)
	const rounds = 200
	var survived, removedOK int
	for i := range rounds {
		version := fmt.Sprintf("1.0.%d", i)
		c := newChart(t, "mychart", version, "race")
		if rec := s.push(s.regA.Hostname, "member", "mychart", c, "a"); rec.Code != http.StatusCreated {
			t.Fatalf("seed push %s = %d %s", version, rec.Code, rec.Body)
		}

		var stop atomic.Bool
		start := make(chan struct{})
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Go(func() {
				<-start
				for n := 0; !stop.Load(); n++ {
					m := c.manifest(fmt.Sprintf("%d-%d", g, n))
					s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+helmhosted.TagFor(version), "member", m,
						"Content-Type", ociregistry.MediaTypeOCIManifest)
				}
			})
		}
		close(start)
		rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/remove", "admin",
			map[string]any{"name": "mychart", "version": version})
		stop.Store(true)
		wg.Wait()
		if rec.Code != http.StatusOK {
			continue
		}
		removedOK++
		get := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+helmhosted.TagFor(version), "member", nil)
		if get.Code == http.StatusOK {
			survived++
		}
	}
	if survived > 0 {
		t.Fatalf("%d of %d successful removals left the version served by tag", survived, removedOK)
	}
	t.Logf("%d successful removals, none left the version served", removedOK)
}
