// Package scenario is the run description shared by the load generator, the
// host-side runner and the evaluator, and the setup state the runner hands
// the load generator.
package scenario

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
)

// Duration is a time.Duration written as "90s" in JSON.
type Duration struct{ time.Duration }

// MarshalJSON writes the duration as a string.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON reads "90s" or a number of seconds.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.ParseDuration(s)
		d.Duration = v
		return err
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("duration: %s", b)
	}
	d.Duration = time.Duration(n * float64(time.Second))
	return nil
}

// Scenario is one run.
type Scenario struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Criteria are the pass criteria (1 to 14) the evaluator checks.
	Criteria []int `json:"criteria"`
	// Duration is the load phase; every side ends by then.
	Duration Duration `json:"duration"`
	// Drain is how long the collector keeps scraping after the load ends,
	// for the leak checks (30s).
	Drain Duration `json:"drain,omitempty"`
	// Tenants holds per-tenant settings applied before the run, by tenant
	// name (CI, CI2, DEV, MID, DORMANT).
	Tenants map[string]TenantSettings `json:"tenants,omitempty"`
	// Hosts are the fake upstream's host configs, applied before the run.
	Hosts map[string]fakeup.HostConfig `json:"hosts,omitempty"`
	// Rules are the fake upstream's rules by host from the start, the
	// warm-up included; a fault step on the host replaces them.
	Rules map[string][]*fakeup.Rule `json:"rules,omitempty"`
	// Images are the generated image sets.
	Images []ImageSet `json:"images,omitempty"`
	// Faults is the fault timeline, relative to the load phase's start.
	Faults []FaultStep `json:"faults,omitempty"`
	Sides  []Side      `json:"sides"`
	// FreshPods restarts kurra before the run: a host's breaker and adaptive
	// cap outlive a run in the pods, and a fault run leaves them changed.
	FreshPods bool `json:"fresh_pods,omitempty"`
	// Requires lists what the deployment must have: "enterprise", "valkey",
	// "devquota", "fq_off"; the runner refuses a mismatch.
	Requires []string `json:"requires,omitempty"`
	// Eval holds the evaluator's parameters.
	Eval EvalParams `json:"eval,omitempty"`
}

// TenantSettings are the tenant settings the runner sets.
type TenantSettings struct {
	RateLimitRPS         *float64 `json:"rate_limit_rps,omitempty"`
	RateLimitBurst       *int     `json:"rate_limit_burst,omitempty"`
	RateLimitConcurrency *int     `json:"rate_limit_concurrency,omitempty"`
}

// ImageSet is a set of generated images on one fake OCI host: Tags images
// (tags t0, t1, ...) of Layers layers of LayerSize bytes each, in repository
// kfq/<run>/<name>, so every run's objects are cold.
type ImageSet struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	Tags      int    `json:"tags,omitempty"`
	Layers    int    `json:"layers"`
	LayerSize int64  `json:"layer_size"`
	// SizeSpread spreads the layers' sizes evenly over LayerSize x (1 ±
	// SizeSpread), so fills started together do not all end together.
	SizeSpread float64 `json:"size_spread,omitempty"`
	// Stable keeps the repository the same across runs (kfq/stable/<name>),
	// for objects meant to be warm from a previous run.
	Stable bool `json:"stable,omitempty"`
}

// FaultStep applies host config or rules at a time in the load phase.
type FaultStep struct {
	At     Duration           `json:"at"`
	Host   string             `json:"host"`
	Rules  []*fakeup.Rule     `json:"rules"`
	Config *fakeup.HostConfig `json:"config,omitempty"`
}

