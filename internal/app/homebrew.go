package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registry"
)

// homebrewMetadataTimeout bounds one request for a metadata file: the formula
// metadata is about 5 MB compressed.
const homebrewMetadataTimeout = 2 * time.Minute

// newHomebrewMetadataClient fetches Homebrew's signed metadata with a copy of
// the shared guarded client (its dial guard and proxy handling, no
// redirects), each request under the gateway's upstream protections as a
// metadata read by the deployment, which has no organization, so only public
// hosts can be dialled.
func newHomebrewMetadataClient(gateway *cache.Gateway, shared *http.Client) *homebrewpackage.MetadataClient {
	c := *shared
	c.Timeout = homebrewMetadataTimeout
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &homebrewpackage.MetadataClient{
		HTTP: &c,
		Call: func(ctx context.Context, do func(context.Context) error) error {
			call := cache.UpstreamCall{
				Principal: auth.Principal{TenantID: homebrewpackage.DeploymentTenant},
				Artifact:  registry.Artifact{Ecosystem: "homebrew", Path: homebrewpackage.FormulaFile},
				Adapter:   homebrewpackage.MetadataUpstream{},
				Kind:      cache.UpstreamMetadata,
				Throttled: true,
				Anonymous: true,
			}
			_, err := cache.CallUpstream(ctx, gateway, call, func(ctx context.Context, _ *registry.Credential) (struct{}, error) {
				return struct{}{}, do(ctx)
			})
			return err
		},
	}
}

// newHomebrewSeedExtension registers the periodic job that seeds the homebrew
// digest map. It fetches nothing while no homebrew registry exists.
func newHomebrewSeedExtension(
	reg *jobqueue.Registry,
	store homebrewpackage.Store,
	client *homebrewpackage.MetadataClient,
	meters metric.MeterProvider,
	logger *slog.Logger,
) error {
	if meters == nil {
		meters = metricnoop.NewMeterProvider()
	}
	metrics, err := homebrewpackage.NewMetrics(meters, store)
	if err != nil {
		return fmt.Errorf("homebrew metrics: %w", err)
	}
	jobqueue.Register(reg, &homebrewpackage.SeedWorker{
		Store:   store,
		Client:  client,
		Metrics: metrics,
		Logger:  logger,
	})
	reg.AddPeriodic(homebrewpackage.SeedInterval, func() river.JobArgs { return homebrewpackage.SeedArgs{} })
	return nil
}
