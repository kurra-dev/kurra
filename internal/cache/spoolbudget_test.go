package cache

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func spoolWith(t *testing.T, b *spoolBudget, size int) *contentSpool {
	t.Helper()
	s := newContentSpool("", b, defaultSpoolMaxFileBytes)
	if s == nil {
		t.Fatal("no spool")
	}
	t.Cleanup(s.Close)
	_, _ = s.Write(bytes.Repeat([]byte("x"), size))
	return s
}

// Concurrent fetches share a byte budget. A spool that would take the total
// past it stops being a faithful copy, which the checks treat as "could not be
// read back", while the ones already inside it carry on.
func TestSpoolBudget_ASpoolPastTheSharedLimitDegradesAndOthersCarryOn(t *testing.T) {
	b := newSpoolBudget(100)
	a := spoolWith(t, b, 60)
	over := spoolWith(t, b, 60)

	if _, ok := a.ready(); !ok {
		t.Fatal("the spool inside the budget was affected")
	}
	if _, ok := over.ready(); ok {
		t.Fatal("a spool past the budget claims to be a faithful copy")
	}
}

// A spool gives its bytes back when it is closed, and when it fails, so a
// failure does not keep the disk it was using.
func TestSpoolBudget_BytesComeBackOnCloseAndOnFailure(t *testing.T) {
	b := newSpoolBudget(100)
	a := spoolWith(t, b, 60)
	failed := spoolWith(t, b, 60) // refused; holds nothing
	if got := b.inUse(); got != 60 {
		t.Fatalf("in use = %d, want 60: a failed spool held bytes", got)
	}
	_ = failed

	a.Close()
	if got := b.inUse(); got != 0 {
		t.Fatalf("in use = %d after Close, want 0", got)
	}
	if _, ok := spoolWith(t, b, 90).ready(); !ok {
		t.Fatal("the budget was not usable again after a spool closed")
	}
}

// A spool that fails midway releases what it had written and empties its file.
func TestSpoolBudget_AFailureMidStreamFreesTheDisk(t *testing.T) {
	b := newSpoolBudget(100)
	s := spoolWith(t, b, 80)
	name := s.f.Name()
	_, _ = s.Write(bytes.Repeat([]byte("y"), 50)) // would make 130
	if b.inUse() != 0 {
		t.Fatalf("in use = %d, want 0 once the spool failed", b.inUse())
	}
	if st, err := os.Stat(name); err != nil || st.Size() != 0 {
		t.Fatalf("file after failure: %v, %v; want it emptied", st, err)
	}
}

func TestSpoolBudget_NilIsUnlimited(t *testing.T) {
	s := spoolWith(t, nil, 1<<20)
	if _, ok := s.ready(); !ok {
		t.Fatal("an unbudgeted spool failed")
	}
}

// Many spools filling at once never hold more than the budget.
func TestSpoolBudget_NeverExceededUnderConcurrency(t *testing.T) {
	const limit = 10_000
	b := newSpoolBudget(limit)
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := newContentSpool("", b, defaultSpoolMaxFileBytes)
			defer s.Close()
			chunk := bytes.Repeat([]byte("z"), 100)
			for range 50 {
				_, _ = s.Write(chunk)
				if used := b.inUse(); used > limit {
					t.Errorf("in use = %d, over the %d budget", used, limit)
					return
				}
			}
		}()
	}
	wg.Wait()
	if b.inUse() != 0 {
		t.Fatalf("in use = %d after every spool closed", b.inUse())
	}
}

func TestSpoolBudget_TheGatewayHasADefaultAndAnOption(t *testing.T) {
	gw := New(nil)
	if gw.spoolBudget == nil || gw.spoolBudget.limit != defaultSpoolBudgetBytes {
		t.Fatalf("default budget = %+v", gw.spoolBudget)
	}
	WithSpoolBudget(123)(gw)
	if gw.spoolBudget.limit != 123 {
		t.Fatalf("budget = %d after the option", gw.spoolBudget.limit)
	}
	WithSpoolBudget(-1)(gw)
	if gw.spoolBudget != nil {
		t.Fatal("a negative budget should mean unlimited")
	}
}

func TestSpool_DirAndPerFileCapHaveDefaultsAndOptions(t *testing.T) {
	gw := New(nil)
	if gw.spoolDir != "" || gw.spoolMaxFile != defaultSpoolMaxFileBytes {
		t.Fatalf("defaults = %q, %d", gw.spoolDir, gw.spoolMaxFile)
	}
	dir := t.TempDir()
	gw = New(nil, WithSpoolDir(dir), WithSpoolMaxFileBytes(1234))
	if gw.spoolDir != dir || gw.spoolMaxFile != 1234 {
		t.Fatalf("after the options = %q, %d", gw.spoolDir, gw.spoolMaxFile)
	}
	if s := gw.newSpool(); s == nil || filepath.Dir(s.f.Name()) != dir {
		t.Fatalf("spool %v not in %s", s, dir)
	} else {
		s.Close()
	}
	if WithSpoolMaxFileBytes(0)(gw); gw.spoolMaxFile != defaultSpoolMaxFileBytes {
		t.Fatalf("a zero cap = %d, want the default", gw.spoolMaxFile)
	}
}
