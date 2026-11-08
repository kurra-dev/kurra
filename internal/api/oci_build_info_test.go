package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/ocimirror"
)

const (
	buildAmd64 = "sha256:5cb45c65713151f856f6b64f6a9b6a96b74d6a10709a7aa18919a444fd00bffa"
	buildAtt   = "sha256:3da6f2d7175b7c4bbb26e1e1922b47651b499e8a6f6493699a88dded7a16e5f1"
	buildArm64 = "sha256:089c73daf1604108ee59172ab9e71bf3d3bcc8aa69ae61593eb0f4fe67108d80"
	buildBase  = "sha256:7378260c0a098d27ac206225db5e7d92b8c7c84ea7afccc86eeb513756bbd392"
)

// A Docker Official Images index, trimmed: the build annotations are on each
// descriptor, and each platform has an attestation manifest.
const buildDOIIndex = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[
{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + buildAmd64 + `","size":2290,"platform":{"architecture":"amd64","os":"linux"},
 "annotations":{"org.opencontainers.image.base.digest":"` + buildBase + `","org.opencontainers.image.base.name":"debian:trixie-slim",
  "org.opencontainers.image.revision":"6fabb4c960a02a1e576d2789974c45f4cd2aa854","org.opencontainers.image.source":"https://github.com/nginx/docker-nginx.git#6fabb4c9:mainline/debian"}},
{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + buildAtt + `","size":841,"platform":{"architecture":"unknown","os":"unknown"},
 "annotations":{"vnd.docker.reference.digest":"` + buildAmd64 + `","vnd.docker.reference.type":"attestation-manifest"}},
{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + buildArm64 + `","size":2292,"platform":{"architecture":"arm64","os":"linux","variant":"v8"}}]}`

// A build-push-action style index: the annotations are on the index itself.
const buildIndexLevel = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json",
"annotations":{"org.opencontainers.image.source":"https://github.com/goreleaser/goreleaser","org.opencontainers.image.revision":"abc"},
"manifests":[
{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + buildAmd64 + `","size":2290,"platform":{"architecture":"amd64","os":"linux"},
 "annotations":{"org.opencontainers.image.revision":"def"}},
{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + buildArm64 + `","size":2292,"platform":{"architecture":"arm64","os":"linux"}}]}`

const buildPlatformManifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",
"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:cf90000000000000000000000000000000000000000000000000000000000000","size":100},
"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:1a1e400100000000000000000000000000000000000000000000000000000000","size":200}],
"annotations":{"org.opencontainers.image.base.name":"alpine:3.23"}}`

const buildAttestationManifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",
"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:8f1360c73e62df2ce2d2d9a886b39fdcbd5739b935830b1a36bb8d47a4cf4564","size":241},
"layers":[{"mediaType":"application/vnd.in-toto+json","digest":"sha256:4582dace95e207d4a18b3ae0a98a449d5d103e5480cf3071d22cb021602b31f4","size":35155,
 "annotations":{"in-toto.io/predicate-type":"https://slsa.dev/provenance/v0.2"}}]}`

