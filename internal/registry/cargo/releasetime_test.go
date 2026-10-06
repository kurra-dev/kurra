package cargo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	cases := []struct {
		name   string
		art    registry.Artifact
		want   string
		wantOK bool
	}{
		{"crate download", registry.Artifact{Name: "serde", Version: "1.0.200"}, "1.0.200", true},
		{"index file", registry.Artifact{Name: "serde"}, "", false},
		{"config", registry.Artifact{Path: ConfigPath}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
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
	cases := []struct {
		name    string
		status  int
		body    string
		want    map[string]time.Time
		wantErr bool
	}{
		{
			name:   "with pubtime",
			status: 200,
			body: `{"name":"serde","vers":"1.0.0","yanked":false,"pubtime":"2026-07-18T23:05:13Z"}` + "\n" +
				`{"name":"serde","vers":"1.0.1","yanked":false,"pubtime":"2026-07-19T01:00:00Z"}` + "\n",
			want: map[string]time.Time{"1.0.0": ts("2026-07-18T23:05:13Z"), "1.0.1": ts("2026-07-19T01:00:00Z")},
		},
		{
			name:   "without pubtime is omitted",
			status: 200,
			body: `{"name":"serde","vers":"0.9.0","yanked":false}` + "\n" +
				`{"name":"serde","vers":"1.0.0","yanked":false,"pubtime":"2026-07-18T23:05:13Z"}`,
			want: map[string]time.Time{"1.0.0": ts("2026-07-18T23:05:13Z")},
		},
		{
			name:   "yanked still included",
			status: 200,
			body:   `{"name":"serde","vers":"1.0.0","yanked":true,"pubtime":"2026-07-18T23:05:13Z"}` + "\n",
			want:   map[string]time.Time{"1.0.0": ts("2026-07-18T23:05:13Z")},
		},
		{
			name:   "garbled and blank lines ignored",
			status: 200,
			body: `{"name":"serde","vers":"1.0.0","pubtime":"2026-07-18T23:05:13Z"}` + "\n\n" +
				`{not json` + "\n" +
				`{"name":"serde","vers":"1.0.1","pubtime":"yesterday"}` + "\n" +
				`{"name":"serde","vers":"1.0.2","pubtime":"2026-07-20T00:00:00Z"}` + "\n",
			want: map[string]time.Time{"1.0.0": ts("2026-07-18T23:05:13Z"), "1.0.2": ts("2026-07-20T00:00:00Z")},
		},
		{name: "empty body", status: 200, body: "", want: map[string]time.Time{}},
		{name: "not found", status: 404, body: "nope", wantErr: true},
		{name: "server error", status: 500, body: "boom", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "serde", Version: "1.0.0"}, nil)
			if gotPath != "/"+IndexPath("serde") {
				t.Errorf("upstream path = %q", gotPath)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ReleaseTimes: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for k, w := range tc.want {
				if g, ok := got[k]; !ok || !g.Equal(w) {
					t.Errorf("version %s = %v (present %v), want %v", k, g, ok, w)
				}
			}
		})
	}
}
