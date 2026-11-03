package fakeup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"
)

// HostConfig is one virtual host's behaviour; zero values are the defaults.
type HostConfig struct {
	// Kind is "oci" or "npm".
	Kind string `json:"kind"`
	// TokenExpiresIn is the expires_in of an OCI token, in seconds (300).
	TokenExpiresIn int `json:"token_expires_in,omitempty"`
	// RateLimit, when set, sends Docker Hub's ratelimit-* headers and counts
	// manifest GETs per identity over a trailing window.
	RateLimit *RateLimit `json:"ratelimit,omitempty"`
	// ByteRate paces each artifact body (blob or tarball), bytes per second;
	// 0 is unpaced.
	ByteRate int64 `json:"byte_rate,omitempty"`
	// HeaderDelayMS delays every response but the token endpoint's.
	HeaderDelayMS int `json:"header_delay_ms,omitempty"`
	// NpmTarballBytes is a generated tarball's padding (32 KiB); a package
	// named "...-s<bytes>" sets its own.
	NpmTarballBytes int64 `json:"npm_tarball_bytes,omitempty"`
}

// RateLimit is a Docker Hub style pull limit.
type RateLimit struct {
	Limit   int `json:"limit"`
	WindowS int `json:"window_s"`
	// AnonKey is how anonymous pulls are counted: "shared" (one egress, the
	// default) or "ip" (per client address).
	AnonKey string `json:"anon_key,omitempty"`
	// Enforce answers 429 once an identity has no pulls left.
	Enforce bool `json:"enforce,omitempty"`
}

// Rule is a fault applied to the requests it matches, first match first.
type Rule struct {
	// Identities limits the rule to these identities (a credential's user
	// name, "anon"); empty matches all.
	Identities []string `json:"identities,omitempty"`
	// Classes limits it to request classes (blob_get, manifest_get,
	// manifest_head, blob_head, tags, npm_doc, npm_tarball, token, ping);
	// empty matches every class but token and ping.
	Classes []string `json:"classes,omitempty"`
	// Status answers 429 or 503 (or any status) with RetryAfterS.
	Status      int `json:"status,omitempty"`
	RetryAfterS int `json:"retry_after_s,omitempty"`
	// Blackhole is "before_headers" (never answer) or "after_headers"
	// (answer, send StallAfterBytes of the body, then stall).
	Blackhole       string `json:"blackhole,omitempty"`
	StallAfterBytes int64  `json:"stall_after_bytes,omitempty"`
	// HoldS bounds a black-holed request (900 s).
	HoldS int `json:"hold_s,omitempty"`
	// ByteRate and HeaderDelayMS replace the host's for matched requests.
	ByteRate      *int64 `json:"byte_rate,omitempty"`
	HeaderDelayMS *int   `json:"header_delay_ms,omitempty"`
	// DurationS ends the rule that long after it is set; 0 keeps it.
	DurationS int `json:"duration_s,omitempty"`

	expires time.Time
}

