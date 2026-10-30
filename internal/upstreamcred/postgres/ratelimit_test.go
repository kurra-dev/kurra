package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

func TestRateLimitRoundTrip(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	want := upstreamcred.RateLimit{RequestsPerSecond: 2.5, Burst: 5}
	c, err := e.cred.Create(ctx, tenantID, upstreamcred.New{
		Name: "limited", Scheme: upstreamcred.SchemeBearer, Secret: "s3cret",
		AllowedUpstreams: []string{testUpstream}, UpstreamRateLimit: &want,
	})
	if err != nil || c.UpstreamRateLimit == nil || *c.UpstreamRateLimit != want {
		t.Fatalf("Create: %+v, %v", c.UpstreamRateLimit, err)
	}
	if got, err := e.cred.Get(ctx, tenantID, c.ID); err != nil || got.UpstreamRateLimit == nil || *got.UpstreamRateLimit != want {
		t.Fatalf("Get: %+v, %v", got.UpstreamRateLimit, err)
	}
	// The gateway reads the limit with the secret, in the same query.
	if got, err := e.cred.Resolve(ctx, tenantID, c.ID); err != nil || got.UpstreamRateLimit == nil || *got.UpstreamRateLimit != want {
		t.Fatalf("Resolve: %+v, %v", got.UpstreamRateLimit, err)
	}
	page, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{All: true})
	if err != nil || len(page.Records) != 1 || page.Records[0].UpstreamRateLimit == nil {
		t.Fatalf("List: %+v, %v", page.Records, err)
	}
	if got := e.create(t, tenantID, "unlimited"); got.UpstreamRateLimit != nil {
		t.Fatalf("Create without a limit: %+v", got.UpstreamRateLimit)
	}

	desc := "renamed"
	if got, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Description: &desc}); err != nil || got.UpstreamRateLimit == nil {
		t.Fatalf("Update of another field: %+v, %v", got.UpstreamRateLimit, err)
	}
	want = upstreamcred.RateLimit{RequestsPerSecond: 1, Burst: 1}
	if got, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{UpstreamRateLimit: &want}); err != nil || *got.UpstreamRateLimit != want {
		t.Fatalf("Update: %+v, %v", got.UpstreamRateLimit, err)
	}
	if got, err := e.cred.Resolve(ctx, tenantID, c.ID); err != nil || *got.UpstreamRateLimit != want {
		t.Fatalf("Resolve after Update: %+v, %v", got.UpstreamRateLimit, err)
	}
	if got, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{UpstreamRateLimit: &upstreamcred.RateLimit{}}); err != nil || got.UpstreamRateLimit != nil {
		t.Fatalf("Update to clear: %+v, %v", got.UpstreamRateLimit, err)
	}
	if got, err := e.cred.Get(ctx, tenantID, c.ID); err != nil || got.UpstreamRateLimit != nil {
		t.Fatalf("Get after clear: %+v, %v", got.UpstreamRateLimit, err)
	}

	bad := upstreamcred.RateLimit{RequestsPerSecond: 1, Burst: 0}
	if _, err := e.cred.Create(ctx, tenantID, upstreamcred.New{
		Name: "bad", Scheme: upstreamcred.SchemeBearer, Secret: "s", AllowedUpstreams: []string{testUpstream}, UpstreamRateLimit: &bad,
	}); !errors.Is(err, upstreamcred.ErrInvalid) {
		t.Fatalf("Create with burst 0: got %v, want ErrInvalid", err)
	}
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{UpstreamRateLimit: &bad}); !errors.Is(err, upstreamcred.ErrInvalid) {
		t.Fatalf("Update with burst 0: got %v, want ErrInvalid", err)
	}

	// The database holds the rules too.
	for _, q := range []string{
		"UPDATE registry_credentials SET upstream_rate_limit = 1 WHERE id = ?",
		"UPDATE registry_credentials SET upstream_rate_limit = 0, upstream_rate_burst = 1 WHERE id = ?",
		"UPDATE registry_credentials SET upstream_rate_limit = 1, upstream_rate_burst = 0 WHERE id = ?",
		"UPDATE registry_credentials SET upstream_rate_limit = 10001, upstream_rate_burst = 1 WHERE id = ?",
	} {
		if _, err := e.db.ExecContext(ctx, q, c.ID); err == nil {
			t.Fatalf("database accepted %q", q)
		}
	}

	// The limit lives on the credential alone: registries carry none.
	var n int
	if err := e.db.NewSelect().TableExpr("information_schema.columns").ColumnExpr("count(*)").
		Where("table_name = 'registries' AND column_name LIKE 'upstream_rate%'").Scan(ctx, &n); err != nil || n != 0 {
		t.Fatalf("registries has %d upstream rate columns (%v), want none", n, err)
	}
}
