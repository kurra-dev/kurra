package app

import (
	"context"
	"time"

	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// runShared runs the shared job over sources with the scenario's settings.
func runShared(ctx context.Context, e *env, spec pendingreaper.Spec, sources ...pendingreaper.Source) (counts, error) {
	job := &pendingreaper.Job{
		Spec: spec, Sources: sources, Content: e.content,
		Grace: e.sc.grace, BatchSize: e.sc.batch, Now: func() time.Time { return e.now },
	}
	if !e.sc.nilAuditor {
		job.Auditor = e.obs
	}
	res, err := job.WithMetrics(e.obs.Provider).Run(ctx)
	return counts(res), err
}

// newDrivers drives the shared job through each ecosystem's production spec,
// args type and adapter.
func newDrivers() map[string]driver {
	np := metricnoop.NewMeterProvider()
	return map[string]driver{
		"npm": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, npmReaperArgs{}, npmReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := &fakeStale[npmpackage.PendingClaim, func(context.Context) error]{
					e: e, claims: claimsFor(e, func(id string) npmpackage.PendingClaim {
						return npmpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "@acme/" + id, Version: "1.0.0", Since: e.since}
					}),
					idOf: func(c npmpackage.PendingClaim) string { return c.ID },
					call: func(d func(context.Context) error, ctx context.Context, _ npmpackage.PendingClaim) error {
						return d(ctx)
					},
				}
				return runShared(ctx, e, npmReaperSpec, npmReaperSource(store))
			},
		},
		"pypi": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, pypiReaperArgs{}, pypiReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) pypipackage.PendingClaim {
					return pypipackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "demo", Filename: "demo-" + id + ".whl", Version: "1.0.0", Since: e.since}
				}), func(c pypipackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, pypiReaperSpec, pypiReaperSource(store))
			},
		},
		"cargo": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, cargoReaperArgs{}, cargoReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) cargopackage.PendingClaim {
					return cargopackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "crate-" + id, Version: "1.0.0", Since: e.since}
				}), func(c cargopackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, cargoReaperSpec, cargoReaperSource(store))
			},
		},
		"rubygems": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, rubygemsReaperArgs{}, rubygemsReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) rubygemspackage.PendingClaim {
					return rubygemspackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "gem-" + id, Version: "1.0.0", Platform: "java", Since: e.since}
				}), func(c rubygemspackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, rubygemsReaperSpec, rubygemsReaperSource(store))
			},
		},
		"go": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, goReaperArgs{}, goReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) gomodpackage.PendingClaim {
					return gomodpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", EscapedModule: "example.com/!acme/" + id, Version: "v1.0.0", Since: e.since}
				}), func(c gomodpackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, goReaperSpec, goReaperSource(store))
			},
		},
		"composer": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, composerReaperArgs{}, composerReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) composerpackage.PendingClaim {
					return composerpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Vendor: "acme", Name: id, Version: "1.0.0", Since: e.since}
				}), func(c composerpackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, composerReaperSpec, composerReaperSource(store))
			},
		},
		"nuget": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, nugetReaperArgs{}, nugetReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) nugetpackage.PendingClaim {
					return nugetpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", PackageID: "Acme." + id, Version: "1.0.0", Since: e.since}
				}), func(c nugetpackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, nugetReaperSpec, nugetReaperSource(store))
			},
		},
		"maven": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, mavenReaperArgs{}, mavenReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := &fakeStale[mavenpackage.PendingClaim, mavenpackage.BlobDeleter]{
					e: e, claims: claimsFor(e, func(id string) mavenpackage.PendingClaim {
						return mavenpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", GroupID: "com.acme", ArtifactID: id, Version: "1.0.0",
							Path: "com/acme/" + id + "/1.0.0/" + id + "-1.0.0.jar", Since: e.since}
					}),
					idOf: func(c mavenpackage.PendingClaim) string { return c.ID },
					call: func(d mavenpackage.BlobDeleter, ctx context.Context, c mavenpackage.PendingClaim) error {
						return d(ctx, []string{"r1/own-" + c.ID})
					},
				}
				return runShared(ctx, e, mavenReaperSpec, mavenReaperSource(store))
			},
		},
		"rpm": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, rpmReaperArgs{}, rpmReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				store := keysStore(e, 0, claimsFor(e, func(id string) rpmpackage.PendingClaim {
					return rpmpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: id, Version: "1.0", Release: "1", Arch: "noarch", Since: e.since}
				}), func(c rpmpackage.PendingClaim) string { return c.ID })
				return runShared(ctx, e, rpmReaperSpec, rpmReaperSource(store))
			},
		},
		"terraform": {
			register: func(reg *jobqueue.Registry, interval time.Duration) {
				registerPendingReaper(reg, terraformReaperArgs{}, terraformReaperSpec, nil, nil, nil, 0, interval, np)
			},
			run: func(ctx context.Context, e *env) (counts, error) {
				id := func(c terraformpackage.PendingClaim) string { return c.ID }
				modules := keysStore(e, 0, claimsFor(e, func(id string) terraformpackage.PendingClaim {
					return terraformpackage.PendingClaim{ID: id, TenantID: "t1", RegistryID: "r1", Name: "acme/" + id + "/aws", Version: "1.0.0", Since: e.since}
				}), id)
				providers := keysStore(e, 1, []terraformpackage.PendingClaim{
					{ID: "p", TenantID: "t1", RegistryID: "r1", Name: "acme/random", Version: "2.0.0", Since: e.since},
				}, id)
				return runShared(ctx, e, terraformReaperSpec, terraformReaperSource("module", modules), terraformReaperSource("provider", providers))
			},
		},
	}
}
