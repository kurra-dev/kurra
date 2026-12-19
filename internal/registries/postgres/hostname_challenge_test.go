package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/registries"
)

func TestHostnameChallengeIsStableAndPerTenant(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	one, two := e.tenant(t), e.tenant(t)

	// Asked for the first time by several requests at once.
	got := make([]string, 8)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			token, err := e.store.HostnameChallenge(ctx, one)
			if err != nil {
				t.Error(err)
			}
			got[i] = token
		})
	}
	wg.Wait()
	for _, token := range got {
		if token != got[0] || len(token) < 20 {
			t.Fatalf("tokens = %q, want one long token", got)
		}
	}
	other, err := e.store.HostnameChallenge(ctx, two)
	if err != nil || other == got[0] {
		t.Errorf("another tenant's token = %q, %v", other, err)
	}
	if _, err := e.store.HostnameChallenge(ctx, uuid.NewString()); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("no such tenant: %v, want ErrNotFound", err)
	}
}
