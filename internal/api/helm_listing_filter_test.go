package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/blockindex"
)

// fakeBlockedByEcosystem answers the tenant-wide lookup a repository index
// needs, where a per-package listing asks about one package.
type fakeBlockedByEcosystem struct {
	fakeBlockedStore
	refused []blockindex.RefusedVersion
}

func (f *fakeBlockedByEcosystem) ActiveVersionsByEcosystem(context.Context, string, string) ([]blockindex.RefusedVersion, error) {
	return f.refused, nil
}

// A chart version the tenant has been refused stays in the index: Helm picks
// it and the download refuses it with the reason, rather than the chart
// seeming not to exist.
func TestHelmMirror_IndexKeepsRefusedVersions(t *testing.T) {
	deps := newHelmMirrorDeps(t)
	deps.BlockedArtifacts = &fakeBlockedByEcosystem{refused: []blockindex.RefusedVersion{{Name: "nginx", Version: "1.1.0"}}}
	e := newHelmMirrorEnv(t, deps, nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			"  nginx:\n"+
				"  - name: nginx\n    version: 1.2.0\n    urls:\n    - charts/nginx-1.2.0.tgz\n"+
				"  - name: nginx\n    version: 1.1.0\n    urls:\n    - charts/nginx-1.1.0.tgz\n",
			helmIndexEntry("redis", "7.0.0", "charts/redis-7.0.0.tgz", ""))
	})

	rec := e.get("up", "/index.yaml")
	if rec.Code != http.StatusOK {
		t.Fatalf("index = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "nginx-1.1.0") || !strings.Contains(body, "nginx-1.2.0") || !strings.Contains(body, "redis-7.0.0") {
		t.Fatalf("index should list every version, refused or not:\n%s", body)
	}
}
