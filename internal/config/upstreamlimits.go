package config

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// UpstreamHostLimit is what KURRA_UPSTREAM_HOST_LIMITS sets for one upstream
// host. A zero field keeps the default.
type UpstreamHostLimit struct {
	// MaxInflight caps the calls open at once toward the host from one
	// replica, in each budget, in place of KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST.
	MaxInflight int `json:"max_inflight"`
	// ClusterMaxInflight caps them across the deployment instead, divided
	// between the live replicas where the replicas share a count.
	ClusterMaxInflight int `json:"cluster_max_inflight"`
	// RPS and Burst replace the shared rate ceiling toward the host, from
	// every tenant together, in each budget.
	RPS   float64 `json:"rps"`
	Burst int     `json:"burst"`
}

// parseUpstreamHostLimits reads KURRA_UPSTREAM_HOST_LIMITS: a JSON object of
// upstream hosts, as host or host:port, each to its limits, such as
// {"ghcr.io": {"max_inflight": 16, "rps": 50, "burst": 100}}. Empty is none.
func parseUpstreamHostLimits(raw string) (map[string]UpstreamHostLimit, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	const usage = `KURRA_UPSTREAM_HOST_LIMITS must be a JSON object of hosts to limits, such as {"ghcr.io": {"max_inflight": 16, "rps": 50, "burst": 100}}`
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var limits map[string]UpstreamHostLimit
	if err := dec.Decode(&limits); err != nil {
		return nil, fmt.Errorf("%s: %w", usage, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: more than one value", usage)
	}
	hosts := make([]string, 0, len(limits))
	for host := range limits {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	for _, host := range hosts {
		l := limits[host]
		switch {
		case host == "" || strings.ContainsAny(host, "/ \t") || strings.Contains(host, "://"):
			return nil, fmt.Errorf("KURRA_UPSTREAM_HOST_LIMITS: %q is not a host; give it as host or host:port, without a scheme or path", host)
		case l.MaxInflight < 0 || l.ClusterMaxInflight < 0 || l.RPS < 0 || l.Burst < 0:
			return nil, fmt.Errorf("KURRA_UPSTREAM_HOST_LIMITS: %s's limits must not be negative", host)
		case l.MaxInflight > 0 && l.ClusterMaxInflight > 0:
			return nil, fmt.Errorf("KURRA_UPSTREAM_HOST_LIMITS: %s sets both max_inflight and cluster_max_inflight; set one", host)
		case l.RPS > 0 && l.Burst < 1:
			return nil, fmt.Errorf("KURRA_UPSTREAM_HOST_LIMITS: %s sets rps without a burst of at least 1", host)
		case l.RPS == 0 && l.Burst > 0:
			return nil, fmt.Errorf("KURRA_UPSTREAM_HOST_LIMITS: %s sets burst without rps", host)
		}
	}
	return limits, nil
}

// removedSettings are settings kurra no longer reads, warned about at start
// while still set.
var removedSettings = []string{
	"KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT",
	"KURRA_UPSTREAM_QUEUE_PER_SLOT",
}

func removedSettingsSet() []string {
	var set []string
	for _, key := range removedSettings {
		if _, ok := os.LookupEnv(key); ok {
			set = append(set, key)
		}
	}
	return set
}
