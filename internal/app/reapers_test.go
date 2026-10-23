package app

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
)

// A module path that is not a valid escaped path is audited as stored.
func TestGoReaperSource_FallsBackToTheStoredPath(t *testing.T) {
	e := &env{now: time.Now()}
	store := keysStore(e, 0, []gomodpackage.PendingClaim{
		{ID: "a", TenantID: "t1", RegistryID: "r1", EscapedModule: "example.com/Acme", Version: "v1.0.0"},
	}, func(c gomodpackage.PendingClaim) string { return c.ID })
	claims, err := goReaperSource(store).List(context.Background(), e.now, 10)
	if err != nil || len(claims) != 1 {
		t.Fatalf("List = %v, %v", claims, err)
	}
	if want := `module="example.com/Acme" version="v1.0.0"`; claims[0].Detail != want {
		t.Fatalf("Detail = %q, want %q", claims[0].Detail, want)
	}
}
