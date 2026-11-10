package audit

import (
	"context"
	"encoding/json"
	"reflect"
)

// Metadata keys Record fills from the request origin.
const (
	MetaIP        = "ip"
	MetaUserAgent = "user_agent"
	// MetaChanges holds a Changes value.
	MetaChanges = "changes"
)

type originKey struct{}

type origin struct{ ip, userAgent string }

// WithRequestOrigin returns ctx carrying the client's IP and user agent, so
// any event recorded under it names where the request came from.
func WithRequestOrigin(ctx context.Context, ip, userAgent string) context.Context {
	return context.WithValue(ctx, originKey{}, origin{ip: ip, userAgent: userAgent})
}

// withOrigin adds ctx's request origin to m without overwriting keys the
// caller set. A context with no origin (a background job) adds nothing.
func withOrigin(ctx context.Context, m map[string]any) map[string]any {
	o, ok := ctx.Value(originKey{}).(origin)
	if !ok {
		return m
	}
	if m == nil {
		m = make(map[string]any, 2)
	}
	if _, set := m[MetaIP]; !set && o.ip != "" {
		m[MetaIP] = o.ip
	}
	if _, set := m[MetaUserAgent]; !set && o.userAgent != "" {
		m[MetaUserAgent] = o.userAgent
	}
	return m
}

// normalizeMetadata round-trips m through JSON, so structs, typed slices and
// numbers hash identically on the write path and after a jsonb read-back.
// A value that will not marshal is kept as its error text under "_invalid".
func normalizeMetadata(m map[string]any) map[string]any {
	if len(m) == 0 {
		return m
	}
	b, err := json.Marshal(m)
	if err != nil {
		return map[string]any{"_invalid": err.Error()}
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{"_invalid": err.Error()}
	}
	return out
}

// Changes is a settings or policy write's before and after values, keyed by
// field, stored under Metadata["changes"]:
//
//	{"strict_mode": {"old": false, "new": true}, "api_key": {"changed": true}}
type Changes map[string]any

// Set records field's old and new value when they differ as JSON, so a
// stored float64(3) and a requested int 3 count as the same value.
func (c Changes) Set(field string, oldValue, newValue any) {
	if sameJSON(oldValue, newValue) {
		return
	}
	c[field] = map[string]any{"old": oldValue, "new": newValue}
}

func sameJSON(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

// SetSensitive records that a secret field changed, without either value.
func (c Changes) SetSensitive(field string, changed bool) {
	if changed {
		c[field] = map[string]any{"changed": true}
	}
}

// Apply stores c under m's "changes" key when c is non-empty, and returns m
// (allocated when nil).
func (c Changes) Apply(m map[string]any) map[string]any {
	if m == nil {
		m = map[string]any{}
	}
	if len(c) > 0 {
		m[MetaChanges] = map[string]any(c)
	}
	return m
}
