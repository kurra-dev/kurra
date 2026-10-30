package upstreamcred

import (
	"errors"
	"testing"
)

func TestRateLimit(t *testing.T) {
	for rate, want := range map[float64]int{0.1: 1, 1: 1, 2.5: 3, 10: 10, MaxRateLimit + 5: MaxRateLimit} {
		if got := DefaultBurst(rate); got != want {
			t.Errorf("DefaultBurst(%v) = %d, want %d", rate, got, want)
		}
	}
	for _, tc := range []struct {
		limit RateLimit
		field string
	}{
		{RateLimit{RequestsPerSecond: 0.01, Burst: 1}, ""},
		{RateLimit{RequestsPerSecond: MaxRateLimit, Burst: MaxRateLimit}, ""},
		{RateLimit{RequestsPerSecond: 0, Burst: 1}, "upstream_rate_limit.requests_per_second"},
		{RateLimit{RequestsPerSecond: -1, Burst: 1}, "upstream_rate_limit.requests_per_second"},
		{RateLimit{RequestsPerSecond: MaxRateLimit + 0.5, Burst: 1}, "upstream_rate_limit.requests_per_second"},
		{RateLimit{RequestsPerSecond: 1, Burst: 0}, "upstream_rate_limit.burst"},
		{RateLimit{RequestsPerSecond: 1, Burst: MaxRateLimit + 1}, "upstream_rate_limit.burst"},
	} {
		err := tc.limit.Validate()
		var bad *InvalidError
		switch {
		case tc.field == "" && err != nil:
			t.Errorf("%+v: %v, want valid", tc.limit, err)
		case tc.field != "" && (!errors.As(err, &bad) || bad.Field != tc.field || !errors.Is(err, ErrInvalid)):
			t.Errorf("%+v: %v, want an ErrInvalid on %s", tc.limit, err, tc.field)
		}
	}
}
