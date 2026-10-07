package rubygemshosted

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// HandleYank serves `gem yank` — DELETE /rubygems/{slug}/api/v1/gems/yank
// (gem_name, version, optional platform).
//
// @Summary		gem yank
// @Description	Removes a version, as yank does on rubygems.org: it leaves the info document,
// @Description	is marked with a "-" in versions and its .gem answers 404 at once. There is no
// @Description	unyank, and the version can never be pushed again. Needs the rubygems:delete
// @Description	permission and is not gated by the license. Parameters come from the query or a
// @Description	form body; a second yank of the version answers 422.
// @Description	https://guides.rubygems.org/rubygems-org-api/
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Param			slug		path		string	true	"Registry slug"
// @Param			gem_name	formData	string	true	"Gem name"
// @Param			version		formData	string	true	"Version"
// @Param			platform	formData	string	false	"Platform, ruby when omitted"
// @Success		200			{string}	string	"Successfully yanked gem"
// @Failure		400			{string}	string	"gem_name and version are required"
// @Failure		403			{string}	string	"missing the rubygems:delete permission"
// @Failure		404			{string}	string	"unknown registry, gem or version"
// @Failure		405			{string}	string	"the registry is a mirror"
// @Failure		422			{string}	string	"the version was removed already"
// @Router			/rubygems/{slug}/api/v1/gems/yank [delete]
func (e *Handler) HandleYank(c *gin.Context) {
	// The permission comes first: a token that may not yank has its body
	// left unread. A refusal names only what the query carries.
	query := c.Request.URL.Query()
	w := e.newWrite(c, opYank, query.Get("gem_name"), query.Get("version"))
	if !w.requirePermission(rbac.PermissionRubyGemsDelete) {
		return
	}
	params := requestParams(c)
	name, version, platform := params.Get("gem_name"), params.Get("version"), params.Get("platform")
	w.name, w.version = name, version
	if name == "" || version == "" {
		w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "gem_name and version are required")
		return
	}
	if platform != "" && platform != rubygemspackage.RubyPlatform {
		w.version = version + " (" + platform + ")"
	}
	_, removed, err := e.Store.RemoveVersion(c.Request.Context(), w.reg.TenantID, w.reg.ID, name, version, platform, principalActor(w.principal), "gem yank")
	switch {
	case errors.Is(err, rubygemspackage.ErrRemoved):
		w.fail(http.StatusUnprocessableEntity, hosted.OutcomeRefused, "The version "+version+" has already been yanked.")
		return
	case errors.Is(err, rubygemspackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "This gem could not be found, or it has no such version.")
		return
	case err != nil:
		slog.WarnContext(c.Request.Context(), "rubygems yank failed", "name", name, "version", version, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, "yank failed")
		return
	}
	e.report(c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind: hosted.EventDelete, Name: name, Version: versionToken(removed),
		Outcome: hosted.OutcomeSuccess, Detail: "operation=" + opYank,
	})
	c.String(http.StatusOK, "Successfully yanked gem: %s (%s)", name, version)
}

// HandleOwnersList serves `gem owner --list`, GET
// /rubygems/{slug}/api/v1/gems/{name}/owners.yaml. kurra has no per-gem
// ownership of its own (its roles govern who may publish at all), so the
// request is refused with 501 for a gem the registry has and 404 for one it
// does not.
func (e *Handler) HandleOwnersList(c *gin.Context, name string) {
	reg := api.RegistryFrom(c)
	if _, _, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, name); err != nil {
		if errors.Is(err, rubygemspackage.ErrNotFound) {
			c.String(http.StatusNotFound, "This gem could not be found")
			return
		}
		lookupFailed(c, "owners "+name, err)
		return
	}
	c.String(http.StatusNotImplemented, ownersMessage)
}

const ownersMessage = "gem owners are managed in kurra's roles and permissions, not per gem"

// HandleOwnersMutate serves `gem owner --add` and `--remove`, POST and DELETE
// /rubygems/{slug}/api/v1/gems/{name}/owners. Ownership is not modelled apart
// from kurra's roles, so the call is refused with 501 and changes nothing.
//
// @Summary		gem owner --add / --remove
// @Description	Not supported: who may publish is managed with kurra's roles, not per gem.
// @Description	Answers 501 and changes nothing; the attempt is audited. Needs the
// @Description	rubygems:publish permission.
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Gem name"
// @Failure		403		{string}	string	"missing the rubygems:publish permission"
// @Failure		501		{string}	string	"owners are managed in kurra roles"
// @Router			/rubygems/{slug}/api/v1/gems/{name}/owners [post]
func (e *Handler) HandleOwnersMutate(c *gin.Context, name string) {
	w := e.newWrite(c, opOwners, name, "")
	if !w.requirePermission(rbac.PermissionRubyGemsPublish) {
		return
	}
	w.fail(http.StatusNotImplemented, hosted.OutcomeUnsupported, ownersMessage)
}

// HandleAPIKey serves the key requests of `gem signin`, GET and POST
// /rubygems/{slug}/api/v1/api_key. kurra issues tokens in its own console or
// API, so the request is refused with 501 and creates nothing.
//
// @Summary		gem signin key request
// @Description	Not supported: API keys are kurra tokens, created in the console or the token
// @Description	API; put one in ~/.gem/credentials or GEM_HOST_API_KEY. Answers 501 and creates
// @Description	nothing; the attempt is audited.
// @Tags			rubygems
// @Security		ApiKeyAuth
// @Param			slug	path	string	true	"Registry slug"
// @Failure		403		{string}	string	"missing the rubygems:publish permission"
// @Failure		501		{string}	string	"keys are kurra tokens"
// @Router			/rubygems/{slug}/api/v1/api_key [post]
func (e *Handler) HandleAPIKey(c *gin.Context) {
	w := e.newWrite(c, opAPIKey, "", "")
	if !w.requirePermission(rbac.PermissionRubyGemsPublish) {
		return
	}
	w.fail(http.StatusNotImplemented, hosted.OutcomeUnsupported, "RubyGems API keys are kurra tokens: create one in the kurra console and set it as the key in ~/.gem/credentials or GEM_HOST_API_KEY")
}

// maxParamsBytes bounds the form body of a yank request.
const maxParamsBytes = 1 << 20

// requestParams merges URL query and form-encoded body params. `gem yank`
// sends its params in a DELETE body, which net/http's ParseForm ignores for
// DELETE, so the body is parsed by hand.
func requestParams(c *gin.Context) url.Values {
	params := c.Request.URL.Query()
	if c.Request.Body == nil {
		return params
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxParamsBytes))
	if err != nil {
		return params
	}
	if form, err := url.ParseQuery(string(body)); err == nil {
		for k, vs := range form {
			for _, v := range vs {
				params.Add(k, v)
			}
		}
	}
	return params
}
