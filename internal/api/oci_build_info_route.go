package api

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
)

// ociBuildInfoSummary is one mirror's build info for a platform image.
// Everything in it is what the upstream reports; none of it is verified.
type ociBuildInfoSummary struct {
	RegistryID string `json:"registry_id"`
	// ReportedBy is the upstream registry host the information came from.
	ReportedBy string `json:"reported_by"`
	// Mode is the mirror's build_info setting with auto resolved: fetch,
	// cache or off.
	Mode string `json:"mode" enums:"fetch,cache,off"`
	// State is where reading the provenance stands.
	State       string                   `json:"state" enums:"pending,fetched,none,not_cached,unlinked,unsupported,too_large,malformed,error,skipped"`
	Reason      string                   `json:"reason,omitempty"`
	CheckedAt   *time.Time               `json:"checked_at,omitempty"`
	Annotations ociBuildAnnotations      `json:"annotations"`
	Attestation *ociBuildAttestationView `json:"attestation,omitempty"`
} //@name OciBuildInfo

// ociBuildAnnotations are the image's OCI build annotations.
type ociBuildAnnotations struct {
	BaseName   string `json:"base_name,omitempty"`
	BaseDigest string `json:"base_digest,omitempty"`
	Source     string `json:"source,omitempty"`
	Revision   string `json:"revision,omitempty"`
} //@name OciBuildAnnotations

// ociBuildAttestationView is what kurra read from the image's BuildKit SLSA
// provenance.
type ociBuildAttestationView struct {
	AttestationDigest string             `json:"attestation_digest"`
	StatementDigest   string             `json:"statement_digest"`
	PredicateType     string             `json:"predicate_type"`
	BuilderID         string             `json:"builder_id,omitempty"`
	SourceRepository  string             `json:"source_repository,omitempty"`
	SourceRef         string             `json:"source_ref,omitempty"`
	SourcePath        string             `json:"source_path,omitempty"`
	Materials         []ociBuildMaterial `json:"materials"`
	// Dockerfile is the Dockerfile text the build embedded; absent when the
	// provenance carries none.
	Dockerfile          string `json:"dockerfile,omitempty"`
	DockerfileTruncated bool   `json:"dockerfile_truncated"`
	// SubjectMatches reports whether the provenance names this image's
	// digest as its subject.
	SubjectMatches bool `json:"subject_matches"`
} //@name OciBuildAttestation

// ociBuildMaterial is one input the build pulled in.
type ociBuildMaterial struct {
	Ref      string `json:"ref"`
	Digest   string `json:"digest,omitempty"`
	Platform string `json:"platform,omitempty"`
	// Frontend marks the BuildKit frontend (the Dockerfile syntax) image.
	Frontend bool `json:"frontend"`
} //@name OciBuildMaterial

func ociBuildInfoToSummary(rec ocibuild.Record, reg registries.Registry, mode ocibuild.Mode) ociBuildInfoSummary {
	s := ociBuildInfoSummary{
		RegistryID: rec.RegistryID,
		Mode:       string(mode),
		State:      string(rec.State),
		Reason:     rec.Reason,
		Annotations: ociBuildAnnotations{
			BaseName: rec.Ann.BaseName, BaseDigest: rec.Ann.BaseDigest, Source: rec.Ann.Source, Revision: rec.Ann.Revision,
		},
	}
	if u, err := url.Parse(reg.UpstreamURL); err == nil {
		s.ReportedBy = u.Host
	}
	if !rec.CheckedAt.IsZero() {
		at := rec.CheckedAt.UTC()
		s.CheckedAt = &at
	}
	if a := rec.Att; a != nil {
		materials := make([]ociBuildMaterial, len(a.Materials))
		for i, m := range a.Materials {
			materials[i] = ociBuildMaterial{Ref: m.Ref, Digest: m.Digest, Platform: m.Platform, Frontend: m.Frontend}
		}
		s.Attestation = &ociBuildAttestationView{
			AttestationDigest: a.ManifestDigest, StatementDigest: a.StatementDigest, PredicateType: a.PredicateType,
			BuilderID: a.BuilderID, SourceRepository: a.SourceRepository, SourceRef: a.SourceRef, SourcePath: a.SourcePath,
			Materials: materials, Dockerfile: a.Dockerfile, DockerfileTruncated: a.DockerfileTruncated, SubjectMatches: a.SubjectMatches,
		}
	}
	return s
}

// @Summary		Get a mirrored image's build info
// @Description	Requires the `oci_images:read` permission on `tenant_id`. Backs a package detail page's build info: the base image, source and revision annotations of one platform image pulled through a Docker mirror, and what its BuildKit SLSA provenance says (builder, source, the images the build pulled in, the Dockerfile). One entry per mirror the image was pulled through, leaving out any the caller may not reach. The upstream reports all of it and none of it is verified. Empty (not 404) for an image no Docker mirror has recorded.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			name		query	string	true	"Repository name"
// @Param			digest		query	string	true	"Platform manifest digest (sha256:<hex>)"
// @Param			registry_id	query	string	false	"Only this mirror registry's entry"
// @Success		200	{object}	object{data=[]ociBuildInfoSummary}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing name or digest, or a malformed digest"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/build-info [get]
func getOCIBuildInfoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		name, digest, only := c.Query("name"), c.Query("digest"), c.Query("registry_id")
		if name == "" || !ociimage.ValidDigest(digest) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "name and digest (sha256:<hex>) query parameters are required")
			return
		}
		data := []ociBuildInfoSummary{}
		if deps.OCIBuildInfo == nil {
			c.JSON(http.StatusOK, gin.H{"data": data})
			return
		}
		ctx := c.Request.Context()
		recs, err := deps.OCIBuildInfo.List(ctx, tenantID, name, digest)
		if err != nil {
			WriteInternalError(c, err, "list oci build info")
			return
		}
		principal := PrincipalFrom(c)
		for _, rec := range recs {
			if only != "" && rec.RegistryID != only {
				continue
			}
			if !mayUseRegistry(principal, rec.RegistryID) {
				continue
			}
			reg, err := deps.Registries.Get(ctx, tenantID, rec.RegistryID)
			if errors.Is(err, registries.ErrNotFound) {
				continue
			}
			if err != nil {
				WriteInternalError(c, err, "get build info registry")
				return
			}
			m, ok := ocimirror.Of(reg)
			if !ok || reg.Kind != registries.KindMirror || reg.Ecosystem != ecosystem.Docker || reg.State != registries.StateActive {
				continue
			}
			// The same upstream-access allowlist and reservation deny a pull
			// through the mirror applies.
			switch status, msg := checkUpstreamAccess(c, deps.UpstreamAccess, reg.ID); status {
			case 0:
			case http.StatusForbidden:
				continue
			default:
				WriteInternalError(c, errors.New(msg), "build info upstream access check")
				return
			}
			if deps.MirrorDenier != nil {
				den, err := deps.MirrorDenier.MirrorDenied(ctx, tenantID, ecosystem.Docker, name, registries.AddressingHostname)
				if err != nil {
					WriteInternalError(c, err, "build info reservation check")
					return
				}
				if den.Denied {
					continue
				}
			}
			data = append(data, ociBuildInfoToSummary(rec, reg, ocibuild.ModeOf(m)))
		}
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}
