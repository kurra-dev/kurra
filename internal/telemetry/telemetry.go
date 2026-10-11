// Package telemetry is kurra's pseudo-anonymous product-usage reporter —
// compiled into every build (OSS and enterprise alike), gated by a
// single KURRA_TELEMETRY flag. See the telemetry design for the
// full design: what's collected, the privacy posture, and why this also
// absorbs what used to be enterprise/licensetelemetry's separate
// revocation check-in (one report/response cycle now covers both).
package telemetry

import (
	"bytes"
	"context"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- scheduling jitter, not security-sensitive, see Run's own nolint:gosec comment
	"net/http"
	"os"
	"time"
)

// WriteKey gates POST /v1/report against generic bot/script traffic —
// not a secret, not cryptographic, and unrelated to license authenticity
// (see License.Signature/Sign below for that). Shared verbatim by the
// client (sends it) and the saas-tagged collector (checks it) so there's
// one literal definition, not two copies that can drift. Sent as an
// HTTP Basic Auth username with an empty password — the same wire
// convention Segment's tracking API and Stripe's API keys both use for
// this exact kind of ingest-key auth.
const WriteKey = "kurra_selfhosted_9f2b6e7a4c1d8f3e0a5b7c9d2e4f6a8b"

// DefaultEndpoint is the one real collector URL — no env var override,
// see the telemetry design's Env vars section for why a
// customer-settable endpoint would just be an easy way to silently point
// a deployment's check-in at nothing, or an attacker-controlled host,
// with no operational upside. Reporter.Endpoint can still be set
// directly in-process (a struct field, not an env var) for tests against
// a fake collector — the same pattern
// enterprise/licensetelemetry.Client.Endpoint originally used.
const DefaultEndpoint = "https://telemetry.kurra.dev/v1/report"

// checkInInterval is the steady-state cadence between reports, jittered
// ±25% in Reporter.Run.
const checkInInterval = 24 * time.Hour

// firstCheckInDelay and firstCheckInSpread bound the wait before a
// process's first check-in: firstCheckInDelay plus up to
// firstCheckInSpread, so a deployment restarted more often than the
// steady-state cadence still reports.
const (
	firstCheckInDelay  = 30 * time.Second
	firstCheckInSpread = time.Minute
)

// minCheckInGap is the least time between two successful check-ins, across
// restarts and replicas — what keeps a crash loop from reporting every start.
const minCheckInGap = time.Hour

// maxBackoff is the ceiling exponential backoff climbs to on repeated
// failure, and the flat retry interval once there.
const maxBackoff = time.Hour

// Counts is the point-in-time organization/tenant/upstream snapshot.
type Counts struct {
	OrganizationCount int `json:"organization_count"`
	TenantCount       int `json:"tenant_count"`
	UpstreamCount     int `json:"upstream_count"`
}

// License carries the correlation fields when a valid enterprise license
// is loaded. Nil (omitted from Payload entirely) otherwise.
type License struct {
	LicenseID      string `json:"license_id"`
	OrganizationID string `json:"organization_id"`
	// Signature is hex(HMAC-SHA256(TelemetrySecret, <ordered fields>)) —
	// see Sign's doc for the exact message format. Empty when the loaded
	// license predates TelemetrySecret (enterprise/license.Claims's
	// migration note) — the collector treats that identically to a
	// present-but-invalid one.
	Signature string `json:"signature,omitempty"`
}

// Payload is the exact wire body of POST /v1/report.
type Payload struct {
	InstanceID       string    `json:"instance_id"`
	ReplicaID        string    `json:"replica_id"`
	Hostname         string    `json:"hostname"`
	DeploymentKind   string    `json:"deployment_kind"` // "oss" | "enterprise"
	KurraVersion     string    `json:"kurra_version"`
	UptimeSeconds    int64     `json:"uptime_seconds"`
	CheckedInAt      time.Time `json:"checked_in_at"`
	Counts           Counts    `json:"counts"`
	EcosystemsActive []string  `json:"ecosystems_active"`
	FeaturesEnabled  []string  `json:"features_enabled,omitempty"`
	License          *License  `json:"license,omitempty"`
}

// Response is what the collector answers with — always returned, on
// every report. Revoked is only meaningful when the request carried a
// License object; a pure OSS report gets false back too, and the client
// simply ignores the field when it sent no license.
type Response struct {
	Revoked bool `json:"revoked"`
}

// Sign computes License.Signature: hex(HMAC-SHA256(telemetrySecret,
// instanceID+"|"+replicaID+"|"+licenseID+"|"+organizationID+"|"+
// checkedInAt)) — an explicit, ordered field concatenation, not "hash
// the JSON," since canonical-JSON serialization (field order,
// whitespace, number formatting) is a real source of
// cross-implementation bugs a fixed string format avoids entirely.
// Binding instanceID/replicaID/checkedInAt into the message (not just
// licenseID) means a captured signature can't be replayed onto a
// different report or a different deployment's claim.
//
// Exported because the saas-tagged collector in enterprise/telemetryingest
// imports this same function to recompute and compare — client and
// server must produce byte-identical output from identical inputs, so
// there can only be one implementation, not two that could drift.
func Sign(telemetrySecret, instanceID, replicaID, licenseID, organizationID string, checkedInAt time.Time) string {
	mac := hmac.New(sha256.New, []byte(telemetrySecret))
	mac.Write([]byte(instanceID + "|" + replicaID + "|" + licenseID + "|" +
		organizationID + "|" + checkedInAt.UTC().Format(time.RFC3339)))
	return hex.EncodeToString(mac.Sum(nil))
}

