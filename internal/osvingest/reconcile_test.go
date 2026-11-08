package osvingest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/osv"
)

type recordingEnqueuer struct{ bootstraps []string }

func (e *recordingEnqueuer) Insert(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	e.bootstraps = append(e.bootstraps, args.(BootstrapArgs).Ecosystem)
	return nil, nil
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

func (r *recordingAudit) summary() []string {
	var out []string
	for _, e := range r.events {
		out = append(out, e.Action+" "+e.Metadata["ecosystem"].(string)+" "+e.Metadata["reason"].(string))
	}
	return out
}

func enabledSet(t *testing.T, store *fakeStore) []string {
	t.Helper()
	got, err := store.ListEnabledEcosystems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	return got
}

// With the sync enabled every supported ecosystem is enabled and bootstrapped.
func TestReconcile_EnabledEnablesEverySupportedEcosystem(t *testing.T) {
	store := newFakeStore()
	enq := &recordingEnqueuer{}
	if err := Reconcile(context.Background(), store, enq, &recordingAudit{}, true, nil); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	want := osv.SyncEcosystems()
	if len(want) == 0 {
		t.Fatal("no supported ecosystems")
	}
	if got := enabledSet(t, store); !slices.Equal(got, want) {
		t.Errorf("enabled = %v, want %v", got, want)
	}
	// Homebrew's records are not on osv.dev: it is enabled, but its own job
	// ingests it.
	fromOSVDev := slices.DeleteFunc(slices.Clone(want), func(f string) bool { return !osv.FromOSVDev(f) })
	if !slices.Contains(want, "Homebrew") || slices.Contains(fromOSVDev, "Homebrew") {
		t.Fatalf("Homebrew is not an enabled family with its own feed: %v", want)
	}
	if !slices.Equal(enq.bootstraps, fromOSVDev) {
		t.Errorf("bootstraps = %v, want %v", enq.bootstraps, fromOSVDev)
	}
}

// reconcileTo enables exactly the wanted ecosystems, disables the rest,
// keeps a disabled ecosystem's sync history, and bootstraps only what has
// never been imported.
func TestReconcile_MatchesWanted(t *testing.T) {
	ctx := context.Background()
	synced := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, KurraEcosystem: "npm", LastFullSyncAt: synced, ModifiedCursor: synced}
	store.syncStates["Go"] = osv.SyncState{Enabled: true, KurraEcosystem: "go", LastFullSyncAt: synced, ModifiedCursor: synced}
	store.syncStates["Maven"] = osv.SyncState{Enabled: false, KurraEcosystem: "maven", LastFullSyncAt: synced, ModifiedCursor: synced}
	enq, rec := &recordingEnqueuer{}, &recordingAudit{}

	if err := reconcileTo(ctx, store, enq, rec, []string{"Maven", "PyPI", "npm"}, reasonUnsupported); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	if got, want := enabledSet(t, store), []string{"Maven", "PyPI", "npm"}; !slices.Equal(got, want) {
		t.Errorf("enabled = %v, want %v", got, want)
	}
	if goState := store.syncStates["Go"]; goState.Enabled || !goState.LastFullSyncAt.Equal(synced) || !goState.ModifiedCursor.Equal(synced) {
		t.Errorf("Go state = %+v, want disabled with its sync history kept", goState)
	}
	if pypi := store.syncStates["PyPI"]; pypi.KurraEcosystem != "pypi" {
		t.Errorf("PyPI kurra ecosystem = %q, want pypi", pypi.KurraEcosystem)
	}
	if want := []string{"PyPI"}; !slices.Equal(enq.bootstraps, want) {
		t.Errorf("bootstraps = %v, want %v (Maven and npm were already imported)", enq.bootstraps, want)
	}
	want := []string{
		"osv.sync.enable Maven enabled",
		"osv.sync.enable PyPI enabled",
		"osv.sync.disable Go unsupported",
	}
	if got := rec.summary(); !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

// Running it again changes nothing and records nothing; an ecosystem whose
// import has not finished is asked to bootstrap again, which River's
// uniqueness collapses into the job already queued.
func TestReconcile_Idempotent(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["Go"] = osv.SyncState{Enabled: true, KurraEcosystem: "go"}
	want := []string{"npm", "crates.io"}

	if err := reconcileTo(ctx, store, &recordingEnqueuer{}, &recordingAudit{}, want, reasonUnsupported); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}
	before := map[string]osv.SyncState{}
	for k, v := range store.syncStates {
		before[k] = v
	}

	enq, rec := &recordingEnqueuer{}, &recordingAudit{}
	if err := reconcileTo(ctx, store, enq, rec, want, reasonUnsupported); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	if len(rec.events) != 0 {
		t.Errorf("second run audited %v, want nothing", rec.summary())
	}
	for k, v := range store.syncStates {
		if before[k] != v {
			t.Errorf("%s changed: %+v -> %+v", k, before[k], v)
		}
	}
	if got, want := enq.bootstraps, []string{"npm", "crates.io"}; !slices.Equal(got, want) {
		t.Errorf("bootstraps = %v, want %v", got, want)
	}

	// Once imported, a further run enqueues nothing either.
	for _, eco := range want {
		s := store.syncStates[eco]
		s.LastFullSyncAt = time.Now()
		store.syncStates[eco] = s
	}
	enq, rec = &recordingEnqueuer{}, &recordingAudit{}
	if err := reconcileTo(ctx, store, enq, rec, want, reasonUnsupported); err != nil {
		t.Fatalf("third Reconcile: %v", err)
	}
	if len(enq.bootstraps) != 0 || len(rec.events) != 0 {
		t.Errorf("third run enqueued %v and audited %v, want nothing", enq.bootstraps, rec.summary())
	}
}

