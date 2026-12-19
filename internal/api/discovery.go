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
	// RegistryHostnameVerify says how a custom registry hostname outside the
	// registry base domain is proven to belong to whoever claims it: "cname"
	// wants a CNAME record to the registry's platform hostname and the
	// tenant's TXT record, checked when the hostname is claimed; "off"
	// accepts any valid name.
	RegistryHostnameVerify string `json:"registry_hostname_verify" enums:"cname,off"`
	// HomebrewMetadata says whether <base_url>/homebrew/api/ serves Homebrew's
	// signed metadata (KURRA_HOMEBREW_METADATA_ENABLED). When it does not,
	// brew reads that from formulae.brew.sh, and only bottles come through
	// kurra.
	HomebrewMetadata bool `json:"homebrew_metadata"`
} //@name Discovery

// discoveryHandler serves GET /api/v1/discovery.
//
// @Summary		Discover the deployment
// @Description	Any authenticated principal. The same for every tenant and non-sensitive. The public base URL path-addressed
// @Description	registries are served on, the registry base domain hostname-addressed registries (Docker, Terraform, Helm OCI)
// @Description	are created under (empty when the deployment has none), the scheme clients use to reach those, and how a
// @Description	custom hostname outside that domain is verified (`cname` or `off`), and whether Homebrew's metadata is served.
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
		verify := hostnameVerifyCNAME
		if deps.RegistryHostnameVerify == hostnameVerifyOff {
			verify = hostnameVerifyOff
		}
		c.JSON(http.StatusOK, discoveryResponse{
			BaseURL:                baseURL,
			RegistryBaseDomain:     deps.RegistryBaseDomain,
			RegistryScheme:         registries.HostnameScheme(baseURL),
			RegistryHostnameVerify: verify,
			HomebrewMetadata:       deps.HomebrewMetadata != nil,
		})
	}
}
