package githubauth

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// The console's own sign-in page, and the prefix every one of its pages lives
// under. legacyConsolePrefix is the address the console had before it moved to
// /dashboard/: an in-flight sign-in can still carry it as its next.
const (
	consolePrefix       = "/dashboard"
	legacyConsolePrefix = "/dashboard-new"
	consoleSignInPath   = consolePrefix + "/sign-in"
)

// Failure codes the console's sign-in page maps to its own copy. A fixed
// vocabulary: nothing from GitHub or from an error value ever reaches the
// address.
const (
	failAccessDenied  = "access_denied"
	failInvalidState  = "invalid_state"
	failProviderError = "provider_error"
	failExchange      = "exchange_failed"
	failIdentity      = "identity_failed"
	failSignupOff     = "signup_disabled"
	failEmailRequired = "email_required"
	failSeatLimit     = "seat_limit"
	failInternal      = "internal"
)

// underPrefix reports whether p is prefix itself or a path or query under it.
func underPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/") || strings.HasPrefix(p, prefix+"?")
}

// fromConsole reports whether next, an already-validated same-origin path,
// points into the console, which is the signal that the person started
// sign-in there and wants failures shown on its page.
func fromConsole(next string) bool {
	return underPrefix(next, consolePrefix) || underPrefix(next, legacyConsolePrefix)
}

// consoleFailureURL is the console's sign-in page with a failure code
// and, so a retry lands back where the person was going, the validated next.
func consoleFailureURL(code, next string) string {
	q := url.Values{"error": {code}}
	if next != "" {
		q.Set("next", next)
	}
	return consoleSignInPath + "?" + q.Encode()
}

// failureCodeForProviderError collapses GitHub's `error` callback parameter to
// a known code; only the person declining is named, everything else is generic.
func failureCodeForProviderError(raw string) string {
	if raw == "access_denied" {
		return failAccessDenied
	}
	return failProviderError
}

// writeLoginInternalError is writeInternalErrorPage for the login callback:
// a person who started in the console goes back to its sign-in page with
// a generic code, anyone else gets the fixed error page. The cause is logged
// either way and never sent.
func writeLoginInternalError(c *gin.Context, err error, action, next string) {
	if fromConsole(next) {
		slog.ErrorContext(c.Request.Context(), action, "error", err)
		c.Redirect(http.StatusFound, consoleFailureURL(failInternal, next))
		return
	}
	writeInternalErrorPage(c, err, action)
}

// redirectFailure sends a browser that started sign-in in the console back
// to its sign-in page with a code. It reports false, writing nothing, for
// anyone else (the Terraform bridge, no next): they keep the plain responses.
func redirectFailure(c *gin.Context, next, code string) bool {
	if !fromConsole(next) {
		return false
	}
	c.Redirect(http.StatusFound, consoleFailureURL(code, next))
	return true
}
