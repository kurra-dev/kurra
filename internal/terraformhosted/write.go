package terraformhosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

func principalActor(p auth.Principal) string {
	if p.UserID != "" {
		return p.UserID
	}
	if p.TokenID != "" {
		return "token:" + p.TokenID
	}
	return ""
}

// auditText bounds text the uploader supplied before it reaches the audit
// line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened. A mirror is never audited.
func (e *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if e.Governance == nil || reg.Kind != registries.KindHosted {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	ev.Name = auditText(ev.Name)
	ev.Version = auditText(ev.Version)
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "terraform hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none. A request that served no bytes (HEAD, 304) is
// not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, ecosystem, name, version string, bytes int64) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes})
		return
	}
	if e.Usage == nil {
		return
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, ecosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// uploadCall is one upload request: it answers in the admin API's error shape
// and audits every refusal, so no attempt goes unrecorded.
type uploadCall struct {
	h         *Handler
	c         *gin.Context
	reg       registries.Registry
	principal auth.Principal
	// operation is what the request does, for the audit line.
	operation string
	// name and version are what the request named, once they have been read.
	name, version string
}

func (e *Handler) newUpload(c *gin.Context, reg registries.Registry, operation string) *uploadCall {
	return &uploadCall{h: e, c: c, reg: reg, principal: api.PrincipalFrom(c), operation: operation}
}

// refuse answers with the error and audits the attempt as having changed
// nothing.
func (u *uploadCall) refuse(status int, code, outcome, message string) {
	api.WriteError(u.c, status, code, message)
	u.h.report(u.c.Request.Context(), u.reg, u.principal, hosted.Event{
		Kind:    hosted.EventRefused,
		Name:    u.name,
		Version: u.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(u.operation) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(auditText(message)),
	})
}

// invalid refuses a request whose content is not acceptable.
func (u *uploadCall) invalid(message string) {
	u.refuse(http.StatusBadRequest, api.CodeBadRequest, hosted.OutcomeRefused, message)
}

// conflict refuses a request that clashes with what the registry holds.
func (u *uploadCall) conflict(message string) {
	u.refuse(http.StatusConflict, api.CodeConflict, hosted.OutcomeConflict, message)
}

// failed refuses a request that hit an internal error: the cause is logged,
// and the client sees the generic message.
func (u *uploadCall) failed(err error, what string) {
	slog.ErrorContext(u.c.Request.Context(), what, "error", err)
	u.refuse(http.StatusInternalServerError, api.CodeInternalError, hosted.OutcomeFailed, "internal error")
}

// authorize checks the token may upload and the organization is licensed for
// hosted registries, refusing (and auditing) otherwise. Only uploads are
// licensed: reads and removals are not.
func (u *uploadCall) authorize(what string) bool {
	if !api.HasPermission(u.principal, rbac.PermissionTerraformModulesWrite) {
		u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, "this token lacks the "+string(rbac.PermissionTerraformModulesWrite)+" permission")
		return false
	}
	licensed, err := u.h.Entitlement.HasFeature(u.c.Request.Context(), u.principal.OrganizationID, entitlement.FeatureHostedRegistry)
	if err != nil {
		u.failed(err, "entitlement lookup")
		return false
	}
	if !licensed {
		u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, "hosted Terraform "+what+" publishing is not licensed for this organization")
		return false
	}
	return true
}

// publishError answers the outcome of a publish and reports whether it
// succeeded.
func (u *uploadCall) publishError(err error, kind, name, version string) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, terraformpackage.ErrVersionExists):
		u.conflict("cannot publish over the previously published version (build metadata and a leading v are ignored when versions are compared)")
	case errors.Is(err, terraformpackage.ErrVersionPending):
		u.c.Header("Retry-After", uploadRetryAfter)
		u.conflict("another upload of this version is in progress; retry shortly")
	case errors.Is(err, terraformpackage.ErrVersionRemoved):
		u.conflict("this version was removed and cannot be published again; publish a new version")
	case errors.Is(err, terraformpackage.ErrClaimLost):
		u.c.Header("Retry-After", uploadRetryAfter)
		u.conflict("the upload took too long and was abandoned; nothing was published, run it again")
	case api.IsBucketNotConfigured(err):
		u.refuse(api.BucketNotConfiguredStatus, api.CodeConflict, hosted.OutcomeRefused, api.BucketNotConfiguredMessage)
	default:
		slog.WarnContext(u.c.Request.Context(), "terraform upload failed", "kind", kind, "name", name, "version", version, "err", err)
		u.failed(err, "publish terraform "+kind)
	}
	return false
}

// published audits a successful publish.
func (u *uploadCall) published(name, version string, bytes int64, detail string) {
	u.h.report(u.c.Request.Context(), u.reg, u.principal, hosted.Event{
		Kind: hosted.EventPublish, Name: name, Version: version, Bytes: bytes,
		Outcome: hosted.OutcomeSuccess, Detail: detail,
	})
}

// ServeUnsupported answers a method the registry's routes do not have: 405
// with Allow, in the registry protocols' error shape, changing nothing. On a
// hosted registry the attempt is audited. The protocols are read-only, so
// modules and providers are uploaded through the admin API.
func (e *Handler) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	c.Header("Allow", "GET, HEAD")
	const message = "this registry is read-only: the module and provider registry protocols have no publish, delete or yank operation; " +
		"upload modules and providers with the admin API's terraform-modules and terraform-providers endpoints"
	c.AbortWithStatusJSON(http.StatusMethodNotAllowed, gin.H{"errors": []string{message}})
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind:    hosted.EventRefused,
		Outcome: hosted.OutcomeUnsupported,
		Detail:  "operation=" + strconv.Quote(c.Request.Method+" "+auditText(c.Request.URL.Path)) + " status=405 reason=" + strconv.Quote("registry protocols are read-only"),
	})
}
