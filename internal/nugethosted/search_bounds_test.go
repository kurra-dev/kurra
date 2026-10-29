package nugethosted_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
)

type searchBody struct {
	TotalHits int `json:"totalHits"`
	Data      []struct {
		PackageID string `json:"id"`
		Version   string `json:"version"`
		Versions  []struct {
			Version string `json:"version"`
		} `json:"versions"`
	} `json:"data"`
}

func search(h http.Handler, target string) (searchBody, error) {
	status, _, body := hostedbench.Get(h, target, nil)
	if status != http.StatusOK {
		return searchBody{}, fmt.Errorf("GET %s = %d: %s", target, status, body)
	}
	var out searchBody
	if err := json.Unmarshal(body, &out); err != nil {
		return searchBody{}, fmt.Errorf("GET %s: %v", target, err)
	}
	return out, nil
}

func decodeSearch(t *testing.T, h http.Handler, target string) searchBody {
	t.Helper()
	out, err := search(h, target)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A page is at most 1,000 packages and starts at most 3,000 in, as on
// nuget.org, and the database work of a request does not grow with the
// registry: a fixed number of statements, whatever the page.
func TestSearchBounds(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.NuGet, "bounds", nil)
	seedBulk(t, f, reg, 3_100)
	h := &nugethosted.Handler{Store: nugetpackagepg.New(f.DB)}
	router := hostedbench.Router(func(c *gin.Context) {
		if c.Request.URL.Path == "/autocomplete" {
			h.ServeAutocomplete(c, reg)
			return
		}
		h.ServeSearch(c, reg, "https://kurra.example.com/nuget/bounds")
	})

	got := decodeSearch(t, router, "/query?take=5000")
	if got.TotalHits != 3_100 || len(got.Data) != 1_000 || got.Data[0].PackageID != "Bench.Package000001" {
		t.Fatalf("take=5000: totalHits %d, %d results", got.TotalHits, len(got.Data))
	}
	got = decodeSearch(t, router, "/query?skip=99999&take=1000")
	if got.TotalHits != 3_100 || len(got.Data) != 100 || got.Data[0].PackageID != "Bench.Package003001" {
		t.Fatalf("skip=99999: totalHits %d, %d results, want the last 100 after the 3,000 skip cap", got.TotalHits, len(got.Data))
	}
	for _, target := range []string{"/query?take=1000&prerelease=true&semVerLevel=2.0.0", "/query?q=package0001", "/autocomplete?take=1000"} {
		f.Queries.Reset()
		if status, _, body := hostedbench.Get(router, target, nil); status != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", target, status, body)
		}
		if n := f.Queries.Load(); n > 5 {
			t.Errorf("GET %s ran %d statements, want at most 5", target, n)
		}
	}
}

// Searches running while packages are pushed see each push whole or not at
// all: every response is consistent with itself.
func TestSearchDuringPublish(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.NuGet, "concurrent", nil)
	seedBulk(t, f, reg, 50)
	store := nugetpackagepg.New(f.DB)
	h := &nugethosted.Handler{Store: store}
	router := hostedbench.Router(func(c *gin.Context) { h.ServeSearch(c, reg, "https://kurra.example.com/nuget/concurrent") })

	const pushes = 20
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(done)
		for i := range pushes {
			id := fmt.Sprintf("Zeta.Pushed%03d", i)
			for _, version := range []string{"1.0.0", "2.0.0"} {
				v := nugetpackage.Version{Version: version, VersionKey: version, Metadata: nugetpackage.Metadata{Description: id},
					ContentDigest: fmt.Sprintf("%064d", i), PackageHash: "aGFzaA==", SizeBytes: 1, NuspecXML: "<package/>"}
				if _, _, err := store.PublishVersion(context.Background(), reg.TenantID, reg.ID, id, v, func(context.Context) error { return nil }); err != nil {
					t.Errorf("push %s %s: %v", id, version, err)
					return
				}
			}
		}
	})
	for range 4 {
		wg.Go(func() {
			last := 0
			for {
				select {
				case <-done:
					return
				default:
				}
				got, err := search(router, "/query?skip=40&take=100")
				if err != nil {
					t.Error(err)
					return
				}
				if got.TotalHits < last || got.TotalHits < 50 || got.TotalHits > 50+pushes {
					t.Errorf("totalHits %d after %d", got.TotalHits, last)
					return
				}
				last = got.TotalHits
				if len(got.Data) != got.TotalHits-40 {
					t.Errorf("%d results of a total of %d past 40", len(got.Data), got.TotalHits)
					return
				}
				for _, d := range got.Data {
					if len(d.Versions) == 0 || d.Versions[len(d.Versions)-1].Version != d.Version {
						t.Errorf("result %s shows version %s of %v", d.PackageID, d.Version, d.Versions)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	if got := decodeSearch(t, router, "/query?q=zeta&take=100"); got.TotalHits != pushes {
		t.Fatalf("after the pushes: totalHits %d, want %d", got.TotalHits, pushes)
	}
}
