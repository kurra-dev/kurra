package main

import (
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newAdvisoryOSVIndexExtension registers the periodic job that matches
// every cached non-npm version against ingested OSV data, so the security
// advisories list covers every ecosystem with synced OSV data.
func newAdvisoryOSVIndexExtension(
	reg *jobqueue.Registry,
	reader catalog.Reader,
	osvStore osv.Store,
	store advisory.Store,
	interval time.Duration,
	logger *slog.Logger,
) {
	jobqueue.Register(reg, &advisory.OSVIndexWorker{Indexer: &advisory.OSVIndexer{
		Reader: reader,
		OSV:    osvStore,
		Store:  store,
		Logger: logger,
	}})
	reg.AddPeriodic(interval, func() river.JobArgs { return advisory.OSVIndexArgs{} })
}