const buildCosignSignature = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",
"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:cf90000000000000000000000000000000000000000000000000000000000000","size":100},
"layers":[{"mediaType":"application/vnd.dev.cosign.simplesigning.v1+json","digest":"sha256:1a1e400100000000000000000000000000000000000000000000000000000000","size":200}]}`

type fakeBuildStore struct {
	ocibuild.Store
	noted     map[string]ocibuild.Annotations
	requested []ocibuild.Key
	ann       []ocibuild.Annotations
	// due is what Request answers.
	due bool
}

func (f *fakeBuildStore) NoteAnnotations(_ context.Context, _, _, _ string, children map[string]ocibuild.Annotations) error {
	f.noted = children
	return nil
}

func (f *fakeBuildStore) Request(_ context.Context, k ocibuild.Key, ann ocibuild.Annotations, _ int) (bool, error) {
	f.requested = append(f.requested, k)
	f.ann = append(f.ann, ann)
	return f.due, nil
}

type fakeBuildJobs struct{ enqueued []ocibuild.Key }

func (f *fakeBuildJobs) Enqueue(_ context.Context, k ocibuild.Key) error {
	f.enqueued = append(f.enqueued, k)
	return nil
}

// buildContext is a request served for a Docker mirror registry r1 whose
// build_info setting is mode.
func buildContext(method, mode string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(method, "/v2/library/alpine/manifests/"+buildAmd64, nil)
	c.Set(ociMirrorContextKey, ociMirror{upstreamID: "r1", Mirror: ocimirror.Mirror{
		Ecosystem: ecosystem.Docker, Host: "ghcr.io", RegistryID: "r1", TenantID: "t1", BuildInfo: mode,
	}})
	return c
}

func TestParseOCIManifestEntries_AttestationRefDigest(t *testing.T) {
	entries, ok := parseOCIManifestEntries([]byte(buildDOIIndex))
	if !ok || len(entries) != 3 {
		t.Fatalf("entries = %+v, ok %v", entries, ok)
	}
	want := []string{"", buildAmd64, ""}
	for i, e := range entries {
		if e.RefDigest != want[i] {
			t.Errorf("entries[%d].RefDigest = %q, want %q", i, e.RefDigest, want[i])
		}
	}
}

func TestParseOCIManifestEntries_AttestationRefDigestMustBeADigest(t *testing.T) {
	body := `{"manifests":[{"digest":"` + buildAtt + `","platform":{"architecture":"unknown","os":"unknown"},
"annotations":{"vnd.docker.reference.digest":"../../etc","vnd.docker.reference.type":"attestation-manifest"}}]}`
	entries, ok := parseOCIManifestEntries([]byte(body))
	if !ok || len(entries) != 1 || entries[0].RefDigest != "" {
		t.Fatalf("entries = %+v, ok %v; want one entry with no ref digest", entries, ok)
	}
}

func TestRecordOCIBuildInfo_IndexNotesEachPlatform(t *testing.T) {
	store := &fakeBuildStore{}
	deps := Deps{OCIBuildInfo: store}
	recordOCIBuildInfo(context.Background(), buildContext(http.MethodGet, "auto"), deps, "t1", "r1", "docker", "library/nginx", "sha256:index", []byte(buildDOIIndex))

	if len(store.requested) != 0 {
		t.Fatalf("an index requested %v", store.requested)
	}
	want := map[string]ocibuild.Annotations{
		buildAmd64: {BaseName: "debian:trixie-slim", BaseDigest: buildBase, Source: "https://github.com/nginx/docker-nginx.git#6fabb4c9:mainline/debian", Revision: "6fabb4c960a02a1e576d2789974c45f4cd2aa854"},
		buildArm64: {},
	}
	if len(store.noted) != len(want) {
		t.Fatalf("noted = %+v, want %+v (no attestation manifest)", store.noted, want)
	}
	for d, a := range want {
		if store.noted[d] != a {
			t.Errorf("noted[%s] = %+v, want %+v", d, store.noted[d], a)
		}
	}
}

func TestRecordOCIBuildInfo_IndexAnnotationsApplyToEveryChild(t *testing.T) {
	store := &fakeBuildStore{}
	recordOCIBuildInfo(context.Background(), buildContext(http.MethodGet, "auto"), Deps{OCIBuildInfo: store}, "t1", "r1", "docker", "goreleaser/goreleaser", "sha256:index", []byte(buildIndexLevel))
	if got := store.noted[buildAmd64]; got != (ocibuild.Annotations{Source: "https://github.com/goreleaser/goreleaser", Revision: "def"}) {
		t.Errorf("amd64 = %+v: the descriptor's revision should win over the index's", got)
	}
	if got := store.noted[buildArm64]; got != (ocibuild.Annotations{Source: "https://github.com/goreleaser/goreleaser", Revision: "abc"}) {
		t.Errorf("arm64 = %+v, want the index's annotations", got)
	}
}

func TestRecordOCIBuildInfo_PlatformImageRequested(t *testing.T) {
	cases := []struct {
		name, method, eco, body string
		want                    bool
	}{
		{"platform image GET", http.MethodGet, "docker", buildPlatformManifest, true},
		{"platform image HEAD", http.MethodHead, "docker", buildPlatformManifest, false},
		{"helm chart", http.MethodGet, "helm", buildPlatformManifest, false},
		{"attestation manifest", http.MethodGet, "docker", buildAttestationManifest, false},
		{"cosign signature", http.MethodGet, "docker", buildCosignSignature, false},
		{"not json", http.MethodGet, "docker", "not json", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, jobs := &fakeBuildStore{due: true}, &fakeBuildJobs{}
			recordOCIBuildInfo(context.Background(), buildContext(tc.method, "auto"), Deps{OCIBuildInfo: store, OCIBuildJobs: jobs}, "t1", "r1", tc.eco, "library/alpine", buildAmd64, []byte(tc.body))
			if got := len(store.requested) == 1; got != tc.want {
				t.Fatalf("requested = %v, want %v", store.requested, tc.want)
			}
			if tc.want {
				wantKey := ocibuild.Key{TenantID: "t1", RegistryID: "r1", Name: "library/alpine", Digest: buildAmd64}
				if store.requested[0] != wantKey || store.ann[0].BaseName != "alpine:3.23" {
					t.Fatalf("Request(%+v, %+v), want key %+v with base alpine:3.23", store.requested[0], store.ann[0], wantKey)
				}
				if len(jobs.enqueued) != 1 || jobs.enqueued[0] != wantKey {
					t.Fatalf("enqueued %v, want %v", jobs.enqueued, wantKey)
				}
			}
		})
	}
}

func TestRecordOCIBuildInfo_EnqueuesOnlyWhenDue(t *testing.T) {
	store, jobs := &fakeBuildStore{due: false}, &fakeBuildJobs{}
	recordOCIBuildInfo(context.Background(), buildContext(http.MethodGet, "cache"), Deps{OCIBuildInfo: store, OCIBuildJobs: jobs}, "t1", "r1", "docker", "library/alpine", buildAmd64, []byte(buildPlatformManifest))
	if len(store.requested) != 1 || len(jobs.enqueued) != 0 {
		t.Fatalf("requested %v, enqueued %v; want a request and no job", store.requested, jobs.enqueued)
	}
}

func TestRecordOCIBuildInfo_OffNotesAnnotationsOnly(t *testing.T) {
	store, jobs := &fakeBuildStore{due: true}, &fakeBuildJobs{}
	recordOCIBuildInfo(context.Background(), buildContext(http.MethodGet, "off"), Deps{OCIBuildInfo: store, OCIBuildJobs: jobs}, "t1", "r1", "docker", "library/alpine", buildAmd64, []byte(buildPlatformManifest))
	if len(store.requested) != 0 || len(jobs.enqueued) != 0 {
		t.Fatalf("requested %v, enqueued %v; want neither with the setting off", store.requested, jobs.enqueued)
	}
	if store.noted[buildAmd64].BaseName != "alpine:3.23" {
		t.Fatalf("noted %+v, want the image's own annotations", store.noted)
	}
}

func TestRecordOCIBuildInfo_SkipsOtherUpstreams(t *testing.T) {
	store := &fakeBuildStore{due: true}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/"+buildAmd64, nil)
	recordOCIBuildInfo(context.Background(), c, Deps{OCIBuildInfo: store}, "t1", "up1", "docker", "library/alpine", buildAmd64, []byte(buildPlatformManifest))
	if len(store.requested) != 0 || store.noted != nil {
		t.Fatalf("an upstream that is not a mirror registry recorded build info: %+v", store)
	}
}

func TestRecordOCIBuildInfo_NilStore(t *testing.T) {
	recordOCIBuildInfo(context.Background(), buildContext(http.MethodGet, "auto"), Deps{}, "t1", "r1", "docker", "library/alpine", buildAmd64, []byte(buildPlatformManifest))
}
