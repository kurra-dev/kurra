package api

import (
	"log/slog"
	"strings"

	"github.com/gin-gonic/gin"
)

// newEngine is gin.New with the settings gin gets wrong by default: it trusts
// every peer's X-Forwarded-For, so any client could write the address that
// audit events, session records and per-IP limits take as its own. Only the
// proxies named in deps.TrustedProxies are believed; with none named the
// connection's own address is the client's. Only X-Forwarded-For is read from
// a trusted proxy: gin also reads X-Real-IP by default, which a proxy that
// sets only X-Forwarded-For passes through from the client.
func newEngine(deps Deps) *gin.Engine {
	engine := gin.New()
	engine.RemoteIPHeaders = []string{"X-Forwarded-For"}
	if err := engine.SetTrustedProxies(deps.TrustedProxies); err != nil {
		// Configuration is validated at startup; failing closed is still
		// the right answer to a value that gets here anyway.
		slog.Error("invalid trusted proxies, trusting none", "err", err)
		_ = engine.SetTrustedProxies(nil)
	}
	return engine
}

// httpsBase reports whether kurra is served over HTTPS as far as it can tell
// without trusting a request header: its configured base URL says so. That is
// what makes Strict-Transport-Security safe to send behind a proxy that ends
// TLS, where the connection kurra sees is plain HTTP.
func httpsBase(deps Deps) bool {
	return strings.HasPrefix(strings.ToLower(deps.BaseURL), "https://")
}
