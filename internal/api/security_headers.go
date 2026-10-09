package api

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

// apiCSP is the policy for every response that is not a page: nothing loads
// or runs, and the response cannot be framed.
const apiCSP = "default-src 'none'; frame-ancestors 'none'; sandbox"

// SecurityHeaders sets baseline response headers on every route. A handler
// that serves its own page overrides Content-Security-Policy by setting it
// (the middleware sets it first). Strict-Transport-Security is sent when the
// connection itself is TLS, or when httpsBase says kurra's configured base URL
// is HTTPS (a proxy ends TLS in front of it). X-Forwarded-Proto is
// client-controlled unless a trusted proxy sets it, so it is not consulted.
func SecurityHeaders(httpsBase bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", apiCSP)
		if c.Request.TLS != nil || httpsBase {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}

var inlineScriptRe = regexp.MustCompile(`(?is)<script(\s[^>]*)?>(.*?)</script>`)

// pageCSP returns the policy for an HTML page served by kurra itself (the
// consoles and /docs): same-origin scripts, styles, fonts and API calls,
// https or data images (avatars), and the page's own inline scripts allowed
// by hash rather than 'unsafe-inline'. style-src keeps 'unsafe-inline'
// because UI libraries inject style elements.
func pageCSP(html []byte) string {
	script := "script-src 'self'"
	for _, m := range inlineScriptRe.FindAllSubmatch(html, -1) {
		if strings.Contains(string(m[1]), "src=") || len(m[2]) == 0 {
			continue
		}
		sum := sha256.Sum256(m[2])
		script += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return "default-src 'none'; " + script + "; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; " +
		"worker-src 'self' blob:; manifest-src 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}
