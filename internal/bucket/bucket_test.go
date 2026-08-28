package bucket

import "testing"

func TestGenerateExternalID_FormatAndUniqueness(t *testing.T) {
	a, err := GenerateExternalID()
	if err != nil {
		t.Fatalf("GenerateExternalID: %v", err)
	}
	b, err := GenerateExternalID()
	if err != nil {
		t.Fatalf("GenerateExternalID: %v", err)
	}

	if a == b {
		t.Fatalf("two calls returned the same external id: %q", a)
	}
	for _, id := range []string{a, b} {
		if len(id) != len("cg_ext_")+48 {
			t.Fatalf("unexpected external id length: %q (len %d)", id, len(id))
		}
		if id[:7] != "cg_ext_" {
			t.Fatalf("external id missing cg_ext_ prefix: %q", id)
		}
	}
}
