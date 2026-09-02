package observability

import (
	"net/http"
	"net/http/pprof"
)

// NewDebugMux builds the handler for kurra's optional debug/metrics
// listener — see internal/config.Config.MetricsAddr's doc comment, which
// mirrors Config.OCIAddr's "optional second http.Server, off by default"
// pattern. Serves Prometheus-format metrics at /metrics (nothing
// registered there when providers.MetricsHandler is nil, i.e. metrics are
// disabled — a request just 404s) and Go's stdlib pprof profiles under
// /debug/pprof/*.
//
// Deliberately unauthenticated, exactly like /healthz — this is precisely
// why both live on their own address rather than the main internet-facing
// listener: both leak internal operational detail /healthz's minimal
// {"status":"ok"} deliberately doesn't. An operator setting
// KURRA_METRICS_ADDR must bind it to a private/internal-only interface,
// never a publicly reachable one.
func NewDebugMux(providers Providers) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	if providers.MetricsHandler != nil {
		mux.Handle("/metrics", providers.MetricsHandler)
	}

	return mux
}