func (r *Rule) matches(identity, class string, now time.Time) bool {
	if !r.expires.IsZero() && !now.Before(r.expires) {
		return false
	}
	if len(r.Classes) == 0 {
		if class == ClassToken || class == ClassPing {
			return false
		}
	} else if !contains(r.Classes, class) {
		return false
	}
	return len(r.Identities) == 0 || contains(r.Identities, identity)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Request classes.
const (
	ClassToken        = "token"
	ClassPing         = "ping"
	ClassManifestGet  = "manifest_get"
	ClassManifestHead = "manifest_head"
	ClassBlobGet      = "blob_get"
	ClassBlobHead     = "blob_head"
	ClassTags         = "tags"
	ClassNpmDoc       = "npm_doc"
	ClassNpmTarball   = "npm_tarball"
)

func groupOf(class string) string {
	switch class {
	case ClassBlobGet, ClassNpmTarball:
		return GroupBlob
	case ClassToken, ClassPing:
		return GroupAuth
	}
	return GroupMeta
}

// ObjectStat counts the requests for one object.
type ObjectStat struct {
	Host string `json:"host"`
	Key  string `json:"key"` // a digest, or npm:<name>@<version>
	Kind string `json:"kind"`
	Size int64  `json:"size,omitempty"`
	Gets int    `json:"gets"`
	// Completed counts GETs whose whole body was sent.
	Completed  int            `json:"completed"`
	Heads      int            `json:"heads,omitempty"`
	FirstGetMS int64          `json:"first_get_ms,omitempty"`
	FirstByte  int64          `json:"first_byte_ms,omitempty"`
	LastByte   int64          `json:"last_byte_ms,omitempty"`
	Identities map[string]int `json:"identities,omitempty"`
	Sources    map[string]int `json:"sources,omitempty"`
}

// Event is something the evaluator needs at better than a second's grain.
type Event struct {
	T        int64  `json:"t_ms"`
	Host     string `json:"host"`
	Identity string `json:"identity"`
	Source   string `json:"source,omitempty"`
	Kind     string `json:"kind"` // sent_429, sent_503, while_waiting, blackhole, stall, arrival, not_found
	Class    string `json:"class,omitempty"`
	// RetryAfterS is what a refusal said; SinceMS how long after the
	// identity was told to wait a while_waiting request arrived.
	RetryAfterS int   `json:"retry_after_s,omitempty"`
	SinceMS     int64 `json:"since_ms,omitempty"`
	// RemainMS is how much of the wait was left.
	RemainMS int64 `json:"remain_ms,omitempty"`
	// Path is a not_found request's path.
	Path string `json:"path,omitempty"`
}

const maxEvents = 200000

type manifest struct {
	body      []byte
	digest    string
	mediaType string
}

// ImageSpec registers an image: a manifest of one config and its layers.
type ImageSpec struct {
	Host   string      `json:"host"`
	Repo   string      `json:"repo"`
	Tag    string      `json:"tag"`
	Layers []LayerSpec `json:"layers"`
}

// LayerSpec is a generated layer.
type LayerSpec struct {
	Seed string `json:"seed"`
	Size int64  `json:"size"`
}

// ImageInfo is a registered image's digests.
type ImageInfo struct {
	Host           string      `json:"host"`
	Repo           string      `json:"repo"`
	Tag            string      `json:"tag"`
	ManifestDigest string      `json:"manifest_digest"`
	ConfigDigest   string      `json:"config_digest"`
	Layers         []LayerInfo `json:"layers"`
}

// LayerInfo is a layer's digest and size.
type LayerInfo struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type hostState struct {
	cfg       HostConfig
	rules     []*Rule
	blobs     map[string]*Blob
	raw       map[string][]byte               // small blobs (configs)
	manifests map[string]map[string]*manifest // repo -> tag or digest
}

func newHostState(cfg HostConfig) *hostState {
	return &hostState{cfg: cfg, blobs: map[string]*Blob{}, raw: map[string][]byte{}, manifests: map[string]map[string]*manifest{}}
}

// State is the server's mutable state.
type State struct {
	mu       sync.Mutex
	now      func() time.Time
	hosts    map[string]*hostState
	tokens   map[string]tokenInfo
	tokenSeq int
	pulls    map[string][]time.Time // host/identity -> manifest GET times
	waitTill map[string]time.Time   // host/identity -> told to wait until
	waitFrom map[string]time.Time
	objects  map[string]*ObjectStat
	events   []Event
	npmMeta  map[string]npmTarball
}

type tokenInfo struct {
	host, identity string
	expires        time.Time
}

// NewState returns a state with the given hosts.
func NewState(now func() time.Time, hosts map[string]HostConfig) *State {
	s := &State{now: now, hosts: map[string]*hostState{}, npmMeta: map[string]npmTarball{}}
	for name, cfg := range hosts {
		s.hosts[name] = newHostState(cfg)
	}
	s.resetCounters()
	return s
}

func (s *State) resetCounters() {
	s.tokens = map[string]tokenInfo{}
	s.pulls = map[string][]time.Time{}
	s.waitTill = map[string]time.Time{}
	s.waitFrom = map[string]time.Time{}
	s.objects = map[string]*ObjectStat{}
	s.events = nil
}

// Reset clears counters, tokens, windows and rules; with images it also
// forgets every registered image.
func (s *State) Reset(images bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetCounters()
	for _, h := range s.hosts {
		h.rules = nil
		if images {
			h.blobs = map[string]*Blob{}
			h.raw = map[string][]byte{}
			h.manifests = map[string]map[string]*manifest{}
		}
	}
}

func (s *State) host(name string) (*hostState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[name]
	return h, ok
}

// SetHost replaces a host's config, creating the host if new.
func (s *State) SetHost(name string, cfg HostConfig) error {
	if cfg.Kind != "oci" && cfg.Kind != "npm" {
		return fmt.Errorf("host %s: kind must be oci or npm", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.hosts[name]; ok {
		h.cfg = cfg
		return nil
	}
	s.hosts[name] = newHostState(cfg)
	return nil
}

// SetRules replaces a host's rules.
func (s *State) SetRules(name string, rules []*Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[name]
	if !ok {
		return fmt.Errorf("no host %s", name)
	}
	now := s.now()
	for _, r := range rules {
		if r.DurationS > 0 {
			r.expires = now.Add(time.Duration(r.DurationS) * time.Second)
		}
	}
	h.rules = rules
	return nil
}

// HostView is a host's config and rules, for the admin API.
type HostView struct {
	Name   string     `json:"name"`
	Config HostConfig `json:"config"`
	Rules  []*Rule    `json:"rules,omitempty"`
	Images int        `json:"images"`
	Blobs  int        `json:"blobs"`
}

// Hosts lists the hosts.
func (s *State) Hosts() []HostView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []HostView{}
	for name, h := range s.hosts {
		n := 0
		for _, refs := range h.manifests {
			n += len(refs)
		}
		out = append(out, HostView{Name: name, Config: h.cfg, Rules: h.rules, Images: n, Blobs: len(h.blobs)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// match returns the first rule matching a request, or nil, and the host's
// config.
func (s *State) match(host, identity, class string) (*Rule, HostConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return nil, HostConfig{}
	}
	now := s.now()
	for _, r := range h.rules {
		if r.matches(identity, class, now) {
			return r, h.cfg
		}
	}
	return nil, h.cfg
}

// Register adds images, replacing a tag already registered.
func (s *State) Register(specs []ImageSpec) ([]ImageInfo, error) {
	out := make([]ImageInfo, 0, len(specs))
	for _, spec := range specs {
		info, err := s.register(spec)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

func (s *State) register(spec ImageSpec) (ImageInfo, error) {
	if spec.Repo == "" || spec.Tag == "" {
		return ImageInfo{}, fmt.Errorf("an image needs a repo and a tag")
	}
	info := ImageInfo{Host: spec.Host, Repo: spec.Repo, Tag: spec.Tag}
	blobs := make([]*Blob, 0, len(spec.Layers))
	diffIDs := make([]string, 0, len(spec.Layers))
	type layer struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	}
	layers := make([]layer, 0, len(spec.Layers))
	for _, l := range spec.Layers {
		b, err := NewBlob(l.Seed, l.Size)
		if err != nil {
			return ImageInfo{}, err
		}
		d := b.Digest()
		blobs = append(blobs, b)
		diffIDs = append(diffIDs, d)
		layers = append(layers, layer{"application/vnd.oci.image.layer.v1.tar", d, l.Size})
		info.Layers = append(info.Layers, LayerInfo{Digest: d, Size: l.Size})
	}
	config, err := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"created":      "2020-01-01T00:00:00Z",
		"config":       map[string]any{"Labels": map[string]string{"kindfq.repo": spec.Repo, "kindfq.tag": spec.Tag}},
		"rootfs":       map[string]any{"type": "layers", "diff_ids": diffIDs},
	})
	if err != nil {
		return ImageInfo{}, err
	}
	configDigest := digestOf(config)
	const mt = "application/vnd.oci.image.manifest.v1+json"
	body, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     mt,
		"config":        layer{"application/vnd.oci.image.config.v1+json", configDigest, int64(len(config))},
		"layers":        layers,
	})
	if err != nil {
		return ImageInfo{}, err
	}
	m := &manifest{body: body, digest: digestOf(body), mediaType: mt}
	info.ManifestDigest, info.ConfigDigest = m.digest, configDigest

	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[spec.Host]
	if !ok || h.cfg.Kind != "oci" {
		return ImageInfo{}, fmt.Errorf("no oci host %q", spec.Host)
	}
	for _, b := range blobs {
		h.blobs[b.Digest()] = b
	}
	h.raw[configDigest] = config
	refs := h.manifests[spec.Repo]
	if refs == nil {
		refs = map[string]*manifest{}
		h.manifests[spec.Repo] = refs
	}
	refs[spec.Tag] = m
	refs[m.digest] = m
	return info, nil
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *State) lookupManifest(host, repo, ref string) (*manifest, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return nil, nil
	}
	refs := h.manifests[repo]
	var tags []string
	for k := range refs {
		if len(k) < 7 || k[:7] != "sha256:" {
			tags = append(tags, k)
		}
	}
	sort.Strings(tags)
	return refs[ref], tags
}

func (s *State) lookupBlob(host, digest string) (*Blob, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return nil, nil
	}
	return h.blobs[digest], h.raw[digest]
}

