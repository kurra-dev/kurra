package terraformhosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// uploadRetryAfter is the Retry-After (seconds) of an upload that found
// another upload of the same version in flight.
const uploadRetryAfter = "5"

// formAllowance bounds an upload's text fields and the multipart framing.
const formAllowance int64 = 64 << 10

// addressPattern is the grammar of a namespace, module name, target system
// or provider type: letters and digits, with "-" and "_" inside, at most 64
// characters.
var addressPattern = regexp.MustCompile(`^[0-9A-Za-z](?:[0-9A-Za-z_-]{0,62}[0-9A-Za-z])?$`)

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API upload endpoints for the modules and
// providers of a hosted Terraform registry: the registry protocols have no
// public write API to mimic.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	group := admin.Group("/tenants/:tenant_id/registries/:registry_id")
	group.POST("/terraform-modules",
		api.RequireAdminPermission(rbac.PermissionTerraformModulesWrite),
		e.moduleUploadHandler(regs))
	group.POST("/terraform-providers",
		api.RequireAdminPermission(rbac.PermissionTerraformModulesWrite),
		e.providerUploadHandler(regs))
}

// hostedTerraformRegistry loads the hosted Terraform registry of the request
// and checks the organization's hosted-registry license, writing the error and
// returning false when there is no such registry or it is unlicensed.
func (e *Handler) hostedTerraformRegistry(c *gin.Context, regs RegistryLookup, what string) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	id := c.Param("registry_id")
	if uuid.Validate(id) != nil {
		api.RegistryNotFound(c)
		return registries.Registry{}, false
	}
	reg, err := regs.Get(c.Request.Context(), tenantID, id)
	if err != nil || reg.Ecosystem != registries.Terraform {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "terraform registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; "+what+" can only be uploaded to a hosted registry")
		return reg, false
	}
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), api.PrincipalFrom(c).OrganizationID, entitlement.FeatureHostedRegistry)
	if err != nil {
		api.WriteInternalError(c, err, "entitlement lookup")
		return reg, false
	}
	if !licensed {
		api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted Terraform publishing is not licensed for this organization")
		return reg, false
	}
	return reg, true
}

// spooled is one uploaded file, streamed to a temporary file while it was
// hashed.
type spooled struct {
	file   *os.File
	name   string // the client's file name
	size   int64
	sha256 string // hex
}

// close removes the temporary file.
func (s *spooled) close() {
	if s.file != nil {
		_ = s.file.Close()
		_ = os.Remove(s.file.Name())
	}
}

// open returns a fresh reader over the file's bytes.
func (s *spooled) open() (*os.File, error) { return os.Open(s.file.Name()) }

// bytes reads the file, which callers only use for small files.
func (s *spooled) bytes() ([]byte, error) { return os.ReadFile(s.file.Name()) }

// spool copies r into a temporary file, hashing as it goes. The caller closes
// the spooled file, also after an error.
func spool(r io.Reader, name string) (*spooled, error) {
	tmp, err := os.CreateTemp("", "kurra-terraform-upload-*")
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	s := &spooled{file: tmp, name: name}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		return s, err
	}
	if err := tmp.Close(); err != nil {
		return s, fmt.Errorf("close temp file: %w", err)
	}
	s.size = n
	s.sha256 = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

// upload is a parsed multipart upload: the first value of each text field and
// the spooled files by form field.
type upload struct {
	fields map[string][]string
	files  map[string][]*spooled
}

func (u *upload) field(name string) string {
	if v := u.fields[name]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

func (u *upload) close() {
	for _, files := range u.files {
		for _, f := range files {
			f.close()
		}
	}
}

// uploadLimits bounds an upload.
type uploadLimits struct {
	// body is the largest request body.
	body int64
	// file gives the largest size of a file in the named form field, and
	// false for a field that takes no file.
	file func(field string) (int64, bool)
	// maxFiles is the most files one upload may carry.
	maxFiles int
}

// readUpload streams the multipart body, writing each file to a temporary file
// as it arrives (at most its field's limit) and holding at most formAllowance
// for the text fields. It writes 413 or 400 and returns false when it can't.
// The caller closes up, also after a failure.
func readUpload(c *gin.Context, up *upload, lim uploadLimits) bool {
	badRequest := func(err error) bool {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid multipart upload: %v", err))
		return false
	}
	tooLarge := func(what string) bool {
		api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, what+" is too large")
		return false
	}
	if c.Request.ContentLength > lim.body {
		return tooLarge("the upload")
	}
	c.Request.Body = io.NopCloser(registry.NewBoundedReader(c.Request.Body, lim.body))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return badRequest(err)
	}
	up.fields = map[string][]string{}
	up.files = map[string][]*spooled{}

	formBytes, files := int64(0), 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return true
		}
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge("the upload")
		}
		if err != nil {
			return badRequest(err)
		}

		if part.FileName() == "" {
			data, err := registry.ReadAllBounded(part, -1, formAllowance-formBytes)
			formBytes += int64(len(data))
			if errors.Is(err, registry.ErrTooLarge) {
				return tooLarge("the form fields")
			}
			if err != nil {
				return badRequest(err)
			}
			up.fields[part.FormName()] = append(up.fields[part.FormName()], string(data))
			continue
		}

		limit, ok := lim.file(part.FormName())
		if !ok {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("unexpected file field %q", part.FormName()))
			return false
		}
		if files++; files > lim.maxFiles {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("too many files: at most %d", lim.maxFiles))
			return false
		}
		s, err := spool(registry.NewBoundedReader(part, limit), part.FileName())
		up.files[part.FormName()] = append(up.files[part.FormName()], s)
		if errors.Is(err, registry.ErrTooLarge) {
			return tooLarge(fmt.Sprintf("the %q file", part.FormName()))
		}
		if err != nil {
			return badRequest(err)
		}
	}
}
