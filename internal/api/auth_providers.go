package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// SignInProvider is one way to start a browser sign-in on this deployment.
type SignInProvider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	LoginURL string `json:"login_url"`
}

// listSignInProvidersHandler serves GET /oauth/providers: which browser
// sign-in methods this deployment has configured, so a sign-in page shows only
// working ones. Public on purpose (it runs before any session exists) and
// carries no secret: ids and fixed paths only. A self-hosted instance lists
// its one login type; SaaS lists GitHub only, since which organization's
// identity provider applies is unknown before a person authenticates.
//
// @Summary		List sign-in providers
// @Description	The browser sign-in methods configured on this deployment. Public.
// @Tags			auth
// @Produce		json
// @Success		200	{object}	object	"{data: [{id, name, login_url}]}"
// @Router			/oauth/providers [get]
func listSignInProvidersHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		providers := []SignInProvider{}
		if deps.GitHubAuth != nil {
			providers = append(providers, SignInProvider{ID: "github", Name: "GitHub", LoginURL: "/oauth/github/login"})
		}
		providers = append(providers, deps.SignInProviders...)
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"data": providers})
	}
}
