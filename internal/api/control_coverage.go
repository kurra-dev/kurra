package api

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/settings"
)

// uncoveredSettingsHeader lists the per-ecosystem overrides of a settings
// write that do nothing, as "<setting>.<ecosystem>".
const uncoveredSettingsHeader = "X-Kurra-Uncovered-Settings"

// overrideControls maps each per-ecosystem override setting to the control it
// configures.
var overrideControls = map[string]controlcoverage.Control{
	settings.KeyMinAgeOverrides:            controlcoverage.MinimumAge,
	settings.KeySignaturePolicyOverrides:   controlcoverage.RegistrySignature,
	settings.KeyAttestationPolicyOverrides: controlcoverage.BuildAttestation,
}

// overrideDoesSomething says whether an override value would change anything
// were its ecosystem covered: a number of days above zero, or a mode other than off.
func overrideDoesSomething(v any) bool {
	switch n := v.(type) {
	case float64:
		return n > 0
	case int:
		return n > 0
	case int64:
		return n > 0
	case string:
		return n != "" && n != "off"
	}
	return false
}

// warnUncoveredSettings reports, in a response header and the log, each
// override in set for an ecosystem its control does not cover. The write is
// not refused: a refusal would block every later save of a settings map that
// already holds one, and the override is harmless where it does nothing.
func warnUncoveredSettings(c *gin.Context, set map[string]any) {
	var uncovered []string
	for key, control := range overrideControls {
		overrides, _ := set[key].(map[string]any)
		for eco, v := range overrides {
			// A key that names no ecosystem is covered by nothing.
			known, ok := ecosystem.Parse(eco)
			if overrideDoesSomething(v) && (!ok || !controlcoverage.Applies(known, control)) {
				uncovered = append(uncovered, key+"."+eco)
			}
		}
	}
	if len(uncovered) == 0 {
		return
	}
	slices.Sort(uncovered)
	slog.WarnContext(c.Request.Context(), "settings write stored overrides for ecosystems their control does not cover", "settings", uncovered)
	c.Header(uncoveredSettingsHeader, strings.Join(uncovered, ","))
}

// controlCoverageHandler lists, for every ecosystem, which controls cover it.
//
// @Summary		List control coverage
// @Description	Any authenticated principal. For every ecosystem, whether each of name reputation, minimum release age,
// @Description	advisory blocking, license policy, registry signature and build attestation covers it, wholly, in part or
// @Description	not at all, with a note on how or why not. A setting for a control does nothing in an ecosystem it does not
// @Description	cover.
// @Tags			controls
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	controlcoverage.Document
// @Router			/api/v1/control-coverage [get]
func controlCoverageHandler() gin.HandlerFunc {
	resp := controlcoverage.Snapshot()
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, resp)
	}
}
