package main

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestPyPISource_SlicesTheRanking(t *testing.T) {
	c := stub(t, "https://hugovk.github.io", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"last_update":"2026-10-01","rows":[{"project":"boto3","download_count":3},{"project":"packaging","download_count":2},{"project":"six","download_count":1}]}`)
	})
	got, err := sources["pypi"].List(context.Background(), c, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"packaging", "six"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
}

func TestNPMSource_ReadsTheNamesOfTheList(t *testing.T) {
	c := stub(t, "https://raw.githubusercontent.com", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "export const top = [\n  'semver',\n  '@babel/core',\n  'left-pad'\n]\n")
	})
	got, err := sources["npm"].List(context.Background(), c, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"semver", "@babel/core"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("names = %v, want %v", names(got), want)
	}
}

// A list whose format changes is an error, not an empty snapshot.
func TestNPMSource_AnUnreadableListIsAnError(t *testing.T) {
	c := stub(t, "https://raw.githubusercontent.com", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{}")
	})
	if _, err := sources["npm"].List(context.Background(), c, 0, 10); err == nil {
		t.Error("no error for a list with no names in it")
	}
}

func TestEcosystemsSources_AskForTheRegistryAndTheFieldItRanksBy(t *testing.T) {
	for ecosystem, tc := range map[string]struct{ registry, field string }{
		"rubygems": {"rubygems.org", "downloads"},
		"maven":    {"repo1.maven.org", "dependent_repos_count"},
		"go":       {"proxy.golang.org", "dependent_repos_count"},
	} {
		t.Run(ecosystem, func(t *testing.T) {
			c := stub(t, "https://packages.ecosyste.ms", func(w http.ResponseWriter, r *http.Request) {
				want := "/api/v1/registries/" + tc.registry + "/packages"
				if r.URL.Path != want || r.URL.Query().Get("sort") != tc.field || r.URL.Query().Get("order") != "desc" {
					t.Errorf("request %s, want %s sorted by %s descending", r.URL, want, tc.field)
				}
				fmt.Fprintf(w, `[{"name":"first","%[1]s":9},{"name":" ","%[1]s":8},{"name":"second","%[1]s":7}]`, tc.field)
			})
			got, err := sources[ecosystem].List(context.Background(), c, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{"first", "second"}; !reflect.DeepEqual(names(got), want) {
				t.Errorf("names = %v, want %v", names(got), want)
			}
			if got[0].Weight != 9 {
				t.Errorf("weight = %d, want 9", got[0].Weight)
			}
		})
	}
}

func TestWindow(t *testing.T) {
	list := []ranked{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	for _, tc := range []struct {
		from, n int
		want    []string
	}{{0, 2, []string{"a", "b"}}, {1, 5, []string{"b", "c"}}, {3, 1, nil}, {9, 1, nil}} {
		if got := names(window(list, tc.from, tc.n)); !(len(got) == 0 && len(tc.want) == 0) && !reflect.DeepEqual(got, tc.want) {
			t.Errorf("window(%d, %d) = %v, want %v", tc.from, tc.n, got, tc.want)
		}
	}
}
