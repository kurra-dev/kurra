package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func (e *membersEnv) mint(t *testing.T, tenantID, userID string) auth.Token {
	t.Helper()
	tok, err := e.tokens.CreateToken(context.Background(), tenantID, "ci", tenancy.RolePublisher, userID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if _, err := e.tokens.VerifyToken(context.Background(), tok.Plaintext); err != nil {
		t.Fatalf("a fresh member token must verify: %v", err)
	}
	return tok
}

func (e *membersEnv) refused(t *testing.T, tok auth.Token, what string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.tokens.VerifyToken(ctx, tok.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("%s: VerifyToken err = %v, want ErrInvalidToken", what, err)
	}
	var live bool
	if err := e.db.NewRaw("SELECT revoked_at IS NULL FROM api_tokens WHERE id = ?", tok.ID).Scan(ctx, &live); err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatalf("%s: the token is still listed as live", what)
	}
}

// Deleting a user revokes every token they created, so none of them is
// left without an owner to bound it.
func TestSecaudit_DeleteUserRevokesTheirTokens(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	u := e.add(t, orgID, t1, "gone@example.com", tenancy.RolePublisher)
	e.add(t, orgID, t2, "gone@example.com", tenancy.RolePublisher)
	tok1, tok2 := e.mint(t, t1, u.ID), e.mint(t, t2, u.ID)

	if err := e.tenancy.DeleteUser(ctx, u.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := e.tenancy.GetUser(ctx, u.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetUser: %v, want ErrNotFound", err)
	}
	e.refused(t, tok1, "token in the first tenant")
	e.refused(t, tok2, "token in the second tenant")
}

// A token in a tenant the user already left stays dead when their last
// removal deletes the user row.
func TestSecaudit_LastRemovalDoesNotReviveTokensElsewhere(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	t2 := e.tenantIn(t, orgID)
	e.add(t, orgID, t1, "root@example.com", tenancy.RoleAdmin)
	u := e.add(t, orgID, t1, "u@example.com", tenancy.RolePublisher)
	e.add(t, orgID, t2, "u@example.com", tenancy.RolePublisher)
	there := e.mint(t, t2, u.ID)

	if err := e.tenancy.RemoveMembership(ctx, u.ID, t2); err != nil {
		t.Fatalf("RemoveMembership: %v", err)
	}
	if _, err := e.tokens.VerifyToken(ctx, there.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("token after leaving its tenant: %v, want ErrInvalidToken", err)
	}
	res, err := e.tenancy.RemoveMember(ctx, t1, u.ID)
	if err != nil || !res.UserDeleted {
		t.Fatalf("RemoveMember = %+v, %v; want the user deleted", res, err)
	}
	e.refused(t, there, "token in the tenant left earlier")
}

// Leaving a tenant revokes the user's tokens there, so joining it again
// does not bring them back.
func TestSecaudit_RemoveMembershipRevokesTheTenantsTokens(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, t1 := e.orgAndTenant(t)
	u := e.add(t, orgID, t1, "back@example.com", tenancy.RolePublisher)
	tok := e.mint(t, t1, u.ID)
	sess := e.session(t, u.ID, t1)

	if err := e.tenancy.RemoveMembership(ctx, u.ID, t1); err != nil {
		t.Fatalf("RemoveMembership: %v", err)
	}
	if _, err := e.tenancy.AddMembership(ctx, u.ID, t1, tenancy.RolePublisher); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	e.refused(t, tok, "token from before leaving")
	var live bool
	if err := e.db.NewRaw("SELECT revoked_at IS NULL FROM sessions WHERE id = ?", sess).Scan(ctx, &live); err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("session from before leaving is still live")
	}
}
