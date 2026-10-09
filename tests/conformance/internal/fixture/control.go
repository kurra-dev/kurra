package fixture

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// Control drives a running fixture server over its control API.
type Control struct {
	BaseURL string
	HTTP    *http.Client
}

// NewControl returns a Control for the server at baseURL.
func NewControl(baseURL string) *Control {
	return &Control{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Control) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("fixture control %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// Ping succeeds once the server answers.
func (c *Control) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/__ping", nil, nil)
}

// SetRules replaces the active fault rules.
func (c *Control) SetRules(ctx context.Context, rules ...Rule) error {
	if rules == nil {
		rules = []Rule{}
	}
	return c.do(ctx, http.MethodPut, "/__rules", rules, nil)
}

// SetConfig replaces the server configuration.
func (c *Control) SetConfig(ctx context.Context, cfg Config) error {
	return c.do(ctx, http.MethodPut, "/__config", cfg, nil)
}

// Requests returns every request logged since the last reset.
func (c *Control) Requests(ctx context.Context) ([]trace.Event, error) {
	var out []trace.Event
	err := c.do(ctx, http.MethodGet, "/__requests", nil, &out)
	return out, err
}

// Reset clears rules, configuration and the request log.
func (c *Control) Reset(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/__reset", nil, nil)
}
