package ocihosted_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted Docker registry asks governance once per accepted manifest push and
// honours the answer. The blobs the manifest names go in first.
func TestHostedPublishParity(t *testing.T) {
	var fx *hostedparity.Fixture
	var gov *hostedparity.RecordingGovernance
	s := newStackWith(t, func(s *stack, h *ocihosted.Handler) {
		fx = &hostedparity.Fixture{Store: s.bucket, Usage: &hostedparity.Usage{}, Audit: &hostedparity.Audit{}}
		gov = hostedparity.NewRecordingGovernance(fx.Governance())
		h.Governance = gov
	})
	tagOf := func(n int) string { return "v" + strconv.Itoa(n) }

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Docker,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { s.hostedHandler.Governance = g },
		Stored:        func() int { return len(s.published) },
		Prepare: func(t *testing.T, n int) {
			if rec := s.pushBlobs(s.hostA, "member", "team/app", newImage(tagOf(n))); rec != nil {
				t.Fatalf("blob push = %d %s", rec.Code, rec.Body)
			}
		},
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			tag := tagOf(n)
			return hostedparity.PublishResult{
				Rec: s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/"+tag, "member", newImage(tag).manifest,
					"Content-Type", ociregistry.MediaTypeOCIManifest),
				Want: hostedparity.PublishWant{Name: "team/app", Version: tag},
			}
		},
	})
}

// A refusal is DENIED and an undecided push UNAVAILABLE with Retry-After, in
// the registry protocol's error shape; a push by digest carries the digest;
// only a manifest push is decided.
func TestHostedPublishParity_ErrorShapeAndScope(t *testing.T) {
	gov := hostedparity.NewRecordingGovernance(nil)
	s := newStackWith(t, func(_ *stack, h *ocihosted.Handler) { h.Governance = gov })
	img := newImage("v1")
	code := func(body string) string {
		var e struct {
			Errors []struct{ Code string }
		}
		if err := json.Unmarshal([]byte(body), &e); err != nil || len(e.Errors) != 1 {
			t.Fatalf("body %q is not a one-error registry error: %v", body, err)
		}
		return e.Errors[0].Code
	}
	manifest := func(ref string) *httptest.ResponseRecorder {
		return s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/"+ref, "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest)
	}

	if rec := s.pushBlobs(s.hostA, "member", "team/app", img); rec != nil {
		t.Fatalf("blob push = %d %s", rec.Code, rec.Body)
	}
	if n := len(gov.Requests()); n != 0 {
		t.Fatalf("Decide calls after pushing only blobs = %d, want 0", n)
	}

	gov.Refuse(hosted.CheckScan, "known bad")
	if rec := manifest("v1"); rec.Code != http.StatusForbidden || code(rec.Body.String()) != "DENIED" {
		t.Fatalf("refused push = %d %s", rec.Code, rec.Body)
	}
	gov.Fail(errors.New("checker down"))
	rec := manifest("v1")
	if rec.Code != http.StatusServiceUnavailable || code(rec.Body.String()) != "UNAVAILABLE" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("undecided push = %d %s (Retry-After %q)", rec.Code, rec.Body, rec.Header().Get("Retry-After"))
	}
	if strings.Contains(rec.Body.String(), "checker down") {
		t.Errorf("the checker error was echoed: %s", rec.Body)
	}

	gov.Allow()
	gov.Reset()
	digest := sum(img.manifest)
	if rec := manifest(digest); rec.Code != http.StatusCreated {
		t.Fatalf("push by digest = %d %s", rec.Code, rec.Body)
	}
	reqs := gov.Requests()
	if len(reqs) != 1 || reqs[0].Version != digest || reqs[0].Digest != strings.TrimPrefix(digest, "sha256:") {
		t.Fatalf("requests = %+v, want one for the digest %s", reqs, digest)
	}
	s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/"+digest, "member", nil)
	if n := len(gov.Requests()); n != 1 {
		t.Errorf("Decide calls after a read = %d, want 1", n)
	}
}
