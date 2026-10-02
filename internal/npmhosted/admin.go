package npmhosted

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.NpmAdmin = (*Handler)(nil)

func versionNames(versions []npmpackage.Version) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
	}
	slices.Sort(names)
	return names
}

func quoteList(items []string) string { return strconv.Quote(strings.Join(items, ",")) }

// AdminRemove implements api.NpmAdmin: an administrator's soft removal. It
// is not gated by the license, like unpublishing.
func (e *Handler) AdminRemove(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version, reason string) (api.NpmAdminResult, error) {
	removal := npmpackage.Removal{By: principalActor(actor), Reason: reason}
	if removal.Reason == "" {
		removal.Reason = "removed by an administrator"
	}
	res := api.NpmAdminResult{Name: name, State: npmpackage.StateRemoved}
	var pkg npmpackage.Package
	var removed []npmpackage.Version
	scope := "version"
	if version == "" {
		scope = "package"
		var err error
		if pkg, removed, err = e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, name, removal); err != nil {
			return res, err
		}
	} else {
		var v npmpackage.Version
		var err error
		if pkg, v, err = e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, name, version, removal); err != nil {
			return res, err
		}
		removed = []npmpackage.Version{v}
	}
	res.Versions = versionNames(removed)
	res.DistTags = pkg.DistTags
	e.reportEvent(ctx, reg, actor, hosted.Event{
		Kind: hosted.EventDelete, Name: name, Outcome: hosted.OutcomeSuccess,
		Detail: "scope=" + scope + " state=removed via=admin versions=" + quoteList(res.Versions),
	}, "admin remove")
	return res, nil
}

// AdminRestore implements api.NpmAdmin.
func (e *Handler) AdminRestore(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version string) (api.NpmAdminResult, error) {
	cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
	pkg, v, err := e.Store.RestoreVersion(ctx, reg.TenantID, reg.ID, name, version, cutoff)
	if err != nil {
		return api.NpmAdminResult{Name: name, State: npmpackage.StateReady}, err
	}
	e.reportEvent(ctx, reg, actor, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
		Detail: "via=admin",
	}, "admin restore")
	return api.NpmAdminResult{Name: name, State: npmpackage.StateReady, Versions: []string{v.Version}, DistTags: pkg.DistTags}, nil
}

// AdminPurge implements api.NpmAdmin. The rows are marked purged (with a
// purged tombstone) before the tarballs are deleted, so nothing can restore
// a version whose tarball is going; if a delete fails the error is returned
// and the same call repeats the deletes.
func (e *Handler) AdminPurge(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version string) (api.NpmAdminResult, error) {
	by := principalActor(actor)
	res := api.NpmAdminResult{Name: name, State: npmpackage.StatePurged}
	var purged []npmpackage.Version
	scope := "version"
	if version == "" {
		scope = "package"
		var err error
		if purged, err = e.Store.PurgePackage(ctx, reg.TenantID, reg.ID, name, by); err != nil {
			return res, err
		}
	} else {
		v, err := e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, name, version, by)
		if err != nil {
			return res, err
		}
		purged = []npmpackage.Version{v}
	}
	res.Versions = versionNames(purged)

	storage := auth.Principal{TenantID: reg.TenantID}
	for _, v := range purged {
		if err := e.Gateway.DeleteDirect(ctx, storage, tarballArtifact(reg, name, v.Version)); err != nil {
			return res, fmt.Errorf("delete tarball of %s@%s: %w", name, v.Version, err)
		}
	}
	e.reportEvent(ctx, reg, actor, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Outcome: hosted.OutcomeSuccess,
		Detail: "scope=" + scope + " via=admin versions=" + quoteList(res.Versions),
	}, "admin purge")
	return res, nil
}
