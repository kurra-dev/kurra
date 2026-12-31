package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// These ecosystems' registries publish no ranking of their own, so their lists
// come from public datasets built for the purpose.
func init() {
	sources["pypi"] = source{
		Description: "top-pypi-packages by Hugo van Kemenade, the 15,000 PyPI projects with the most downloads in 30 days (https://hugovk.github.io/top-pypi-packages/)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			var r struct {
				Rows []struct {
					Project   string `json:"project"`
					Downloads int64  `json:"download_count"`
				} `json:"rows"`
			}
			if err := c.getJSON(ctx, c.base("https://hugovk.github.io")+"/top-pypi-packages/top-pypi-packages.min.json", &r); err != nil {
				return nil, err
			}
			out := make([]ranked, 0, len(r.Rows))
			for _, x := range r.Rows {
				out = append(out, ranked{x.Project, x.Downloads})
			}
			return window(out, from, n), nil
		},
	}

	sources["npm"] = source{
		Description: "npm-high-impact by Titus Wormer, npm packages that are downloaded 1,000,000 times a week or depended on by 500 packages, most downloaded first (https://github.com/wooorm/npm-high-impact, MIT)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			body, err := c.get(ctx, c.base("https://raw.githubusercontent.com")+"/wooorm/npm-high-impact/main/lib/top.js")
			if err != nil {
				return nil, err
			}
			var out []ranked
			for _, m := range npmTopEntry.FindAllStringSubmatch(string(body), -1) {
				out = append(out, ranked{Name: m[1]})
			}
			if len(out) == 0 {
				return nil, fmt.Errorf("no package names in the npm-high-impact list; its format may have changed")
			}
			return window(out, from, n), nil
		},
	}

	sources["rubygems"] = ecosystems("rubygems.org", "downloads", "RubyGems gems by total downloads")
	sources["maven"] = ecosystems("repo1.maven.org", "dependent_repos_count", "Maven Central artifacts by the number of repositories that depend on them")
	sources["go"] = ecosystems("proxy.golang.org", "dependent_repos_count", "Go modules by the number of repositories that depend on them")
}

// npmTopEntry matches a quoted package name on its own line of npm-high-impact's list.
var npmTopEntry = regexp.MustCompile(`(?m)^\s+'([^']+)',?\s*$`)

// window is ranks from+1 to from+n of list.
func window(list []ranked, from, n int) []ranked {
	if from >= len(list) {
		return nil
	}
	list = list[from:]
	if len(list) > n {
		list = list[:n]
	}
	return list
}

// ecosystems is a source that ranks a registry's packages by field through the
// ecosyste.ms packages API (https://packages.ecosyste.ms, data under CC BY-SA 4.0).
func ecosystems(registry, field, what string) source {
	return source{
		Description: what + ", from ecosyste.ms (https://packages.ecosyste.ms/registries/" + registry + ", CC BY-SA 4.0)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			return paged(from, n, 100, func(page int) ([]ranked, error) {
				var r []map[string]any
				u := fmt.Sprintf("%s/api/v1/registries/%s/packages?sort=%s&order=desc&per_page=100&page=%d", c.base("https://packages.ecosyste.ms"), registry, field, page+1)
				if err := c.getJSON(ctx, u, &r); err != nil {
					return nil, err
				}
				out := make([]ranked, 0, len(r))
				for _, p := range r {
					name, _ := p["name"].(string)
					weight, _ := p[field].(float64)
					if strings.TrimSpace(name) != "" {
						out = append(out, ranked{name, int64(weight)})
					}
				}
				return out, nil
			})
		},
	}
}
