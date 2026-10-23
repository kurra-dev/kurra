package app

import (
	"context"
	"strconv"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// registerPendingReaper schedules the periodic removal of the pending version
// claims that crashed publishes left behind (internal/pendingreaper). It
// checks no entitlement. A is the ecosystem's args type, which carries the
// River kind.
func registerPendingReaper[A river.JobArgs](
	reg *jobqueue.Registry,
	args A,
	spec pendingreaper.Spec,
	sources []pendingreaper.Source,
	content registries.ContentResolver,
	auditor pendingreaper.Auditor,
	grace, interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&pendingreaper.Job{Spec: spec, Sources: sources, Content: content, Auditor: auditor, Grace: grace}).WithMetrics(mp)

	jobqueue.Register(reg, &pendingreaper.Worker[A]{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return args })
}

// keysDeleter is the blob-delete callback of every ReapPending but npm's and
// Maven's.
type keysDeleter = func(ctx context.Context, keys []string) error

// pendingStore is the part of an ecosystem's store the reaper uses. C is the
// store's PendingClaim and D its blob-delete callback type.
type pendingStore[C, D any] interface {
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]C, error)
	ReapPending(ctx context.Context, claim C, cutoff time.Time, deleteBlobs D) (bool, error)
}

// pendingSource lists a store's stale claims and converts each with claim.
func pendingSource[C any](
	kind string,
	list func(ctx context.Context, cutoff time.Time, limit int) ([]C, error),
	claim func(C) pendingreaper.Claim,
) pendingreaper.Source {
	return pendingreaper.Source{Kind: kind, List: func(ctx context.Context, cutoff time.Time, limit int) ([]pendingreaper.Claim, error) {
		stale, err := list(ctx, cutoff, limit)
		if err != nil {
			return nil, err
		}
		claims := make([]pendingreaper.Claim, len(stale))
		for i, c := range stale {
			claims[i] = claim(c)
		}
		return claims, nil
	}}
}

// Each ecosystem's River args are empty: every run looks at every stale
// claim. The next periodic tick picks up the same work, so 3 attempts do.
type (
	npmReaperArgs       struct{}
	pypiReaperArgs      struct{}
	cargoReaperArgs     struct{}
	rubygemsReaperArgs  struct{}
	goReaperArgs        struct{}
	composerReaperArgs  struct{}
	nugetReaperArgs     struct{}
	mavenReaperArgs     struct{}
	rpmReaperArgs       struct{}
	terraformReaperArgs struct{}
)

func (npmReaperArgs) Kind() string       { return "npm.pending_reaper" }
func (pypiReaperArgs) Kind() string      { return "pypi.pending_reaper" }
func (cargoReaperArgs) Kind() string     { return "cargo.pending_reaper" }
func (rubygemsReaperArgs) Kind() string  { return "rubygems.pending_reaper" }
func (goReaperArgs) Kind() string        { return "go.pending_reaper" }
func (composerReaperArgs) Kind() string  { return "composer.pending_reaper" }
func (nugetReaperArgs) Kind() string     { return "nuget.pending_reaper" }
func (mavenReaperArgs) Kind() string     { return "maven.pending_reaper" }
func (rpmReaperArgs) Kind() string       { return "rpm.pending_reaper" }
func (terraformReaperArgs) Kind() string { return "terraform.pending_reaper" }

func (npmReaperArgs) InsertOpts() river.InsertOpts       { return pendingReaperInsertOpts }
func (pypiReaperArgs) InsertOpts() river.InsertOpts      { return pendingReaperInsertOpts }
func (cargoReaperArgs) InsertOpts() river.InsertOpts     { return pendingReaperInsertOpts }
func (rubygemsReaperArgs) InsertOpts() river.InsertOpts  { return pendingReaperInsertOpts }
func (goReaperArgs) InsertOpts() river.InsertOpts        { return pendingReaperInsertOpts }
func (composerReaperArgs) InsertOpts() river.InsertOpts  { return pendingReaperInsertOpts }
func (nugetReaperArgs) InsertOpts() river.InsertOpts     { return pendingReaperInsertOpts }
func (mavenReaperArgs) InsertOpts() river.InsertOpts     { return pendingReaperInsertOpts }
func (rpmReaperArgs) InsertOpts() river.InsertOpts       { return pendingReaperInsertOpts }
func (terraformReaperArgs) InsertOpts() river.InsertOpts { return pendingReaperInsertOpts }

var pendingReaperInsertOpts = river.InsertOpts{MaxAttempts: 3}

