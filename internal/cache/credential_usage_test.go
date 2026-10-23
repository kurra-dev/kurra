package cache

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// usageRecordingCredentials is fakeUpstreamCredentials that also records
// MarkUsed calls.
type usageRecordingCredentials struct {
	*fakeUpstreamCredentials
	marked [][2]string
}

func (u *usageRecordingCredentials) MarkUsed(tenantID, id string) {
	u.marked = append(u.marked, [2]string{tenantID, id})
}

func TestGatewayFetch_MarksCredentialUsedOnlyWhenApplied(t *testing.T) {
	adapter := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tarball-bytes"}}
	reg := registry.NewManager()
	reg.Register(adapter)

	creds := &usageRecordingCredentials{fakeUpstreamCredentials: newFakeUpstreamCredentials()}
	creds.set("t1", "c1", upstreamcred.Resolved{Credential: upstreamcred.Credential{Scheme: "bearer"}, Secret: "s"})

	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	gw.UpstreamCredentials = creds
	principal := auth.Principal{TenantID: "t1"}

	// A mirror without a credential marks nothing.
	anon := registry.Artifact{Ecosystem: "npm", Name: "a", Version: "1.0.0", Path: "a-1.0.0.tgz", RegistryID: "r1"}
	if rc, _, err := gw.FetchWithAdapter(context.Background(), principal, anon, adapter); err != nil {
		t.Fatalf("Fetch: %v", err)
	} else {
		rc.Close()
	}
	if len(creds.marked) != 0 {
		t.Fatalf("anonymous fetch marked %v", creds.marked)
	}

	withCred := registry.Artifact{Ecosystem: "npm", Name: "b", Version: "1.0.0", Path: "b-1.0.0.tgz", RegistryID: "r1", UpstreamCredentialID: "c1"}
	if rc, _, err := gw.FetchWithAdapter(context.Background(), principal, withCred, adapter); err != nil {
		t.Fatalf("Fetch: %v", err)
	} else {
		rc.Close()
	}
	if len(creds.marked) != 1 || creds.marked[0] != [2]string{"t1", "c1"} {
		t.Fatalf("marked = %v, want [[t1 c1]]", creds.marked)
	}

	// A credential that cannot be resolved fails closed and marks nothing.
	missing := registry.Artifact{Ecosystem: "npm", Name: "c", Version: "1.0.0", Path: "c-1.0.0.tgz", RegistryID: "r1", UpstreamCredentialID: "gone"}
	if rc, _, err := gw.FetchWithAdapter(context.Background(), principal, missing, adapter); err == nil {
		rc.Close()
		t.Fatal("want an error for a missing credential")
	}
	if len(creds.marked) != 1 {
		t.Fatalf("a failed resolve marked %v", creds.marked)
	}
}

// A store without MarkUsed (any other implementation) is fine.
func TestGatewayFetch_StoreWithoutUsageRecorderStillWorks(t *testing.T) {
	adapter := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "x"}}
	reg := registry.NewManager()
	reg.Register(adapter)
	creds := newFakeUpstreamCredentials()
	creds.set("t1", "c1", upstreamcred.Resolved{Credential: upstreamcred.Credential{Scheme: "raw"}, Secret: "s"})
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	gw.UpstreamCredentials = creds
	art := registry.Artifact{Ecosystem: "npm", Name: "d", Version: "1.0.0", Path: "d-1.0.0.tgz", RegistryID: "r1", UpstreamCredentialID: "c1"}
	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()
}
