package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// countingCodes counts Consume calls on a shared store.
type countingCodes struct {
	oauthcode.Store
	mu    sync.Mutex
	calls []string
}

func (c *countingCodes) Consume(ctx context.Context, nonce string, expiresAt time.Time) (bool, error) {
	c.mu.Lock()
	c.calls = append(c.calls, nonce)
	c.mu.Unlock()
	return c.Store.Consume(ctx, nonce, expiresAt)
}

func (c *countingCodes) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// A failed PKCE (or redirect_uri, or client_id) attempt must not burn the
// code: the legitimate client holding the verifier must still be able to
// exchange it.
func TestTerraformTokenHandler_FailedAttemptsDoNotBurnTheCode(t *testing.T) {
	codes := &countingCodes{Store: oauthcode.NewMemory()}
	deps := Deps{Tokens: newFakeTokenStore(), OAuthCodes: codes}
	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	if got := terraformExchangeStatus(deps, code, redirectURI, "attacker-guess"); got != http.StatusBadRequest {
		t.Fatalf("wrong verifier status = %d, want 400", got)
	}
	if got := terraformExchangeStatus(deps, code, "http://localhost:1/other", verifier); got != http.StatusBadRequest {
		t.Fatalf("wrong redirect_uri status = %d, want 400", got)
	}
	if codes.count() != 0 {
		t.Fatalf("a failed attempt reached the single-use store %d time(s), want 0", codes.count())
	}
	if got := terraformExchangeStatus(deps, code, redirectURI, verifier); got != http.StatusOK {
		t.Fatalf("legitimate exchange after failed attempts = %d, want 200 (code was burned by the failed attempts)", got)
	}
	if codes.count() != 1 {
		t.Fatalf("store consulted %d times for one valid exchange, want 1", codes.count())
	}
}

// A code signed for no user is refused before it is consumed.
func TestTerraformTokenHandler_UnattributedCodeIsNotConsumed(t *testing.T) {
	codes := &countingCodes{Store: oauthcode.NewMemory()}
	deps := Deps{Tokens: newFakeTokenStore(), OAuthCodes: codes}
	verifier, challenge := terraformOAuthPKCE()
	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID:      "t1",
		Role:          string(tenancy.RolePublisher),
		RedirectURI:   "http://localhost:10000/callback",
		ClientID:      terraformOAuthClientID,
		CodeChallenge: challenge,
		ExpiresAt:     time.Now().Add(terraformOAuthCodeTTL),
	})

	if got := terraformExchangeStatus(deps, code, "http://localhost:10000/callback", verifier); got != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", got)
	}
	if codes.count() != 0 {
		t.Fatalf("an unattributed code reached the single-use store %d time(s), want 0", codes.count())
	}
}

// syncTokens serializes the fake token store so concurrent exchanges can share it.
type syncTokens struct {
	*fakeTokenStore
	mu sync.Mutex
}

func (s *syncTokens) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fakeTokenStore.CreateScopedToken(ctx, tenantID, name, role, createdBy, expiresAt, scope)
}

func (s *syncTokens) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fakeTokenStore.CreateToken(ctx, tenantID, name, role, createdBy)
}

// N concurrent valid exchanges of one code mint exactly one token.
func TestTerraformTokenHandler_ConcurrentValidExchangesMintOnce(t *testing.T) {
	tokens := &syncTokens{fakeTokenStore: newFakeTokenStore()}
	deps := Deps{Tokens: tokens, OAuthCodes: oauthcode.NewMemory()}
	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	const n = 16
	statuses := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses[i] = terraformExchangeStatus(deps, code, redirectURI, verifier)
		}()
	}
	close(start)
	wg.Wait()

	ok := 0
	for _, s := range statuses {
		switch s {
		case http.StatusOK:
			ok++
		case http.StatusBadRequest:
		default:
			t.Errorf("unexpected status %d", s)
		}
	}
	if ok != 1 {
		t.Fatalf("%d exchanges succeeded, want exactly 1 (statuses %v)", ok, statuses)
	}
	tokens.mu.Lock()
	minted := len(tokens.scoped)
	tokens.mu.Unlock()
	if minted != 1 {
		t.Fatalf("%d tokens minted, want 1", minted)
	}
}
