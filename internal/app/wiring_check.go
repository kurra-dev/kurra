package app

import (
	"fmt"
	"strings"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/wirecheck"
)

// verifyDeps fails when a dependency the API layer needs was left unset. The
// router treats a nil field as "off", which is right for an optional feature
// and silent for a protection: without this, forgetting one assignment in Run
// would start a server whose routes quietly skip a check or answer 501.
func verifyDeps(deps api.Deps) error {
	if missing := wirecheck.Missing(deps); len(missing) > 0 {
		return fmt.Errorf("api dependencies required by this build are not wired: %s", strings.Join(missing, ", "))
	}
	return nil
}
