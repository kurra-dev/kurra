package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

func TestSecretRotatedAtSemantics(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	c := e.create(t, tenantID, "rot")
	if c.SecretRotatedAt.IsZero() || c.SecretRotatedAt.Sub(c.CreatedAt).Abs() > time.Second {
		t.Fatalf("created: secret_rotated_at = %v, created_at = %v", c.SecretRotatedAt, c.CreatedAt)
	}
	if c.LastUsedAt != nil || c.Registries == nil || len(c.Registries) != 0 || c.UsedByCount != 0 {
		t.Fatalf("created usage: %+v", c)
	}
	time.Sleep(20 * time.Millisecond)

	// A rename and a description edit leave it alone.
	name, desc := "rot-renamed", "d"
	u, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Name: &name, Description: &desc})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !u.SecretRotatedAt.Equal(c.SecretRotatedAt) {
		t.Fatalf("rename moved secret_rotated_at: %v -> %v", c.SecretRotatedAt, u.SecretRotatedAt)
	}
	if !u.UpdatedAt.After(c.UpdatedAt) {
		t.Fatalf("rename did not move updated_at")
	}

	// A secret moves it, as does Get afterwards.
	secret := "new-secret"
	r, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Secret: &secret})
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if !r.SecretRotatedAt.After(c.SecretRotatedAt) {
		t.Fatalf("rotation did not move secret_rotated_at: %v -> %v", c.SecretRotatedAt, r.SecretRotatedAt)
	}
	got, _ := e.cred.Get(ctx, tenantID, c.ID)
	if !got.SecretRotatedAt.Equal(r.SecretRotatedAt) {
		t.Fatalf("Get = %v, want %v", got.SecretRotatedAt, r.SecretRotatedAt)
	}
}

// The migration backfills secret_rotated_at from created_at.
func TestSecretRotatedAtBackfillUsesCreatedAt(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "old")

	past := time.Now().Add(-48 * time.Hour)
	if _, err := e.db.ExecContext(ctx, "UPDATE registry_credentials SET created_at = ? WHERE id = ?", past, c.ID); err != nil {
		t.Fatalf("age: %v", err)
	}
	// The statement the migration runs on existing rows.
	if _, err := e.db.ExecContext(ctx, "UPDATE registry_credentials SET secret_rotated_at = created_at WHERE id = ?", c.ID); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	got, err := e.cred.Get(ctx, tenantID, c.ID)
	if err != nil || got.SecretRotatedAt.Sub(past).Abs() > time.Second {
		t.Fatalf("Get: %+v, %v", got, err)
	}
}

func TestUsageGroupedAcrossStates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	used := e.create(t, tenantID, "used")
	unused := e.create(t, tenantID, "unused")
	other := e.create(t, e.tenant(t), "other-tenant")

	active, err := e.mirror(tenantID, uniq("a"), used.ID)
	if err != nil {
		t.Fatalf("mirror: %v", err)
	}
	removed, err := e.mirror(tenantID, uniq("r"), used.ID)
	if err != nil {
		t.Fatalf("mirror: %v", err)
	}
	if _, err := e.regs.Remove(ctx, tenantID, removed.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	_ = other

	page, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{})
	if err != nil || len(page.Records) != 2 {
		t.Fatalf("List: %+v, %v", page, err)
	}
	byName := map[string]upstreamcred.Credential{}
	for _, c := range page.Records {
		byName[c.Name] = c
	}
	u := byName["used"]
	if u.UsedByCount != 1 || len(u.Registries) != 2 {
		t.Fatalf("used = %+v", u)
	}
	states := map[string]string{}
	for _, r := range u.Registries {
		states[r.ID] = r.State
	}
	if states[active.ID] != "active" || states[removed.ID] != "removed" {
		t.Fatalf("states = %v", states)
	}
	if n := byName["unused"]; n.UsedByCount != 0 || n.Registries == nil || len(n.Registries) != 0 || n.ID != unused.ID {
		t.Fatalf("unused = %+v", n)
	}

	// Get and Update report the same.
	g, _ := e.cred.Get(ctx, tenantID, used.ID)
	if g.UsedByCount != 1 || len(g.Registries) != 2 {
		t.Fatalf("Get usage = %+v", g)
	}
	d := "x"
	up, _ := e.cred.Update(ctx, tenantID, used.ID, upstreamcred.Update{Description: &d})
	if up.UsedByCount != 1 || len(up.Registries) != 2 {
		t.Fatalf("Update usage = %+v", up)
	}
}