// With the sync switched off nothing is enabled, and anything enabled is
// turned off with the reason recorded.
func TestReconcile_DisabledByConfig(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, KurraEcosystem: "npm"}
	enq, rec := &recordingEnqueuer{}, &recordingAudit{}

	if err := Reconcile(ctx, store, enq, rec, false, []string{"Wolfi"}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if got := enabledSet(t, store); len(got) != 0 {
		t.Errorf("enabled = %v, want none", got)
	}
	if _, ok := store.syncStates["PyPI"]; ok {
		t.Error("a disabled sync must not create sync state")
	}
	if len(enq.bootstraps) != 0 {
		t.Errorf("bootstraps = %v, want none", enq.bootstraps)
	}
	if got, want := rec.summary(), []string{"osv.sync.disable npm disabled_by_config"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}

	if err := Reconcile(ctx, store, enq, rec, false, nil); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	if len(rec.events) != 1 {
		t.Errorf("a second run audited %v, want nothing new", rec.summary())
	}
}

// Every change is a deployment-level event attributed to operator
// configuration, never to a user, tenant or organization.
func TestReconcile_AuditsAsOperator(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["Go"] = osv.SyncState{Enabled: true, KurraEcosystem: "go"}
	rec := &recordingAudit{}

	if err := reconcileTo(ctx, store, &recordingEnqueuer{}, rec, []string{"npm"}, reasonUnsupported); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(rec.events) != 2 {
		t.Fatalf("audit = %v, want an enable and a disable", rec.summary())
	}
	for _, e := range rec.events {
		if e.Actor != audit.ActorOperatorConfig {
			t.Errorf("%s actor = %q, want %q", e.Action, e.Actor, audit.ActorOperatorConfig)
		}
		if e.TenantID != "" || e.OrganizationID != "" {
			t.Errorf("%s scoped to tenant %q org %q, want deployment-level", e.Action, e.TenantID, e.OrganizationID)
		}
		if e.Metadata["reason"] == nil || e.Detail == "" {
			t.Errorf("%s metadata = %v detail = %q", e.Action, e.Metadata, e.Detail)
		}
	}
}

func TestReconcile_RejectsUnsupportedEcosystem(t *testing.T) {
	store := newFakeStore()
	err := reconcileTo(context.Background(), store, &recordingEnqueuer{}, &recordingAudit{}, []string{"Hex"}, reasonUnsupported)
	if err == nil {
		t.Fatal("Reconcile accepted an ecosystem with no kurra adapter")
	}
	if len(store.syncStates) != 0 {
		t.Errorf("sync state written: %+v", store.syncStates)
	}
}

