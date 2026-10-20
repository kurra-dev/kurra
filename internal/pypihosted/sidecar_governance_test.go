package pypihosted_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

type verdictBlocklist struct {
	verdict policy.Verdict
	err     error
}

func (b verdictBlocklist) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return b.verdict, b.err
}

type mapSettings map[string]any

func (m mapSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return m, nil
}

// A wheel's .metadata and a file's provenance are governed like the file: a
// block is a 451 and, for a tenant that refuses when the check cannot run, an
// unavailable blocklist is a 503.
func TestSidecars_FollowTheFilesGovernance(t *testing.T) {
	e := newEnv(t)
	e.handler.Provenance = &fakeProvenanceIngester{}
	router := e.router()
	wheel := buildWheel(t, "demo_pkg", "1.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", filetype: "bdist_wheel", content: wheel})
	_, field := pip25Fixtures(t)
	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d", rec.Code)
	}
	paths := map[string]string{
		"metadata":   "/pypi/main/files/demo-pkg/demo_pkg-1.0-py3-none-any.whl.metadata",
		"provenance": pip25Path,
	}
	gw := e.deps.Gateway

	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			gw.Settings = mapSettings{}
			gw.Blocklist = nil
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusOK {
				t.Fatalf("control: status = %d, want 200", rec.Code)
			}

			gw.Blocklist = verdictBlocklist{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}}
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("blocked: status = %d, want 451", rec.Code)
			}

			gw.Blocklist = verdictBlocklist{err: errors.New("governance store down")}
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusOK {
				t.Fatalf("unavailable, default posture: status = %d, want 200", rec.Code)
			}
			gw.Settings = mapSettings{cache.GovernanceFailClosedKey: true}
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("unavailable, fail-closed: status = %d, want 503", rec.Code)
			}
		})
	}
}
