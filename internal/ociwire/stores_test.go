package ociwire_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
)

func TestBehavioursMemory(t *testing.T) {
	runBehaviours(t, func(t *testing.T) *env {
		a := ociregistry.Scope{TenantID: uuid.NewString(), RegistryID: uuid.NewString()}
		b := ociregistry.Scope{TenantID: uuid.NewString(), RegistryID: uuid.NewString()}
		return newEnv(t, memory.New(), a, b)
	})
}

func TestBehavioursPostgres(t *testing.T) {
	runBehaviours(t, func(t *testing.T) *env {
		f := pgtest.New(t)
		return newEnv(t, ocipg.New(f.DB), f.A, f.B)
	})
}
