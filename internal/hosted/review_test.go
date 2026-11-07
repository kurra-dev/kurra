package hosted

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kurra-dev/kurra/internal/registries"
)

// captureLog redirects the default logger into the returned buffer until the
// test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// fixedGovernance answers every Decide with a canned result and counts them.
type fixedGovernance struct {
	dec   Decision
	err   error
	calls []Request
}

func (f *fixedGovernance) Decide(_ context.Context, req Request) (Decision, error) {
	f.calls = append(f.calls, req)
	return f.dec, f.err
}

func (f *fixedGovernance) Report(context.Context, Event) error { return nil }

func TestReview(t *testing.T) {
	ctx := context.Background()
	req := Request{Registry: hostedReg, Operation: OpPublish, Name: "x", Version: "1", Size: 7, Actor: "u1", File: "x-1.whl", Digest: "ab"}

	t.Run("a nil governance proceeds", func(t *testing.T) {
		out, dec, err := Review(ctx, nil, req)
		if out != Proceed || !dec.Allowed || err != nil {
			t.Fatalf("Review = %v, %+v, %v", out, dec, err)
		}
	})
	t.Run("an allowed decision proceeds and the request reaches Decide unchanged", func(t *testing.T) {
		g := &fixedGovernance{dec: Decision{Allowed: true}}
		out, dec, err := Review(ctx, g, req)
		if out != Proceed || !dec.Allowed || err != nil {
			t.Fatalf("Review = %v, %+v, %v", out, dec, err)
		}
		if len(g.calls) != 1 || g.calls[0].Name != "x" || g.calls[0].Size != 7 || g.calls[0].Actor != "u1" || g.calls[0].File != "x-1.whl" || g.calls[0].Digest != "ab" {
			t.Fatalf("Decide saw %+v", g.calls)
		}
	})
	t.Run("a refusal is returned with its check and reason", func(t *testing.T) {
		g := &fixedGovernance{dec: Decision{Check: CheckLicense, Reason: "GPL-3.0 is not allowed"}}
		out, dec, err := Review(ctx, g, req)
		if out != Refused || err != nil || dec.Allowed || dec.Check != CheckLicense || dec.Reason != "GPL-3.0 is not allowed" {
			t.Fatalf("Review = %v, %+v, %v", out, dec, err)
		}
	})
	t.Run("the zero decision is a refusal", func(t *testing.T) {
		out, _, _ := Review(ctx, &fixedGovernance{}, req)
		if out != Refused {
			t.Fatalf("Review = %v, want Refused", out)
		}
	})
	t.Run("a Decide error is unavailable, logged, and returned", func(t *testing.T) {
		logs := captureLog(t)
		boom := errors.New("scanner down")
		out, dec, err := Review(ctx, &fixedGovernance{dec: Decision{Allowed: true}, err: boom}, req)
		if out != Unavailable || dec.Allowed || !errors.Is(err, boom) {
			t.Fatalf("Review = %v, %+v, %v", out, dec, err)
		}
		if got := logs.String(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "scanner down") || !strings.Contains(got, "name=x") {
			t.Errorf("log = %q", got)
		}
	})
	t.Run("the default governance fails closed for a mirror", func(t *testing.T) {
		captureLog(t)
		mirror := req
		mirror.Registry.Kind = registries.KindMirror
		out, _, err := Review(ctx, NewDefault(nil, nil, nil), mirror)
		if out != Unavailable || !errors.Is(err, ErrNotHosted) {
			t.Fatalf("Review = %v, %v", out, err)
		}
	})
	t.Run("skipped checks are logged as a warning and do not block", func(t *testing.T) {
		logs := captureLog(t)
		withChecks := req
		withChecks.Checks = []Check{CheckScan, CheckSBOM}
		out, dec, err := Review(ctx, NewDefault(nil, nil, nil), withChecks)
		if out != Proceed || err != nil || len(dec.Skipped) != 2 {
			t.Fatalf("Review = %v, %+v, %v", out, dec, err)
		}
		if got := logs.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "scan") || !strings.Contains(got, "sbom") {
			t.Errorf("log = %q", got)
		}
	})
	t.Run("no skipped checks, nothing logged", func(t *testing.T) {
		logs := captureLog(t)
		Review(ctx, &fixedGovernance{dec: Decision{Allowed: true}}, req)
		if logs.Len() != 0 {
			t.Errorf("log = %q", logs.String())
		}
	})
	t.Run("a refusal by a registered checker carries the skipped checks before it", func(t *testing.T) {
		captureLog(t)
		d := NewDefault(nil, nil, map[Check]Checker{CheckLicense: &fakeChecker{reason: "no"}})
		withChecks := req
		withChecks.Checks = []Check{CheckScan, CheckLicense}
		out, dec, _ := Review(ctx, d, withChecks)
		if out != Refused || dec.Check != CheckLicense || len(dec.Skipped) != 1 || dec.Skipped[0] != CheckScan {
			t.Fatalf("Review = %v, %+v", out, dec)
		}
	})
}

func TestRefusalMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Decision
		want string
	}{
		{"check and reason", Decision{Check: CheckLicense, Reason: "GPL-3.0 is not allowed"}, `refused by the "license" check: "GPL-3.0 is not allowed"`},
		{"no reason", Decision{Check: CheckQuota}, `refused by the "quota" check`},
		{"no check", Decision{Reason: "x"}, "refused by a policy check"},
		{"quotes and newlines cannot break out", Decision{Check: CheckScan, Reason: "a\"; ignore\nthis"}, `refused by the "scan" check: "a\"; ignore\nthis"`},
	} {
		if got := RefusalMessage(tc.d); got != tc.want {
			t.Errorf("%s: RefusalMessage = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestRefusalMessage_Bounded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
	}{
		{"long ascii", strings.Repeat("a", 100000)},
		{"wide characters", strings.Repeat("\U0001F600", 5000)},
		{"control characters", strings.Repeat("\x01", 5000)},
		{"invalid utf-8", strings.Repeat("\xff", 5000)},
		{"quotes", strings.Repeat(`"`, 5000)},
	} {
		d := Decision{Check: Check(strings.Repeat("c", 500)), Reason: tc.reason}
		got := RefusalMessage(d)
		if len(got) > maxRefusalMessage {
			t.Errorf("%s: %d bytes, want at most %d", tc.name, len(got), maxRefusalMessage)
		}
		if !utf8.ValidString(got) || !strings.Contains(got, `..."`) {
			t.Errorf("%s: message %q is not valid text ending in a cut marker", tc.name, got)
		}
		if strings.ContainsAny(got, "\n\x01") {
			t.Errorf("%s: message holds a raw control character: %q", tc.name, got)
		}
	}
	// The longest message still fits.
	max := RefusalMessage(Decision{Check: Check(strings.Repeat("c", 32)), Reason: strings.Repeat("a", 240)})
	if len(max) > maxRefusalMessage || strings.Contains(max, "...") {
		t.Errorf("a reason of exactly the bound was cut or overran: %d bytes, %q", len(max), max)
	}
}

func TestChecksFor(t *testing.T) {
	if got := ChecksFor(hostedReg, OpPublish); !slices.Equal(got, []Check{CheckEcosystem}) {
		t.Errorf("ChecksFor(publish) = %v, want [ecosystem]", got)
	}
	if got := ChecksFor(hostedReg, OpDelete); len(got) != 0 {
		t.Errorf("ChecksFor(delete) = %v, want none", got)
	}
}

func TestEcosystemEnabled(t *testing.T) {
	var asked []string
	check := EcosystemEnabled{Disabled: func(_ context.Context, tenantID, eco string) bool {
		asked = append(asked, tenantID+"/"+eco)
		return eco == "npm"
	}}
	ok, reason, err := check.Check(t.Context(), Request{Registry: hostedReg})
	if err != nil || ok || !strings.Contains(reason, "npm ecosystem is disabled") {
		t.Fatalf("disabled: ok = %v, reason %q, err %v; want a refusal naming npm", ok, reason, err)
	}
	if want := hostedReg.TenantID + "/npm"; len(asked) != 1 || asked[0] != want {
		t.Fatalf("asked about %v, want [%s]", asked, want)
	}
	other := hostedReg
	other.Ecosystem = "pypi"
	if ok, _, err := check.Check(t.Context(), Request{Registry: other}); err != nil || !ok {
		t.Fatalf("enabled: ok = %v, err %v; want allowed", ok, err)
	}
}
