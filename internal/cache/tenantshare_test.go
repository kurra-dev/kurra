package cache

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
)

// A tenant alone takes every slot; once another tenant holds or wants one, a
// tenant holding half stops while a quarter or fewer are free.
func TestTenantSlots_ATenantPastHalfLeavesRoomForOthers(t *testing.T) {
	s := newTenantSlots(8)
	for i := range 8 {
		if !s.tryTake("big") {
			t.Fatalf("alone, slot %d refused", i+1)
		}
	}
	for range 8 {
		s.release("big")
	}

	if !s.tryTake("small") {
		t.Fatal("small refused")
	}
	taken := 0
	for s.tryTake("big") {
		taken++
	}
	if taken != 5 || s.inUse() != 6 {
		t.Fatalf("beside another tenant, big took %d (in use %d), want 5: past half while a quarter is left", taken, s.inUse())
	}
	if !s.tryTake("small") {
		t.Fatal("the other tenant was refused the room left for it")
	}
}

// A tenant waiting for a slot holds back one holding half, and gets the next
// one freed.
func TestTenantSlots_AWaitingTenantGetsTheNextSlot(t *testing.T) {
	s := newTenantSlots(4)
	for range 4 {
		if !s.tryTake("big") {
			t.Fatal("setup")
		}
	}
	got := make(chan error, 1)
	go func() {
		release, err := s.take(context.Background(), "small")
		if err == nil {
			defer release()
		}
		got <- err
	}()
	waitUntil(t, "small waits", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.waiting["small"] == 1
	})
	s.release("big")
	if s.tryTake("big") {
		t.Fatal("big took the slot freed for the waiting tenant")
	}
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

// A tenant past half the spool budget takes more only while a quarter is
// free, once another tenant holds some; alone it may use all of it.
func TestSpoolBudget_ATenantPastHalfLeavesRoomForOthers(t *testing.T) {
	b := newSpoolBudget(100)
	big, small := b.shareOf("big"), b.shareOf("small")
	if !b.reserveAs(100, big) {
		t.Fatal("alone, the whole budget was refused")
	}
	b.releaseAs(100, big)

	if !b.reserveAs(5, small) || !b.reserveAs(70, big) {
		t.Fatal("setup")
	}
	if b.reserveAs(5, big) {
		t.Fatal("past half and past three quarters beside another tenant, big took more")
	}
	if !b.reserveAs(20, small) {
		t.Fatal("the other tenant was refused the room left for it")
	}
	b.releaseAs(25, small)
	if !b.reserveAs(25, big) {
		t.Fatal("once the other tenant left, big could not use the rest")
	}
}

// One tenant's artifact calls toward many hosts take at most half the
// replica's cap, so another tenant still gets slots.
func TestUpstreamInflight_ATenantTakesHalfTheReplicaCap(t *testing.T) {
	gw := totalGateway(0, 0, 4, 30*time.Millisecond)
	held := newHeldAdapter()
	big := auth.Principal{TenantID: "big"}
	var dones []<-chan error
	for i := range 2 {
		dones = append(dones, fetchInBackground(gw, big, coldArt(fmt.Sprintf("b%d", i)), hostHeldAdapter{held, fmt.Sprintf("h%d", i)}))
	}
	waitUntil(t, "big holds two slots", func() bool { return held.fetches.Load() == 2 })
	if _, _, err := gw.FetchWithAdapter(context.Background(), big, coldArt("b2"), hostHeldAdapter{held, "h2"}); !isBusy(err) {
		t.Fatalf("big's third call: err = %v, want ErrUpstreamBusy past its half", err)
	}
	other := fetchInBackground(gw, auth.Principal{TenantID: "small"}, coldArt("s0"), hostHeldAdapter{held, "h3"})
	waitUntil(t, "small gets a slot", func() bool { return held.fetches.Load() == 3 })
	close(held.release)
	for _, done := range append(dones, other) {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, upstreamTotalKey, upstreamTenantKey("big"), upstreamTenantKey("small"))
}

func TestTenantShareOf(t *testing.T) {
	for _, tc := range []struct{ total, perTenant, want int }{
		{0, 16, 0},
		{792, 16, 396},
		{20, 16, 16},
		{8, 16, 8},
		{3, 0, 1},
	} {
		if got := tenantShareOf(tc.total, tc.perTenant); got != tc.want {
			t.Errorf("tenantShareOf(%d, %d) = %d, want %d", tc.total, tc.perTenant, got, tc.want)
		}
	}
}
