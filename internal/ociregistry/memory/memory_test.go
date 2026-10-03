package memory_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociregistry/metatest"
)

func TestMetaStore(t *testing.T) {
	metatest.Run(t, func(t *testing.T) metatest.Env {
		return metatest.Env{
			Store: memory.New(),
			A:     ociregistry.Scope{TenantID: uuid.NewString(), RegistryID: uuid.NewString()},
			B:     ociregistry.Scope{TenantID: uuid.NewString(), RegistryID: uuid.NewString()},
		}
	})
}
