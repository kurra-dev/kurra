package quota

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ParseDockerHubHeaders extracts a Quota from a Docker Hub response's
// headers, observed at now. Returns ok=false if none of
// RateLimit-Limit/RateLimit-Remaining/Retry-After is present or
// well-formed — every other OCI registry's response just has none of
// these headers, which is a normal, silent no-op here, never an error;
// this never fails the fetch that produced the headers.
//
// Header format: "RateLimit-Limit: <n>;w=<window-seconds>",
// "RateLimit-Remaining: <n>;w=<window-seconds>",
// "Retry-After: <delay-seconds>" (present on a 429) — see
// https://docs.docker.com/docker-hub/usage/pulls/.
func ParseDockerHubHeaders(h http.Header, now time.Time) (Quota, bool) {
	limit, limitWindow, hasLimit := parseRateLimitValue(h.Get("RateLimit-Limit"))
	remaining, remWindow, hasRemaining := parseRateLimitValue(h.Get("RateLimit-Remaining"))
	retryAfter, hasRetryAfter := parseRetryAfterSeconds(h.Get("Retry-After"))

	if !hasLimit && !hasRemaining && !hasRetryAfter {
		return Quota{}, false
	}

	window := limitWindow
	if hasRemaining && remWindow > 0 {
		window = remWindow
	}
	wait := window
	if hasRetryAfter {
		wait = retryAfter // the more precise signal — Docker Hub's own countdown on the throttled response itself
	}

	return Quota{
		Limit:      limit,
		Remaining:  remaining,
		ResetAt:    now.Add(wait),
		ObservedAt: now,
	}, true
}

// parseRateLimitValue parses "<n>;w=<seconds>". The ";w=" part is
// optional as far as this parser is concerned (window just comes back
// zero), though Docker Hub always sends it in practice.
func parseRateLimitValue(v string) (n int, window time.Duration, ok bool) {
	if v == "" {
		return 0, 0, false
	}
	head, rest, _ := strings.Cut(v, ";")
	count, err := strconv.Atoi(strings.TrimSpace(head))
	if err != nil {
		return 0, 0, false
	}
	if w, found := strings.CutPrefix(strings.TrimSpace(rest), "w="); found {
		if secs, err := strconv.Atoi(w); err == nil {
			window = time.Duration(secs) * time.Second
		}
	}
	return count, window, true
}

// parseRetryAfterSeconds handles Retry-After's delay-seconds form, the
// only one Docker Hub sends in practice; the HTTP-date alternative isn't
// handled.
func parseRetryAfterSeconds(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs < 0 {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}
