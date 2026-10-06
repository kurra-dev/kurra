package composer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := newTestAdapter("https://repo.packagist.org", nil)
	tests := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{"dist archive", "dists/monolog/monolog/4a2b3c4d5e.zip", "monolog/monolog@4a2b3c4d5e", true},
		{"dotted reference", "dists/acme/pkg/v1.2.3.tar", "acme/pkg@v1.2.3", true},
		{"mixed-case name", "dists/Acme/Pkg/abc.zip", "acme/pkg@abc", true},
		{"token download", "dist/monolog/monolog/abc123", "", false},
		{"p2 document", "p2/monolog/monolog.json", "", false},
		{"packages.json", "packages.json", "", false},
		{"full url", "https://github.com/a/b/archive/v1.zip", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(registry.Artifact{Ecosystem: "composer", Path: tt.path})
			if got != tt.want || ok != tt.ok {
				t.Fatalf("ReleaseVersion(%q) = %q, %v; want %q, %v", tt.path, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestReleaseTimes(t *testing.T) {
	mustTime := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tests := []struct {
		name    string
		status  int
		body    string
		want    map[string]time.Time
		wantErr bool
	}{
		{
			name:   "published-time later than time wins",
			status: 200,
			body: `{"packages":{"acme/pkg":[{"version":"1.0.0","time":"2020-01-01T00:00:00+00:00",` +
				`"published-time":"2026-09-29T19:21:12+00:00","dist":{"type":"zip","reference":"aaa"}}]}}`,
			want: map[string]time.Time{"acme/pkg@aaa": mustTime("2026-09-29T19:21:12Z")},
		},
		{
			name:   "backdated published-time cannot lower time",
			status: 200,
			body: `{"packages":{"acme/pkg":[{"version":"1.0.0","time":"2026-09-29T00:00:00+00:00",` +
				`"published-time":"2026-01-01T00:00:00+00:00","dist":{"reference":"aaa"}}]}}`,
			want: map[string]time.Time{"acme/pkg@aaa": mustTime("2026-09-29T00:00:00Z")},
		},
		{
			name:   "only time",
			status: 200,
			body:   `{"packages":{"acme/pkg":[{"version":"1.0.0","time":"2020-05-06T07:08:09+02:00","dist":{"reference":"aaa"}}]}}`,
			want:   map[string]time.Time{"acme/pkg@aaa": mustTime("2020-05-06T05:08:09Z")},
		},
		{
			name:   "only published-time",
			status: 200,
			body:   `{"packages":{"acme/pkg":[{"version":"1.0.0","published-time":"2021-02-03T04:05:06+00:00","dist":{"reference":"aaa"}}]}}`,
			want:   map[string]time.Time{"acme/pkg@aaa": mustTime("2021-02-03T04:05:06Z")},
		},
		{
			name:   "neither, and unparseable, are skipped",
			status: 200,
			body: `{"packages":{"acme/pkg":[{"version":"1.0.0","dist":{"reference":"aaa"}},` +
				`{"version":"1.0.1","time":"yesterday","dist":{"reference":"bbb"}},` +
				`{"version":"1.0.2","time":"2022-01-01T00:00:00+00:00","dist":{"reference":"ccc"}}]}}`,
			want: map[string]time.Time{"acme/pkg@ccc": mustTime("2022-01-01T00:00:00Z")},
		},
		{
			name:   "v-prefixed versions key by reference",
			status: 200,
			body: `{"packages":{"acme/pkg":[{"version":"v8.1.8","version_normalized":"8.1.8.0","time":"2023-01-01T00:00:00+00:00","dist":{"reference":"r8"}},` +
				`{"version":"3.12.1","version_normalized":"3.12.1.0","time":"2022-01-01T00:00:00+00:00","dist":{"reference":"r3"}}]}}`,
			want: map[string]time.Time{"acme/pkg@r8": mustTime("2023-01-01T00:00:00Z"), "acme/pkg@r3": mustTime("2022-01-01T00:00:00Z")},
		},
		{
			name:   "shared reference keeps the latest time",
			status: 200,
			body: `{"packages":{"acme/pkg":[{"version":"1.0.0","time":"2020-01-01T00:00:00+00:00","dist":{"reference":"aaa"}},` +
				`{"version":"1.0.1","time":"2024-01-01T00:00:00+00:00","dist":{"reference":"aaa"}}]}}`,
			want: map[string]time.Time{"acme/pkg@aaa": mustTime("2024-01-01T00:00:00Z")},
		},
		{
			name:   "minified document is expanded",
			status: 200,
			body: `{"minified":"composer/2.0","packages":{"acme/pkg":[` +
				`{"name":"acme/pkg","version":"2.0.0","time":"2024-01-01T00:00:00+00:00","published-time":"2024-01-02T00:00:00+00:00","dist":{"type":"zip","reference":"r2"}},` +
				`{"version":"1.1.0","time":"2023-01-01T00:00:00+00:00","published-time":"__unset","dist":{"reference":"r1"}}]}}`,
			want: map[string]time.Time{"acme/pkg@r2": mustTime("2024-01-02T00:00:00Z"), "acme/pkg@r1": mustTime("2023-01-01T00:00:00Z")},
		},
		{name: "non-200", status: 404, body: `{}`, wantErr: true},
		{name: "bad json", status: 200, body: `{not json`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			a := newTestAdapter(srv.URL, srv.Client())
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Ecosystem: "composer", Name: "acme/pkg"}, nil)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ReleaseTimes: %v", err)
			}
			if gotPath != "/p2/acme/pkg.json" {
				t.Fatalf("requested %q", gotPath)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, w := range tt.want {
				if g, ok := got[k]; !ok || !g.Equal(w) {
					t.Fatalf("key %q = %v (present %v), want %v", k, g, ok, w)
				}
			}
		})
	}
}

func TestReleaseTimes_NameFromDistPath(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"packages":{}}`))
	}))
	defer srv.Close()
	a := newTestAdapter(srv.URL, srv.Client())
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Path: "dists/Acme/Pkg/abc.zip"}, nil); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/p2/acme/pkg.json" {
		t.Fatalf("requested %q", gotPath)
	}
}
