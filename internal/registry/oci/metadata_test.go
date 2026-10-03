package oci

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func sha256Digest(b string) string {
	sum := sha256.Sum256([]byte(b))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func metadataAdapter(t *testing.T, h http.HandlerFunc) *Adapter {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
}

func TestFetchMetadata_ManifestIsVerifiedAgainstTheClaimedDigest(t *testing.T) {
	const manifest = `{"schemaVersion":2}`
	for name, tc := range map[string]struct {
		claimed string
		wantErr bool
	}{
		"matching claim":    {claimed: sha256Digest(manifest)},
		"no claim":          {claimed: ""},
		"another algorithm": {claimed: "sha512:abcd"},
		"mismatching claim": {claimed: sha256Digest("something else"), wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.claimed != "" {
					w.Header().Set("Docker-Content-Digest", tc.claimed)
				}
				w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
				_, _ = w.Write([]byte(manifest))
			})
			res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "manifests/latest"}, nil, "")
			if tc.wantErr {
				if !errors.Is(err, ErrDigestMismatch) {
					t.Fatalf("err = %v, want ErrDigestMismatch", err)
				}
				return
			}
			if err != nil || string(res.Body) != manifest || res.ContentType != "application/vnd.oci.image.manifest.v1+json" {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
		})
	}
}

func TestFetchMetadata_DigestAddressedManifestMustHashToItsDigest(t *testing.T) {
	a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("tampered")) })
	art := registry.Artifact{Name: "library/alpine", Path: "manifests/" + sha256Digest("original")}
	if _, err := a.FetchMetadata(context.Background(), art, nil, ""); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("err = %v, want ErrDigestMismatch", err)
	}
}

func TestFetchMetadata_ConditionalRequestAndNotModified(t *testing.T) {
	var sent string
	a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	})
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "tags/list"}, nil, `"v1"`)
	if err != nil || !res.NotModified || sent != `"v1"` {
		t.Fatalf("res = %+v, err = %v, sent If-None-Match %q", res, err, sent)
	}
}

func TestFetchMetadata_ListingKeepsItsQueryAndLink(t *testing.T) {
	var gotQuery string
	a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Link", `</v2/library/alpine/tags/list?last=b&n=1>; rel="next"`)
		_, _ = w.Write([]byte(`{"name":"library/alpine","tags":["b"]}`))
	})
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "tags/list?last=a&n=1"}, nil, "")
	if err != nil || gotQuery != "last=a&n=1" || !strings.Contains(res.Link, `rel="next"`) {
		t.Fatalf("res = %+v, err = %v, upstream query %q", res, err, gotQuery)
	}
}

func TestFetchMetadata_ThrottlingIsATypedErrorWithRetryAfter(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		})
		_, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "tags/list"}, nil, "")
		var st *registry.ErrUpstreamStatus
		if !errors.As(err, &st) || st.StatusCode != status || st.RetryAfter != 30*time.Second {
			t.Fatalf("status %d: err = %v, want *ErrUpstreamStatus with Retry-After 30s", status, err)
		}
	}
}

func TestFetchMetadata_OtherStatusesAreResults(t *testing.T) {
	a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`))
	})
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "manifests/nope"}, nil, "")
	if err != nil || res.StatusCode != http.StatusNotFound || !strings.Contains(string(res.Body), "MANIFEST_UNKNOWN") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestFetchMetadata_BodiesAreBounded(t *testing.T) {
	a := metadataAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxListingBytes+1)))
	})
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "tags/list"}, nil, ""); !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

// The credential goes to the token endpoint, not to the resource, and a
// conditional request is repeated with the token.
func TestFetchMetadata_TokenFlowKeepsTheConditionalHeader(t *testing.T) {
	var srv *httptest.Server
	var retryEtag string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"token":"t0k"}`))
		case r.Header.Get("Authorization") == "Bearer t0k":
			retryEtag = r.Header.Get("If-None-Match")
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "library/alpine", Path: "tags/list"}, nil, `"e"`)
	if err != nil || !res.NotModified || retryEtag != `"e"` {
		t.Fatalf("res = %+v, err = %v, retried with If-None-Match %q", res, err, retryEtag)
	}
}
