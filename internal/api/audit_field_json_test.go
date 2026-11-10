package api

import (
	"encoding/json"

	"github.com/kurra-dev/kurra/internal/audit"
)

// auditFieldJSON is ev.Metadata[key] as JSON (object keys sorted), or "" when
// absent, so a test compares a recorded value whatever its Go type.
func auditFieldJSON(ev audit.Event, key string) string {
	v, ok := ev.Metadata[key]
	if !ok {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "!" + err.Error()
	}
	return string(b)
}