// The meter names are the retired per-ecosystem packages' import paths, and
// gomod's differs from its "go" kind: both are part of the exported metrics.
var (
	npmReaperSpec = pendingreaper.Spec{
		Ecosystem: "npm", Meter: "kurra/npmpackage/reaper", MetricName: "npm.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending npm version claims the reaper handled, by result (ok, skipped, error)",
	}
	pypiReaperSpec = pendingreaper.Spec{
		Ecosystem: "pypi", Meter: "kurra/pypipackage/reaper", MetricName: "pypi.pending.reaped", IDLogKey: "file_id",
		MetricDescription: "Pending PyPI file claims the reaper handled, by result (ok, skipped, error)",
	}
	cargoReaperSpec = pendingreaper.Spec{
		Ecosystem: "cargo", Meter: "kurra/cargopackage/reaper", MetricName: "cargo.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending Cargo version claims the reaper handled, by result (ok, skipped, error)",
	}
	rubygemsReaperSpec = pendingreaper.Spec{
		Ecosystem: "rubygems", Meter: "kurra/rubygemspackage/reaper", MetricName: "rubygems.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending RubyGems version claims the reaper handled, by result (ok, skipped, error)",
	}
	goReaperSpec = pendingreaper.Spec{
		Ecosystem: "go", Meter: "kurra/gomodpackage/reaper", MetricName: "go.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending Go module version claims the reaper handled, by result (ok, skipped, error)",
	}
	composerReaperSpec = pendingreaper.Spec{
		Ecosystem: "composer", Meter: "kurra/composerpackage/reaper", MetricName: "composer.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending Composer version claims the reaper handled, by result (ok, skipped, error)",
	}
	nugetReaperSpec = pendingreaper.Spec{
		Ecosystem: "nuget", Meter: "kurra/nugetpackage/reaper", MetricName: "nuget.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending NuGet version claims the reaper handled, by result (ok, skipped, error)",
	}
	mavenReaperSpec = pendingreaper.Spec{
		Ecosystem: "maven", Meter: "kurra/mavenpackage/reaper", MetricName: "maven.pending.reaped", IDLogKey: "file_id",
		MetricDescription: "Pending Maven file claims the reaper handled, by result (ok, skipped, error)",
	}
	rpmReaperSpec = pendingreaper.Spec{
		Ecosystem: "rpm", Meter: "kurra/rpmpackage/reaper", MetricName: "rpm.pending.reaped", IDLogKey: "package_id",
		MetricDescription: "Pending RPM package claims the reaper handled, by result (ok, skipped, error)",
	}
	terraformReaperSpec = pendingreaper.Spec{
		Ecosystem: "terraform", Meter: "kurra/terraformpackage/reaper", MetricName: "terraform.pending.reaped", IDLogKey: "version_id",
		MetricDescription: "Pending Terraform version claims the reaper handled, by result (ok, skipped, error)",
	}
)

func npmReaperSource(s pendingStore[npmpackage.PendingClaim, func(ctx context.Context) error]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c npmpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "name=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, func(ctx context.Context) error {
					return del(ctx, []string{npmpackage.TarballKey(c.RegistryID, c.Name, c.Version)})
				})
			},
		}
	})
}

func pypiReaperSource(s pendingStore[pypipackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c pypipackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "name=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version) + " filename=" + strconv.Quote(c.Filename),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func cargoReaperSource(s pendingStore[cargopackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c cargopackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "name=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func rubygemsReaperSource(s pendingStore[rubygemspackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c rubygemspackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "name=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version) + " platform=" + strconv.Quote(c.Platform),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func goReaperSource(s pendingStore[gomodpackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c gomodpackage.PendingClaim) pendingreaper.Claim {
		path, err := module.UnescapePath(c.EscapedModule)
		if err != nil {
			path = c.EscapedModule
		}
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "module=" + strconv.Quote(path) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func composerReaperSource(s pendingStore[composerpackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c composerpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "package=" + strconv.Quote(c.Vendor+"/"+c.Name) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func nugetReaperSource(s pendingStore[nugetpackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c nugetpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "package=" + strconv.Quote(c.PackageID) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func mavenReaperSource(s pendingStore[mavenpackage.PendingClaim, mavenpackage.BlobDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c mavenpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "package=" + strconv.Quote(c.GroupID+":"+c.ArtifactID) + " version=" + strconv.Quote(c.Version) + " file=" + strconv.Quote(c.Path),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

func rpmReaperSource(s pendingStore[rpmpackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource("", s.ListStalePending, func(c rpmpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "package=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version+"-"+c.Release+"."+c.Arch),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}

// terraformReaperSource adapts the module store (kind "module") or the
// provider store (kind "provider"), which share one claim type.
func terraformReaperSource(kind string, s pendingStore[terraformpackage.PendingClaim, keysDeleter]) pendingreaper.Source {
	return pendingSource(kind, s.ListStalePending, func(c terraformpackage.PendingClaim) pendingreaper.Claim {
		return pendingreaper.Claim{
			ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
			Detail: "kind=" + kind + " name=" + strconv.Quote(c.Name) + " version=" + strconv.Quote(c.Version),
			Reap: func(ctx context.Context, cutoff time.Time, del keysDeleter) (bool, error) {
				return s.ReapPending(ctx, c, cutoff, del)
			},
		}
	})
}
