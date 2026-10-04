package apt

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapter_RequestURLKeepsDebianNamesAsWritten(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.RequestURI)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL+"/debian/", srv.Client())
	for _, p := range []string{
		"pool/main/libs/libstdc++6/libstdc++6_14-1_amd64.deb",
		"pool/main/x/x/x_1.0~rc1+b2_amd64.deb",
		"pool/main/x/x/x_1:2_amd64.deb",
	} {
		rc, err := a.Fetch(context.Background(), registry.Artifact{Path: p})
		if err != nil {
			t.Fatalf("Fetch(%q): %v", p, err)
		}
		_ = rc.Close()
		if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "dists/" + p}, nil, ""); err != nil {
			t.Fatalf("FetchMetadata(%q): %v", p, err)
		}
	}
	want := []string{
		"/debian/pool/main/libs/libstdc++6/libstdc++6_14-1_amd64.deb",
		"/debian/dists/pool/main/libs/libstdc++6/libstdc++6_14-1_amd64.deb",
		"/debian/pool/main/x/x/x_1.0~rc1+b2_amd64.deb",
		"/debian/dists/pool/main/x/x/x_1.0~rc1+b2_amd64.deb",
		"/debian/pool/main/x/x/x_1:2_amd64.deb",
		"/debian/dists/pool/main/x/x/x_1:2_amd64.deb",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests = %q, want %q", seen, want)
	}
}

func TestAdapter_RefusesAnInvalidPathWithoutARequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	for _, p := range []string{"", "../x", "pool/../../x", "pool/a%2e/b", "pool/a b", "pool//b", "pool/a?x=1"} {
		if _, err := a.Fetch(context.Background(), registry.Artifact{Path: p}); err == nil {
			t.Errorf("Fetch(%q) succeeded", p)
		}
		if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: p}, nil, ""); err == nil {
			t.Errorf("FetchMetadata(%q) succeeded", p)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream", hits.Load())
	}
}

func TestAdapterFetchMetadata_ThrottleIsAnErrorWithRetryAfter(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		}))
		a := NewForUpstream(srv.URL, srv.Client())
		_, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "dists/x/InRelease"}, nil, "")
		srv.Close()
		var st *registry.ErrUpstreamStatus
		if !errors.As(err, &st) || st.StatusCode != status || st.RetryAfter.Seconds() != 30 {
			t.Fatalf("status %d: err = %v, want an ErrUpstreamStatus with Retry-After 30s", status, err)
		}
	}
}

// A trust root is capped far below an index, so a hostile upstream cannot make
// kurra buffer a huge Release file.
func TestAdapterFetchMetadata_BodyBounds(t *testing.T) {
	big := bytes.Repeat([]byte("x"), int(MaxTrustRootBytes)+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(big) }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())

	for _, p := range []string{"dists/x/InRelease", "dists/x/Release", "dists/x/Release.gpg"} {
		_, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: p}, nil, "")
		if !errors.Is(err, registry.ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", p, err)
		}
	}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "dists/x/main/binary-amd64/Packages"}, nil, "")
	if err != nil || len(res.Body) != len(big) {
		t.Fatalf("an index of the same size: err = %v, body = %d bytes", err, len(res.Body))
	}
	a.MaxMetadataBytes = 1000
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "dists/x/main/binary-amd64/Packages"}, nil, ""); !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge with a lower bound", err)
	}
}

// The credential is for the upstream's own origin: a redirect elsewhere is
// followed without it.
func TestAdapter_CredentialIsNotSentToAnotherOrigin(t *testing.T) {
	var otherAuth atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("from the cdn"))
	}))
	defer other.Close()
	var ownAuth atomic.Value
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ownAuth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer own.Close()

	a := NewForUpstream(own.URL, nil)
	cred := registry.Credential{Scheme: "bearer", Token: "secret"}
	rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Path: "pool/a/a/a_1_all.deb"}, cred)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "from the cdn" || ownAuth.Load() != "Bearer secret" {
		t.Fatalf("body = %q, own origin saw %v", body, ownAuth.Load())
	}
	if got := otherAuth.Load(); got != "" {
		t.Fatalf("the other origin saw Authorization %q", got)
	}
}

func TestAdapterPeekControl(t *testing.T) {
	deb := debfiletest.Build(debfiletest.Options{Package: "peeked", ExtraFields: []string{"Provides: virtual-thing"}})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/pool/p/peeked_1_amd64.deb":
			_, _ = w.Write(deb)
		case "/pool/p/garbage_1_amd64.deb":
			_, _ = w.Write([]byte("this is not a package"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())

	control, err := a.PeekControl(context.Background(), registry.Artifact{Path: "pool/p/peeked_1_amd64.deb"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	names, err := debfile.ControlNames(control)
	if err != nil || strings.Join(names, ",") != "peeked,virtual-thing" {
		t.Fatalf("names = %v, err = %v", names, err)
	}
	if _, err := a.PeekControl(context.Background(), registry.Artifact{Path: "pool/p/garbage_1_amd64.deb"}, nil); !errors.Is(err, debfile.ErrInvalid) {
		t.Fatalf("garbage: err = %v, want ErrInvalid", err)
	}
	var st *registry.ErrUpstreamStatus
	if _, err := a.PeekControl(context.Background(), registry.Artifact{Path: "pool/p/missing_1_amd64.deb"}, nil); !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("missing: err = %v, want a 404 ErrUpstreamStatus", err)
	}
}
