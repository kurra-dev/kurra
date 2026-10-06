package nuget

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := New()
	cases := []struct {
		name string
		art  registry.Artifact
		want string
		ok   bool
	}{
		{"nupkg", registry.Artifact{Name: "newtonsoft.json", Version: "13.0.3", Path: "13.0.3/newtonsoft.json.13.0.3.nupkg"}, "13.0.3", true},
		{"prerelease upper", registry.Artifact{Name: "x", Version: "1.0.0-Beta.1", Path: "1.0.0-beta.1/x.1.0.0-beta.1.nupkg"}, "1.0.0-beta.1", true},
		{"metadata and zeros", registry.Artifact{Name: "x", Version: "01.2.3.0+abc", Path: "v/x.nupkg"}, "1.2.3", true},
		{"nuspec", registry.Artifact{Name: "x", Version: "1.0.0", Path: "1.0.0/x.nuspec"}, "", false},
		{"registration", registry.Artifact{Name: "x", Path: "registration/index.json"}, "", false},
		{"index", registry.Artifact{Path: "v3/index.json"}, "", false},
		{"no version", registry.Artifact{Name: "x", Path: "1.0.0/x.1.0.0.nupkg"}, "", false},
	}
	for _, c := range cases {
		got, ok := a.ReleaseVersion(c.art)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", c.name, got, ok, c.want, c.ok)
		}
	}
}

func leaf(version, published string) string {
	return fmt.Sprintf(`{"catalogEntry":{"version":%q,"published":%q}}`, version, published)
}

// regServer serves a service index and the registration documents in docs
// (keyed by path), counting requests to paths under /reg/.
type regServer struct {
	*httptest.Server
	regHits atomic.Int32
}

func newRegServer(t *testing.T, docs map[string]string, status int) *regServer {
	t.Helper()
	s := &regServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/index.json" {
			_, _ = fmt.Fprintf(w, `{"version":"3.0.0","resources":[
				{"@id":"http://%[1]s/flat/","@type":"PackageBaseAddress/3.0.0"},
				{"@id":"http://%[1]s/reg/","@type":"RegistrationsBaseUrl/3.6.0"}]}`, r.Host)
			return
		}
		s.regHits.Add(1)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		doc, ok := docs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(strings.ReplaceAll(doc, "HOST", r.Host)))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *regServer) adapter() *Adapter {
	return NewForUpstream(s.URL+"/v3/index.json", s.Client())
}

var pkg = registry.Artifact{Ecosystem: "nuget", Name: "Foo.Bar"}

func TestReleaseTimes_InlineAndPaged(t *testing.T) {
	docs := map[string]string{
		"/reg/foo.bar/index.json": `{"items":[
			{"@id":"http://HOST/reg/foo.bar/page/1.0.0/1.1.0.json","items":[` +
			leaf("1.0.0", "2020-01-02T03:04:05.123+00:00") + `,` + leaf("1.1.0-Beta", "2020-02-01T00:00:00Z") + `]},
			{"@id":"http://HOST/reg/foo.bar/page/2.0.0/2.0.0.json"}]}`,
		"/reg/foo.bar/page/2.0.0/2.0.0.json": `{"items":[` + leaf("2.0.0.0", "2021-05-06T07:08:09Z") + `]}`,
	}
	s := newRegServer(t, docs, http.StatusOK)
	got, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{
		"1.0.0":      time.Date(2020, 1, 2, 3, 4, 5, 123000000, time.UTC),
		"1.1.0-beta": time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC),
		"2.0.0":      time.Date(2021, 5, 6, 7, 8, 9, 0, time.UTC),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, w := range want {
		if !got[k].Equal(w) {
			t.Errorf("%s: got %v, want %v", k, got[k], w)
		}
	}
	if n := s.regHits.Load(); n != 2 {
		t.Errorf("registration requests = %d, want 2", n)
	}
}

