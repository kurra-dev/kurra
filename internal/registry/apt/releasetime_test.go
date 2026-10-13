package apt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const releaseDeb = "pool/main/b/bash/bash_5.2.37-2+b10_amd64.deb"

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want string
		ok   bool
	}{
		"deb":        {registry.Artifact{Name: "bash", Version: "5.2.37-2+b10", Path: releaseDeb}, releaseDeb, true},
		"udeb":       {registry.Artifact{Name: "bash", Path: "pool/main/b/bash/bash-udeb_5.2.37-2_amd64.udeb"}, "pool/main/b/bash/bash-udeb_5.2.37-2_amd64.udeb", true},
		"index":      {registry.Artifact{Path: "dists/bookworm/main/binary-amd64/Packages.xz"}, "", false},
		"release":    {registry.Artifact{Path: "dists/bookworm/InRelease"}, "", false},
		"by-hash":    {registry.Artifact{Path: "dists/bookworm/main/by-hash/SHA256/abc"}, "", false},
		"source":     {registry.Artifact{Name: "bash", Path: "pool/main/b/bash/bash_5.2.37-2.dsc"}, "", false},
		"no name":    {registry.Artifact{Path: releaseDeb}, "", false},
		"bad path":   {registry.Artifact{Name: "bash", Path: "pool/../x/bash_1_amd64.deb"}, "", false},
		"empty path": {registry.Artifact{Name: "bash"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes_ReadsLastModifiedOfThePoolFile(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.URL.Path != "/debian/"+releaseDeb {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		w.Header().Set("Last-Modified", "Sun, 12 Jul 2026 17:09:38 GMT")
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL+"/debian", srv.Client())

	got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: releaseDeb}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 7, 12, 17, 9, 38, 0, time.UTC)
	if len(got) != 1 || !got[releaseDeb].Equal(want) {
		t.Errorf("times = %v, want %s", got, want)
	}
	if len(methods) != 1 || methods[0] != http.MethodHead {
		t.Errorf("methods = %v, want one HEAD (no download of the package)", methods)
	}
}

// A server that does not answer HEAD is asked for the first byte instead.
func TestReleaseTimes_FallsBackToARangedGetWhereHeadIsNotAllowed(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Range") != "bytes=0-0" {
			t.Errorf("Range = %q, want bytes=0-0", r.Header.Get("Range"))
		}
		w.Header().Set("Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("x"))
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: releaseDeb}, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("times = %v, %v", got, err)
	}
	if len(methods) != 2 || methods[1] != http.MethodGet {
		t.Errorf("methods = %v, want HEAD then GET", methods)
	}
}

func TestReleaseTimes_NoTimeOrAnUnknownFileGivesNone(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"no header":   func(w http.ResponseWriter, r *http.Request) {},
		"bad header":  func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Last-Modified", "yesterday") },
		"not on file": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) },
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)
			a := NewForUpstream(srv.URL, srv.Client())
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: releaseDeb}, nil)
			if err != nil || len(got) != 0 {
				t.Errorf("times = %v, %v, want none", got, err)
			}
		})
	}
}

func TestReleaseTimes_Errors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: releaseDeb}, nil); err == nil {
		t.Error("a failing upstream is not an answer: want an error")
	}
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: "../etc/passwd"}, nil); err == nil {
		t.Error("an unsafe path must not reach the upstream URL")
	}
}

func TestReleaseTimes_SendsTheCredentialToTheUpstream(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT")
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: releaseDeb}, &registry.Credential{Scheme: "bearer", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok" {
		t.Errorf("Authorization = %q, want the registry's credential", auth)
	}
}
