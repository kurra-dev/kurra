package app

import (
	"runtime/debug"
	"testing"

	"github.com/kurra-dev/kurra/internal/config"
)

func TestUpstreamInflightTotal(t *testing.T) {
	prev := debug.SetMemoryLimit(1 << 30)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	for _, tc := range []struct {
		name       string
		configured int
		want       int
	}{
		{"unset derives from the memory limit", config.UpstreamMaxInflightTotalFromMemory, 792},
		{"0 is off", 0, 0},
		{"set is kept", 40, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := upstreamInflightTotal(config.Config{UpstreamMaxInflightTotal: tc.configured}); got != tc.want {
				t.Fatalf("upstreamInflightTotal = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestFillDirectMax(t *testing.T) {
	prev := debug.SetMemoryLimit(1 << 30)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	for _, tc := range []struct {
		name string
		cfg  config.Config
		want int
	}{
		{"unset derives from the memory limit", config.Config{}, 8},
		{"larger parts allow fewer", config.Config{StoragePartSizeBytes: 10 << 20}, 4},
		{"set is kept", config.Config{FillDirectMax: 3}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fillDirectMax(tc.cfg); got != tc.want {
				t.Fatalf("fillDirectMax = %d, want %d", got, tc.want)
			}
		})
	}
}
