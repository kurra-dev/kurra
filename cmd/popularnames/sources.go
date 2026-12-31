package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// ranked is a package name with the figure its source ranks it by.
type ranked struct {
	Name   string
	Weight int64
}

// source lists an ecosystem's most popular package names, best first.
type source struct {
	// Description says where the list comes from and how it is ranked, for the
	// header of the file.
	Description string
	// Max is how many ranks the source can list at all (0: no known limit).
	Max int
	// List returns the names ranked from+1 to from+n, fewer when the source
	// has fewer.
	List func(ctx context.Context, c *client, from, n int) ([]ranked, error)
}

// client is an HTTP client that paces its requests and retries a throttled one.
type client struct {
	http  *http.Client
	agent string
	pause time.Duration
	// retry is the wait before the first retry; each further one waits longer.
	retry time.Duration
	last  time.Time
	// bases maps a source's default host to another, for tests.
	bases map[string]string
}

func newClient() *client {
	return &client{
		http:  &http.Client{Timeout: 60 * time.Second},
		agent: "kurra-popular-names/1.0 (+https://github.com/kurra-dev/kurra)",
		pause: time.Second,
		retry: 5 * time.Second,
		bases: map[string]string{},
	}
}

func (c *client) base(def string) string {
	if b, ok := c.bases[def]; ok {
		return b
	}
	return def
}

// statusError is a response that is not a success and is not worth retrying.
type statusError struct {
	url, status string
	code        int
}

func (e *statusError) Error() string { return e.url + ": " + e.status }

// getJSON GETs u and decodes the JSON body into v.
func (c *client) getJSON(ctx context.Context, u string, v any) error {
	body, err := c.get(ctx, u)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s: %w", u, err)
	}
	return nil
}

