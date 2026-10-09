// Package ecosystems lists every adapter the conformance suite knows.
package ecosystems

import (
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/npm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

// All returns the registered adapters.
func All() []engine.Adapter {
	return []engine.Adapter{npm.Adapter{}}
}
