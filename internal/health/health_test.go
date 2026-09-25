package health

import "testing"

func TestClassify_BelowMinSamples_ReturnsUnknown(t *testing.T) {
	if got := Classify(MinSamples-1, 0); got != "unknown" {
		t.Fatalf("Classify(%d, 0) = %q, want unknown", MinSamples-1, got)
	}
}

func TestClassify_Thresholds(t *testing.T) {
	tests := []struct {
		name                string
		successes, failures int
		want                string
	}{
		{"exactly 95%", 95, 5, "ok"},
		{"just under 95%", 94, 6, "degraded"},
		{"exactly 50%", 50, 50, "degraded"},
		{"just under 50%", 49, 51, "down"},
		{"all success", 10, 0, "ok"},
		{"all failure", 0, 10, "down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.successes, tt.failures); got != tt.want {
				t.Fatalf("Classify(%d, %d) = %q, want %q", tt.successes, tt.failures, got, tt.want)
			}
		})
	}
}
