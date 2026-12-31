package typosquat

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/policy"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		score int
		want  policy.Decision
	}{
		{0, policy.Allow},
		{29, policy.Allow},
		{30, policy.Warn},
		{65, policy.Warn},
		{66, policy.Block},
		{100, policy.Block},
	}
	for _, tc := range cases {
		if got := Classify(tc.score); got != tc.want {
			t.Errorf("Classify(%d) = %v, want %v", tc.score, got, tc.want)
		}
	}
}
