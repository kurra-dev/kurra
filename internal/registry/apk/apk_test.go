package apk

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestParsePath(t *testing.T) {
	for p, want := range map[string]Kind{
		"v3.20/main/x86_64/APKINDEX.tar.gz":                             KindIndex,
		"edge/community/aarch64/APKINDEX.tar.gz":                        KindIndex,
		"latest-stable/main/x86_64/APKINDEX.tar.gz":                     KindIndex,
		"v3.20/main/x86_64/busybox-1.36.1-r29.apk":                      KindPackage,
		"v3.20/main/x86_64/libstdc++-13.2.1-r2.apk":                     KindPackage,
		"v3.20/main/x86_64/py3-yaml-6.0.1-r1.apk":                       KindPackage,
		"v3.20/main/x86_64/busybox.apk":                                 KindUnknown,
		"v3.20/main/x86_64/busybox-1.36.1.apk":                          KindUnknown,
		"v3.20/main/x86_64/README":                                      KindUnknown,
		"v3.20/main/x86_64/APKINDEX.tar.gz.sig":                         KindUnknown,
		"v3.20/main/APKINDEX.tar.gz":                                    KindUnknown,
		"v3.20/main/x86_64/extra/APKINDEX.tar.gz":                       KindUnknown,
		"v3/main/x86_64/APKINDEX.tar.gz":                                KindUnknown,
		"stable/main/x86_64/APKINDEX.tar.gz":                            KindUnknown,
		"../main/x86_64/APKINDEX.tar.gz":                                KindUnknown,
		"v3.20/../x86_64/APKINDEX.tar.gz":                               KindUnknown,
		"v3.20/./x86_64/APKINDEX.tar.gz":                                KindUnknown,
		"v3.20//x86_64/APKINDEX.tar.gz":                                 KindUnknown,
		"v3.20/ma in/x86_64/APKINDEX.tar.gz":                            KindUnknown,
		"v3.20/main/x86_64/APKINDEX.tar.gz%2e":                          KindUnknown,
		"v3.20/main/x86_64/a/../busybox-1.0-r0.apk":                     KindUnknown,
		"v3.20/main/x86_64/" + strings.Repeat("a", 300) + "-1.0-r0.apk": KindUnknown,
		"": KindUnknown,
	} {
		if got := Classify(p); got != want {
			t.Errorf("Classify(%q) = %d, want %d", p, got, want)
		}
	}
	got := ParsePath("v3.20/main/x86_64/py3-yaml-6.0.1-r1.apk")
	if got.Name != "py3-yaml" || got.Version != "6.0.1-r1" || got.Architecture != "x86_64" || got.Branch != "v3.20" {
		t.Fatalf("ParsePath = %+v", got)
	}
}

func TestMirrorArtifact(t *testing.T) {
	reg := registries.Registry{ID: "r1", UpstreamCredentialID: "c1"}
	art := MirrorArtifact(reg, "busybox", "1.36.1-r29", "v3.20/main/x86_64/busybox-1.36.1-r29.apk")
	if art.Ecosystem != "apk" || art.RegistryID != "r1" || art.UpstreamCredentialID != "c1" ||
		art.Name != "busybox" || art.Version != "1.36.1-r29" || art.Path == "" ||
		!strings.HasPrefix(art.StorageKey, registries.StoragePrefix("r1")) {
		t.Fatalf("artifact = %+v", art)
	}
}

func TestAdapter_FetchAndMetadata(t *testing.T) {
	var auth, inm []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		inm = append(inm, r.Header.Get("If-None-Match"))
		if r.Header.Get("If-None-Match") == `"e1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"e1"`)
		_, _ = w.Write([]byte("body:" + r.URL.Path))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL+"/alpine/", srv.Client())
	ctx := context.Background()

	rc, err := a.FetchWithCredential(ctx, registry.Artifact{Path: "v3.20/main/x86_64/busybox-1.0-r0.apk"}, registry.Credential{Scheme: "bearer", Token: "s"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "body:/alpine/v3.20/main/x86_64/busybox-1.0-r0.apk" || auth[0] != "Bearer s" {
		t.Fatalf("body = %q auth = %q", b, auth)
	}

	res, err := a.FetchMetadata(ctx, registry.Artifact{Path: "v3.20/main/x86_64/APKINDEX.tar.gz"}, nil, "")
	if err != nil || res.StatusCode != 200 || res.ETag != `"e1"` {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	res, err = a.FetchMetadata(ctx, registry.Artifact{Path: "v3.20/main/x86_64/APKINDEX.tar.gz"}, nil, `"e1"`)
	if err != nil || !res.NotModified {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if a.UpstreamHost() != strings.TrimPrefix(srv.URL, "http://") {
		t.Fatalf("host = %q", a.UpstreamHost())
	}
}

func TestAdapter_RefusesAnInvalidPathWithoutARequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	for _, p := range []string{"", "../x", "v3.20/main/x86_64/../../x", "v3.20/main/x86_64/other", "v3.20/main/x86_64/x%2f.apk"} {
		if _, err := a.Fetch(context.Background(), registry.Artifact{Path: p}); err == nil {
			t.Errorf("Fetch(%q) succeeded", p)
		}
		if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: p}, nil, ""); err == nil {
			t.Errorf("FetchMetadata(%q) succeeded", p)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("upstream hit %d times", hits.Load())
	}
}

func TestAdapter_UpstreamErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".apk") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	_, err := a.Fetch(context.Background(), registry.Artifact{Path: "edge/main/x86_64/a-1-r0.apk"})
	var us *registry.ErrUpstreamStatus
	if !errors.As(err, &us) || us.StatusCode != 404 {
		t.Fatalf("err = %v", err)
	}
	_, err = a.FetchMetadata(context.Background(), registry.Artifact{Path: "edge/main/x86_64/APKINDEX.tar.gz"}, nil, "")
	if !errors.As(err, &us) || us.StatusCode != 429 {
		t.Fatalf("err = %v", err)
	}
}

func TestAdapter_CredentialDroppedOnCrossOriginRedirect(t *testing.T) {
	var got atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("ok"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Path: "edge/main/x86_64/a-1-r0.apk"}, registry.Credential{Scheme: "bearer", Token: "s"})
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if v, _ := got.Load().(string); v != "" {
		t.Fatalf("Authorization followed the redirect: %q", v)
	}
}
