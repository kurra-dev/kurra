package postgres_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A token with neither a user nor a service principal behind it has no live
// owner to bound it. Only the bootstrap token is minted that way on purpose;
// any other such token is one whose owner was deleted, and is refused.
func TestSecaudit_VerifyTokenRefusesOrphanedTokens(t *testing.T) {
	t.Run("owner's user row deleted behind the stores' back", func(t *testing.T) {
		e := newScopeEnv(t)
		owner := e.member(t, tenancy.RoleAdmin)
		tok, err := e.tokens.CreateToken(e.ctx, e.tenantID, "ci", tenancy.RoleAdmin, owner)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); err != nil {
			t.Fatalf("VerifyToken: %v", err)
		}
		if _, err := e.database.NewRaw("DELETE FROM users WHERE id = ?", owner).Exec(e.ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("orphaned token: err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("an unattributed token that is not the bootstrap token", func(t *testing.T) {
		e := newScopeEnv(t)
		tok, err := e.tokens.CreateToken(e.ctx, e.tenantID, "ci", tenancy.RoleAdmin, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("unattributed token: err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("the bootstrap token still works", func(t *testing.T) {
		e := newScopeEnv(t)
		tok, err := e.tokens.CreateToken(e.ctx, e.tenantID, auth.BootstrapTokenName, tenancy.RoleAdmin, "")
		if err != nil {
			t.Fatal(err)
		}
		p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext)
		if err != nil || !p.BootstrapToken {
			t.Fatalf("bootstrap token: %+v, %v; want it verified as the bootstrap token", p, err)
		}
	})

	t.Run("a service principal's token still works", func(t *testing.T) {
		e := newScopeEnv(t)
		sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", e.systemRoleID(t, tenancy.RolePublisher), "")
		if err != nil {
			t.Fatal(err)
		}
		tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "deploy", nil, pullAll)
		if err != nil {
			t.Fatal(err)
		}
		p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext)
		if err != nil || p.ServicePrincipalID != sp.ID {
			t.Fatalf("service principal token: %+v, %v", p, err)
		}
	})
}
