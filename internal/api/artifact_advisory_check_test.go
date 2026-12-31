package api

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestAdvisoryCheckForDetail(t *testing.T) {
	ctx := context.Background()
	deps := func(r cache.SettingsResolver) Deps {
		gw := cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()})
		gw.Settings = r
		return Deps{Gateway: gw}
	}

	got := advisoryCheckForDetail(ctx, deps(fakeSettingsResolver{settings: map[string]any{
		settings.KeyAdvisoryBlockEnabled:   true,
		settings.KeyAdvisoryBlockFirstPull: true,
	}}), "t1")
	if got == nil || !got.Enabled || !got.FirstPull {
		t.Errorf("both on = %+v", got)
	}

	// Advisory blocking is opt-in: nothing set means off.
	got = advisoryCheckForDetail(ctx, deps(fakeSettingsResolver{settings: map[string]any{}}), "t1")
	if got == nil || got.Enabled || got.FirstPull {
		t.Errorf("nothing set = %+v, want both off", got)
	}

	if got := advisoryCheckForDetail(ctx, deps(fakeSettingsResolver{err: errors.New("down")}), "t1"); got != nil {
		t.Errorf("failed read = %+v, want omitted", got)
	}
	if got := advisoryCheckForDetail(ctx, Deps{}, "t1"); got != nil {
		t.Errorf("no gateway = %+v, want omitted", got)
	}
}
