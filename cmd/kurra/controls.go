package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/cache"
)

// verifyControls fails when a control this build depends on was left unwired,
// and logs which controls are on. The gateway treats an unset field as "off",
// which is right for an optional feature and silent for a protection: without
// this, forgetting one assignment in main would start a server that quietly
// applies no governance.
func verifyControls(gw *cache.Gateway, required []cache.Control) error {
	var on, off []string
	for _, c := range gw.ActiveControls() {
		if c.Active {
			on = append(on, string(c.Name))
		} else {
			off = append(off, string(c.Name))
		}
	}
	slog.Info("gateway controls", "active", strings.Join(on, ","), "inactive", strings.Join(off, ","))

	if missing := gw.MissingControls(required...); len(missing) > 0 {
		names := make([]string, len(missing))
		for i, c := range missing {
			names[i] = string(c)
		}
		return fmt.Errorf("gateway controls required by this build are not wired: %s", strings.Join(names, ", "))
	}
	return nil
}
