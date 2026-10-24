package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/epss"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// epssFeedTimeout bounds one request for the feed, a few MB.
const epssFeedTimeout = 5 * time.Minute

// newEPSSHTTPClient derives the feed client from the shared guarded upstream
// client. A struct copy keeps its transport, and with it the dial guard and
// proxy handling, instead of building a second connection pool; only the
// redirect policy and timeout change. Replacing the redirect policy drops the
// shared one, which is covered by SameHostHTTPS keeping every hop on the
// feed's own https host.
func newEPSSHTTPClient(shared *http.Client) *http.Client {
	c := *shared
	c.Timeout = epssFeedTimeout
	c.CheckRedirect = epss.SameHostHTTPS
	return &c
}

// newEPSSSyncExtension registers the periodic job that keeps the EPSS scores
// current. The caller skips it entirely when KURRA_EPSS_ENABLED is false.
func newEPSSSyncExtension(
	reg *jobqueue.Registry,
	store epss.Store,
	httpClient *http.Client,
	meters metric.MeterProvider,
	logger *slog.Logger,
) error {
	if meters == nil {
		meters = metricnoop.NewMeterProvider()
	}
	metrics, err := epss.NewMetrics(meters, store)
	if err != nil {
		return fmt.Errorf("epss metrics: %w", err)
	}
	jobqueue.Register(reg, &epss.SyncWorker{
		Store:   store,
		Client:  &epss.Client{HTTP: newEPSSHTTPClient(httpClient)},
		Metrics: metrics,
		Logger:  logger,
	})
	reg.AddPeriodic(epss.SyncInterval, func() river.JobArgs { return epss.SyncArgs{} })
	return nil
}
