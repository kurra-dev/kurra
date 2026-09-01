package session

import (
	"testing"
	"time"
)

func TestResolveLifetimes(t *testing.T) {
	defaultMax := 30 * 24 * time.Hour
	defaultIdle := 24 * time.Hour

	cases := []struct {
		name     string
		settings map[string]any
		wantMax  time.Duration
		wantIdle time.Duration
	}{
		{
			name:     "no override falls back to defaults",
			settings: map[string]any{},
			wantMax:  defaultMax,
			wantIdle: defaultIdle,
		},
		{
			name: "both overridden",
			settings: map[string]any{
				SettingMaxLifetimeMinutesKey: float64(60),
				SettingIdleTimeoutMinutesKey: float64(15),
			},
			wantMax:  60 * time.Minute,
			wantIdle: 15 * time.Minute,
		},
		{
			name: "only one overridden — the other keeps its default",
			settings: map[string]any{
				SettingIdleTimeoutMinutesKey: float64(5),
			},
			wantMax:  defaultMax,
			wantIdle: 5 * time.Minute,
		},
		{
			name: "zero or negative is treated as unset, not immediate expiry",
			settings: map[string]any{
				SettingMaxLifetimeMinutesKey: float64(0),
				SettingIdleTimeoutMinutesKey: float64(-5),
			},
			wantMax:  defaultMax,
			wantIdle: defaultIdle,
		},
		{
			name: "wrong type (e.g. a string) falls back rather than panicking",
			settings: map[string]any{
				SettingMaxLifetimeMinutesKey: "not a number",
			},
			wantMax:  defaultMax,
			wantIdle: defaultIdle,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotMax, gotIdle := ResolveLifetimes(tc.settings, defaultMax, defaultIdle)
			if gotMax != tc.wantMax {
				t.Errorf("maxLifetime = %v, want %v", gotMax, tc.wantMax)
			}
			if gotIdle != tc.wantIdle {
				t.Errorf("idleTimeout = %v, want %v", gotIdle, tc.wantIdle)
			}
		})
	}
}
