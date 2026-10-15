package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/registries"
)

// discoveryResponse is what a client needs to know about this deployment
// before it has a registry to ask.
type discoveryResponse struct {
	// BaseURL is this instance's public base URL (KURRA_BASE_URL), without a
	// trailing slash: the origin path-addressed registries are served on
	// (<base_url>/<ecosystem>/<slug>/).
	BaseURL string `json:"base_url"`
	// RegistryBaseDomain is the domain hostname-addressed registries live
	// under (<slug>.<registry_base_domain>). Empty when none is configured,
	// in which case a hostname-addressed registry cannot be created.
	RegistryBaseDomain string `json:"registry_base_domain"`
	// RegistryScheme is the scheme clients use to reach a hostname-addressed
	// registry: "https", or "http" in a dev setup.
	RegistryScheme string `json:"registry_scheme" enums:"http,https"`
} //@name Discovery

// discoveryHandler serves GET /api/v1/discovery.
//
// @Summary		Discover the deployment
// @Description	Any authenticated principal. The same for every tenant and non-sensitive. The public base URL path-addressed
// @Description	registries are served on, the registry base domain hostname-addressed registries (Docker, Terraform, Helm OCI)
// @Description	are created under (empty when the deployment has none), and the scheme clients use to reach those.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	discoveryResponse
// @Router			/api/v1/discovery [get]
func discoveryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		baseURL := strings.TrimRight(deps.BaseURL, "/")
		if baseURL == "" {
			baseURL = SelfBaseURL(c)
		}
		c.JSON(http.StatusOK, discoveryResponse{
			BaseURL:            baseURL,
			RegistryBaseDomain: deps.RegistryBaseDomain,
			RegistryScheme:     registries.HostnameScheme(baseURL),
		})
	}
}
