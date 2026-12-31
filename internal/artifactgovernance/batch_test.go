package artifactgovernance

import (
	"net/http"
	"testing"
)

// The single POST rejects an allow without a reason. The batch endpoint takes
// the same permission and must hold an allow to the same rule, otherwise it is
// a way to set an unreviewed, unscoped, never-expiring exception.
func TestBatch_AllowWithoutReasonIsRejected(t *testing.T) {
	// Control: the single POST refuses it.
	single := doRequest(t, newTestServer(newFakeStore(), nil), http.MethodPost, govPath,
		setOverrideRequest{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Decision: "allow"})
	if single.Code != http.StatusUnprocessableEntity {
		t.Fatalf("control: single POST allow without reason: status %d, want 422", single.Code)
	}

	store := newFakeStore()
	rec := doRequest(t, newTestServer(store, nil), http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Decision: "allow"},
	}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("batch allow without reason: status %d, want 422 like the single POST (body %s)", rec.Code, rec.Body.String())
	}
	if got, ok := store.overrides[[3]string{"npm", "left-pad", "1.3.0"}]; ok {
		t.Errorf("an unreviewed allow was stored: %+v", got)
	}
}