// State is the one persisted row per deployment (telemetry_state).
type State struct {
	InstanceID    string
	LastCheckInAt time.Time // zero if the deployment has never reported
}

// StateStore persists State — postgres implementation in
// internal/telemetry/postgres, mirroring enterprise/license.StateStore's
// shape but living here since it must exist in OSS builds too.
type StateStore interface {
	// GetOrCreate returns the existing row, or atomically creates one
	// with a freshly generated InstanceID if none exists yet — the
	// HA-safe "whoever gets there first wins" path (INSERT ... ON
	// CONFLICT DO NOTHING, then re-read), so every replica behind a
	// load balancer converges on the same InstanceID instead of each
	// minting its own.
	GetOrCreate(ctx context.Context) (State, error)
	// RecordCheckIn stores at as the deployment's last successful check-in.
	RecordCheckIn(ctx context.Context, at time.Time) error
}

// Counters aggregates in-memory, request-path-cheap facts between
// reports, reset after each successful one. Safe for concurrent use.
type Counters interface {
	// MarkEcosystemActive records that ecosystem saw at least one
	// request since the last report — a set, not a per-request log.
	MarkEcosystemActive(ecosystem string)
	// MarkFeatureUsed is a no-op under OSS/Static entitlement — callers
	// don't need to check which build they're in before calling it.
	MarkFeatureUsed(feature string)
	// Snapshot returns what's accumulated so far, without resetting it.
	Snapshot() (ecosystemsActive, featuresEnabled []string)
	// Reset clears accumulated state after a successful report.
	Reset()
}

// CountsSource resolves the point-in-time organization/tenant/upstream
// counts at report time.
type CountsSource interface {
	Counts(ctx context.Context) (Counts, error)
}

// LicenseSource resolves the current license's correlation fields and
// its TelemetrySecret, if any. Satisfied by enterprise/license.Checker
// via a small adapter in cmd/kurra's enterprise-tagged wiring; nil (or
// ok=false) in every OSS build. TelemetrySecret never appears on the
// wire directly — Sign consumes it locally to produce License.Signature,
// which does.
type LicenseSource interface {
	Current(ctx context.Context) (licenseID, organizationID, telemetrySecret string, ok bool)
}

// RevocationHandler is the enterprise-only hook Reporter calls after a
// report succeeds and the response is decoded — the replacement for
// enterprise/licensetelemetry.Client.applyResponse. Nil in every OSS
// build, in which case Reporter skips the call entirely.
type RevocationHandler func(ctx context.Context, licenseID string, revoked bool)

// Reporter runs the periodic check-in loop. HTTPClient defaults to a
// 10s-timeout client if nil.
type Reporter struct {
	// Endpoint overrides DefaultEndpoint — for tests against a fake
	// collector only. No env var reads into this; see DefaultEndpoint's
	// doc.
	Endpoint     string
	HTTPClient   *http.Client
	States       StateStore
	Counters     Counters
	CountsSource CountsSource
	License      LicenseSource     // nil under Static entitlement
	OnRevocation RevocationHandler // nil in OSS builds
	Logger       *slog.Logger

	KurraVersion   string
	DeploymentKind string // "oss" | "enterprise"

	replicaID string // generated once in Run, never persisted
	startedAt time.Time
}

// Run blocks until ctx is canceled: checks in shortly after start (at
// most once per minCheckInGap across restarts), then on a jittered
// once-daily cadence, retries a failed check-in with exponential backoff (1m, 2m,
// 4m, 8m, 16m, 32m, capped at 1h, then flat 1h) until one succeeds, and
// resets to the steady-state schedule on the next success. Never
// panics or returns an error — every failure mode is logged and
// swallowed internally, per the "never blocks a package fetch, never
// brick a deployment over a telemetry outage" posture this package
// shares with enterprise/license's own failure handling.
func (r *Reporter) Run(ctx context.Context) {
	backoff := time.Duration(0) // 0 means "not currently backing off"
	first := true
	for {
		var wait time.Duration
		switch {
		case first:
			wait = r.firstWait(ctx)
		case backoff > 0:
			wait = backoff
		default:
			wait = jitter(checkInInterval)
		}
		first = false

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}

		if err := r.CheckInOnce(ctx); err != nil {
			r.logger().Debug("telemetry: check-in failed (non-fatal)", "err", err)
			if backoff == 0 {
				backoff = time.Minute
			} else {
				backoff = min(backoff*2, maxBackoff)
			}
			continue
		}
		backoff = 0 // reset to steady-state on the next tick
	}
}

