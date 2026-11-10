package mavenhosted

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxPlugins bounds the plugin entries one group-level document may add.
const maxPlugins = 1000

// putMetadata handles a client's maven-metadata.xml. kurra always serves
// metadata it generated itself, so the document is never stored; it is read
// for what it says the client just did:
//
//   - at the artifact level, the versions it lists commit the staged versions of
//     that artifact the principal deployed;
//   - at the version level of a snapshot, the snapshot it names is the build the
//     principal just deployed;
//   - at the group level, its plugin entries are merged into the group's list.
//
// A checksum of metadata is accepted and discarded.
func (e *Handler) putMetadata(c *gin.Context, reg registries.Registry, p mavenpackage.Path) {
	if p.Checksum != "" {
		if _, err := io.Copy(io.Discard, registry.NewBoundedReader(c.Request.Body, maxChecksumBytes)); errors.Is(err, registry.ErrTooLarge) {
			c.String(http.StatusRequestEntityTooLarge, "checksum too large")
			return
		}
		c.String(http.StatusCreated, "checksum accepted (kurra serves its own, computed from the metadata it generates)")
		return
	}

	raw, err := registry.ReadAllBounded(c.Request.Body, c.Request.ContentLength, maxMetadataBytes)
	if errors.Is(err, registry.ErrTooLarge) {
		c.String(http.StatusRequestEntityTooLarge, "maven-metadata.xml too large")
		return
	}
	if err != nil {
		c.String(http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var doc metadataDoc
	if err := xml.Unmarshal(raw, &doc); err != nil {
		c.String(http.StatusBadRequest, "invalid maven-metadata.xml: "+err.Error())
		return
	}

	dirs := p.Dirs
	last := dirs[len(dirs)-1]
	if strings.HasSuffix(last, "-SNAPSHOT") && len(dirs) >= 3 {
		e.commitSnapshot(c, reg, doc, strings.Join(dirs[:len(dirs)-2], "."), dirs[len(dirs)-2], last)
		return
	}

	if doc.Plugins != nil && len(doc.Plugins.Plugins) > 0 {
		if !e.checkReserved(c, reg, strings.Join(dirs, ".")) || !e.putPlugins(c, reg, strings.Join(dirs, "."), doc.Plugins.Plugins) {
			return
		}
	}
	if len(dirs) < 2 || len(doc.Versioning.listed()) == 0 {
		c.String(http.StatusCreated, "metadata accepted")
		return
	}
	e.commitVersions(c, reg, doc, strings.Join(dirs[:len(dirs)-1], "."), last)
}

// mismatch reports a coordinate the document states that differs from the one
// its path says.
func mismatch(stated, path string) bool { return stated != "" && stated != path }

func (e *Handler) putPlugins(c *gin.Context, reg registries.Registry, groupID string, entries []pluginEntry) bool {
	if len(entries) > maxPlugins {
		c.String(http.StatusBadRequest, "too many plugin entries")
		return false
	}
	plugins := make([]mavenpackage.Plugin, 0, len(entries))
	for _, entry := range entries {
		if entry.Prefix == "" || entry.ArtifactID == "" || strings.ContainsAny(entry.Prefix+entry.ArtifactID, "/\\ \t\r\n") {
			c.String(http.StatusBadRequest, "invalid plugin entry: each needs a prefix and an artifactId")
			return false
		}
		plugins = append(plugins, mavenpackage.Plugin{Prefix: entry.Prefix, ArtifactID: entry.ArtifactID, Name: strings.TrimSpace(entry.Name)})
	}
	if err := e.Store.PutPlugins(c.Request.Context(), reg.TenantID, reg.ID, groupID, plugins); err != nil {
		e.storageFailed(c, "plugins "+groupID, err)
		return false
	}
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedDeployFile, Name: groupID, Outcome: hosted.OutcomeSuccess,
		Metadata: map[string]any{"file": mavenpackage.MetadataFile, "file_kind": "plugins", "entries": len(plugins)},
	})
	return true
}