// Side is a group of runners of one tenant and principal.
type Side struct {
	Name   string `json:"name"`
	Tenant string `json:"tenant"`
	// Principal is "sp" (the tenant's service principal, one token per
	// runner from its pool), "user" (one user's token) or "token" (a token
	// of its own).
	Principal string `json:"principal"`
	// Mirror is the tenant mirror the side pulls through: oci-a, oci-b,
	// hub (the anonymous Hub-like mirror) or npm.
	Mirror  string `json:"mirror"`
	Runners int    `json:"runners"`
	// RunnersPerReplica adds that many runners per kurra replica, so an
	// offered load stated against the per-replica cap scales with N.
	RunnersPerReplica int `json:"runners_per_replica,omitempty"`
	// Mode is "closed" (each runner issues its next request when the last
	// ends) or "open" (Rate arrivals a second, at most Runners in flight).
	Mode     string   `json:"mode,omitempty"`
	Rate     float64  `json:"rate,omitempty"`
	Start    Duration `json:"start,omitempty"`
	Duration Duration `json:"duration,omitempty"` // 0: to the end of the load phase
	// Requests is the weighted request mix.
	Requests []Mix       `json:"requests"`
	Retry    RetryPolicy `json:"retry,omitempty"`
	// Timeout is the client's timeout for one attempt (120s).
	Timeout Duration `json:"timeout,omitempty"`
	Think   Duration `json:"think,omitempty"`
	// Iterations stops a closed-loop runner after that many requests; 0
	// runs to the end.
	Iterations int `json:"iterations,omitempty"`
}

// Request kinds.
const (
	// KindBlobHit fetches a random layer of a set the runner warmed first.
	KindBlobHit = "blob_hit"
	// KindBlobCold fetches the side's next unused layer, so every request
	// is a distinct cold object while the set lasts.
	KindBlobCold = "blob_cold"
	// KindBlobShared fetches layer (runner+iteration) mod layers, so the
	// runners share the set's layers; a set of one layer is one object.
	KindBlobShared = "blob_shared"
	// KindManifestTag GETs a manifest by tag, round robin over the set's
	// tags; KindManifestHead HEADs it.
	KindManifestTag  = "manifest_tag"
	KindManifestHead = "manifest_head"
	// KindImagePull GETs the manifest by tag, then each layer.
	KindImagePull = "image_pull"
	// KindNpmDoc GETs a packument, KindNpmTarball its tarball, and
	// KindNpmInstall both; the package is <package>-<i>-s<size>, i round
	// robin below Packages.
	KindNpmDoc     = "npm_doc"
	KindNpmTarball = "npm_tarball"
	KindNpmInstall = "npm_install"
)

