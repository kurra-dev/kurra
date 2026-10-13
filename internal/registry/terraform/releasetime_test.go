package terraform

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func releaseAdapter(t *testing.T, handler http.HandlerFunc) *Adapter {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL, srv.Client()).WithServices(srv.URL+"/v1/providers", srv.URL+"/v1/modules")
}

func TestReleaseVersion(t *testing.T) {
	a := New()
	const zip = "https://releases.example.com/terraform-provider-random_3.6.0_linux_amd64.zip"
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want string
		ok   bool
	}{
		"provider archive": {registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.6.0", Path: zip}, "3.6.0", true},
		"module archive":   {registry.Artifact{Name: ModuleName("ns", "vpc", "aws"), Version: "5.0.0", Path: "https://example.com/vpc.zip"}, "5.0.0", true},
		"version list":     {registry.Artifact{Name: ProviderName("hashicorp", "random"), Path: VersionsPath}, "", false},
		"download meta":    {registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.6.0", Path: "download/linux/amd64"}, "", false},
		"module download":  {registry.Artifact{Name: ModuleName("ns", "vpc", "aws"), Version: "5.0.0", Path: ModuleDownloadPath}, "", false},
		"discovery":        {registry.Artifact{Path: DiscoveryPath}, "", false},
		"no version":       {registry.Artifact{Name: ProviderName("hashicorp", "random"), Path: zip}, "", false},
		"not a package":    {registry.Artifact{Name: "other", Version: "1", Path: zip}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes_ProviderAndModuleVersionDocuments(t *testing.T) {
	a := releaseAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/providers/hashicorp/random/3.6.0":
			fmt.Fprint(w, `{"version":"3.6.0","published_at":"2023-12-04T14:00:32Z"}`)
		case "/v1/modules/ns/vpc/aws/5.0.0":
			fmt.Fprint(w, `{"version":"5.0.0","published_at":"2025-06-19T11:07:27.949303Z"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want time.Time
	}{
		"provider": {registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.6.0"}, time.Date(2023, 12, 4, 14, 0, 32, 0, time.UTC)},
		"module":   {registry.Artifact{Name: ModuleName("ns", "vpc", "aws"), Version: "5.0.0"}, time.Date(2025, 6, 19, 11, 7, 27, 949303000, time.UTC)},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := a.ReleaseTimes(context.Background(), tc.art, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[tc.art.Version].Equal(tc.want) {
				t.Errorf("times = %v, want only %s at %s", got, tc.art.Version, tc.want)
			}
		})
	}
}

// A registry that states no time, or does not know the version, gives none: the
// policy then decides by its setting for an unknown age.
func TestReleaseTimes_NoTimeStated(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"field absent":  func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"3.6.0"}`) },
		"unparseable":   func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"published_at":"yesterday"}`) },
		"unknown":       func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"the zero time": func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"published_at":"0001-01-01T00:00:00Z"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			a := releaseAdapter(t, handler)
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.6.0"}, nil)
			if err != nil || len(got) != 0 {
				t.Errorf("times = %v, %v, want none", got, err)
			}
		})
	}
}

func TestReleaseTimes_Errors(t *testing.T) {
	failing := releaseAdapter(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	art := registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "3.6.0"}
	if _, err := failing.ReleaseTimes(context.Background(), art, nil); err == nil {
		t.Error("a failing upstream is not an answer: want an error")
	}
	if _, err := failing.ReleaseTimes(context.Background(), registry.Artifact{Name: ProviderName("hashicorp", "random"), Version: "../x"}, nil); err == nil {
		t.Error("a version that is not a path segment must not reach the upstream URL")
	}
	noService := NewForUpstream("https://registry.example.com", nil)
	if _, err := noService.ReleaseTimes(context.Background(), art, nil); err == nil {
		t.Error("a registry without a provider service has no times")
	}
}
