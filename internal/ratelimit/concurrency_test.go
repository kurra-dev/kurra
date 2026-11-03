package ratelimit

import "testing"

func TestConcurrencyLimiter_TryAcquireUpToMax(t *testing.T) {
	c := NewConcurrencyLimiter()
	for i := range 3 {
		if ok, _ := c.TryAcquire("tenant", 3); !ok {
			t.Fatalf("acquire %d/3: want true", i+1)
		}
	}
}

func TestConcurrencyLimiter_RejectsAtCapacity(t *testing.T) {
	c := NewConcurrencyLimiter()
	for range 2 {
		if ok, _ := c.TryAcquire("tenant", 2); !ok {
			t.Fatal("acquire within capacity: want true")
		}
	}
	if ok, release := c.TryAcquire("tenant", 2); ok {
		t.Fatal("acquire over capacity: want false")
	} else {
		release() // must be a safe no-op even though nothing was reserved
	}
}

func TestConcurrencyLimiter_ReleaseFreesSlot(t *testing.T) {
	c := NewConcurrencyLimiter()
	ok, release := c.TryAcquire("tenant", 1)
	if !ok {
		t.Fatal("1st acquire: want true")
	}
	if ok, _ := c.TryAcquire("tenant", 1); ok {
		t.Fatal("2nd acquire before release: want false")
	}

	release()

	if ok, _ := c.TryAcquire("tenant", 1); !ok {
		t.Fatal("acquire after release: want true, slot should be free again")
	}
}

func TestConcurrencyLimiter_KeysAreIndependent(t *testing.T) {
	c := NewConcurrencyLimiter()
	if ok, _ := c.TryAcquire("tenant-a", 1); !ok {
		t.Fatal("tenant-a acquire: want true")
	}
	if ok, _ := c.TryAcquire("tenant-b", 1); !ok {
		t.Fatal("tenant-b acquire: want true, independent budget from tenant-a")
	}
}

func TestConcurrencyLimiter_ZeroMaxDisabled(t *testing.T) {
	c := NewConcurrencyLimiter()
	for range 1000 {
		ok, release := c.TryAcquire("tenant", 0)
		if !ok {
			t.Fatal("acquire with limit disabled: want true")
		}
		release()
	}
}

func TestConcurrencyLimiter_InUseAndLimit(t *testing.T) {
	c := NewConcurrencyLimiter()
	_, release := c.TryAcquire("tenant", 3)
	c.TryAcquire("tenant", 3)
	c.TryAcquire("other", 3)
	if n := c.InUse("tenant"); n != 2 {
		t.Fatalf("InUse = %d, want 2", n)
	}
	release()
	if n := c.InUse("tenant"); n != 1 {
		t.Fatalf("InUse after a release = %d, want 1", n)
	}
	if n := c.InUse("nobody"); n != 0 {
		t.Fatalf("InUse of an unused key = %d, want 0", n)
	}
	if l := c.Limit(20); l != 20 {
		t.Fatalf("Limit(20) = %d, want 20", l)
	}
}

func TestConcurrencyLimiter_ReleaseIsSafeNoOpOnFailedAcquire(t *testing.T) {
	c := NewConcurrencyLimiter()
	if ok, _ := c.TryAcquire("tenant", 1); !ok {
		t.Fatal("1st acquire: want true")
	}
	_, release := c.TryAcquire("tenant", 1) // fails, at capacity
	release()
	release() // calling twice must not corrupt shared state

	if ok, _ := c.TryAcquire("tenant", 1); ok {
		t.Fatal("acquire after only-the-holder released nothing: want false, slot never freed")
	}
}