func TestReleaseTimes_UnlistedAndBadTimesOmitted(t *testing.T) {
	docs := map[string]string{
		"/reg/foo.bar/index.json": `{"items":[{"items":[` +
			leaf("1.0.0", "1900-01-01T00:00:00+00:00") + `,` +
			leaf("1.1.0", "not a time") + `,` +
			leaf("1.2.0", "") + `,` +
			leaf("1.3.0", "2022-01-01T00:00:00Z") + `]}]}`,
	}
	s := newRegServer(t, docs, http.StatusOK)
	got, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["1.3.0"].IsZero() {
		t.Fatalf("got %v, want only 1.3.0", got)
	}
}

func TestReleaseTimes_PageCap(t *testing.T) {
	var pages []string
	for i := 0; i <= maxRegistrationPages; i++ {
		pages = append(pages, fmt.Sprintf(`{"@id":"http://HOST/reg/foo.bar/page/%d.json"}`, i))
	}
	docs := map[string]string{"/reg/foo.bar/index.json": `{"items":[` + strings.Join(pages, ",") + `]}`}
	for i := 0; i <= maxRegistrationPages; i++ {
		docs[fmt.Sprintf("/reg/foo.bar/page/%d.json", i)] = `{"items":[]}`
	}
	s := newRegServer(t, docs, http.StatusOK)
	if _, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil); err == nil {
		t.Fatal("expected an error past the page cap")
	}
}

func TestReleaseTimes_Errors(t *testing.T) {
	s := newRegServer(t, nil, http.StatusNotFound)
	_, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil)
	var us *registry.ErrUpstreamStatus
	if !errors.As(err, &us) || us.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want upstream 404", err)
	}

	s = newRegServer(t, map[string]string{"/reg/foo.bar/index.json": `{not json`}, http.StatusOK)
	if _, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil); err == nil {
		t.Fatal("expected a JSON error")
	}

	s = newRegServer(t, map[string]string{
		"/reg/foo.bar/index.json":  `{"items":[{"@id":"http://HOST/reg/foo.bar/page/p.json"}]}`,
		"/reg/foo.bar/page/p.json": `[`,
	}, http.StatusOK)
	if _, err := s.adapter().ReleaseTimes(context.Background(), pkg, nil); err == nil {
		t.Fatal("expected a page JSON error")
	}

	if _, err := New().ReleaseTimes(context.Background(), registry.Artifact{Name: "../x"}, nil); err == nil {
		t.Fatal("expected an invalid id error")
	}
}

func TestReleaseTimes_NoRegistrationResource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"3.0.0","resources":[{"@id":"http://x/flat/","@type":"PackageBaseAddress/3.0.0"}]}`))
	}))
	defer srv.Close()
	_, err := NewForUpstream(srv.URL, srv.Client()).ReleaseTimes(context.Background(), pkg, nil)
	if !errors.Is(err, ErrNotOffered) {
		t.Fatalf("err = %v, want ErrNotOffered", err)
	}
}

func TestReleaseTimes_CredentialOnlyToIndexOrigin(t *testing.T) {
	var other atomic.Value
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer otherSrv.Close()
	var own atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/index.json" {
			_, _ = fmt.Fprintf(w, `{"resources":[{"@id":"http://%s/flat/","@type":"PackageBaseAddress/3.0.0"},{"@id":"http://%s/reg/","@type":"RegistrationsBaseUrl/3.6.0"}]}`, r.Host, r.Host)
			return
		}
		own.Store(r.Header.Get("Authorization"))
		_, _ = fmt.Fprintf(w, `{"items":[{"@id":"%s/page.json"}]}`, otherSrv.URL)
	}))
	defer srv.Close()

	cred := &registry.Credential{Scheme: "basic", Username: "u", Password: "p"}
	if _, err := NewForUpstream(srv.URL+"/v3/index.json", srv.Client()).ReleaseTimes(context.Background(), pkg, cred); err != nil {
		t.Fatal(err)
	}
	if v, _ := own.Load().(string); v == "" {
		t.Error("credential not sent to the index origin")
	}
	if v, _ := other.Load().(string); v != "" {
		t.Errorf("credential leaked to another origin: %q", v)
	}
}
