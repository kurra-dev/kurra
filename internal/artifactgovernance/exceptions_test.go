package artifactgovernance

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestOverride_Excepts(t *testing.T) {
	advisoryBlock := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1", "GHSA-2"}}
	licenseBlock := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateLicense}}

	cases := []struct {
		name string
		o    Override
		v    policy.Verdict
		want bool
	}{
		{"all scope waives anything", Override{Decision: policy.Allow, Scope: ScopeAll}, licenseBlock, true},
		{"empty scope is all", Override{Decision: policy.Allow}, advisoryBlock, true},
		{"block never waives", Override{Decision: policy.Block}, advisoryBlock, false},
		{"other gate is not waived", Override{Decision: policy.Allow, Scope: policy.GateAdvisory}, licenseBlock, false},
		{"advisory scope, any advisory", Override{Decision: policy.Allow, Scope: policy.GateAdvisory}, advisoryBlock, true},
		{"every matched advisory accepted", Override{Decision: policy.Allow, Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-2", "GHSA-1"}}, advisoryBlock, true},
		{"a new advisory still refuses", Override{Decision: policy.Allow, Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}}, advisoryBlock, false},
		{"no references cannot be matched", Override{Decision: policy.Allow, Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}}, policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}}, false},
		{"allow verdict needs nothing", Override{Decision: policy.Allow}, policy.Verdict{Decision: policy.Allow}, false},
	}
	for _, tc := range cases {
		if got := tc.o.Excepts(tc.v); got != tc.want {
			t.Errorf("%s: Excepts = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestOverride_Covers(t *testing.T) {
	cases := []struct {
		o    Override
		gate string
		want bool
	}{
		{Override{Decision: policy.Allow, Scope: ScopeAll}, policy.GateMinAge, true},
		{Override{Decision: policy.Allow, Scope: policy.GateMinAge}, policy.GateMinAge, true},
		{Override{Decision: policy.Allow, Scope: policy.GateMinAge}, policy.GateReputation, false},
		{Override{Decision: policy.Allow, Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}}, policy.GateAdvisory, false},
		{Override{Decision: policy.Block}, policy.GateMinAge, false},
	}
	for i, tc := range cases {
		if got := tc.o.Covers(tc.gate); got != tc.want {
			t.Errorf("case %d: Covers(%s) = %v, want %v", i, tc.gate, got, tc.want)
		}
	}
}

// An npm pull carries its version only in the tarball path; ExceptionFor
// recovers it so a version-scoped exception applies.
func TestExceptionFor_RecoversNPMVersion(t *testing.T) {
	store := newFakeStore()
	store.overrides[[3]string{"npm", "left-pad", "1.3.0"}] = Override{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Decision: policy.Allow, Scope: policy.GateMinAge, Reason: "pinned"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.3.0.tgz"}
	if o, found, err := ExceptionFor(context.Background(), store, "t1", art, policy.GateMinAge); err != nil || !found || o.Reason != "pinned" {
		t.Fatalf("ExceptionFor = %+v, %v, %v", o, found, err)
	}
	if _, found, _ := ExceptionFor(context.Background(), store, "t1", art, policy.GateReputation); found {
		t.Fatal("a min_age exception must not cover reputation")
	}
}

func TestSetOverrideHandler_ExceptionValidation(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(24 * time.Hour)
	cases := []struct {
		name string
		req  setOverrideRequest
		want int
	}{
		{"scoped allow", setOverrideRequest{Decision: "allow", Reason: "false positive", Scope: "advisory", AcceptedAdvisoryIDs: []string{"GHSA-1"}, ExpiresAt: &future}, http.StatusCreated},
		{"allow without reason", setOverrideRequest{Decision: "allow"}, http.StatusUnprocessableEntity},
		{"scoped block", setOverrideRequest{Decision: "block", Scope: "advisory"}, http.StatusUnprocessableEntity},
		{"unknown scope", setOverrideRequest{Decision: "allow", Reason: "r", Scope: "typosquat"}, http.StatusUnprocessableEntity},
		{"advisories on a min_age scope", setOverrideRequest{Decision: "allow", Reason: "r", Scope: "min_age", AcceptedAdvisoryIDs: []string{"GHSA-1"}}, http.StatusUnprocessableEntity},
		{"advisories on a license scope", setOverrideRequest{Decision: "allow", Reason: "r", Scope: "license", AcceptedAdvisoryIDs: []string{"GHSA-1"}}, http.StatusUnprocessableEntity},
		{"expired", setOverrideRequest{Decision: "allow", Reason: "r", ExpiresAt: &past}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore()
			tc.req.Ecosystem, tc.req.Name, tc.req.Version = "npm", "left-pad", "1.3.0"
			rec := doRequest(t, newTestServer(store, nil), http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", tc.req)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want != http.StatusCreated {
				return
			}
			got := store.overrides[[3]string{"npm", "left-pad", "1.3.0"}]
			if got.Scope != "advisory" || !slices.Equal(got.AcceptedAdvisoryIDs, []string{"GHSA-1"}) || got.ExpiresAt == nil {
				t.Errorf("stored = %+v", got)
			}
		})
	}
}

// An exception is audited under an action naming what it waives, with every
// field the reviewer chose; removing it is audited as such.
func TestExceptionAudit(t *testing.T) {
	st := &recordingAuditStore{}
	store := newFakeStore()
	router := newTestServerAudit(store, nil, auditLogger(st))
	future := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
		Ecosystem: "npm", Name: "multer", Version: "2.2.0", Decision: "allow", Reason: "not reachable in our use",
		Scope: "advisory", AcceptedAdvisoryIDs: []string{"1193790"}, ExpiresAt: &future,
	})
	if rec.Code != http.StatusCreated || len(st.events) != 1 {
		t.Fatalf("status %d, events %d", rec.Code, len(st.events))
	}
	e := st.events[0]
	if e.Action != "artifact.exception.vulnerability" {
		t.Errorf("action = %q", e.Action)
	}
	want := map[string]any{
		"decision": "allow", "ecosystem": "npm", "package": "multer", "applies_to": "version", "version": "2.2.0",
		"reason": "not reachable in our use", "scope": "advisory", "expires_at": future.Format(time.RFC3339),
	}
	for k, v := range want {
		if e.Metadata[k] != v {
			t.Errorf("metadata[%s] = %v, want %v", k, e.Metadata[k], v)
		}
	}
	if ids, _ := e.Metadata["accepted_advisory_ids"].([]any); !slices.Equal(ids, []any{"1193790"}) {
		t.Errorf("accepted_advisory_ids = %v", e.Metadata["accepted_advisory_ids"])
	}

	rec = doRequest(t, router, http.MethodDelete, "/api/v1/tenants/t1/artifacts/governance?ecosystem=npm&name=multer&version=2.2.0&reason=fixed+upstream", nil)
	if rec.Code != http.StatusNoContent || len(st.events) != 2 {
		t.Fatalf("clear: status %d, events %d", rec.Code, len(st.events))
	}
	if cleared := st.events[1]; cleared.Action != "artifact.exception.removed" || cleared.Metadata["scope"] != "advisory" {
		t.Errorf("clear event = %s %v", cleared.Action, cleared.Metadata)
	}
}

