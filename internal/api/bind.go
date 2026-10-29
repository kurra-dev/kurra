package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

// DefaultJSONBodyLimit caps a JSON request body at 1 MiB. Every admin and
// OAuth body is a small object; a handler that needs more calls LimitBody
// with its own limit.
const DefaultJSONBodyLimit = 1 << 20

// bodyReadTimeout bounds how long a client may take to deliver a request
// body. A variable so tests can shorten it.
var bodyReadTimeout = 30 * time.Second

// ErrBodyTooLarge reports a request body over its limit. The error returned
// by BindJSONErr wraps both it and the underlying *http.MaxBytesError, so
// either can be matched with errors.Is or errors.As.
var ErrBodyTooLarge = errors.New("request body too large")

// LimitBody bounds c's request body to limit bytes and the time taken to
// read it to bodyReadTimeout. Use it directly only where the body is not
// JSON or the caller writes its own error response.
//
// The read deadline goes through http.ResponseController, so it applies to
// the one request: net/http resets it before the next request on a
// keep-alive connection, and a server-wide ReadTimeout (which would cut off
// large uploads and streamed downloads) is not needed. A writer that cannot
// set a deadline (a test recorder) leaves only the size limit in force. Under
// bodyReadDeadline the idle timeout still applies within this deadline.
func LimitBody(c *gin.Context, limit int64) {
	if c.Request.Body == nil {
		c.Request.Body = http.NoBody
	}
	deadline := time.Now().Add(bodyReadTimeout)
	if b, ok := c.Get(bodyDeadlineKey); ok {
		b.(*deadlineBody).limitTo(deadline)
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	_ = http.NewResponseController(c.Writer).SetReadDeadline(deadline)
}

// BindJSONErr limits c's body to DefaultJSONBodyLimit and decodes it into
// dst, writing no response. An over-limit body returns an error wrapping
// ErrBodyTooLarge and the *http.MaxBytesError; an empty body returns io.EOF
// (match it with errors.Is); anything else is the decoder or validator error
// as gin reports it. A body that stalls past the read deadline returns the
// read error, which matches os.ErrDeadlineExceeded.
func BindJSONErr(c *gin.Context, dst any) error {
	LimitBody(c, DefaultJSONBodyLimit)
	err := c.ShouldBindJSON(dst)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return fmt.Errorf("%w: %w", ErrBodyTooLarge, err)
	}
	return err
}

// BindJSON decodes c's body into dst under DefaultJSONBodyLimit. On failure
// it writes the error response (413 for an over-limit body, 408 for one that
// stopped arriving, 400 otherwise) and returns false; the caller returns
// without writing anything more.
func BindJSON(c *gin.Context, dst any) bool {
	err := BindJSONErr(c, dst)
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrBodyTooLarge):
		WriteError(c, http.StatusRequestEntityTooLarge, CodeBadRequest, ErrBodyTooLarge.Error())
	case errors.Is(err, os.ErrDeadlineExceeded):
		WriteError(c, http.StatusRequestTimeout, CodeBadRequest, "request body not received in time")
	default:
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
	}
	return false
}
