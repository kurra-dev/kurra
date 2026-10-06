package npm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	tests := []struct {
		name   string
		art    registry.Artifact
		want   string
		wantOK bool
	}{
		{"plain", registry.Artifact{Name: "left-pad", Path: "left-pad-1.3.0.tgz"}, "1.3.0", true},
		{"full path", registry.Artifact{Name: "left-pad", Path: "left-pad/-/left-pad-1.3.0.tgz"}, "1.3.0", true},
		{"scoped", registry.Artifact{Name: "@babel/core", Path: "core-7.24.0.tgz"}, "7.24.0", true},
		{"scoped full path", registry.Artifact{Name: "@babel/core", Path: "@babel/core/-/core-7.24.0.tgz"}, "7.24.0", true},
		{"prerelease", registry.Artifact{Name: "left-pad", Path: "left-pad-1.0.0-beta.1.tgz"}, "1.0.0-beta.1", true},
		{"build metadata", registry.Artifact{Name: "pkg", Path: "pkg-1.0.0-rc.1+build.5.tgz"}, "1.0.0-rc.1+build.5", true},
		{"dashed name", registry.Artifact{Name: "a-b-c", Path: "a-b-c-2.0.0.tgz"}, "2.0.0", true},
		{"not a tarball", registry.Artifact{Name: "left-pad", Path: "left-pad"}, "", false},
		{"empty path", registry.Artifact{Name: "left-pad"}, "", false},
		{"wrong prefix", registry.Artifact{Name: "left-pad", Path: "other-1.0.0.tgz"}, "", false},
		{"no version", registry.Artifact{Name: "left-pad", Path: "left-pad-.tgz"}, "", false},
	}
	a := New()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tt.art)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestReleaseTimes(t *testing.T) {
	ts := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tests := []struct {
		name     string
		art      registry.Artifact
		status   int
		body     string
		wantPath string
		want     map[string]time.Time
		wantErr  bool
	}{
		{
			name:     "normal",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body: `{"name":"left-pad","time":{"created":"2014-03-14T09:09:20.762Z","modified":"2021-06-01T00:00:00.000Z",
				"0.0.0":"2014-03-14T09:09:20.762Z","1.3.0":"2018-04-10T01:39:31.371Z"}}`,
			want: map[string]time.Time{
				"0.0.0": ts("2014-03-14T09:09:20.762Z"),
				"1.3.0": ts("2018-04-10T01:39:31.371Z"),
			},
		},
		{
			name:     "scoped",
			art:      registry.Artifact{Name: "@babel/core", Version: "ignored"},
			status:   200,
			wantPath: "/@babel/core",
			body:     `{"time":{"created":"2014-10-01T00:00:00Z","7.0.0":"2018-08-27T21:43:00.000Z"}}`,
			want:     map[string]time.Time{"7.0.0": ts("2018-08-27T21:43:00.000Z")},
		},
		{
			name:     "prerelease names",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body:     `{"time":{"1.0.0-beta.1":"2020-01-01T00:00:00.000Z","1.0.0+build.5":"2020-02-01T00:00:00.000Z"}}`,
			want: map[string]time.Time{
				"1.0.0-beta.1":  ts("2020-01-01T00:00:00Z"),
				"1.0.0+build.5": ts("2020-02-01T00:00:00Z"),
			},
		},
		{
			name:     "unparseable entries skipped",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body:     `{"time":{"1.0.0":"not a time","1.1.0":"2020-01-01T00:00:00Z"}}`,
			want:     map[string]time.Time{"1.1.0": ts("2020-01-01T00:00:00Z")},
		},
		{
			name:     "missing time",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body:     `{"name":"left-pad"}`,
			want:     map[string]time.Time{},
		},
		{
			name:     "garbled time",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body:     `{"time":["a","b"]}`,
			wantErr:  true,
		},
		{
			name:     "garbled json",
			art:      registry.Artifact{Name: "left-pad"},
			status:   200,
			wantPath: "/left-pad",
			body:     `{not json`,
			wantErr:  true,
		},
		{
			name:     "non-200",
			art:      registry.Artifact{Name: "left-pad"},
			status:   404,
			wantPath: "/left-pad",
			body:     `{"error":"Not found"}`,
			wantErr:  true,
		},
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

			a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
			got, err := a.ReleaseTimes(context.Background(), tt.art, nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if gotPath != tt.wantPath {
				t.Fatalf("upstream path = %q, want %q", gotPath, tt.wantPath)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, w := range tt.want {
				if g, ok := got[k]; !ok || !g.Equal(w) {
					t.Fatalf("times[%q] = %v (present %v), want %v", k, g, ok, w)
				}
			}
		})
	}
}

func TestReleaseTimes_MetadataCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"time":{"1.0.0":"2020-01-01T00:00:00Z"}}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client(), MaxMetadataBytes: 8}
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "left-pad"}, nil); err == nil {
		t.Fatal("expected an error when the packument exceeds the metadata cap")
	}
}
