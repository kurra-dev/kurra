package oci

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// countingReserver is a registry.QuotaReserver that records its tickets.
type countingReserver struct {
	mu       sync.Mutex
	reserved int
	marked   int
	settled  []settled
	refuse   error
}

type settled struct {
	reserved, sent, headers bool
}

type countingTicket struct {
	r        *countingReserver
	reserved bool
}

func (r *countingReserver) Reserve(context.Context) (registry.QuotaTicket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refuse != nil {
		return nil, r.refuse
	}
	r.reserved++
	return &countingTicket{r: r, reserved: true}, nil
}

func (r *countingReserver) Mark(context.Context) registry.QuotaTicket {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.marked++
	return &countingTicket{r: r}
}

func (t *countingTicket) Settle(h http.Header, sent bool) {
	t.r.mu.Lock()
	defer t.r.mu.Unlock()
	t.r.settled = append(t.r.settled, settled{reserved: t.reserved, sent: sent, headers: h != nil})
}

func (r *countingReserver) counts() (reserved, marked int, s []settled) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reserved, r.marked, append([]settled(nil), r.settled...)
}

// challengingRegistry asks for a bearer token from its own realm on every
// request without one, as Docker Hub does, and serves what serve answers.
func challengingRegistry(t *testing.T, serve func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	requests := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		if r.URL.Path == "/token" {
			_, _ = io.WriteString(w, `{"token":"tok"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("RateLimit-Limit", "100;w=21600")
		w.Header().Set("RateLimit-Remaining", "50;w=21600")
		serve(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestQuota_OnlyManifestGETsReserve(t *testing.T) {
	srv, _ := challengingRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v2/library/alpine/referrers/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"manifests":[]}`)
	})
	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
	reserver := &countingReserver{}
	ctx := registry.WithQuotaReserver(context.Background(), reserver)
	art := func(path string) registry.Artifact {
		return registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: path}
	}

	// A tag's manifest: one pull, though the request is sent twice for the token.
	if _, err := a.FetchMetadata(ctx, art("manifests/latest"), nil, ""); err != nil {
		t.Fatal(err)
	}
	if reserved, marked, s := reserver.counts(); reserved != 1 || marked != 0 || len(s) != 1 || !s[0].sent || !s[0].headers {
		t.Fatalf("manifest GET: reserved %d, marked %d, settled %+v; want one reservation, sent, with headers", reserved, marked, s)
	}

	// Blobs, listings and HEADs reserve nothing; a manifest HEAD marks its place.
	rc, err := a.Fetch(ctx, art("blobs/sha256:aaaa"))
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if _, err := a.FetchMetadata(ctx, art("tags/list"), nil, ""); err != nil {
		t.Fatal(err)
	}
	head, err := a.requestResponse(ctx, http.MethodHead, art("manifests/latest"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = head.Body.Close()
	if reserved, marked, _ := reserver.counts(); reserved != 1 || marked != 1 {
		t.Fatalf("after a blob, a listing and a HEAD: reserved %d, marked %d; want 1 and 1", reserved, marked)
	}

	// The signature image's lookup: a HEAD of its tag, then its manifest's GET.
	a.readSignatureImage(ctx, art("manifests/sha256:"+strings.Repeat("a", 64)), registry.ContentFile{})
	if reserved, marked, _ := reserver.counts(); reserved != 2 || marked != 2 {
		t.Fatalf("after the signature lookup: reserved %d, marked %d; want 2 and 2", reserved, marked)
	}

	// A registry with no referrers API: the listing asks the referrers tag, a
	// HEAD and then a GET of that manifest.
	if _, err := a.referrersOf(ctx, repoOf(art("")), "sha256:"+strings.Repeat("b", 64), nil, bundleArtifactType); err != nil {
		t.Fatal(err)
	}
	if reserved, marked, _ := reserver.counts(); reserved != 3 || marked != 3 {
		t.Fatalf("after the referrers lookup: reserved %d, marked %d; want 3 and 3", reserved, marked)
	}
}

func TestQuota_ARefusedReservationSendsNothing(t *testing.T) {
	srv, requests := challengingRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	})
	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
	refusal := errors.New("no pulls left")
	ctx := registry.WithQuotaReserver(context.Background(), &countingReserver{refuse: refusal})

	_, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest"}, nil, "")
	if !errors.Is(err, refusal) {
		t.Fatalf("err = %v, want the reserver's refusal", err)
	}
	if *requests != 0 {
		t.Fatalf("the upstream was sent %d requests", *requests)
	}
}

func TestQuota_ARequestThatNeverLeftIsGivenBack(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	host := testHost(t, srv)
	srv.Close() // nothing listens: the connection is refused before anything is written
	a := &Adapter{ecosystem: "docker", Upstream: host, Scheme: "http"}
	reserver := &countingReserver{}
	ctx := registry.WithQuotaReserver(context.Background(), reserver)

	if _, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest"}, nil, ""); err == nil {
		t.Fatal("a refused connection succeeded")
	}
	if _, _, s := reserver.counts(); len(s) != 1 || !s[0].reserved || s[0].sent || s[0].headers {
		t.Fatalf("settled %+v, want the reservation given back with no answer", s)
	}
}

func TestQuota_AChallengeWithNoTokenIsNotAPull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+r.Host+`/token",service="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
	reserver := &countingReserver{}
	ctx := registry.WithQuotaReserver(context.Background(), reserver)

	if _, err := a.FetchMetadata(ctx, registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, s := reserver.counts(); len(s) != 1 || s[0].sent {
		t.Fatalf("settled %+v, want the reservation given back", s)
	}
}
