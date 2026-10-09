package registries

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateRetentionDays(t *testing.T) {
	for _, d := range []int{1, 30, 3650} {
		if err := ValidateRetentionDays(d); err != nil {
			t.Errorf("ValidateRetentionDays(%d) = %v", d, err)
		}
	}
	for _, d := range []int{-1, 0, 3651, 1 << 30} {
		if err := ValidateRetentionDays(d); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateRetentionDays(%d) = %v, want ErrInvalid", d, err)
		}
	}
}

func TestPastRetention(t *testing.T) {
	removedAt := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	removed := Registry{State: StateRemoved, DeletedAt: &removedAt, RetentionDays: 30}
	end := removedAt.AddDate(0, 0, 30)

	tests := []struct {
		name string
		r    Registry
		now  time.Time
		want bool
	}{
		{"just removed", removed, removedAt, false},
		{"one second before the end", removed, end.Add(-time.Second), false},
		{"exactly at the end", removed, end, true},
		{"long after", removed, end.AddDate(1, 0, 0), true},
		{"before removal (clock skew)", removed, removedAt.Add(-time.Hour), false},
		{"one day retention", Registry{State: StateRemoved, DeletedAt: &removedAt, RetentionDays: 1}, removedAt.Add(24 * time.Hour), true},
		{"active", Registry{State: StateActive, RetentionDays: 30}, end.AddDate(5, 0, 0), false},
		{"purged", Registry{State: StatePurged, DeletedAt: &removedAt, RetentionDays: 30}, end.AddDate(5, 0, 0), false},
		{"removed without a timestamp", Registry{State: StateRemoved, RetentionDays: 30}, end.AddDate(5, 0, 0), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PastRetention(tt.r, tt.now); got != tt.want {
				t.Errorf("PastRetention = %v, want %v", got, tt.want)
			}
		})
	}
}

// RestoreCutoff applies the same rule as PastRetention to one removal time.
func TestRestoreCutoff(t *testing.T) {
	now := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	cutoff := RestoreCutoff(30, now)
	for _, tt := range []struct {
		name      string
		removedAt time.Time
		want      bool // restorable
	}{
		{"just removed", now, true},
		{"one second inside", cutoff.Add(time.Second), true},
		{"exactly at the end", cutoff, false},
		{"long ago", cutoff.AddDate(-1, 0, 0), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.removedAt.After(cutoff); got != tt.want {
				t.Errorf("restorable = %v, want %v", got, tt.want)
			}
			removed := Registry{State: StateRemoved, DeletedAt: &tt.removedAt, RetentionDays: 30}
			if got := !PastRetention(removed, now); got != tt.want {
				t.Errorf("PastRetention disagrees: restorable = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetentionEnd(t *testing.T) {
	removedAt := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	got := RetentionEnd(Registry{State: StateRemoved, DeletedAt: &removedAt, RetentionDays: 30})
	if want := removedAt.AddDate(0, 0, 30); !got.Equal(want) {
		t.Errorf("RetentionEnd = %v, want %v", got, want)
	}
	if !RetentionEnd(Registry{State: StateActive}).IsZero() {
		t.Error("RetentionEnd of an active registry should be zero")
	}
}

func TestMirrorPrefix(t *testing.T) {
	r := Registry{ID: "abc", UpstreamURL: "https://registry.npmjs.org"}
	got := MirrorPrefix(r)
	// Under the registry's storage prefix, so deleting its content deletes it.
	if !strings.HasPrefix(got, StoragePrefix("abc")) || !strings.HasSuffix(got, "/") || got == StoragePrefix("abc") {
		t.Fatalf("MirrorPrefix = %q", got)
	}
	// Spelling that names the same upstream keeps the same cache.
	for _, same := range []string{"https://registry.npmjs.org/", " HTTPS://Registry.NPMJS.org ", "https://registry.npmjs.org//"} {
		if MirrorPrefix(Registry{ID: "abc", UpstreamURL: same}) != got {
			t.Errorf("MirrorPrefix(%q) differs from the canonical spelling", same)
		}
	}
	// A different upstream, or a different registry, never shares one.
	for name, other := range map[string]Registry{
		"other upstream": {ID: "abc", UpstreamURL: "https://registry.example.com"},
		"other path":     {ID: "abc", UpstreamURL: "https://registry.npmjs.org/other"},
		"other registry": {ID: "abd", UpstreamURL: "https://registry.npmjs.org"},
	} {
		if MirrorPrefix(other) == got {
			t.Errorf("%s shares the cache prefix %q", name, got)
		}
	}
}

func TestStoragePrefix(t *testing.T) {
	// The trailing slash keeps one registry's prefix from matching another
	// whose id merely starts with the same characters.
	if got := StoragePrefix("abc"); got != "abc/" {
		t.Errorf("StoragePrefix = %q", got)
	}
}
