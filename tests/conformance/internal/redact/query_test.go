package redact

import (
	"strings"
	"testing"
)

func TestQuery(t *testing.T) {
	Reset()
	got := Query("X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIAEXAMPLE%2F2026&X-Amz-Expires=60&X-Amz-Signature=abc123&response-content-type=application%2Foctet-stream")
	for _, secret := range []string{"AKIAEXAMPLE", "abc123"} {
		if strings.Contains(got, secret) {
			t.Errorf("Query leaks %q: %s", secret, got)
		}
	}
	for _, kept := range []string{"X-Amz-Algorithm=AWS4-HMAC-SHA256", "X-Amz-Expires=60", "X-Amz-Signature=" + Mask, "response-content-type="} {
		if !strings.Contains(got, kept) {
			t.Errorf("Query lost %q: %s", kept, got)
		}
	}
	if Query("") != "" {
		t.Error("empty query must stay empty")
	}
	if got := Query("flag&x=1"); got != "flag&x=1" {
		t.Errorf("benign query changed: %q", got)
	}
}
