package rubygemshosted_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// readCounter records how much of a request body was read.
type readCounter struct {
	r io.Reader
	n int
}

func (c *readCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// A token without rubygems:delete is refused before the yank body is read,
// even one that may publish.
func TestYank_RefusesWithoutDeletePermissionBeforeReadingTheBody(t *testing.T) {
	e := newEnv(t)
	router := e.router()

	for _, tc := range []struct {
		name  string
		token string
		want  int
		read  bool
	}{
		{"reader", tokenReader, http.StatusForbidden, false},
		{"publisher", "kurra_test", http.StatusForbidden, false},
		{"admin", tokenAdmin, http.StatusNotFound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &readCounter{r: strings.NewReader("gem_name=kurra-test&version=1.0.0")}
			req := httptest.NewRequest(http.MethodDelete, hostedURL+"/api/v1/gems/yank", body)
			req.Header.Set("Authorization", tc.token)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			requireStatus(t, rec, tc.want)
			if got := body.n > 0; got != tc.read {
				t.Errorf("body read = %v (%d bytes), want %v", got, body.n, tc.read)
			}
		})
	}
}
