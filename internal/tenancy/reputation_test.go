package tenancy

import "testing"

func TestReputationAction(t *testing.T) {
	if ReputationBlocks(map[string]any{}) {
		t.Fatal("unset must warn")
	}
	if !ReputationBlocks(map[string]any{ReputationActionKey: ReputationActionBlock}) {
		t.Fatal("block must refuse")
	}

	for name, tc := range map[string]struct {
		tenant, org any
		want        bool
	}{
		"org block beats tenant warn": {ReputationActionWarn, ReputationActionBlock, true},
		"org warn keeps tenant block": {ReputationActionBlock, ReputationActionWarn, true},
		"org warn keeps tenant unset": {nil, ReputationActionWarn, false},
		"org block over tenant unset": {nil, ReputationActionBlock, true},
	} {
		effective := map[string]any{}
		if tc.tenant != nil {
			effective[ReputationActionKey] = tc.tenant
		}
		if !mergeReputationSetting(effective, ReputationActionKey, tc.org) {
			t.Fatalf("%s: the key was not merged", name)
		}
		if got := ReputationBlocks(effective); got != tc.want {
			t.Errorf("%s: blocks = %v, want %v", name, got, tc.want)
		}
	}

	org := map[string]any{ReputationActionKey: ReputationActionBlock}
	if _, _, ok := ValidateReputationFloor(map[string]any{ReputationActionKey: ReputationActionWarn}, org); ok {
		t.Fatal("a tenant warn under an organization block must be refused")
	}
	if _, _, ok := ValidateReputationFloor(map[string]any{ReputationActionKey: ReputationActionWarn}, map[string]any{}); !ok {
		t.Fatal("no organization floor means no violation")
	}
}
