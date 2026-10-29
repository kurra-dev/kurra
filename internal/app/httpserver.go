package app

import (
	"net/http"

	"github.com/kurra-dev/kurra/internal/config"
)

// newHTTPServer builds a listener's server with the connection limits every
// listener shares. It sets no ReadTimeout or WriteTimeout: those bound a whole
// request or response, and would cut long uploads and downloads. A streamed
// artifact body bounds each write instead (cfg.HTTPWriteIdleTimeout, see
// api.StreamWriter).
func newHTTPServer(addr string, h http.Handler, cfg config.Config) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       cfg.HTTPIdleTimeout,
		MaxHeaderBytes:    cfg.HTTPMaxHeaderBytes,
	}
}