// IssueToken mints an OCI bearer token for identity on host.
func (s *State) IssueToken(host, identity string, lifetime time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenSeq++
	sum := sha256.Sum256([]byte(host + "/" + identity + "/" + strconv.Itoa(s.tokenSeq)))
	tok := "kfq-" + strconv.Itoa(s.tokenSeq) + "-" + hex.EncodeToString(sum[:8])
	s.tokens[tok] = tokenInfo{host: host, identity: identity, expires: s.now().Add(lifetime)}
	return tok
}

// TokenIdentity resolves a bearer token; ok is false when unknown or expired.
func (s *State) TokenIdentity(host, tok string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ti, ok := s.tokens[tok]
	if !ok || ti.host != host || !s.now().Before(ti.expires) {
		return "", false
	}
	return ti.identity, true
}

// pull counts a manifest GET against identity's window and returns the
// limit, what is left after it, and, when the pull is refused, how long
// until one is free.
func (s *State) pull(host, identity string, rl RateLimit, count bool) (remaining int, refuseFor time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	window := time.Duration(rl.WindowS) * time.Second
	key := host + "/" + identity
	kept := s.pulls[key][:0]
	for _, t := range s.pulls[key] {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	s.pulls[key] = kept
	if count {
		if rl.Enforce && len(kept) >= rl.Limit {
			wait := window
			if len(kept) > 0 {
				wait = window - now.Sub(kept[0])
			}
			return 0, max(wait, time.Second)
		}
		s.pulls[key] = append(kept, now)
	}
	return max(0, rl.Limit-len(s.pulls[key])), 0
}

// toldToWait records that identity was told to wait for d, and
// whileWaiting reports, for an arrival, how long ago it was told to if it
// still should be waiting.
func (s *State) toldToWait(host, identity string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := host + "/" + identity
	now := s.now()
	if till := now.Add(d); till.After(s.waitTill[key]) {
		if !now.Before(s.waitTill[key]) {
			s.waitFrom[key] = now
		}
		s.waitTill[key] = till
	}
}

// whileWaiting reports whether identity should still be waiting, since when
// and for how much longer; watched reports whether it was told to wait in
// the last 10 minutes, so its arrivals are worth recording one by one.
func (s *State) whileWaiting(host, identity string) (since, remain time.Duration, waiting, watched bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := host + "/" + identity
	now := s.now()
	till, ok := s.waitTill[key]
	if !ok {
		return 0, 0, false, false
	}
	watched = now.Sub(till) < 10*time.Minute
	if now.Before(till) {
		return now.Sub(s.waitFrom[key]), till.Sub(now), true, true
	}
	return 0, 0, false, watched
}

func (s *State) event(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) < maxEvents {
		s.events = append(s.events, e)
	}
}

