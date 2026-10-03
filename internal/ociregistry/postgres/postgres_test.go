package postgres_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ociregistry/metatest"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
)

func TestMetaStore(t *testing.T) {
	metatest.Run(t, func(t *testing.T) metatest.Env {
		f := pgtest.New(t)
		return metatest.Env{Store: ocipg.New(f.DB), A: f.A, B: f.B}
	})
}
