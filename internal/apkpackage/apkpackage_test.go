package apkpackage

import (
	"testing"
	"time"
)

func TestPoolDigest(t *testing.T) {
	const reg = "11111111-1111-1111-1111-111111111111"
	if got := PoolDigest(reg, PoolKey(reg, "abc")); got != "abc" {
		t.Errorf("PoolDigest of a pool key = %q", got)
	}
	for _, key := range []string{IndexKey(reg, "abc"), PoolPrefix(reg), PoolPrefix(reg) + "a/b", PoolKey("other", "abc")} {
		if got := PoolDigest(reg, key); got != "" {
			t.Errorf("PoolDigest(%q) = %q, want empty", key, got)
		}
	}
}

func TestPackage_StateAndFileName(t *testing.T) {
	now := time.Now()
	p := Package{Name: "tool", Version: "1.0-r2"}
	if p.State() != StateReady || p.FileName() != "tool-1.0-r2.apk" {
		t.Errorf("ready package: %s %s", p.State(), p.FileName())
	}
	p.RemovedAt = &now
	if p.State() != StateRemoved {
		t.Errorf("state = %s", p.State())
	}
	p.PurgedAt = &now
	if p.State() != StatePurged {
		t.Errorf("state = %s", p.State())
	}
}

func TestSnapshot_ServedKey(t *testing.T) {
	s := Snapshot{ContentKey: "c"}
	if s.ServedKey() != "c" {
		t.Errorf("unsigned = %q", s.ServedKey())
	}
	s.SignedKey = "s"
	if s.ServedKey() != "s" {
		t.Errorf("signed = %q", s.ServedKey())
	}
}
