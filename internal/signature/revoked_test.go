package signature

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

type fixedRevocations struct {
	last time.Time
	err  error
}

func (f fixedRevocations) LastRevoked(context.Context, string, string) (time.Time, error) {
	return f.last, f.err
}

func TestStoredFor_DistrustsAVerificationMadeBeforeARevoke(t *testing.T) {
	verifiedAt := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	scope := Scope{TenantID: "t1", RegistryID: "r1"}
	verified := Record{State: StateVerified, Scheme: registry.SchemeSignature, KeyID: "K", VerifiedAt: verifiedAt}

	cases := []struct {
		name string
		rec  Record
		revs Revocations
		want bool
	}{
		{"no key was ever revoked", verified, fixedRevocations{}, true},
		{"revoked before it was verified", verified, fixedRevocations{last: verifiedAt.Add(-time.Hour)}, true},
		{"revoked after it was verified", verified, fixedRevocations{last: verifiedAt.Add(time.Minute)}, false},
		{"revoked just before it was stamped, within the clock slack", verified, fixedRevocations{last: verifiedAt.Add(-time.Second)}, false},
		{"a record kept before schemes existed", Record{State: StateVerified, KeyID: "K", VerifiedAt: verifiedAt}, fixedRevocations{last: verifiedAt.Add(time.Minute)}, false},
		{"a record with no time", Record{State: StateVerified, Scheme: registry.SchemeSignature, KeyID: "K"}, fixedRevocations{last: verifiedAt}, false},
		{"an unsigned file is not vouched for by a key", Record{State: StateUnsigned, Scheme: registry.SchemeSignature, VerifiedAt: verifiedAt}, fixedRevocations{last: verifiedAt.Add(time.Minute)}, true},
		{"a checksum database verdict names no registered key", Record{State: StateVerified, Scheme: registry.SchemeChecksumDatabase, VerifiedAt: verifiedAt}, fixedRevocations{last: verifiedAt.Add(time.Minute)}, true},
		{"a build attestation names no registered key", Record{State: StateVerified, Scheme: registry.SchemeAttestation, VerifiedAt: verifiedAt}, fixedRevocations{last: verifiedAt.Add(time.Minute)}, true},
		{"no revocation source", verified, nil, true},
		{"the revocation time cannot be read", verified, fixedRevocations{err: errors.New("db down")}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := New(nil)
			v.Revocations = c.revs
			if err := v.Save(context.Background(), "t1", "r1/docker/file", c.rec); err != nil {
				t.Fatal(err)
			}
			_, ok, err := v.StoredFor(context.Background(), scope, "r1/docker/file")
			if err != nil || ok != c.want {
				t.Fatalf("StoredFor = %v, %v; want found %v", ok, err, c.want)
			}
		})
	}
}

// A file with no registry (a record kept under the tenant) is never judged by
// a registry's revocations.
func TestStoredFor_NeedsARegistry(t *testing.T) {
	verifiedAt := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	v := New(nil)
	v.Revocations = fixedRevocations{last: verifiedAt.Add(time.Hour)}
	_ = v.Save(context.Background(), "t1", "k", Record{State: StateVerified, Scheme: registry.SchemeSignature, VerifiedAt: verifiedAt})

	if _, ok, _ := v.StoredFor(context.Background(), Scope{TenantID: "t1"}, "k"); !ok {
		t.Fatal("a record with no registry was distrusted")
	}
}

// The memo keeps a passing record for ten minutes; the revoke still reaches it.
func TestStoredFor_ReachesARecordKeptInMemory(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	v := New(newMemStore())
	v.Now = func() time.Time { return now }
	revs := &movingRevocations{}
	v.Revocations = revs
	scope := Scope{TenantID: "t1", RegistryID: "r1"}

	_ = v.Save(context.Background(), "t1", "r1/f", Record{State: StateVerified, Scheme: registry.SchemeSignature, KeyID: "K", VerifiedAt: now})
	if _, ok, _ := v.StoredFor(context.Background(), scope, "r1/f"); !ok {
		t.Fatal("a fresh verification was distrusted")
	}

	revs.last = now.Add(time.Second)
	now = now.Add(time.Minute) // still inside the memo's ten minutes
	if _, ok, _ := v.StoredFor(context.Background(), scope, "r1/f"); ok {
		t.Fatal("the memo kept a verification passing after a key was revoked")
	}
}

type movingRevocations struct{ last time.Time }

func (m *movingRevocations) LastRevoked(context.Context, string, string) (time.Time, error) {
	return m.last, nil
}