// get GETs u and returns the body, retrying a throttled or failing request.
func (c *client) get(ctx context.Context, u string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if wait := c.pause - time.Since(c.last); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		c.last = time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", c.agent)
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
		} else {
			body, rerr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
			_ = resp.Body.Close()
			switch {
			case rerr != nil:
				lastErr = rerr
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				lastErr = fmt.Errorf("%s: %s", u, resp.Status)
			case resp.StatusCode != http.StatusOK:
				return nil, &statusError{url: u, code: resp.StatusCode, status: resp.Status}
			default:
				return body, nil
			}
		}
		select {
		case <-time.After(time.Duration(attempt+1) * c.retry):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

// paged lists ranks from+1 to from+n of a source that serves them in pages of
// pageSize, through fetch(page, pageSize) for 0-based page numbers. A page that
// comes back short ends the list.
func paged(from, n, pageSize int, fetch func(page int) ([]ranked, error)) ([]ranked, error) {
	var out []ranked
	for page := from / pageSize; len(out) < n; page++ {
		got, err := fetch(page)
		if err != nil {
			return nil, err
		}
		skip := 0
		if page == from/pageSize {
			skip = from % pageSize
		}
		if skip < len(got) {
			out = append(out, got[skip:]...)
		}
		if len(got) < pageSize {
			break
		}
	}
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

var sources = map[string]source{
	"cargo": {
		Description: "crates.io, by total downloads (https://crates.io/api/v1/crates?sort=downloads)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			return paged(from, n, 100, func(page int) ([]ranked, error) {
				var r struct {
					Crates []struct {
						Name      string `json:"name"`
						Downloads int64  `json:"downloads"`
					} `json:"crates"`
				}
				u := fmt.Sprintf("%s/api/v1/crates?sort=downloads&per_page=100&page=%d", c.base("https://crates.io"), page+1)
				if err := c.getJSON(ctx, u, &r); err != nil {
					return nil, err
				}
				out := make([]ranked, 0, len(r.Crates))
				for _, x := range r.Crates {
					out = append(out, ranked{x.Name, x.Downloads})
				}
				return out, nil
			})
		},
	},
	"composer": {
		Description: "Packagist, by downloads (https://packagist.org/explore/popular.json)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			return paged(from, n, 100, func(page int) ([]ranked, error) {
				var r struct {
					Packages []struct {
						Name      string `json:"name"`
						Downloads int64  `json:"downloads"`
					} `json:"packages"`
				}
				u := fmt.Sprintf("%s/explore/popular.json?per_page=100&page=%d", c.base("https://packagist.org"), page+1)
				if err := c.getJSON(ctx, u, &r); err != nil {
					return nil, err
				}
				out := make([]ranked, 0, len(r.Packages))
				for _, x := range r.Packages {
					out = append(out, ranked{x.Name, x.Downloads})
				}
				return out, nil
			})
		},
	},
	"nuget": {
		Description: "NuGet search, by total downloads, stable releases (https://azuresearch-usnc.nuget.org/query?sortBy=totalDownloads)",
		// The search service lists no further than this.
		Max: 3100,
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			return paged(from, n, 100, func(page int) ([]ranked, error) {
				var r struct {
					Data []struct {
						ID             string `json:"id"`
						TotalDownloads int64  `json:"totalDownloads"`
					} `json:"data"`
				}
				u := fmt.Sprintf("%s/query?take=100&skip=%d&sortBy=totalDownloads&prerelease=false", c.base("https://azuresearch-usnc.nuget.org"), page*100)
				if err := c.getJSON(ctx, u, &r); err != nil {
					return nil, err
				}
				out := make([]ranked, 0, len(r.Data))
				for _, x := range r.Data {
					out = append(out, ranked{x.ID, x.TotalDownloads})
				}
				return out, nil
			})
		},
	},
	"docker": {
		Description: "Docker Hub repositories by pull count: the most pulled that its search lists for each single-letter and digit query, merged (https://hub.docker.com/v2/search/repositories/?ordering=-pull_count)",
		// Anonymous search lists two pages of 100 for a query, so the list is
		// what 36 such queries reach; the most pulled repositories are among them.
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			best := map[string]int64{}
			for _, q := range "abcdefghijklmnopqrstuvwxyz0123456789" {
				for page := 1; page <= 4; page++ {
					var r struct {
						Results []struct {
							Name      string `json:"repo_name"`
							PullCount int64  `json:"pull_count"`
						} `json:"results"`
					}
					u := fmt.Sprintf("%s/v2/search/repositories/?query=%c&page_size=100&page=%d&ordering=-pull_count", c.base("https://hub.docker.com"), q, page)
					if err := c.getJSON(ctx, u, &r); err != nil {
						// Past the pages anonymous search lists it answers 403.
						var se *statusError
						if page > 1 && errors.As(err, &se) && se.code == http.StatusForbidden {
							break
						}
						return nil, err
					}
					for _, x := range r.Results {
						best[x.Name] = x.PullCount
					}
					if len(r.Results) < 100 {
						break
					}
				}
			}
			all := make([]ranked, 0, len(best))
			for name, pulls := range best {
				all = append(all, ranked{name, pulls})
			}
			sort.Slice(all, func(i, j int) bool {
				if all[i].Weight != all[j].Weight {
					return all[i].Weight > all[j].Weight
				}
				return all[i].Name < all[j].Name
			})
			if from >= len(all) {
				return nil, nil
			}
			all = all[from:]
			if len(all) > n {
				all = all[:n]
			}
			return all, nil
		},
	},
	"helm": {
		Description: "Artifact Hub charts, by stars (https://artifacthub.io/api/v1/packages/search?kind=0&sort=stars), starred charts only, one entry per chart name",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			// A chart name repeats across repositories, so ranks are over the
			// names, not over the search's rows: read until n distinct names.
			// Artifact Hub throttles quickly.
			c.pause = 3 * time.Second
			seen := map[string]bool{}
			var out []ranked
			for offset := 0; len(out) < from+n; offset += 60 {
				var r struct {
					Packages []struct {
						Name  string `json:"name"`
						Stars int64  `json:"stars"`
					} `json:"packages"`
				}
				u := fmt.Sprintf("%s/api/v1/packages/search?kind=0&sort=stars&limit=60&offset=%d", c.base("https://artifacthub.io"), offset)
				if err := c.getJSON(ctx, u, &r); err != nil {
					return nil, err
				}
				for _, x := range r.Packages {
					if x.Stars <= 0 {
						offset = -60 // the rest has no stars: stop
						break
					}
					key := strings.ToLower(x.Name)
					if !seen[key] {
						seen[key] = true
						out = append(out, ranked{x.Name, x.Stars})
					}
				}
				if offset < 0 || len(r.Packages) < 60 {
					break
				}
			}
			if from >= len(out) {
				return nil, nil
			}
			out = out[from:]
			if len(out) > n {
				out = out[:n]
			}
			return out, nil
		},
	},
	"terraform": {
		Description: "Terraform Registry providers and modules, merged by downloads (https://registry.terraform.io/v2/providers and /v2/modules, sort=-downloads)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			// Providers and modules rank on one downloads scale, so take the best
			// from+n of each and merge them.
			list := func(kind string) ([]ranked, error) {
				return paged(0, from+n, 100, func(page int) ([]ranked, error) {
					var r struct {
						Data []struct {
							Attributes struct {
								FullName  string `json:"full-name"`
								Downloads int64  `json:"downloads"`
							} `json:"attributes"`
						} `json:"data"`
					}
					u := fmt.Sprintf("%s/v2/%s?sort=-downloads&page%%5Bsize%%5D=100&page%%5Bnumber%%5D=%d", c.base("https://registry.terraform.io"), kind, page+1)
					if err := c.getJSON(ctx, u, &r); err != nil {
						return nil, err
					}
					out := make([]ranked, 0, len(r.Data))
					for _, x := range r.Data {
						out = append(out, ranked{x.Attributes.FullName, x.Attributes.Downloads})
					}
					return out, nil
				})
			}
			providers, err := list("providers")
			if err != nil {
				return nil, err
			}
			modules, err := list("modules")
			if err != nil {
				return nil, err
			}
			all := append(providers, modules...)
			sort.SliceStable(all, func(i, j int) bool { return all[i].Weight > all[j].Weight })
			if from >= len(all) {
				return nil, nil
			}
			all = all[from:]
			if len(all) > n {
				all = all[:n]
			}
			return all, nil
		},
	},
}
