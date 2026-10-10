package main

import "testing"

type recordedInvalidation struct{ tenant, ecosystem, name string }

type recordingBlocklistInvalidator struct{ got []recordedInvalidation }

func (r *recordingBlocklistInvalidator) Invalidate(tenantID, ecosystem, name string) {
	r.got = append(r.got, recordedInvalidation{tenantID, ecosystem, name})
}

func TestLateBlocklistInvalidator(t *testing.T) {
	var late lateBlocklistInvalidator
	late.Invalidate("t1", "apt", "perl") // before the cache exists: nothing to do, no panic

	inner := &recordingBlocklistInvalidator{}
	late.Set(inner)
	late.Invalidate("t1", "apt", "perl")
	if len(inner.got) != 1 || inner.got[0] != (recordedInvalidation{"t1", "apt", "perl"}) {
		t.Fatalf("forwarded = %v, want the one call made after Set", inner.got)
	}
}
