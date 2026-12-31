package governance

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/policy"
)

type canonicalizingStore struct {
	fakeGovernanceStore
	changes []artifactgovernance.Respelled
}

func (s *canonicalizingStore) CanonicalizeOverrides(context.Context) ([]artifactgovernance.Respelled, error) {
	return s.changes, nil
}

type recordedEvents struct {
	audit.Store
	events []audit.Event
}

func (r *recordedEvents) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

// Every override a start renames or removes is in its tenant's audit log, with
// the name it had.
func TestCanonicalizeOverrides_IsAudited(t *testing.T) {
	was := func(name string, d policy.Decision) artifactgovernance.Override {
		return artifactgovernance.Override{Ecosystem: "nuget", Name: name, Decision: d, Reason: "why"}
	}
	store := &canonicalizingStore{changes: []artifactgovernance.Respelled{
		{TenantID: "t1", Was: was("Acme.Core", policy.Block), Name: "acme.core"},
		{TenantID: "t2", Was: was("ACME.Core", policy.Allow), Name: "acme.core", Dropped: true},
	}}
	recorded := &recordedEvents{}
	if err := CanonicalizeOverrides(context.Background(), store, audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), recorded)); err != nil {
		t.Fatal(err)
	}
	if len(recorded.events) != 2 {
		t.Fatalf("events = %+v, want 2", recorded.events)
	}
	for i, want := range []struct{ tenant, action, previous string }{
		{"t1", "artifact.block", "Acme.Core"}, {"t2", "artifact.exception.removed", "ACME.Core"},
	} {
		e := recorded.events[i]
		if e.TenantID != want.tenant || e.Action != want.action || e.Metadata["previous_name"] != want.previous || e.Metadata["reason"] != "why" {
			t.Errorf("event %d = %+v, want %+v", i, e, want)
		}
	}
}