// CheckInOnce runs exactly one check-in cycle and returns any error
// instead of swallowing it — Run's loop is what applies backoff/retry
// on top of this. Exported (not just Run's internal helper) since it's
// independently useful: a real end-to-end test driving one check-in
// against a real collector without waiting out Run's ~24h jittered
// cadence (enterprise/telemetryingest's own end-to-end test does
// exactly this), and a plausible future "check in now" diagnostic
// command needs the same single-shot entry point.
func (r *Reporter) CheckInOnce(ctx context.Context) error {
	// Lazy-initialized here, not just in Run, so CheckInOnce behaves
	// correctly regardless of entry point (Run's loop, or a direct call
	// as this package's own tests make) — a bug this package's own test
	// suite caught: initializing these only in Run left a
	// directly-called CheckInOnce silently reporting an empty
	// replica_id/startedAt.
	if r.startedAt.IsZero() {
		r.startedAt = time.Now()
	}
	if r.replicaID == "" {
		r.replicaID = newReplicaID()
	}

	state, err := r.States.GetOrCreate(ctx)
	if err != nil {
		return err
	}

	payload := Payload{
		InstanceID:     state.InstanceID,
		ReplicaID:      r.replicaID,
		Hostname:       hostnameOrEmpty(),
		DeploymentKind: r.DeploymentKind,
		KurraVersion:   r.KurraVersion,
		UptimeSeconds:  int64(time.Since(r.startedAt).Seconds()),
		CheckedInAt:    time.Now().UTC(),
	}
	payload.EcosystemsActive, payload.FeaturesEnabled = r.Counters.Snapshot()
	if payload.EcosystemsActive == nil {
		payload.EcosystemsActive = []string{} // always an array on the wire, unlike the omitempty FeaturesEnabled/License
	}

	if r.CountsSource != nil {
		counts, err := r.CountsSource.Counts(ctx)
		if err != nil {
			r.logger().Warn("telemetry: read counts", "err", err)
		} else {
			payload.Counts = counts
		}
	}

	var licenseID string
	if r.License != nil {
		if id, orgID, secret, ok := r.License.Current(ctx); ok {
			licenseID = id
			payload.License = &License{
				LicenseID:      id,
				OrganizationID: orgID,
				Signature:      Sign(secret, payload.InstanceID, payload.ReplicaID, id, orgID, payload.CheckedInAt),
			}
		}
	}

	resp, err := r.send(ctx, payload)
	if err != nil {
		return err
	}

	if r.OnRevocation != nil && licenseID != "" {
		r.OnRevocation(ctx, licenseID, resp.Revoked)
	}
	r.Counters.Reset()
	if err := r.States.RecordCheckIn(ctx, payload.CheckedInAt); err != nil {
		r.logger().Warn("telemetry: record check-in", "err", err)
	}
	return nil
}

// firstWait is the delay before a process's first check-in: a short random
// delay, pushed out so it lands at least minCheckInGap after the last
// recorded check-in.
func (r *Reporter) firstWait(ctx context.Context) time.Duration {
	var last time.Time
	if state, err := r.States.GetOrCreate(ctx); err != nil {
		r.logger().Debug("telemetry: read last check-in (non-fatal)", "err", err)
	} else {
		last = state.LastCheckInAt
	}
	return firstWaitAfter(last, time.Now())
}

func firstWaitAfter(last, now time.Time) time.Duration {
	wait := firstCheckInDelay + time.Duration(rand.Int64N(int64(firstCheckInSpread))) //nolint:gosec // scheduling jitter, not security-sensitive
	if last.IsZero() {
		return wait
	}
	return max(wait, minCheckInGap-now.Sub(last))
}

func (r *Reporter) send(ctx context.Context, payload Payload) (Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}

	endpoint := r.Endpoint
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(WriteKey, "")

	httpClient := r.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("telemetry: unexpected status %d", resp.StatusCode)
	}

	var r2 Response
	if err := json.NewDecoder(resp.Body).Decode(&r2); err != nil {
		return Response{}, err
	}
	return r2, nil
}

func (r *Reporter) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

// jitter applies the same ±25%-style spread
// enterprise/licensetelemetry.Client.Run originally used:
// interval - interval/4 + rand(0, interval/2), giving roughly an 18–30h
// window around a 24h base (or the equivalent proportional spread when
// called with a backoff duration).
func jitter(interval time.Duration) time.Duration {
	j := time.Duration(rand.Int64N(int64(interval) / 2)) //nolint:gosec // scheduling jitter, not security-sensitive
	return interval - interval/4 + j
}

func newReplicaID() string {
	b := make([]byte, 12)
	if _, err := crand.Read(b); err != nil {
		panic("telemetry: read random bytes: " + err.Error())
	}
	return "repl_" + hex.EncodeToString(b)
}

// hostnameOrEmpty wraps os.Hostname(), returning "" rather than
// propagating an error — a missing hostname isn't worth failing a
// report over, see this package's overall failure posture.
func hostnameOrEmpty() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}
