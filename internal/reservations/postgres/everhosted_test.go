package postgres_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
)

func TestEverHostedRecordPublish(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	eh := reservationspg.NewEverHosted(e.db)
	tenantID := e.tenant(t, e.organization(t))
	first := e.hosted(t, tenantID, ecosystem.PyPI)
	second := e.hosted(t, tenantID, ecosystem.PyPI)

	rec, created, err := eh.RecordPublish(ctx, tenantID, ecosystem.PyPI, "Friendly_Bard", first.ID)
	if err != nil || !created {
		t.Fatalf("first RecordPublish: %+v, created=%v, %v", rec, created, err)
	}
	if rec.Name != "friendly-bard" || rec.FirstRegistryID != first.ID || rec.TenantID != tenantID ||
		rec.Ecosystem != ecosystem.PyPI || rec.FirstPublishedAt.IsZero() {
		t.Fatalf("record = %+v", rec)
	}

	// Same name in a different spelling, from another registry: idempotent,
	// and the first registry and time are kept.
	again, created, err := eh.RecordPublish(ctx, tenantID, ecosystem.PyPI, "friendly.bard", second.ID)
	if err != nil || created {
		t.Fatalf("second RecordPublish: %+v, created=%v, %v", again, created, err)
	}
	if again.FirstRegistryID != first.ID || !again.FirstPublishedAt.Equal(rec.FirstPublishedAt) {
		t.Fatalf("the first record was overwritten: %+v", again)
	}

	for _, spelling := range []string{"friendly-bard", "FRIENDLY__BARD"} {
		if ok, err := eh.Has(ctx, tenantID, ecosystem.PyPI, spelling); err != nil || !ok {
			t.Fatalf("Has(%q) = %v, %v", spelling, ok, err)
		}
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.PyPI, "other"); ok {
		t.Fatalf("Has(other) = true")
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.NPM, "friendly-bard"); ok {
		t.Fatalf("an ecosystem's record leaked into another")
	}
}

func TestEverHostedRecordPublishRules(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	eh := reservationspg.NewEverHosted(e.db)
	tenantID := e.tenant(t, e.organization(t))
	other := e.tenant(t, e.organization(t))
	maven := e.hosted(t, tenantID, ecosystem.Maven)
	npm := e.hosted(t, tenantID, ecosystem.NPM)
	foreign := e.hosted(t, other, ecosystem.NPM)
	mirror, err := e.regs.Create(ctx, registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: uniq("m"), DisplayName: "m", UpstreamURL: "https://upstream.example.com",
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}

	// Maven is keyed by groupId:artifactId.
	rec, _, err := eh.RecordPublish(ctx, tenantID, ecosystem.Maven, "Com.Acme:Billing", maven.ID)
	if err != nil || rec.Name != "com.acme:billing" {
		t.Fatalf("maven record: %+v, %v", rec, err)
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.Maven, "com.acme:billing"); !ok {
		t.Fatalf("maven Has")
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.Maven, "com.acme:other"); ok {
		t.Fatalf("a sibling artifact of the same group must not be recorded")
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.Maven, "com.acme"); ok {
		t.Fatalf("a bare groupId has no record")
	}
	for _, bad := range []string{"com.acme", "com.acme:", ":billing", "a:b:c", ""} {
		if _, _, err := eh.RecordPublish(ctx, tenantID, ecosystem.Maven, bad, maven.ID); !errors.Is(err, reservations.ErrInvalidName) {
			t.Errorf("maven name %q: got %v, want ErrInvalidName", bad, err)
		}
	}

	// The registry must be a hosted registry of the same tenant and
	// ecosystem.
	for name, registryID := range map[string]string{
		"mirror": mirror.ID, "other tenant's": foreign.ID, "wrong ecosystem": maven.ID, "not a uuid": "nope",
	} {
		if _, created, err := eh.RecordPublish(ctx, tenantID, ecosystem.NPM, "@x/"+name[:3], registryID); !errors.Is(err, reservations.ErrNotFound) || created {
			t.Errorf("%s registry: created=%v err=%v, want ErrNotFound", name, created, err)
		}
	}
	if _, _, err := eh.RecordPublish(ctx, tenantID, "nope", "x", npm.ID); !errors.Is(err, reservations.ErrInvalidName) {
		t.Errorf("unknown ecosystem: %v", err)
	}

	// Tenant scoping.
	if _, _, err := eh.RecordPublish(ctx, other, ecosystem.NPM, "@acme/shared", foreign.ID); err != nil {
		t.Fatalf("other tenant record: %v", err)
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.NPM, "@acme/shared"); ok {
		t.Fatalf("another tenant's record is visible")
	}
}