func TestOverrideAuditAction(t *testing.T) {
	for scope, want := range map[string]string{
		"": "artifact.exception.all", "all": "artifact.exception.all", "advisory": "artifact.exception.vulnerability",
		"license": "artifact.exception.license", "min_age": "artifact.exception.release_age", "reputation": "artifact.exception.reputation",
		"signature": "artifact.exception.signature", "attestation": "artifact.exception.attestation",
	} {
		if got := overrideAuditAction(Override{Decision: policy.Allow, Scope: scope}); got != want {
			t.Errorf("scope %q: %s, want %s", scope, got, want)
		}
	}
	if got := overrideAuditAction(Override{Decision: policy.Block}); got != "artifact.block" {
		t.Errorf("block: %s", got)
	}
}

type markCall struct {
	version  string
	gates    []string
	excepted bool
	change   blockindex.Change
}

type recordingBlocked struct {
	blockindex.Store
	calls    []markCall
	resolved []markCall
}

func (r *recordingBlocked) MarkExcepted(_ context.Context, _, _, _, version string, gates []string, excepted bool, ch blockindex.Change) error {
	r.calls = append(r.calls, markCall{version, gates, excepted, ch})
	return nil
}

func (r *recordingBlocked) Resolve(_ context.Context, _, _, _, version string, gates []string, ch blockindex.Change) error {
	r.resolved = append(r.resolved, markCall{version: version, gates: gates, change: ch})
	return nil
}

