package mavenhosted

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Operations of the write routes, as the audit lines name them.
const (
	opDeploy  = "deploy"
	opRemove  = "remove"
	opPromote = "promote"
	opRestore = "restore"
	opPurge   = "purge"
)

// coordinates names what a layout path addresses for the audit line: the
// groupId:artifactId (a bare groupId for a group-level document) and the
// version, empty when the path has none.
func coordinates(p mavenpackage.Path) (name, version string) {
	switch p.Kind {
	case mavenpackage.PathFile:
		return p.GroupID + ":" + p.ArtifactID, p.Version
	case mavenpackage.PathMetadata:
		dirs := p.Dirs
		last := dirs[len(dirs)-1]
		switch {
		case strings.HasSuffix(last, "-SNAPSHOT") && len(dirs) >= 3:
			return strings.Join(dirs[:len(dirs)-2], ".") + ":" + dirs[len(dirs)-2], last
		case len(dirs) >= 2:
			return strings.Join(dirs[:len(dirs)-1], ".") + ":" + last, ""
		}
		return strings.Join(dirs, "."), ""
	}
	return "", ""
}

// recordedWriter keeps the status and the start of the body a handler wrote,
// so a refused write can be audited with the reason the client was told.
type recordedWriter struct {
	gin.ResponseWriter
	body []byte
}

const recordedBodyLimit = 512

func (w *recordedWriter) keep(b []byte) {
	if room := recordedBodyLimit - len(w.body); room > 0 {
		w.body = append(w.body, b[:min(room, len(b))]...)
	}
}

func (w *recordedWriter) Write(b []byte) (int, error) {
	if w.Status() >= http.StatusBadRequest {
		w.keep(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *recordedWriter) WriteString(s string) (int, error) {
	if w.Status() >= http.StatusBadRequest {
		w.keep([]byte(s))
	}
	return w.ResponseWriter.WriteString(s)
}

// outcomeFor classifies the status of a write that did not succeed.
func outcomeFor(status int) string {
	switch {
	case status == http.StatusConflict, status == http.StatusServiceUnavailable:
		return hosted.OutcomeConflict
	case status == http.StatusNotImplemented:
		return hosted.OutcomeUnsupported
	case status >= http.StatusInternalServerError:
		return hosted.OutcomeFailed
	}
	return hosted.OutcomeRefused
}

// auditWrites makes every response of the request of 400 or above an audit
// record of a refused or failed attempt, carrying the operation, the status and
// the reason the client was told. The returned function writes the record and
// restores the writer; the handler defers it. Successes are audited where they
// happen, because only there is it known what changed.
func (e *Handler) auditWrites(c *gin.Context, reg registries.Registry, op, name, version string) func() {
	rw := &recordedWriter{ResponseWriter: c.Writer}
	c.Writer = rw
	principal := api.PrincipalFrom(c)
	return func() {
		c.Writer = rw.ResponseWriter
		status := rw.Status()
		if status < http.StatusBadRequest {
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind:    hosted.EventRefused,
			Name:    name,
			Version: version,
			Outcome: outcomeFor(status),
			Detail:  "operation=" + strconv.Quote(op) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(auditText(string(rw.body))),
		})
	}
}

// requirePublishPermission answers 403 unless the token may deploy.
func requirePublishPermission(c *gin.Context) bool {
	if api.HasPermission(api.PrincipalFrom(c), rbac.PermissionMavenPublish) {
		return true
	}
	c.String(http.StatusForbidden, "this token lacks the "+string(rbac.PermissionMavenPublish)+" permission")
	return false
}

// reportFile audits a file a deploy stored, or found already stored with
// identical bytes (changed false).
func (e *Handler) reportFile(c *gin.Context, reg registries.Registry, p mavenpackage.Path, f mavenpackage.File, changed bool) {
	name, version := coordinates(p)
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedDeployFile, Name: name, Version: version, Outcome: hosted.OutcomeSuccess,
		Detail: "file=" + strconv.Quote(auditText(f.Path)) + " kind=" + f.Kind + " sha256=" + f.ContentDigest +
			" size=" + strconv.FormatInt(f.SizeBytes, 10) + " changed=" + strconv.FormatBool(changed),
	})
}

// reportAvailable audits a version, or a snapshot build of it, becoming
// available to readers.
func (e *Handler) reportAvailable(c *gin.Context, reg registries.Registry, name, version, detail string) {
	principal := api.PrincipalFrom(c)
	e.report(c.Request.Context(), reg, principal, hosted.Event{
		Kind: hosted.EventPublish, Name: name, Version: version, Outcome: hosted.OutcomeSuccess, Detail: detail,
	})
	e.recordEverHosted(c.Request.Context(), reg, principal, name)
}

// ServeUnsupported answers a method the layout does not use (POST, PATCH,
// DELETE): 405 with Allow, changing nothing, and the refused attempt is
// audited. Maven has no delete or promote on the wire; both are administrator
// actions in the admin API.
func (e *Handler) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	c.Header("Allow", "GET, HEAD, PUT")
	message := "this registry takes GET, HEAD and PUT; files are deployed with PUT"
	if c.Request.Method == http.MethodDelete {
		message = "Maven has no delete operation: an administrator removes a version through the admin API " +
			"(DELETE /api/v1/tenants/{tenant_id}/registries/{registry_id}/maven-packages/{groupId}/{artifactId}/{version})"
	}
	var name, version string
	if p, err := mavenpackage.ParsePath(strings.Trim(c.Param("path"), "/")); err == nil {
		name, version = coordinates(p)
	}
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventRefused, Name: name, Version: version, Outcome: hosted.OutcomeUnsupported,
		Detail: "operation=" + strconv.Quote(c.Request.Method+" "+auditText(c.Request.URL.Path)) + " status=405 reason=" + strconv.Quote(message),
	})
	c.String(http.StatusMethodNotAllowed, message)
}