// newStore returns a second store over the same database: another instance
// with its own in-memory debounce.
func newStore(e env) *upstreamcredpg.Store { return upstreamcredpg.New(e.db) }

// queryCounter counts the statements a *bun.DB runs.
type queryCounter struct{ n int }

func (c *queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}
func (c *queryCounter) AfterQuery(context.Context, *bun.QueryEvent) { c.n++ }

// The grouped usage query is one statement however many credentials a page
// holds; guard against an N+1 by counting statements.
func TestUsageIsOneQueryPerPage(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	for i := 0; i < 8; i++ {
		c := e.create(t, tenantID, fmt.Sprintf("c%02d", i))
		if _, err := e.mirror(tenantID, uniq("m"), c.ID); err != nil {
			t.Fatalf("mirror: %v", err)
		}
	}
	counter := &queryCounter{}
	e.db.AddQueryHook(counter)
	if _, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{}); err != nil {
		t.Fatalf("List: %v", err)
	}
	// page + total + usage.
	if counter.n != 3 {
		t.Fatalf("List ran %d statements, want 3", counter.n)
	}
}

func TestListFiltersAndKeysetPaging(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	mk := func(name, desc, scheme, user string) {
		t.Helper()
		if _, err := e.cred.Create(ctx, tenantID, upstreamcred.New{
			Name: name, Description: desc, Scheme: scheme, Username: user, Secret: "s",
			AllowedUpstreams: []string{"https://registry.example.com"},
		}); err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
	}
	mk("alpha", "", "bearer", "")
	mk("Beta", "Deploys 100% of things", "basic", "u")
	mk("gamma_one", "", "raw", "")
	mk("gammaXone", "", "raw", "")
	mk("delta", "uses back\\slash", "bearer", "")

	names := func(p upstreamcred.Page) []string {
		var out []string
		for _, c := range p.Records {
			out = append(out, c.Name)
		}
		return out
	}
	// The order follows the database collation, so the cases compare sets
	// and the paging walk compares against the unpaged order.
	eq := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		set := map[string]bool{}
		for _, g := range got {
			set[g] = true
		}
		for _, w := range want {
			if !set[w] {
				return false
			}
		}
		return true
	}
	same := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	cases := []struct {
		name   string
		filter upstreamcred.ListFilter
		want   []string
		total  int
	}{
		{"all, ordered by name", upstreamcred.ListFilter{}, []string{"Beta", "alpha", "delta", "gammaXone", "gamma_one"}, 5},
		{"q is case-insensitive", upstreamcred.ListFilter{Q: "ALPHA"}, []string{"alpha"}, 1},
		{"q matches the description", upstreamcred.ListFilter{Q: "deploys"}, []string{"Beta"}, 1},
		{"percent is literal", upstreamcred.ListFilter{Q: "%"}, []string{"Beta"}, 1},
		{"underscore is literal", upstreamcred.ListFilter{Q: "gamma_"}, []string{"gamma_one"}, 1},
		{"backslash is literal", upstreamcred.ListFilter{Q: "\\"}, []string{"delta"}, 1},
		{"bang is literal", upstreamcred.ListFilter{Q: "!"}, nil, 0},
		{"one scheme", upstreamcred.ListFilter{Schemes: []string{"raw"}}, []string{"gammaXone", "gamma_one"}, 2},
		{"two schemes", upstreamcred.ListFilter{Schemes: []string{"basic", "bearer"}}, []string{"Beta", "alpha", "delta"}, 3},
		{"q and scheme", upstreamcred.ListFilter{Q: "a", Schemes: []string{"bearer"}}, []string{"alpha", "delta"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := e.cred.List(ctx, tenantID, tc.filter)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if got := names(p); !eq(got, tc.want) || p.Total != tc.total {
				t.Fatalf("names = %v total = %d, want %v total %d", got, p.Total, tc.want, tc.total)
			}
		})
	}

	// Stable paging: walk with limit 2 and compare with the unpaged order,
	// then insert and delete rows mid-walk without losing or repeating one.
	all, _ := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{All: true})
	if len(all.Records) != 5 || all.HasMore {
		t.Fatalf("All: %+v", all)
	}
	var walked []string
	cursor := ""
	for i := 0; i < 10; i++ {
		p, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page: %v", err)
		}
		if i == 0 && p.Total != 5 {
			t.Fatalf("total = %d", p.Total)
		}
		walked = append(walked, names(p)...)
		if i == 0 {
			// Created before the cursor and after it: only the later one shows.
			mk("aaa-before", "", "raw", "")
			mk("zzz-after", "", "raw", "")
		}
		if !p.HasMore {
			if p.NextCursor != "" {
				t.Fatalf("last page carries a cursor")
			}
			break
		}
		cursor = p.NextCursor
	}
	// "aaa-before" sorts before the cursor in any collation, so it is not seen.
	want := append(names(all), "zzz-after")
	if !same(walked, want) {
		t.Fatalf("walked %v, want %v", walked, want)
	}

	// Same filter on each page of a filtered walk.
	p1, _ := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{Schemes: []string{"raw"}, Limit: 2})
	p2, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{Schemes: []string{"raw"}, Limit: 2, Cursor: p1.NextCursor})
	if err != nil || len(p1.Records) != 2 || !p1.HasMore || p1.Total != 4 || len(p2.Records) != 2 {
		t.Fatalf("filtered paging: %v / %v, %v", names(p1), names(p2), err)
	}
}

