package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Homebrew publishes its own install analytics. Only homebrew/core formulae
// are kept: a third-party tap's formula is named "owner/tap/name", and kurra
// serves none.
func init() {
	sources["homebrew"] = source{
		Description: "Homebrew's analytics, homebrew/core formulae by installs on request in 365 days (https://formulae.brew.sh/api/analytics/install-on-request/365d.json)",
		List: func(ctx context.Context, c *client, from, n int) ([]ranked, error) {
			var r struct {
				Items []struct {
					Formula string `json:"formula"`
					Count   string `json:"count"`
				} `json:"items"`
			}
			if err := c.getJSON(ctx, c.base("https://formulae.brew.sh")+"/api/analytics/install-on-request/365d.json", &r); err != nil {
				return nil, err
			}
			out := make([]ranked, 0, len(r.Items))
			for _, x := range r.Items {
				if x.Formula == "" || strings.Contains(x.Formula, "/") {
					continue
				}
				count, err := strconv.ParseInt(strings.ReplaceAll(x.Count, ",", ""), 10, 64)
				if err != nil {
					return nil, fmt.Errorf("homebrew analytics: count %q of %s: %w", x.Count, x.Formula, err)
				}
				out = append(out, ranked{x.Formula, count})
			}
			if len(out) == 0 {
				return nil, fmt.Errorf("no formulae in Homebrew's analytics; its format may have changed")
			}
			return window(out, from, n), nil
		},
	}
}
