package maven

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := New()
	cases := []struct {
		name    string
		path    string
		version string
		want    string
		ok      bool
	}{
		{"jar", "org/acme/lib/1.2/lib-1.2.jar", "1.2", "1.2", true},
		{"pom", "org/acme/lib/1.2/lib-1.2.pom", "1.2", "1.2", true},
		{"module", "org/acme/lib/1.2/lib-1.2.module", "1.2", "1.2", true},
		{"sources", "org/acme/lib/1.2/lib-1.2-sources.jar", "1.2", "1.2", true},
		{"javadoc", "org/acme/lib/1.2/lib-1.2-javadoc.jar", "1.2", "1.2", true},
		{"classifier jar", "org/acme/lib/1.2/lib-1.2-linux-x86_64.jar", "1.2", "1.2", true},
		{"sha1", "org/acme/lib/1.2/lib-1.2.jar.sha1", "1.2", "", false},
		{"md5", "org/acme/lib/1.2/lib-1.2.pom.md5", "1.2", "", false},
		{"sha256", "org/acme/lib/1.2/lib-1.2.jar.sha256", "1.2", "", false},
		{"sha512", "org/acme/lib/1.2/lib-1.2.jar.sha512", "1.2", "", false},
		{"signature", "org/acme/lib/1.2/lib-1.2.jar.asc", "1.2", "", false},
		{"metadata", "org/acme/lib/maven-metadata.xml", "", "", false},
		{"metadata with version", "org/acme/lib/1.2/maven-metadata.xml", "1.2", "", false},
		{"metadata checksum", "org/acme/lib/maven-metadata.xml.sha1", "lib", "", false},
		{"meta dir", ".meta/prefixes.txt", "x", "", false},
		{"snapshot jar", "org/acme/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar", "1.0-SNAPSHOT", "", false},
		{"timestamped snapshot", "org/acme/lib/1.0-SNAPSHOT/lib-1.0-20260101.120000-1.jar", "1.0-SNAPSHOT", "", false},
		{"no version", "org/acme/lib/lib.jar", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(registry.Artifact{Name: "org.acme:lib", Version: tc.version, Path: tc.path})
			if got != tc.want || ok != tc.ok {
				t.Fatalf("ReleaseVersion = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes(t *testing.T) {
	const pomURL = "/org/acme/lib/1.2/lib-1.2.pom"
	stamp := time.Date(2021, 2, 13, 16, 31, 54, 0, time.UTC)
	cases := []struct {
		name    string
		handler func(w http.ResponseWriter, r *http.Request)
		want    map[string]time.Time
		wantErr bool
	}{
		{"last-modified", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Last-Modified", stamp.Format(http.TimeFormat))
		}, map[string]time.Time{"1.2": stamp}, false},
		{"absent", func(w http.ResponseWriter, r *http.Request) {}, map[string]time.Time{}, false},
		{"garbled", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Last-Modified", "yesterday-ish")
		}, map[string]time.Time{}, false},
		{"404", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, nil, true},
		{"500", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pomURL || r.Method != http.MethodHead {
					t.Errorf("request %s %s", r.Method, r.URL.Path)
				}
				tc.handler(w, r)
			}))
			defer srv.Close()
			got, err := NewForUpstream(srv.URL, srv.Client()).ReleaseTimes(context.Background(), registry.Artifact{Name: "org.acme:lib", Version: "1.2"}, nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if len(got) != len(tc.want) || !got["1.2"].Equal(tc.want["1.2"]) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReleaseTimes_HeadNotAllowedFallsBackToGet(t *testing.T) {
	stamp := time.Date(2021, 2, 13, 16, 31, 54, 0, time.UTC)
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		var methods []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			methods = append(methods, r.Method)
			if r.Method == http.MethodHead {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Last-Modified", stamp.Format(http.TimeFormat))
			_, _ = w.Write([]byte("<project/>"))
		}))
		got, err := NewForUpstream(srv.URL, srv.Client()).ReleaseTimes(context.Background(), registry.Artifact{Name: "org.acme:lib", Version: "1.2"}, nil)
		srv.Close()
		if err != nil || !got["1.2"].Equal(stamp) {
			t.Fatalf("status %d: got %v, %v", status, got, err)
		}
		if len(methods) != 2 || methods[0] != http.MethodHead || methods[1] != http.MethodGet {
			t.Fatalf("status %d: methods = %v", status, methods)
		}
	}
}

func TestReleaseTimes_CredentialStaysOnUpstreamOrigin(t *testing.T) {
	stamp := time.Date(2021, 2, 13, 16, 31, 54, 0, time.UTC)
	var otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		w.Header().Set("Last-Modified", stamp.Format(http.TimeFormat))
	}))
	defer other.Close()
	var upstreamAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamAuth = r.Header.Get("Authorization")
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer up.Close()

	cred := &registry.Credential{Scheme: "bearer", Token: "s3cret"}
	got, err := NewForUpstream(up.URL, up.Client()).ReleaseTimes(context.Background(), registry.Artifact{Name: "org.acme:lib", Version: "1.2"}, cred)
	if err != nil || !got["1.2"].Equal(stamp) {
		t.Fatalf("got %v, %v", got, err)
	}
	if upstreamAuth == "" {
		t.Fatal("the upstream received no credential")
	}
	if otherAuth != "" {
		t.Fatalf("credential leaked to another origin: %q", otherAuth)
	}
}

func TestReleaseTimes_RejectsBadCoordinates(t *testing.T) {
	a := New()
	for _, art := range []registry.Artifact{
		{Name: "lib", Version: "1.2"},
		{Name: "org.acme:lib"},
		{Name: "org.acme:lib", Version: "../1.2"},
		{Name: "org.acme:../lib", Version: "1.2"},
	} {
		if _, err := a.ReleaseTimes(context.Background(), art, nil); err == nil {
			t.Fatalf("%+v: want an error", art)
		}
	}
}