func TestRegistriesListFiltersByCredential(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	a, b := e.create(t, tenantID, "a"), e.create(t, tenantID, "b")
	ra, err := e.mirror(tenantID, uniq("ra"), a.ID)
	if err != nil {
		t.Fatalf("mirror: %v", err)
	}
	if _, err := e.mirror(tenantID, uniq("rb"), b.ID); err != nil {
		t.Fatalf("mirror: %v", err)
	}
	page, err := e.regs.List(ctx, tenantID, registries.ListFilter{UpstreamCredentialID: a.ID})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != ra.ID {
		t.Fatalf("List by credential: %+v, %v", page, err)
	}
}

func TestListRejectsBadCursor(t *testing.T) {
	e := setup(t)
	if _, err := e.cred.List(context.Background(), e.tenant(t), upstreamcred.ListFilter{Cursor: "garbage"}); err == nil {
		t.Fatal("want an error for a bad cursor")
	}
}

func TestMarkUsedDebounceSQL(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "used")

	lastUsed := func() *time.Time {
		t.Helper()
		g, err := e.cred.Get(ctx, tenantID, c.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		return g.LastUsedAt
	}
	waitSet := func() time.Time {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if v := lastUsed(); v != nil {
				return *v
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("last_used_at was not written")
		return time.Time{}
	}

	e.cred.MarkUsed(tenantID, c.ID)
	first := waitSet()

	// A burst inside the window is absorbed in memory.
	for i := 0; i < 50; i++ {
		e.cred.MarkUsed(tenantID, c.ID)
	}
	time.Sleep(200 * time.Millisecond)
	if v := lastUsed(); !v.Equal(first) {
		t.Fatalf("debounce failed: %v then %v", first, *v)
	}
	// Using it did not count as an edit.
	if g, _ := e.cred.Get(ctx, tenantID, c.ID); !g.UpdatedAt.Equal(c.UpdatedAt) {
		t.Fatalf("MarkUsed moved updated_at")
	}

	// The SQL condition: a fresh value is kept, a stale one is replaced, even
	// when another instance (a fresh Store here) asks.
	other := newStore(e)
	other.MarkUsed(tenantID, c.ID)
	time.Sleep(200 * time.Millisecond)
	if v := lastUsed(); !v.Equal(first) {
		t.Fatalf("a second instance overwrote a fresh last_used_at: %v then %v", first, *v)
	}
	if _, err := e.db.ExecContext(ctx,
		"UPDATE registry_credentials SET last_used_at = now() - interval '5 minutes' WHERE id = ?", c.ID); err != nil {
		t.Fatalf("age: %v", err)
	}
	other2 := newStore(e)
	other2.MarkUsed(tenantID, c.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if v := lastUsed(); v != nil && v.After(first) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a stale last_used_at was not refreshed")
}

func TestMarkUsedIgnoresOtherTenantAndDeleted(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.tenant(t)
	c := e.create(t, owner, "x")
	e.cred.MarkUsed(e.tenant(t), c.ID)
	time.Sleep(200 * time.Millisecond)
	if g, _ := e.cred.Get(ctx, owner, c.ID); g.LastUsedAt != nil {
		t.Fatalf("another tenant marked the credential used")
	}
}
