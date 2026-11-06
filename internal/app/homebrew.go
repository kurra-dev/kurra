package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registry"
	homebrewregistry "github.com/kurra-dev/kurra/internal/registry/homebrew"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

const (
	// homebrewMetadataTimeout bounds one request for a metadata file: the
	// formula metadata is about 5 MB compressed.
	homebrewMetadataTimeout = 2 * time.Minute
	// homebrewAdvisoryTimeout bounds reading the advisory feed, about 19 MB
	// compressed, which is written to the database as it is read.
	homebrewAdvisoryTimeout = 15 * time.Minute
)

// newHomebrewMetadataClient fetches Homebrew's metadata with a copy of the
// shared guarded client (its dial guard and proxy handling, no redirects),
// each request bounded by timeout and under the gateway's upstream
// protections as a metadata read by the deployment, which has no
// organization, so only public hosts can be dialled.
func newHomebrewMetadataClient(gateway *cache.Gateway, shared *http.Client, timeout time.Duration) *homebrewpackage.MetadataClient {
	c := *shared
	c.Timeout = timeout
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

// homebrewMetadataPrefetchInterval is how often a replica fetches the metadata
// files it will be asked for and does not hold yet.
const homebrewMetadataPrefetchInterval = time.Hour

// homebrewMetadataOptions configures the unauthenticated /homebrew/api/ route,
// nil when KURRA_HOMEBREW_METADATA_ENABLED is false. Prefetching runs for as
// long as lifetime.
func homebrewMetadataOptions(lifetime context.Context, cfg config.Config, gateway *cache.Gateway, shared *http.Client) *api.HomebrewMetadataOptions {
	if !cfg.HomebrewMetadataEnabled {
		return nil
	}
	return &api.HomebrewMetadataOptions{
		Client:           newHomebrewMetadataClient(gateway, shared, homebrewMetadataTimeout),
		Dir:              cfg.HomebrewMetadataDir,
		BudgetBytes:      cfg.HomebrewMetadataBudgetBytes,
		Rate:             cfg.HomebrewMetadataRate,
		Burst:            cfg.HomebrewMetadataBurst,
		PrefetchInterval: homebrewMetadataPrefetchInterval,
		Lifetime:         lifetime,
	}
}

// homebrewIndexFetcher reads bottle indexes and tag lists from ghcr.io for the
// seed job, through the gateway as the deployment, anonymously: the indexes
// are public.
type homebrewIndexFetcher struct {
	gateway *cache.Gateway
	client  *http.Client
}

func (f homebrewIndexFetcher) get(ctx context.Context, repository, path string) (registry.MetadataResult, error) {
	inner := ociregistry.New(homebrewregistry.Ecosystem, homebrewpackage.GHCRHost)
	inner.Client = f.client
	adapter := homebrewregistry.New(inner, repository)
	art := registry.Artifact{Ecosystem: homebrewregistry.Ecosystem, Name: homebrewpackage.PortableRuby, Path: path}
	call := cache.UpstreamCall{
		Principal: auth.Principal{TenantID: homebrewpackage.DeploymentTenant},
		Artifact:  art, Adapter: adapter, Kind: cache.UpstreamMetadata, Throttled: true, Anonymous: true,
	}
	res, err := cache.CallUpstream(ctx, f.gateway, call, func(ctx context.Context, _ *registry.Credential) (registry.MetadataResult, error) {
		return adapter.FetchMetadata(ctx, art, nil, "")
	})
	if err != nil {
		return res, err
	}
	if res.StatusCode != http.StatusOK {
		return res, &registry.ErrUpstreamStatus{Artifact: art, StatusCode: res.StatusCode}
	}
	return res, nil
}

// Tags implements homebrewpackage.IndexFetcher.
func (f homebrewIndexFetcher) Tags(ctx context.Context, repository string) ([]string, error) {
	res, err := f.get(ctx, repository, "tags/list")
	if err != nil {
		return nil, err
	}
	var list struct {
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(res.Body, &list); err != nil {
		return nil, fmt.Errorf("homebrew: tag list of %s: %w", repository, err)
	}
	return list.Tags, nil
}

// Index implements homebrewpackage.IndexFetcher. The body is used only when
// ghcr.io's ETag is the quoted sha256 of exactly these bytes.
func (f homebrewIndexFetcher) Index(ctx context.Context, repository, tag string) ([]byte, error) {
	res, err := f.get(ctx, repository, "manifests/"+tag)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(res.Body)
	if res.ETag != `"sha256:`+hex.EncodeToString(sum[:])+`"` {
		return nil, fmt.Errorf("homebrew: index %s:%s does not hash to its ETag %s", repository, tag, res.ETag)
	}
	return res.Body, nil
}

// newHomebrewSeedExtension registers the periodic jobs that seed the homebrew
// digest map and ingest Homebrew's advisory feed into advisories. They fetch
// nothing while no homebrew registry exists, and the feed nothing while OSV
// sync is off.
func newHomebrewSeedExtension(
	reg *jobqueue.Registry,
	store homebrewpackage.Store,
	client, advisoryClient *homebrewpackage.MetadataClient,
	indexes homebrewpackage.IndexFetcher,
	advisories homebrewpackage.AdvisoryStore,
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
		Indexes: indexes,
		Metrics: metrics,
		Logger:  logger,
	})
	// Each job looks every CheckInterval and fetches only when its last
	// fetch is SeedInterval old, so a first homebrew registry is seeded soon.
	reg.AddPeriodic(homebrewpackage.CheckInterval, func() river.JobArgs { return homebrewpackage.SeedArgs{} })
	jobqueue.Register(reg, &homebrewpackage.AdvisoryWorker{
		Store:   store,
		OSV:     advisories,
		Client:  advisoryClient,
		Metrics: metrics,
		Logger:  logger,
	})
	reg.AddPeriodic(homebrewpackage.CheckInterval, func() river.JobArgs { return homebrewpackage.AdvisoryArgs{} })
	return nil
}
