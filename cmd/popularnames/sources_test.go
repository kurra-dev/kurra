package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// stub serves handler and points the client's default host at it.
func stub(t *testing.T, host string, handler http.HandlerFunc) *client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := newClient()
	c.pause, c.retry = 0, 0
	c.bases[host] = srv.URL
	return c
}

func names(r []ranked) []string {
	out := make([]string, 0, len(r))
	for _, x := range r {
		out = append(out, x.Name)
	}
	return out
}

func TestPaged_SkipsToFromAndStopsOnAShortPage(t *testing.T) {
	calls := 0
	fetch := func(page int) ([]ranked, error) {
		calls++
		if page == 3 {
			return []ranked{{Name: "p3a"}}, nil // short: the list ends here
		}
		return []ranked{{Name: fmt.Sprintf("p%da", page)}, {Name: fmt.Sprintf("p%db", page)}}, nil
	}
	got, err := paged(3, 10, 2, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"p1b", "p2a", "p2b", "p3a"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
	if calls != 3 {
		t.Errorf("fetched %d pages, want 3 (pages 1 to 3)", calls)
	}

	got, err = paged(0, 3, 2, func(page int) ([]ranked, error) {
		return []ranked{{Name: fmt.Sprint(page, "a")}, {Name: fmt.Sprint(page, "b")}}, nil
	})
	if err != nil || len(got) != 3 {
		t.Errorf("paged(0, 3, 2) = %v, %v, want 3 names", names(got), err)
	}
}

func TestCargoSource(t *testing.T) {
	c := stub(t, "https://crates.io", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/crates" || r.URL.Query().Get("sort") != "downloads" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("crates.io requires a User-Agent")
		}
		fmt.Fprintf(w, `{"crates":[{"name":"serde","downloads":9},{"name":"syn","downloads":8}]}`)
	})
	got, err := sources["cargo"].List(context.Background(), c, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"serde", "syn"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
}

func TestTerraformSource_MergesProvidersAndModulesByDownloads(t *testing.T) {
	c := stub(t, "https://registry.terraform.io", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/providers"):
			fmt.Fprint(w, `{"data":[{"attributes":{"full-name":"hashicorp/aws","downloads":900}},{"attributes":{"full-name":"hashicorp/null","downloads":100}}]}`)
		case strings.HasPrefix(r.URL.Path, "/v2/modules"):
			fmt.Fprint(w, `{"data":[{"attributes":{"full-name":"terraform-aws-modules/vpc/aws","downloads":500}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	got, err := sources["terraform"].List(context.Background(), c, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"hashicorp/aws", "terraform-aws-modules/vpc/aws", "hashicorp/null"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
}

func TestDockerSource_MergesQueriesByPullCountAndKeepsTheBestOfARepeat(t *testing.T) {
	queries := map[string]bool{}
	c := stub(t, "https://hub.docker.com", func(w http.ResponseWriter, r *http.Request) {
		queries[r.URL.Query().Get("query")] = true
		if r.URL.Query().Get("ordering") != "-pull_count" {
			t.Errorf("not ordered by pull count: %s", r.URL)
		}
		fmt.Fprint(w, `{"results":[{"repo_name":"nginx","pull_count":300},{"repo_name":"acme/api","pull_count":5}]}`)
	})
	got, err := sources["docker"].List(context.Background(), c, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"nginx", "acme/api"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
	if len(queries) != 36 {
		t.Errorf("ran %d distinct queries, want 36 (a to z, 0 to 9)", len(queries))
	}
}

// Anonymous search stops answering after its last page; that ends a query.
func TestDockerSource_AForbiddenPageEndsTheQuery(t *testing.T) {
	c := stub(t, "https://hub.docker.com", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var b strings.Builder
		b.WriteString(`{"results":[`)
		for i := 0; i < 100; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"repo_name":"img%d","pull_count":%d}`, i, 1000-i)
		}
		b.WriteString(`]}`)
		fmt.Fprint(w, b.String())
	})
	got, err := sources["docker"].List(context.Background(), c, 0, 500)
	if err != nil {
		t.Fatalf("a 403 after page 1 should end the query, got %v", err)
	}
	if len(got) != 100 {
		t.Errorf("got %d names, want the 100 of page 1", len(got))
	}
}

func TestHelmSource_OneEntryPerChartNameAndNoUnstarredCharts(t *testing.T) {
	c := stub(t, "https://artifacthub.io", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"packages":[{"name":"nginx","stars":90},{"name":"NGINX","stars":80},{"name":"redis","stars":70},{"name":"unloved","stars":0}]}`)
	})
	got, err := sources["helm"].List(context.Background(), c, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"nginx", "redis"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
}

func TestGetJSON_RetriesAThrottledRequest(t *testing.T) {
	hits := 0
	c := stub(t, "x", func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	})
	var v struct{ OK bool }
	if err := c.getJSON(context.Background(), c.bases["x"], &v); err != nil || !v.OK {
		t.Errorf("getJSON = %+v, %v after %d requests", v, err, hits)
	}
}

func TestClean_DropsRepeatsOfTheSameNormalizedName(t *testing.T) {
	got := clean("pypi", []ranked{{Name: "Typing_Extensions"}, {Name: "typing-extensions"}, {Name: " "}, {Name: "requests"}})
	if want := []string{"Typing_Extensions", "requests"}; !reflect.DeepEqual(got, want) {
		t.Errorf("clean = %v, want %v", got, want)
	}
}
