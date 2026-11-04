package registry

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIndexMemo_LoadsOncePerKeyWithinTheTTL(t *testing.T) {
	m := NewIndexMemo[int](time.Hour, time.Hour, 4)
	var loads atomic.Int32
	load := func() (int, error) { loads.Add(1); return 7, nil }
	for range 3 {
		if v, err := m.Get("a", nil, load); err != nil || v != 7 {
			t.Fatalf("Get = %d, %v", v, err)
		}
	}
	if _, err := m.Get("b", nil, load); err != nil {
		t.Fatal(err)
	}
	if n := loads.Load(); n != 2 {
		t.Errorf("loads = %d, want 2 (one per key)", n)
	}
}

func TestIndexMemo_ReloadsAfterTheTTLAndDoesNotRememberAFailure(t *testing.T) {
	m := NewIndexMemo[int](time.Millisecond, time.Hour, 4)
	var loads int
	if _, err := m.Get("a", nil, func() (int, error) { loads++; return 0, errors.New("down") }); err == nil {
		t.Fatal("want the load's error")
	}
	if v, _ := m.Get("a", nil, func() (int, error) { loads++; return 1, nil }); v != 1 {
		t.Errorf("a failed load must not be remembered: got %d", v)
	}
	time.Sleep(5 * time.Millisecond)
	if v, _ := m.Get("a", nil, func() (int, error) { loads++; return 2, nil }); v != 2 || loads != 3 {
		t.Errorf("after the TTL: value %d after %d loads, want 2 after 3", v, loads)
	}
}

// A value that lacks what the caller wants is read again, but not more often
// than refreshAfter: a package published after the index was read must be found,
// and a request for one that does not exist must not make the index be read over
// and over.
func TestIndexMemo_ReadsAgainForWhatIsMissingButNotMoreOftenThanRefreshAfter(t *testing.T) {
	m := NewIndexMemo[map[string]bool](time.Hour, 20*time.Millisecond, 4)
	var loads int
	index := map[string]bool{"old": true}
	load := func() (map[string]bool, error) {
		loads++
		out := map[string]bool{}
		for k, v := range index {
			out[k] = v
		}
		return out, nil
	}
	has := func(name string) func(map[string]bool) bool {
		return func(m map[string]bool) bool { return m[name] }
	}

	if _, err := m.Get("k", has("old"), load); err != nil {
		t.Fatal(err)
	}
	// Missing, but the value is fresh: returned as it is.
	if v, _ := m.Get("k", has("new"), load); v["new"] || loads != 1 {
		t.Fatalf("a fresh value must not be read again: new=%v loads=%d", v["new"], loads)
	}
	// Published meanwhile; once the value is old enough it is found.
	index["new"] = true
	time.Sleep(30 * time.Millisecond)
	if v, _ := m.Get("k", has("new"), load); !v["new"] || loads != 2 {
		t.Fatalf("a stale value that lacks the package must be read again: new=%v loads=%d", v["new"], loads)
	}
	// Still missing: read again at most once per refreshAfter.
	for range 5 {
		_, _ = m.Get("k", has("nonexistent"), load)
	}
	if loads != 2 {
		t.Errorf("%d loads for repeated requests of a missing package, want no more", loads)
	}
	// Present: never read again.
	for range 5 {
		_, _ = m.Get("k", has("old"), load)
	}
	if loads != 2 {
		t.Errorf("%d loads, want 2: a present package needs no read", loads)
	}
}

func TestIndexMemo_IsBounded(t *testing.T) {
	m := NewIndexMemo[int](time.Hour, time.Hour, 2)
	for i := range 10 {
		_, _ = m.Get(string(rune('a'+i)), nil, func() (int, error) { return i, nil })
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) > 2 {
		t.Errorf("%d entries kept, want at most 2", len(m.entries))
	}
}

func TestForgetIndexMemos_EmptiesEveryMemo(t *testing.T) {
	a := NewIndexMemo[int](time.Hour, time.Hour, 4)
	b := NewIndexMemo[string](time.Hour, time.Hour, 4)
	_, _ = a.Get("k", nil, func() (int, error) { return 1, nil })
	_, _ = b.Get("k", nil, func() (string, error) { return "old", nil })
	ForgetIndexMemos()
	if got, _ := a.Get("k", nil, func() (int, error) { return 2, nil }); got != 2 {
		t.Errorf("int memo answered %d after ForgetIndexMemos, want a fresh load", got)
	}
	if got, _ := b.Get("k", nil, func() (string, error) { return "new", nil }); got != "new" {
		t.Errorf("string memo answered %q after ForgetIndexMemos, want a fresh load", got)
	}
}

func TestMemoKey_SeparatesCredentialsWithoutKeepingThem(t *testing.T) {
	anon := MemoKey("https://r", "index", nil)
	a := MemoKey("https://r", "index", &Credential{Scheme: "bearer", Token: "secret-a"})
	b := MemoKey("https://r", "index", &Credential{Scheme: "bearer", Token: "secret-b"})
	if anon == a || a == b || anon == b {
		t.Errorf("keys must differ per credential: %q %q %q", anon, a, b)
	}
	for _, k := range []string{a, b} {
		if strings.Contains(k, "secret-a") || strings.Contains(k, "secret-b") {
			t.Errorf("key %q holds the credential", k)
		}
	}
	if MemoKey("https://r", "x", nil) == anon || MemoKey("https://other", "index", nil) == anon {
		t.Error("keys must differ per path and upstream")
	}
}
