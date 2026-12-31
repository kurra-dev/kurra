package artifactgovernance

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fakeStore is an in-memory Store keyed by (ecosystem, name, version) —
// version "" is its own distinct key, matching how GetOverride treats a
// whole-name row as a separate entry from any version-specific one.
type fakeStore struct {
	overrides  map[[3]string]Override
	lastFilter *ListFilter
	failBatch  bool
	batchCalls int
}

func newFakeStore() *fakeStore {
	return &fakeStore{overrides: make(map[[3]string]Override)}
}

func (f *fakeStore) SetOverride(ctx context.Context, tenantID string, o Override) (Override, error) {
	f.overrides[[3]string{o.Ecosystem, o.Name, o.Version}] = o
	return o, nil
}

func (f *fakeStore) ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error {
	delete(f.overrides, [3]string{ecosystem, name, version})
	return nil
}

func (f *fakeStore) ListOverrides(ctx context.Context, tenantID string) ([]Override, error) {
	out := make([]Override, 0, len(f.overrides))
	for _, o := range f.overrides {
		out = append(out, o)
	}
	return out, nil
}

// ListOverridesPage records the filter it was given and returns every row
// ordered by name; the real filtering and keyset logic is the Postgres
// store's, tested there.
func (f *fakeStore) ListOverridesPage(ctx context.Context, tenantID string, flt ListFilter) (Page, error) {
	f.lastFilter = &flt
	if flt.Cursor == "bad" {
		return Page{}, pagination.ErrInvalidCursor
	}
	rows, _ := f.ListOverrides(ctx, tenantID)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	page := Page{Total: len(rows)}
	if flt.Limit > 0 && len(rows) > flt.Limit {
		rows = rows[:flt.Limit]
		page.HasMore = true
		page.NextCursor = "next"
	}
	page.Rows = rows
	return page, nil
}

// ApplyBatch is all-or-nothing against failBatch: it applies to a copy.
func (f *fakeStore) ApplyBatch(ctx context.Context, tenantID string, ops []BatchOp) ([]Override, error) {
	f.batchCalls++
	if f.failBatch {
		return nil, errors.New("boom")
	}
	out := make([]Override, len(ops))
	for i, op := range ops {
		if op.Clear {
			delete(f.overrides, [3]string{op.Override.Ecosystem, op.Override.Name, op.Override.Version})
			continue
		}
		f.overrides[[3]string{op.Override.Ecosystem, op.Override.Name, op.Override.Version}] = op.Override
		out[i] = op.Override
	}
	return out, nil
}

func (f *fakeStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (Override, bool, error) {
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, art.Version}]; ok {
		return o, true, nil
	}
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, ""}]; ok {
		return o, true, nil
	}
	return Override{}, false, nil
}

var _ Store = (*fakeStore)(nil)

func TestCheck_NoOverrideConfigured(t *testing.T) {
	checker := &Checker{Store: newFakeStore()}

	verdict, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Fatalf("expected Allow with no override configured, got %v", verdict.Decision)
	}
}

func TestCheck_WholeNameOverride(t *testing.T) {
	store := newFakeStore()
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "left-pad", Decision: policy.Block, Reason: "malicious", SetBy: "u1"})
	checker := &Checker{Store: store}

	verdict, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "9.9.9"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Block || len(verdict.Reasons) != 1 || verdict.Reasons[0] != "malicious" {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
	// The refusal names who set the block, for the blocked-package index.
	if verdict.DecidedBy != "u1" {
		t.Fatalf("DecidedBy = %q, want u1", verdict.DecidedBy)
	}
}

func TestCheck_ExactVersionOverridesWholeName(t *testing.T) {
	store := newFakeStore()
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "left-pad", Decision: policy.Block})
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Decision: policy.Allow})
	checker := &Checker{Store: store}

	// The exact-version override (Allow) wins over the whole-name one
	// (Block) for the version it names...
	verdict, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Fatalf("expected the exact-version override to win, got %v", verdict.Decision)
	}

	// ...while every other version still falls back to the whole-name one.
	verdict, err = checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "9.9.9"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Block {
		t.Fatalf("expected other versions to fall back to the whole-name override, got %v", verdict.Decision)
	}
}

func TestCheck_ClearedOverrideAllowsAgain(t *testing.T) {
	store := newFakeStore()
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "left-pad", Decision: policy.Block})
	checker := &Checker{Store: store}

	if err := store.ClearOverride(context.Background(), "t1", "npm", "left-pad", ""); err != nil {
		t.Fatalf("ClearOverride: %v", err)
	}

	verdict, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Fatalf("expected Allow after clearing the override, got %v", verdict.Decision)
	}
}