func TestEverHostedConcurrentFirstPublish(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	eh := reservationspg.NewEverHosted(e.db)
	tenantID := e.tenant(t, e.organization(t))

	const n = 10
	regs := make([]string, n)
	for i := range regs {
		regs[i] = e.hosted(t, tenantID, ecosystem.Cargo).ID
	}
	var wg sync.WaitGroup
	created := make([]bool, n)
	firsts := make([]string, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var rec reservations.EverHosted
			rec, created[i], errs[i] = eh.RecordPublish(ctx, tenantID, ecosystem.Cargo, "Serde_Json", regs[i])
			firsts[i] = rec.FirstRegistryID
		}()
	}
	close(start)
	wg.Wait()

	winners := 0
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("RecordPublish %d: %v", i, errs[i])
		}
		if created[i] {
			winners++
		}
		if firsts[i] != firsts[0] {
			t.Fatalf("callers disagree on the first registry: %v", firsts)
		}
	}
	if winners != 1 {
		t.Fatalf("%d callers created the record, want 1", winners)
	}
}

func TestEverHostedListAndRemove(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	eh := reservationspg.NewEverHosted(e.db)
	tenantID := e.tenant(t, e.organization(t))
	other := e.tenant(t, e.organization(t))
	npm, py := e.hosted(t, tenantID, ecosystem.NPM), e.hosted(t, tenantID, ecosystem.PyPI)
	otherReg := e.hosted(t, other, ecosystem.NPM)

	for i := range 5 {
		if _, _, err := eh.RecordPublish(ctx, tenantID, ecosystem.NPM, "pkg-"+strconv.Itoa(i), npm.ID); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	if _, _, err := eh.RecordPublish(ctx, tenantID, ecosystem.PyPI, "py-pkg", py.ID); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, _, err := eh.RecordPublish(ctx, other, ecosystem.NPM, "other-pkg", otherReg.ID); err != nil {
		t.Fatalf("record: %v", err)
	}

	var seen []string
	cursor := ""
	for pages := 0; ; pages++ {
		page, err := eh.List(ctx, tenantID, reservations.EverHostedFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, r := range page.Records {
			seen = append(seen, string(r.Ecosystem)+"/"+r.Name)
		}
		if !page.HasMore {
			break
		}
		if pages > 10 {
			t.Fatalf("pagination does not terminate")
		}
		cursor = page.NextCursor
	}
	want := []string{"npm/pkg-0", "npm/pkg-1", "npm/pkg-2", "npm/pkg-3", "npm/pkg-4", "pypi/py-pkg"}
	if len(seen) != len(want) {
		t.Fatalf("listed %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("listed %v, want %v", seen, want)
		}
	}
	filtered, err := eh.List(ctx, tenantID, reservations.EverHostedFilter{Ecosystem: ecosystem.PyPI})
	if err != nil || len(filtered.Records) != 1 {
		t.Fatalf("filtered list: %+v, %v", filtered, err)
	}
	if _, err := eh.List(ctx, tenantID, reservations.EverHostedFilter{Cursor: "garbage"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("bad cursor: %v", err)
	}

	// Remove is tenant-scoped and removes the record.
	if _, err := eh.Remove(ctx, other, ecosystem.NPM, "pkg-0"); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("Remove from another tenant: %v", err)
	}
	if rec, err := eh.Remove(ctx, tenantID, ecosystem.NPM, "PKG-0"); err != nil || rec.Name != "pkg-0" {
		t.Fatalf("Remove: %+v, %v", rec, err)
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.NPM, "pkg-0"); ok {
		t.Fatalf("record survives Remove")
	}
	if _, err := eh.Remove(ctx, tenantID, ecosystem.NPM, "pkg-0"); !errors.Is(err, reservations.ErrNotFound) {
		t.Fatalf("second Remove: %v", err)
	}
	// Once released, the name can be recorded again as a new first publish.
	if _, created, err := eh.RecordPublish(ctx, tenantID, ecosystem.NPM, "pkg-0", npm.ID); err != nil || !created {
		t.Fatalf("re-record: created=%v, %v", created, err)
	}
}

// The record outlives the registry's soft delete and purge, and goes away
// with its tenant.
func TestEverHostedSurvivesRegistryLifecycle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	eh := reservationspg.NewEverHosted(e.db)
	orgID := e.organization(t)
	tenantID := e.tenant(t, orgID)
	reg := e.hosted(t, tenantID, ecosystem.NPM)
	if _, _, err := eh.RecordPublish(ctx, tenantID, ecosystem.NPM, "@acme/web", reg.ID); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := e.regs.Remove(ctx, tenantID, reg.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := e.regs.MarkPurged(ctx, tenantID, reg.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if ok, err := eh.Has(ctx, tenantID, ecosystem.NPM, "@acme/web"); err != nil || !ok {
		t.Fatalf("record after purge: %v, %v", ok, err)
	}

	if _, err := e.db.ExecContext(ctx, `DELETE FROM tenants WHERE id = ?`, tenantID); err != nil {
		t.Fatalf("delete tenant: %v", err)
	}
	if ok, _ := eh.Has(ctx, tenantID, ecosystem.NPM, "@acme/web"); ok {
		t.Fatalf("record survives its tenant")
	}
}