// Events returns the events at or after sinceMS.
func (s *State) Events(sinceMS int64) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Event{}
	for _, e := range s.events {
		if e.T >= sinceMS {
			out = append(out, e)
		}
	}
	return out
}

func (s *State) object(host, key, kind string, size int64) *ObjectStat {
	k := host + "|" + key
	o := s.objects[k]
	if o == nil {
		o = &ObjectStat{Host: host, Key: key, Kind: kind, Size: size, Identities: map[string]int{}, Sources: map[string]int{}}
		s.objects[k] = o
	}
	return o
}

func (s *State) objectGet(host, key, kind string, size int64, identity, source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.object(host, key, kind, size)
	o.Gets++
	o.Identities[identity]++
	o.Sources[source]++
	if o.FirstGetMS == 0 {
		o.FirstGetMS = s.now().UnixMilli()
	}
}

func (s *State) objectHead(host, key, kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.object(host, key, kind, 0).Heads++
}

func (s *State) objectByte(host, key string, first bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.objects[host+"|"+key]
	if o == nil {
		return
	}
	now := s.now().UnixMilli()
	if first && o.FirstByte == 0 {
		o.FirstByte = now
	}
	if !first {
		o.Completed++
		o.LastByte = now
	}
}

// Objects lists the per-object counts.
func (s *State) Objects() []ObjectStat {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ObjectStat, 0, len(s.objects))
	for _, o := range s.objects {
		c := *o
		c.Identities = copyMap(o.Identities)
		c.Sources = copyMap(o.Sources)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host+out[i].Key < out[j].Host+out[j].Key })
	return out
}

func copyMap(m map[string]int) map[string]int {
	c := make(map[string]int, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}