// An extra family is enabled and bootstrapped alongside the mapped ones,
// with no kurra ecosystem, and disabled once it is no longer asked for.
func TestReconcile_ExtraFamilies(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	enq, rec := &recordingEnqueuer{}, &recordingAudit{}

	if err := Reconcile(ctx, store, enq, rec, true, []string{"Wolfi", "Bitnami"}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	enabled := enabledSet(t, store)
	for _, f := range []string{"Wolfi", "Bitnami", "npm"} {
		if !slices.Contains(enabled, f) {
			t.Errorf("enabled = %v, want %s in it", enabled, f)
		}
	}
	if wolfi := store.syncStates["Wolfi"]; wolfi.KurraEcosystem != "" {
		t.Errorf("Wolfi kurra ecosystem = %q, want none", wolfi.KurraEcosystem)
	}
	if !slices.Contains(enq.bootstraps, "Wolfi") || !slices.Contains(enq.bootstraps, "Bitnami") {
		t.Errorf("bootstraps = %v, want Wolfi and Bitnami", enq.bootstraps)
	}

	rec = &recordingAudit{}
	if err := Reconcile(ctx, store, &recordingEnqueuer{}, rec, true, []string{"Wolfi"}); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	if store.syncStates["Bitnami"].Enabled {
		t.Error("Bitnami still enabled after it was dropped from the extra families")
	}
	if got, want := rec.summary(), []string{"osv.sync.disable Bitnami not_requested"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestReconcile_RejectsBadExtraFamily(t *testing.T) {
	for _, extra := range []string{"Debian", "Homebrew", "Wolfi:1"} {
		store := newFakeStore()
		if err := Reconcile(context.Background(), store, &recordingEnqueuer{}, &recordingAudit{}, true, []string{extra}); err == nil {
			t.Errorf("Reconcile accepted extra family %q", extra)
		}
		if len(store.syncStates) != 0 {
			t.Errorf("%q: sync state written: %+v", extra, store.syncStates)
		}
	}
}

type failingStore struct{ *fakeStore }

func (failingStore) EnableEcosystem(context.Context, string, string) (bool, error) {
	return false, errors.New("db down")
}

// A failed write is reported and not audited as a change.
func TestReconcile_StoreFailureNotAudited(t *testing.T) {
	rec := &recordingAudit{}
	err := Reconcile(context.Background(), failingStore{newFakeStore()}, &recordingEnqueuer{}, rec, true, nil)
	if err == nil {
		t.Fatal("Reconcile swallowed a store failure")
	}
	if len(rec.events) != 0 {
		t.Errorf("audited %v for a change that was not made", rec.summary())
	}
}

// Jobs queued before an ecosystem was disabled do no work once it is.
func TestWorkers_SkipDisabledEcosystem(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	synced := time.Now()
	store.syncStates["npm"] = osv.SyncState{Enabled: false, KurraEcosystem: "npm", LastFullSyncAt: synced}

	if err := (&BootstrapWorker{Store: store}).Work(ctx, &river.Job[BootstrapArgs]{Args: BootstrapArgs{Ecosystem: "npm"}}); err != nil {
		t.Errorf("bootstrap Work = %v, want a no-op", err)
	}
	if err := (&DeltaSyncWorker{Store: store}).Work(ctx, &river.Job[DeltaSyncArgs]{Args: DeltaSyncArgs{Ecosystem: "npm"}}); err != nil {
		t.Errorf("delta Work = %v, want a no-op", err)
	}
	if s := store.syncStates["npm"]; s.Enabled || !s.LastFullSyncAt.Equal(synced) {
		t.Errorf("state = %+v, want untouched", s)
	}
}

// A delta sync never runs before the first full import has finished.
func TestDeltaSync_RefusesBeforeBootstrap(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, KurraEcosystem: "npm"}
	err := (&DeltaSyncWorker{Store: store}).Work(context.Background(), &river.Job[DeltaSyncArgs]{Args: DeltaSyncArgs{Ecosystem: "npm"}})
	var cancel *rivertype.JobCancelError
	if !errors.As(err, &cancel) {
		t.Fatalf("Work = %v, want a job cancel", err)
	}
}
