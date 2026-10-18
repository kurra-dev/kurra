package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const abortConnectionKey = "kurra.abort_connection"

// abortConnection marks the response as one the client must not receive as
// complete: its status and leading bytes are already sent, and the body
// turned out bad. AbortConnection, outside gin.Recovery, cuts the connection
// once the handler returns.
func abortConnection(c *gin.Context) {
	c.Set(abortConnectionKey, true)
	c.Abort()
}

// AbortConnection re-raises http.ErrAbortHandler for a response a handler
// marked with abortConnection, so net/http drops the connection instead of
// finishing the response. It must run before gin.Recovery, which treats that
// panic as a broken pipe and returns normally.
func AbortConnection() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.GetBool(abortConnectionKey) {
			panic(http.ErrAbortHandler)
		}
	}
}
