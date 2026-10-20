package postgres_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// orgAccount is one person's organization-scoped user in its own organization.
type orgAccount struct {
	user   tenancy.User
	tenant tenancy.Tenant
}

type crossOrgEnv struct {
	fenceEnv
	db *bun.DB
	a  orgAccount // org A: the fence env's own user
}

func newCrossOrgEnv(t *testing.T) crossOrgEnv {
	t.Helper()
	e := newFenceEnv(t) // org A: e.user in e.tenant
	database, err := db.Connect(e.ctx, os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return crossOrgEnv{fenceEnv: e, db: database, a: orgAccount{user: e.user, tenant: e.tenant}}
}

// accountInNewOrg gives the same person (same email) an account in a new
// organization.
func (e crossOrgEnv) accountInNewOrg(t *testing.T, name string) orgAccount {
	t.Helper()
	org, err := orgpg.New(e.db).CreateOrganization(e.ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := e.tenancy.CreateTenant(e.ctx, org.ID, name, uniqueSlug("t"+strings.ToLower(name)))
	if err != nil {
		t.Fatal(err)
	}
	user, err := e.tenancy.CreateUser(e.ctx, org.ID, "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.tenancy.AddMembership(e.ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	return orgAccount{user: user, tenant: tenant}
}

// signIn creates a fresh session for acct and returns its plaintext and principal.
func (e crossOrgEnv) signIn(t *testing.T, acct orgAccount) (string, session.Session) {
	t.Helper()
	plain, sess, err := e.sessions.Create(e.ctx, acct.user.ID, acct.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return plain, sess
}

// derive mints a session for target exactly as the tenant switch does: the
// parent's auth time and root user, through CreateFrom.
func (e crossOrgEnv) derive(t *testing.T, parentPlain string, target orgAccount) string {
	t.Helper()
	parent, err := e.sessions.Verify(e.ctx, parentPlain)
	if err != nil {
		t.Fatalf("verify parent: %v", err)
	}
	root := parent.SessionRootUserID
	plain, _, err := session.CreateFrom(e.ctx, e.sessions, target.user.ID, target.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour,
		session.Origin{AuthTime: parent.SessionAuthTime, RootUserID: root})
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func (e crossOrgEnv) mustVerify(t *testing.T, plain, what string) {
	t.Helper()
	if _, err := e.sessions.Verify(e.ctx, plain); err != nil {
		t.Fatalf("%s should verify: %v", what, err)
	}
}

func (e crossOrgEnv) mustBeRevoked(t *testing.T, plain, what string) {
	t.Helper()
	if _, err := e.sessions.Verify(e.ctx, plain); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("%s still verifies (err=%v), want ErrInvalidSession", what, err)
	}
}

// A session derived across organizations dies when the user whose sign-in it
// descends from is revoked everywhere.
func TestCrossOrgDerivedSessionDiesWithParentUserRevoke(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	parent, _ := e.signIn(t, e.a)
	derived := e.derive(t, parent, b)
	e.mustVerify(t, derived, "derived session before the revoke")

	time.Sleep(20 * time.Millisecond)
	if err := e.sessions.RevokeAllForUser(e.ctx, e.a.user.ID); err != nil {
		t.Fatal(err)
	}
	e.mustBeRevoked(t, parent, "parent session")
	e.mustBeRevoked(t, derived, "cross-org derived session")
}

// Verify reports the root the session descends from.
func TestDerivedSessionPrincipalCarriesItsRoot(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	parent, _ := e.signIn(t, e.a)
	derived := e.derive(t, parent, b)

	p, err := e.sessions.Verify(e.ctx, parent)
	if err != nil || p.SessionRootUserID != e.a.user.ID {
		t.Fatalf("fresh session root = %q, %v; want its own user %s", p.SessionRootUserID, err, e.a.user.ID)
	}
	d, err := e.sessions.Verify(e.ctx, derived)
	if err != nil || d.UserID != b.user.ID || d.SessionRootUserID != e.a.user.ID {
		t.Fatalf("derived session user %q root %q, %v; want user %s rooted at %s", d.UserID, d.SessionRootUserID, err, b.user.ID, e.a.user.ID)
	}
	if !d.SessionAuthTime.Equal(p.SessionAuthTime) {
		t.Fatalf("derived auth_time %v, want the parent's %v", d.SessionAuthTime, p.SessionAuthTime)
	}
}

// A chain A -> B -> C keeps root A, so revoking A ends C.
func TestDerivedChainKeepsTheOriginalRoot(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")
	c := e.accountInNewOrg(t, "OrgC")

	root, _ := e.signIn(t, e.a)
	viaB := e.derive(t, root, b)
	viaC := e.derive(t, viaB, c)
	if p, err := e.sessions.Verify(e.ctx, viaC); err != nil || p.SessionRootUserID != e.a.user.ID {
		t.Fatalf("chained session root = %q, %v; want %s", p.SessionRootUserID, err, e.a.user.ID)
	}

	time.Sleep(20 * time.Millisecond)
	if err := e.sessions.RevokeAllForUser(e.ctx, e.a.user.ID); err != nil {
		t.Fatal(err)
	}
	e.mustBeRevoked(t, viaB, "session derived into B")
	e.mustBeRevoked(t, viaC, "session derived into C")
}

// Revoking a derived user does not end the root's sessions: an administrator of
// the other organization cannot sign the person out of theirs.
func TestRevokeDerivedUserDoesNotEndRootSessions(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	root, _ := e.signIn(t, e.a)
	derived := e.derive(t, root, b)

	time.Sleep(20 * time.Millisecond)
	if err := e.sessions.RevokeAllForUser(e.ctx, b.user.ID); err != nil {
		t.Fatal(err)
	}
	e.mustBeRevoked(t, derived, "the revoked user's own session")
	e.mustVerify(t, root, "the root session")
}

// "Log out my other sessions" from the root ends the derived sessions too,
// and keeps the session it was pressed from.
func TestRevokeAllForUserExcept_EndsDerivedCrossOrgSessions(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	keep, keepSess := e.signIn(t, e.a)
	other, _ := e.signIn(t, e.a)
	derived := e.derive(t, keep, b)

	if err := e.sessions.RevokeAllForUserExcept(e.ctx, e.a.user.ID, keepSess.ID); err != nil {
		t.Fatal(err)
	}
	e.mustVerify(t, keep, "the exempt session")
	e.mustBeRevoked(t, other, "another session of the same user")
	e.mustBeRevoked(t, derived, "the cross-org derived session")
}

// Pressed from a derived session, sweeping the root's family as well ends the
// root session and keeps only the current one.
func TestRevokeAllForUserExcept_FromTheDerivedSideWithRoot(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	root, _ := e.signIn(t, e.a)
	derived := e.derive(t, root, b)
	dp, err := e.sessions.Verify(e.ctx, derived)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{dp.UserID, dp.SessionRootUserID} {
		if err := e.sessions.RevokeAllForUserExcept(e.ctx, id, dp.SessionID); err != nil {
			t.Fatal(err)
		}
	}
	e.mustVerify(t, derived, "the current derived session")
	e.mustBeRevoked(t, root, "the root session")
}

// A derived session created after a user-wide revoke, with the pre-revoke auth
// time it inherited, is fenced the moment it lands.
func TestDerivedSessionCreatedDuringRevokeIsFenced(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	parent, _ := e.signIn(t, e.a)
	p, err := e.sessions.Verify(e.ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := e.sessions.RevokeAllForUser(e.ctx, e.a.user.ID); err != nil {
		t.Fatal(err)
	}
	late, _, err := session.CreateFrom(e.ctx, e.sessions, b.user.ID, b.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour,
		session.Origin{AuthTime: p.SessionAuthTime, RootUserID: e.a.user.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.mustBeRevoked(t, late, "a derived session created after the revoke")
}

// A tenant-scoped sign-out of the root user does not reach the session another
// organization authorises.
func TestTenantScopedRevokeDoesNotEndCrossOrgDerived(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")

	root, _ := e.signIn(t, e.a)
	derived := e.derive(t, root, b)

	time.Sleep(20 * time.Millisecond)
	if err := e.sessions.RevokeAllForUserInTenant(e.ctx, e.a.user.ID, e.a.tenant.ID); err != nil {
		t.Fatal(err)
	}
	e.mustBeRevoked(t, root, "the root session in the revoked tenant")
	e.mustVerify(t, derived, "the session in the other organization")
}

// A session written before the column existed (NULL root) is its own root.
func TestSessionWithoutRootIsItsOwnRoot(t *testing.T) {
	e := newCrossOrgEnv(t)

	plain, _ := e.signIn(t, e.a)
	if _, err := e.db.ExecContext(e.ctx, "UPDATE sessions SET root_user_id = NULL WHERE user_id = ?", e.a.user.ID); err != nil {
		t.Fatal(err)
	}
	p, err := e.sessions.Verify(e.ctx, plain)
	if err != nil || p.SessionRootUserID != e.a.user.ID {
		t.Fatalf("root = %q, %v; want the session's own user", p.SessionRootUserID, err)
	}
}

// The migration's backfill links a live derived session to the fresh sign-in
// it was copied from, and leaves fresh and same-organization rows alone.
func TestRootUserBackfillLinksLegacyDerivedSessions(t *testing.T) {
	e := newCrossOrgEnv(t)
	b := e.accountInNewOrg(t, "OrgB")
	c := e.accountInNewOrg(t, "OrgC")

	root, rootSess := e.signIn(t, e.a)
	// Legacy shape: derived sessions through Create (no root recorded), one hop
	// each from the root and from the first derived session.
	rp, err := e.sessions.Verify(e.ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // the derived rows are created after their auth_time
	_, bSess, err := e.sessions.Create(e.ctx, b.user.ID, b.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, rp.SessionAuthTime)
	if err != nil {
		t.Fatal(err)
	}
	_, cSess, err := e.sessions.Create(e.ctx, c.user.ID, c.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, rp.SessionAuthTime)
	if err != nil {
		t.Fatal(err)
	}
	_, freshSess := e.signIn(t, b) // a fresh sign-in of B: not derived

	sqlText, err := os.ReadFile("../../db/migrations/20261020090000_session_root_user.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, backfill, ok := strings.Cut(string(sqlText), "UPDATE sessions d")
	if !ok {
		t.Fatal("backfill statement not found in the migration")
	}
	if _, err := e.db.ExecContext(e.ctx, "UPDATE sessions d"+backfill); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	rootOf := func(id string) *string {
		var r *string
		if err := e.db.NewSelect().Table("sessions").Column("root_user_id").Where("id = ?", id).Scan(e.ctx, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, d := range []session.Session{bSess, cSess} {
		if got := rootOf(d.ID); got == nil || *got != e.a.user.ID {
			t.Errorf("derived session %s root = %v, want %s", d.ID, got, e.a.user.ID)
		}
	}
	for what, id := range map[string]string{"root": rootSess.ID, "fresh sign-in": freshSess.ID} {
		if got := rootOf(id); got != nil {
			t.Errorf("%s session root = %s, want it left NULL", what, *got)
		}
	}
}
