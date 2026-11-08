package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/ocibuild"
)

// newOCIBuildExtension registers the worker that reads the build provenance
// of images pulled through Docker mirrors, on a queue of its own, and returns
// what the request path enqueues reads with.
func newOCIBuildExtension(
	reg *jobqueue.Registry,
	store ocibuild.Store,
	gateway *cache.Gateway,
	registries ocibuild.RegistryLookup,
	tenants ocibuild.TenantLookup,
	httpClient *http.Client,
	meters metric.MeterProvider,
	logger *slog.Logger,
) (*ocibuild.Trigger, error) {
	if meters == nil {
		meters = metricnoop.NewMeterProvider()
	}
	metrics, err := ocibuild.NewMetrics(meters)
	if err != nil {
		return nil, fmt.Errorf("oci build info metrics: %w", err)
	}
	source := &ocibuild.GatewaySource{
		Gateway: gateway, Registries: registries, Tenants: tenants, Client: httpClient,
		Fetched: metrics.Upstream,
	}
	reg.AddQueues(ocibuild.Queues)
	jobqueue.Register(reg, &ocibuild.Worker{
		Store:   store,
		Reader:  &ocibuild.Reader{Store: store, Source: source},
		Metrics: metrics,
		Logger:  logger,
	})
	return &ocibuild.Trigger{Enqueuer: reg.Enqueuer()}, nil
}
