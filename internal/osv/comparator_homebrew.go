package osv

import (
	"fmt"

	"github.com/kurra-dev/kurra/internal/homebrewversion"
)

// homebrewComparator orders Homebrew versions (<version>[_<revision>]) as
// brew's PkgVersion does. It compares version strings only: Homebrew writes
// each advisory range within one version_scheme, and a formula that changed
// scheme gets ranges for each, so a bottle is judged by its own version.
type homebrewComparator struct{}

func (homebrewComparator) Compare(a, b string) (int, error) {
	c, err := homebrewversion.Compare(a, b)
	if err != nil {
		return 0, fmt.Errorf("osv: malformed homebrew version: %w", err)
	}
	return c, nil
}
