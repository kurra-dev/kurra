package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/kev"
)

// kevFeedTimeout bounds one request for the catalogue, about 200 KB.
const kevFeedTimeout = 2 * time.Minute

// newKEVHTTPClient derives the catalogue client from the shared guarded
// upstream client. A struct copy keeps its transport, and with it the dial
// guard and proxy handling, instead of building a second connection pool; only
// the redirect policy and timeout change. The feed does not redirect, so every
// redirect is refused, which is stricter than the shared policy it replaces.
func newKEVHTTPClient(shared *http.Client) *http.Client {
	c := *shared
	c.Timeout = kevFeedTimeout
	c.CheckRedirect = kev.NoRedirect
	return &c
}

// newKEVSyncExtension registers the periodic job that keeps the KEV catalogue
// current. The caller skips it entirely when KURRA_KEV_ENABLED is false.
func newKEVSyncExtension(
	reg *jobqueue.Registry,
	store kev.Store,
	httpClient *http.Client,
	meters metric.MeterProvider,
	logger *slog.Logger,
) error {
	if meters == nil {
		meters = metricnoop.NewMeterProvider()
	}
	metrics, err := kev.NewMetrics(meters, store)
	if err != nil {
		return fmt.Errorf("kev metrics: %w", err)
	}
	jobqueue.Register(reg, &kev.SyncWorker{
		Store:   store,
		Client:  &kev.Client{HTTP: newKEVHTTPClient(httpClient)},
		Metrics: metrics,
		Logger:  logger,
	})
	reg.AddPeriodic(kev.SyncInterval, func() river.JobArgs { return kev.SyncArgs{} })
	return nil
}