// commitVersions commits the staged versions the artifact-level document
// lists. Each becomes available when none of its files is still being written.
func (e *Handler) commitVersions(c *gin.Context, reg registries.Registry, doc metadataDoc, groupID, artifactID string) {
	if mismatch(doc.GroupID, groupID) || mismatch(doc.ArtifactID, artifactID) {
		c.String(http.StatusBadRequest, "maven-metadata.xml names "+doc.GroupID+":"+doc.ArtifactID+" but its path is "+groupID+":"+artifactID)
		return
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)

	listed := doc.Versioning.listed()
	// The document may list thousands of versions; only the staged ones need
	// their signatures judged.
	staged, err := e.Store.ListStagedVersions(ctx, reg.TenantID, reg.ID, groupID, artifactID)
	if err != nil {
		e.storageFailed(c, "staged versions of "+groupID+":"+artifactID, err)
		return
	}
	if len(staged) > 0 {
		inDocument := make(map[string]bool, len(listed))
		for _, version := range listed {
			inDocument[version] = true
		}
		for _, v := range staged {
			if !inDocument[v.Version] {
				continue
			}
			if err := e.reverify(ctx, principal, reg, groupID, artifactID, v.Version); err != nil {
				e.storageFailed(c, "verify "+groupID+":"+artifactID+":"+v.Version, err)
				return
			}
		}
	}

	result, err := e.Store.CommitVersions(ctx, reg.TenantID, reg.ID, groupID, artifactID, mavenpackage.CommitRequest{
		Principal: principalKey(principal), Versions: listed, Check: promotionCheck(reg),
	})
	if e.commitFailed(c, err) {
		return
	}
	if len(result.Conflicts) > 0 {
		c.String(http.StatusConflict, "version "+strings.Join(result.Conflicts, ", ")+" being deployed by another principal; use a distinct token per pipeline")
		return
	}
	for _, version := range result.Promoted {
		e.reportAvailable(c, reg, groupID+":"+artifactID, version, map[string]any{"committed": true})
	}
	msg := "metadata accepted"
	if len(result.Promoted) > 0 {
		msg += "; available: " + strings.Join(result.Promoted, ", ")
	}
	if len(result.Waiting) > 0 {
		msg += "; becomes available when its files finish uploading: " + strings.Join(result.Waiting, ", ")
	}
	c.String(http.StatusCreated, msg)
}

// commitSnapshot commits the snapshot build a version-level document names.
func (e *Handler) commitSnapshot(c *gin.Context, reg registries.Registry, doc metadataDoc, groupID, artifactID, version string) {
	if mismatch(doc.GroupID, groupID) || mismatch(doc.ArtifactID, artifactID) || mismatch(doc.Version, version) {
		c.String(http.StatusBadRequest, "maven-metadata.xml names "+doc.GroupID+":"+doc.ArtifactID+":"+doc.Version+" but its path is "+groupID+":"+artifactID+":"+version)
		return
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	commit := mavenpackage.SnapshotCommit{Principal: principalKey(principal), Check: promotionCheck(reg)}
	if doc.Versioning != nil && doc.Versioning.Snapshot != nil {
		commit.Timestamp, commit.Number = doc.Versioning.Snapshot.Timestamp, doc.Versioning.Snapshot.BuildNumber
	}

	if err := e.reverify(ctx, principal, reg, groupID, artifactID, version); err != nil {
		e.storageFailed(c, "verify "+groupID+":"+artifactID+":"+version, err)
		return
	}
	promoted, err := e.Store.CommitSnapshotBuild(ctx, reg.TenantID, reg.ID, groupID, artifactID, version, commit)
	if errors.Is(err, mavenpackage.ErrNotFound) {
		c.String(http.StatusBadRequest, "no files of this snapshot build have been deployed; upload them before maven-metadata.xml")
		return
	}
	if e.commitFailed(c, err) {
		return
	}
	if promoted {
		e.reportAvailable(c, reg, groupID+":"+artifactID, version, map[string]any{"snapshot_build": commit.Timestamp + "-" + strconv.Itoa(commit.Number)})
		c.String(http.StatusCreated, "metadata accepted; snapshot build available")
		return
	}
	c.String(http.StatusCreated, "metadata accepted")
}

// commitFailed answers an error of a commit and reports whether there was one.
func (e *Handler) commitFailed(c *gin.Context, err error) bool {
	var refused *mavenpackage.PromotionError
	switch {
	case err == nil:
		return false
	case errors.As(err, &refused):
		c.String(http.StatusBadRequest, "not committed, the version stays unavailable: "+refused.Reason)
	case errors.Is(err, mavenpackage.ErrLeaseHeld):
		c.String(http.StatusConflict, "version being deployed by another principal; use a distinct token per pipeline")
	case errors.Is(err, mavenpackage.ErrVersionRemoved):
		c.String(http.StatusConflict, "this version was removed and cannot be deployed again; deploy a new version")
	default:
		e.storageFailed(c, "commit", err)
	}
	return true
}
