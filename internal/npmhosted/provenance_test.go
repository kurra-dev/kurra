package npmhosted_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

// ingestCall is one IngestProvenance invocation.
type ingestCall struct {
	tenantID, ecosystem, name, digest string
	evidence                          []byte
	publishers                        []string
	subjectName                       string
}

// fakeProvenanceIngester records what a publish hands to the provenance
// ingester; the real Sigstore verifier is exercised where it lives.
type fakeProvenanceIngester struct {
	mu         sync.Mutex
	calls      []ingestCall
	err        error
	unverified bool
}

func (f *fakeProvenanceIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest, subjectName string, evidence []byte, publishers []string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ingestCall{tenantID, ecosystem, name, digest, evidence, publishers, subjectName})
	return !f.unverified && f.err == nil, f.err
}

// setAttestationPolicy sets the hosted registry's attestation policy; call it
// before the first request, as the resolver caches registries.
func setAttestationPolicy(e *npmEnv, policy string) {
	e.regs.mu.Lock()
	defer e.regs.mu.Unlock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == hostedID {
			e.regs.rows[i].Settings = map[string]any{"attestations": policy}
		}
	}
}

// publishBodyWithBundle builds the shape a genuine `npm publish
// --provenance` sends: two _attachments (the tarball, and a
// "<name>-<version>.sigstore" bundle), the latter's `data` a plain (not
// base64) JSON string, as libnpmpublish writes it. Both fixtures are real:
// testdata/sigstore-5.0.0.tgz is the npm tarball for "sigstore@5.0.0" and
// testdata/sigstore-5.0.0-slsa-bundle.json its SLSA provenance
// attestation, whose subject digest matches the tarball's sha512.
func publishBodyWithBundle(t *testing.T) []byte {
	t.Helper()
	tarball, err := os.ReadFile("testdata/sigstore-5.0.0.tgz")
	if err != nil {
		t.Fatalf("read tarball fixture: %v", err)
	}
	bundle, err := os.ReadFile("testdata/sigstore-5.0.0-slsa-bundle.json")
	if err != nil {
		t.Fatalf("read bundle fixture: %v", err)
	}
	body, err := json.Marshal(map[string]any{
		"name":      "sigstore",
		"dist-tags": map[string]string{"latest": "5.0.0"},
		"versions": map[string]any{
			"5.0.0": map[string]any{"name": "sigstore", "version": "5.0.0"},
		},
		"_attachments": map[string]any{
			"sigstore-5.0.0.tgz": map[string]any{
				"content_type": "application/octet-stream",
				"data":         base64.StdEncoding.EncodeToString(tarball),
			},
			"sigstore-5.0.0.sigstore": map[string]any{
				"content_type": "application/vnd.dev.sigstore.bundle.v0.3+json",
				"data":         string(bundle),
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal publish body: %v", err)
	}
	return body
}

const sigstoreTarballSHA512 = "sha512:849a897e81bf7b8a8541a6ae40bd3473a27a16b1cb0462ad905bd6dc96d34881053a12eb4a375233f81677fc9439f628fe0b0445e8535c60b5559597fbd5f80e"

// TestNpmPublish_ProvenanceBundle_HandedToIngester checks that a bundle
// attachment is passed to the ingester unmodified, keyed by the stored
// tarball's sha512, and that the publish still succeeds.
func TestNpmPublish_ProvenanceBundle_HandedToIngester(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	ing := &fakeProvenanceIngester{}
	deps.NpmHosted.(*npmhosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if len(ing.calls) != 1 {
		t.Fatalf("ingester calls = %d, want 1", len(ing.calls))
	}
	call := ing.calls[0]
	if call.tenantID != "t1" || call.ecosystem != "npm-published" || call.name != "sigstore" || call.digest != sigstoreTarballSHA512 ||
		call.subjectName != "pkg:npm/sigstore@5.0.0" {
		t.Fatalf("unexpected ingest call: %+v", call)
	}
	bundle, _ := os.ReadFile("testdata/sigstore-5.0.0-slsa-bundle.json")
	if string(call.evidence) != string(bundle) {
		t.Fatal("the bundle was altered before reaching the ingester")
	}
}

// A failing ingester (for example a malformed bundle) never fails an
// otherwise valid publish.
func TestNpmPublish_ProvenanceIngestFailure_DoesNotFailPublish(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.NpmHosted.(*npmhosted.Handler).Provenance = &fakeProvenanceIngester{err: errors.New("malformed evidence")}
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// With no ingester wired a bundle attachment is skipped and the publish
// still succeeds.
func TestNpmPublish_ProvenanceBundle_NoIngesterStillPublishes(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "sigstore", "5.0.0"); err != nil {
		t.Fatalf("version was not stored: %v", err)
	}
}

// A tarball-only publish still works with an ingester wired, and never
// calls it.
func TestNpmPublish_TarballOnly_StillWorks_WithProvenanceWired(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	ing := &fakeProvenanceIngester{}
	deps.NpmHosted.(*npmhosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "tarball-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(ing.calls) != 0 {
		t.Fatalf("ingester called %d times for a tarball-only publish", len(ing.calls))
	}
}

// publishWithPolicy publishes the sigstore fixture (with its bundle, or
// tarball-only) to a registry set to policy, with ing wired unless it is nil.
func publishWithPolicy(t *testing.T, policy string, ing *fakeProvenanceIngester, withBundle bool) (*httptest.ResponseRecorder, *fakeNpmPackageStore) {
	t.Helper()
	env := newNpmEnv(t)
	setAttestationPolicy(env, policy)
	if ing != nil {
		env.deps.NpmHosted.(*npmhosted.Handler).Provenance = ing
	}
	body := publishBodyWithBundle(t)
	if !withBundle {
		tarball, err := os.ReadFile("testdata/sigstore-5.0.0.tgz")
		if err != nil {
			t.Fatal(err)
		}
		body = buildNpmPublishBody("sigstore", "5.0.0", string(tarball))
	}
	return doNpmRequest(api.NewRouter(env.deps), http.MethodPut, "/npm/main/sigstore", "kurra_test", body), env.packages
}

func TestNpmPublish_RequireValid(t *testing.T) {
	stored := func(t *testing.T, packages *fakeNpmPackageStore) bool {
		t.Helper()
		_, err := packages.GetVersion(t.Context(), "t1", hostedID, "sigstore", "5.0.0")
		return err == nil
	}

	t.Run("a verified bundle publishes", func(t *testing.T) {
		ing := &fakeProvenanceIngester{}
		rec, packages := publishWithPolicy(t, registries.AttestationsRequireValid, ing, true)
		if rec.Code != http.StatusCreated || !stored(t, packages) {
			t.Fatalf("status = %d, stored = %v, body = %s", rec.Code, stored(t, packages), rec.Body.String())
		}
		if len(ing.calls) != 1 || ing.calls[0].digest != sigstoreTarballSHA512 {
			t.Fatalf("ingester calls = %+v, want one for the tarball's sha512", ing.calls)
		}
	})

	t.Run("a bundle that does not verify publishes nothing", func(t *testing.T) {
		rec, packages := publishWithPolicy(t, registries.AttestationsRequireValid, &fakeProvenanceIngester{unverified: true}, true)
		if rec.Code != http.StatusBadRequest || stored(t, packages) {
			t.Fatalf("status = %d, stored = %v, body = %s", rec.Code, stored(t, packages), rec.Body.String())
		}
	})

	t.Run("a missing bundle publishes nothing", func(t *testing.T) {
		ing := &fakeProvenanceIngester{}
		rec, packages := publishWithPolicy(t, registries.AttestationsRequireValid, ing, false)
		if rec.Code != http.StatusBadRequest || stored(t, packages) || len(ing.calls) != 0 {
			t.Fatalf("status = %d, stored = %v, calls = %d, body = %s", rec.Code, stored(t, packages), len(ing.calls), rec.Body.String())
		}
	})

	t.Run("a verifier that cannot run publishes nothing", func(t *testing.T) {
		rec, packages := publishWithPolicy(t, registries.AttestationsRequireValid, &fakeProvenanceIngester{err: errors.New("store down")}, true)
		if rec.Code != http.StatusBadGateway || stored(t, packages) {
			t.Fatalf("status = %d, stored = %v, body = %s", rec.Code, stored(t, packages), rec.Body.String())
		}
	})

	t.Run("a build with no verifier refuses every publish", func(t *testing.T) {
		rec, packages := publishWithPolicy(t, registries.AttestationsRequireValid, nil, true)
		if rec.Code != http.StatusForbidden || stored(t, packages) {
			t.Fatalf("status = %d, stored = %v, body = %s", rec.Code, stored(t, packages), rec.Body.String())
		}
	})
}

// The registry's publisher patterns go to the ingester with the bundle, under
// accept and under require-valid, and none when the registry lists none.
func TestNpmPublish_PassesThePublishersToTheIngester(t *testing.T) {
	pinned := []any{"https://github.com/sigstore/*"}
	for _, policy := range []string{registries.AttestationsAccept, registries.AttestationsRequireValid} {
		env := newNpmEnv(t)
		env.regs.mu.Lock()
		for i := range env.regs.rows {
			if env.regs.rows[i].ID == hostedID {
				env.regs.rows[i].Settings = map[string]any{"attestations": policy, "attestation_publishers": pinned}
			}
		}
		env.regs.mu.Unlock()
		ing := &fakeProvenanceIngester{}
		env.deps.NpmHosted.(*npmhosted.Handler).Provenance = ing

		rec := doNpmRequest(api.NewRouter(env.deps), http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
		if rec.Code != http.StatusCreated || len(ing.calls) != 1 {
			t.Fatalf("%s: status = %d, calls = %d, body = %s", policy, rec.Code, len(ing.calls), rec.Body.String())
		}
		if got := ing.calls[0].publishers; len(got) != 1 || got[0] != "https://github.com/sigstore/*" {
			t.Fatalf("%s: publishers = %v", policy, got)
		}
	}

	ing := &fakeProvenanceIngester{}
	if rec, _ := publishWithPolicy(t, registries.AttestationsAccept, ing, true); rec.Code != http.StatusCreated || len(ing.calls) != 1 || len(ing.calls[0].publishers) != 0 {
		t.Fatalf("no list: status = %d, calls = %+v", rec.Code, ing.calls)
	}
}

// A bundle signed by a publisher the registry does not allow is not verified:
// require-valid refuses the publish, naming the cause.
func TestNpmPublish_RequireValid_RefusesAnUnlistedPublisher(t *testing.T) {
	env := newNpmEnv(t)
	env.regs.mu.Lock()
	for i := range env.regs.rows {
		if env.regs.rows[i].ID == hostedID {
			env.regs.rows[i].Settings = map[string]any{"attestations": "require-valid", "attestation_publishers": []any{"https://github.com/acme/*"}}
		}
	}
	env.regs.mu.Unlock()
	env.deps.NpmHosted.(*npmhosted.Handler).Provenance = &fakeProvenanceIngester{unverified: true}

	rec := doNpmRequest(api.NewRouter(env.deps), http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "publisher this registry does not allow") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := env.packages.GetVersion(t.Context(), "t1", hostedID, "sigstore", "5.0.0"); err == nil {
		t.Fatal("a refused publish stored the version")
	}
}

// Under accept a bundle that does not verify is recorded and the publish
// still succeeds; under ignore the bundle is not looked at.
func TestNpmPublish_AcceptAndIgnore(t *testing.T) {
	ing := &fakeProvenanceIngester{unverified: true}
	rec, packages := publishWithPolicy(t, registries.AttestationsAccept, ing, true)
	if rec.Code != http.StatusCreated || len(ing.calls) != 1 {
		t.Fatalf("accept: status = %d, calls = %d, body = %s", rec.Code, len(ing.calls), rec.Body.String())
	}
	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "sigstore", "5.0.0"); err != nil {
		t.Fatalf("accept: version was not stored: %v", err)
	}

	ing = &fakeProvenanceIngester{}
	rec, _ = publishWithPolicy(t, registries.AttestationsIgnore, ing, true)
	if rec.Code != http.StatusCreated || len(ing.calls) != 0 {
		t.Fatalf("ignore: status = %d, calls = %d, body = %s", rec.Code, len(ing.calls), rec.Body.String())
	}
}