// Setting an exception returns everything to active, then marks what the
// exception covers; clearing returns exceptions to active and resolves the
// manual block's own entries, so they stop hiding versions from listings.
func TestSyncBlockedIndex(t *testing.T) {
	blocked := &recordingBlocked{}
	syncBlockedIndex(context.Background(), blocked, "t1",
		Override{Ecosystem: "npm", Name: "p", Version: "1.0.0", Decision: policy.Allow, Scope: policy.GateAdvisory}, false, "u1")
	if len(blocked.calls) != 2 || blocked.calls[0].excepted || !blocked.calls[1].excepted ||
		!slices.Equal(blocked.calls[1].gates, []string{policy.GateAdvisory}) {
		t.Fatalf("set calls = %+v", blocked.calls)
	}
	if ch := blocked.calls[1].change; ch != (blockindex.Change{By: "u1", Cause: blockindex.CauseException}) {
		t.Fatalf("exception change = %+v, want u1's exception", ch)
	}

	if len(blocked.resolved) != 0 {
		t.Fatalf("setting an exception resolved entries: %+v", blocked.resolved)
	}

	blocked.calls = nil
	syncBlockedIndex(context.Background(), blocked, "t1", Override{Ecosystem: "npm", Name: "p", Version: "1.0.0"}, true, "u2")
	if len(blocked.calls) != 1 || blocked.calls[0].excepted {
		t.Fatalf("clear calls = %+v", blocked.calls)
	}
	if len(blocked.resolved) != 1 || blocked.resolved[0].version != "1.0.0" ||
		!slices.Equal(blocked.resolved[0].gates, []string{policy.GateGovernance}) {
		t.Fatalf("clearing a block must resolve its governance entries: %+v", blocked.resolved)
	}
	if ch := blocked.resolved[0].change; ch != (blockindex.Change{By: "u2", Cause: blockindex.CauseBlockRemoved}) {
		t.Fatalf("clear change = %+v, want u2 removing the block", ch)
	}

	blocked.calls, blocked.resolved = nil, nil
	syncBlockedIndex(context.Background(), blocked, "t1", Override{Ecosystem: "npm", Name: "p", Decision: policy.Block}, false, "u1")
	if len(blocked.calls) != 1 || len(blocked.resolved) != 0 {
		t.Fatalf("a block marks nothing excepted and resolves nothing: %+v %+v", blocked.calls, blocked.resolved)
	}
}

// Through the routes: a manual block is stored with the person who set it
// (its refusals name them), and clearing it or adding an exception records
// the person who did, for single and batch requests alike.
func TestRoutes_RecordWhoBlockedAndUnblocked(t *testing.T) {
	store := newFakeStore()
	blocked := &recordingBlocked{}
	router := newTestServerBlocked(store, nil, nil, blocked, "u1")

	rec := doRequest(t, router, http.MethodPost, govPath, map[string]any{"ecosystem": "npm", "name": "evil", "decision": "block"})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("block: %d %s", rec.Code, rec.Body.String())
	}
	checker := &Checker{Store: store}
	v, err := checker.Check(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "evil", Version: "1.0.0"})
	if err != nil || v.Decision != policy.Block || v.DecidedBy != "u1" {
		t.Fatalf("block verdict = %+v, %v; want blocked by u1", v, err)
	}

	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&name=evil", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body.String())
	}
	if len(blocked.resolved) != 1 || blocked.resolved[0].change != (blockindex.Change{By: "u1", Cause: blockindex.CauseBlockRemoved}) {
		t.Fatalf("clear resolved = %+v, want u1 removing the block", blocked.resolved)
	}

	blocked.calls = nil
	rec = doRequest(t, router, http.MethodPost, govPath, map[string]any{"ecosystem": "npm", "name": "risky", "decision": "allow", "reason": "vetted", "scope": "advisory"})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("exception: %d %s", rec.Code, rec.Body.String())
	}
	last := blocked.calls[len(blocked.calls)-1]
	if !last.excepted || last.change != (blockindex.Change{By: "u1", Cause: blockindex.CauseException}) {
		t.Fatalf("exception calls = %+v, want u1's exception", blocked.calls)
	}

	blocked.resolved = nil
	rec = doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{{Action: "clear", Ecosystem: "npm", Name: "risky"}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	if len(blocked.resolved) != 1 || blocked.resolved[0].change.By != "u1" {
		t.Fatalf("batch clear resolved = %+v, want u1", blocked.resolved)
	}
}