// Mix is one weighted request kind.
type Mix struct {
	Kind   string `json:"kind"`
	Weight int    `json:"weight,omitempty"`
	// Images names an ImageSet for the OCI kinds.
	Images string `json:"images,omitempty"`
	// Fanout, for blob_shared, has runners in groups of that many ask for
	// the same layer, a fresh one each iteration: layer (iteration x
	// groups + runner / fanout) mod layers. 0 keeps (runner + iteration)
	// mod layers.
	Fanout int `json:"fanout,omitempty"`
	// Package, Packages and Size name npm packages.
	Package  string `json:"package,omitempty"`
	Packages int    `json:"packages,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// RetryPolicy is how a runner retries a refused request.
type RetryPolicy struct {
	// MaxAttempts is the attempts per request (1: no retry).
	MaxAttempts int `json:"max_attempts,omitempty"`
	// HonourRetryAfter waits the response's Retry-After before the next
	// attempt; otherwise Backoff.
	HonourRetryAfter bool     `json:"honour_retry_after,omitempty"`
	Backoff          Duration `json:"backoff,omitempty"`
	// MaxWait caps one wait (60s).
	MaxWait Duration `json:"max_wait,omitempty"`
}

// EvalParams tunes the evaluator. Zero values take the defaults it states.
type EvalParams struct {
	// HostCap is the per-host cap P (64); TotalCap the replica cap C (64).
	HostCap  int `json:"host_cap,omitempty"`
	TotalCap int `json:"total_cap,omitempty"`
	// HoldS is the longest artifact hold, seconds, for the convergence and
	// leak windows; ShortHoldS a short one (MID's).
	HoldS      float64 `json:"hold_s,omitempty"`
	ShortHoldS float64 `json:"short_hold_s,omitempty"`
	// Heavy are the two heavy sides compared for fair shares, Light the
	// side whose first cold request is timed, Hits the side whose hit
	// latency is compared with BASE.
	Heavy []string `json:"heavy,omitempty"`
	Light string   `json:"light,omitempty"`
	Hits  string   `json:"hits,omitempty"`
	// Probe is a side whose uncontended requests time a short hold.
	Probe string `json:"probe,omitempty"`
	// Host is the fake host the fairness checks read (oci-a).
	Host string `json:"host,omitempty"`
	// FaultHost is the black-holed or throttled host; OtherHost the one
	// whose latency must hold.
	FaultHost string `json:"fault_host,omitempty"`
	OtherHost string `json:"other_host,omitempty"`
	OtherSide string `json:"other_side,omitempty"`
	// RetryAfterS is the upstream's Retry-After in a 429 storm.
	RetryAfterS int `json:"retry_after_s,omitempty"`
	// PausedIdentity is the credential the storm targets, Unaffected one
	// that must keep its throughput.
	PausedIdentity     string `json:"paused_identity,omitempty"`
	UnaffectedIdentity string `json:"unaffected_identity,omitempty"`
	// QuotaLimit and QuotaWindowS are the fake Hub's limit.
	QuotaLimit   int `json:"quota_limit,omitempty"`
	QuotaWindowS int `json:"quota_window_s,omitempty"`
	// InboundLimit is the tenant inbound concurrency L (20).
	InboundLimit int `json:"inbound_limit,omitempty"`
	// Parked is the side parked on one cold layer, Resume the light side
	// that must resume in the first round.
	Parked string `json:"parked,omitempty"`
	Resume string `json:"resume,omitempty"`
	// Tail lists the tail checks: side name -> "tail" (first byte within
	// TailWithinS of the fill's), "commit" (waits for the whole fill),
	// "record" (says which happened) or "rule" ("tail" when the deployed
	// spool budget is at least twice the file plus the concurrent fills,
	// else "record").
	Tail        map[string]string `json:"tail,omitempty"`
	TailWithinS float64           `json:"tail_within_s,omitempty"`
	// Overload is the heavy side for criterion 14 and Capacity its
	// expected concurrent upstream slots (32 per replica).
	Overload string `json:"overload,omitempty"`
	Capacity int    `json:"capacity,omitempty"`
	// OfferedX is the offered load in multiples of the host cap; criterion
	// 14's goodput holds at 8x, so below that it is reported, not checked.
	OfferedX float64 `json:"offered_x,omitempty"`
	// SteadyFromS and SteadyToS bound the steady window, seconds into the
	// load phase.
	SteadyFromS float64 `json:"steady_from_s,omitempty"`
	SteadyToS   float64 `json:"steady_to_s,omitempty"`
	// Tolerance overrides a criterion's tolerance, keyed "c7_p99" and so on.
	Tolerance map[string]float64 `json:"tolerance,omitempty"`
}

// Load reads a scenario file.
func Load(path string) (*Scenario, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Scenario
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, s.Validate()
}

// Validate checks what the load generator relies on.
func (s *Scenario) Validate() error {
	if s.Name == "" || s.Duration.Duration <= 0 || len(s.Sides) == 0 {
		return fmt.Errorf("scenario needs a name, a duration and sides")
	}
	sets := map[string]bool{}
	for _, im := range s.Images {
		if im.Name == "" || im.Host == "" || im.Layers <= 0 {
			return fmt.Errorf("image set %q needs a name, a host and layers", im.Name)
		}
		if im.SizeSpread < 0 || im.SizeSpread >= 1 {
			return fmt.Errorf("image set %q: size_spread must be in [0, 1)", im.Name)
		}
		sets[im.Name] = true
	}
	for _, side := range s.Sides {
		if side.Name == "" || side.Tenant == "" || side.Mirror == "" || side.Runners+side.RunnersPerReplica <= 0 || len(side.Requests) == 0 {
			return fmt.Errorf("side %q needs a name, tenant, mirror, runners and requests", side.Name)
		}
		if side.Mode == "open" && side.Rate <= 0 {
			return fmt.Errorf("side %s: an open-loop side needs a rate", side.Name)
		}
		for _, m := range side.Requests {
			switch m.Kind {
			case KindNpmDoc, KindNpmTarball, KindNpmInstall:
				if m.Package == "" {
					return fmt.Errorf("side %s: %s needs a package", side.Name, m.Kind)
				}
			case KindBlobHit, KindBlobCold, KindBlobShared, KindManifestTag, KindManifestHead, KindImagePull:
				if !sets[m.Images] {
					return fmt.Errorf("side %s: %s names unknown image set %q", side.Name, m.Kind, m.Images)
				}
			default:
				return fmt.Errorf("side %s: unknown request kind %q", side.Name, m.Kind)
			}
		}
	}
	return nil
}

// Scale fixes each side's runner count for a deployment of replicas.
func (s *Scenario) Scale(replicas int) {
	for i := range s.Sides {
		s.Sides[i].Runners += s.Sides[i].RunnersPerReplica * replicas
		s.Sides[i].RunnersPerReplica = 0
	}
}

// Repo is an image set's repository in a run.
func (im ImageSet) Repo(run string) string {
	if im.Stable {
		return "kfq/stable/" + im.Name
	}
	return "kfq/" + run + "/" + im.Name
}

// Specs are the image set's fake upstream registrations.
func (im ImageSet) Specs(run string) []fakeup.ImageSpec {
	tags := max(im.Tags, 1)
	out := make([]fakeup.ImageSpec, 0, tags)
	seed := run
	if im.Stable {
		seed = "stable"
	}
	for t := range tags {
		spec := fakeup.ImageSpec{Host: im.Host, Repo: im.Repo(run), Tag: "t" + strconv.Itoa(t)}
		// Each tag has its own layers, except that the set's layers are
		// split over its tags so a set of L layers is L objects in all.
		for l := t; l < im.Layers; l += tags {
			spec.Layers = append(spec.Layers, fakeup.LayerSpec{Seed: seed + "/" + im.Name + "/" + strconv.Itoa(l), Size: im.layerSize(l)})
		}
		out = append(out, spec)
	}
	return out
}

// layerSize is layer l's size: LayerSize, or with SizeSpread a point of a
// low-discrepancy sequence over the spread, so any run of layers covers it
// evenly and the mean stays LayerSize.
func (im ImageSet) layerSize(l int) int64 {
	if im.SizeSpread <= 0 {
		return im.LayerSize
	}
	frac := math.Mod(float64(l)*0.6180339887498949, 1)
	return max(1, int64(float64(im.LayerSize)*(1-im.SizeSpread+2*im.SizeSpread*frac)))
}

// Setup is what the runner created in kurra, as the load generator needs it.
type Setup struct {
	// BaseDomain and MainHost are the registry base domain and the main
	// listener's host name.
	BaseDomain string                 `json:"base_domain"`
	MainHost   string                 `json:"main_host"`
	Tenants    map[string]TenantSetup `json:"tenants"`
	// Edition is "oss" or "enterprise", as deployed.
	Edition string `json:"edition,omitempty"`
}

// TenantSetup is one tenant's ids, principals' tokens and mirrors.
type TenantSetup struct {
	ID string `json:"id"`
	// AdminToken is used by the runner only; it is stripped before the
	// setup reaches the load generator.
	AdminToken string `json:"admin_token,omitempty"`
	// Principals maps "sp", "user", "token" to their tokens.
	Principals map[string][]string `json:"principals"`
	// Mirrors maps oci-a, oci-b, hub, npm to the mirror's slug.
	Mirrors map[string]Mirror `json:"mirrors"`
	// Credential is the upstream credential's user name at the fake
	// upstream, which is the identity its series are kept under.
	Credential string `json:"credential"`
}

// Mirror is a kurra mirror registry.
type Mirror struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Ecosystem string `json:"ecosystem"`
	Upstream  string `json:"upstream"`
}

// ForLoadgen copies the setup without admin tokens.
func (s Setup) ForLoadgen() Setup {
	c := s
	c.Tenants = map[string]TenantSetup{}
	for k, t := range s.Tenants {
		t.AdminToken = ""
		c.Tenants[k] = t
	}
	return c
}

// TenantNames lists the tenants in a fixed order.
func (s Setup) TenantNames() []string {
	out := make([]string, 0, len(s.Tenants))
	for k := range s.Tenants {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
