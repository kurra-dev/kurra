package homebrewpackage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/osv"
)

// fakeOSV is the OSV store, in memory, with WithdrawAbsent's cap.
type fakeOSV struct {
	state     osv.SyncState
	haveState bool
	records   map[string]osv.Vulnerability
	withdrawn map[string]bool
	writes    int
	progress  []osv.SyncProgress
}

func newFakeOSV() *fakeOSV {
	return &fakeOSV{
		state: osv.SyncState{Enabled: true, KurraEcosystem: "homebrew"}, haveState: true,
		records: map[string]osv.Vulnerability{}, withdrawn: map[string]bool{},
	}
}

func (f *fakeOSV) GetSyncState(context.Context, string) (osv.SyncState, bool, error) {
	return f.state, f.haveState, nil
}

func (f *fakeOSV) RecordSync(_ context.Context, _ string, p osv.SyncProgress) error {
	f.progress = append(f.progress, p)
	return nil
}

func (f *fakeOSV) UpsertBatch(_ context.Context, vs []osv.Vulnerability) error {
	for _, v := range vs {
		f.records[v.ID] = v
		delete(f.withdrawn, v.ID)
		f.writes++
	}
	return nil
}

func (f *fakeOSV) ModifiedByID(context.Context, string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	for id, v := range f.records {
		if !f.withdrawn[id] {
			out[id] = v.Modified
		}
	}
	return out, nil
}

func (f *fakeOSV) WithdrawAbsent(_ context.Context, _ string, present []string, _ time.Time, limit int) (int, error) {
	var gone []string
	for id := range f.records {
		if !f.withdrawn[id] && !slices.Contains(present, id) {
			gone = append(gone, id)
		}
	}
	if len(gone) > limit {
		return 0, osv.ErrTooManyWithdrawals
	}
	for _, id := range gone {
		f.withdrawn[id] = true
	}
	return len(gone), nil
}

func (f *fakeOSV) live() []string {
	var out []string
	for id := range f.records {
		if !f.withdrawn[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// brewRecord is one feed record for formula, modified at day d of November.
func brewRecord(formula, id string, d int) string {
	return fmt.Sprintf(`{"schema_version":"1.7.3","id":%q,"modified":"2026-11-%02dT00:00:00Z","upstream":["CVE-2026-%d"],
 "affected":[{"package":{"ecosystem":"Homebrew","name":%q,"purl":"pkg:brew/%s"},
  "ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"1.8.2"}]}]}],"summary":"s"}`, id, d, d, formula, formula)
}

// feedOf builds a feed of formula → records, with count records claimed.
func feedOf(count int, byFormula map[string][]string) string {
	var parts []string
	for _, f := range slices.Sorted(func(yield func(string) bool) {
		for k := range byFormula {
			if !yield(k) {
				return
			}
		}
	}) {
		parts = append(parts, fmt.Sprintf("%q:[%s]", f, strings.Join(byFormula[f], ",")))
	}
	return fmt.Sprintf(`{"meta":{"count":%d,"skipped_uncomparable":0,"schema_version":"1.7.3"},"advisories":{%s}}`, count, strings.Join(parts, ","))
}

func TestReadAdvisories(t *testing.T) {
	jq1, jq2, wget := brewRecord("jq", "BREW-jq-1", 1), brewRecord("jq", "BREW-jq-2", 2), brewRecord("wget", "BREW-wget-1", 3)
	foreign := strings.Replace(brewRecord("jq", "BREW-jq-npm", 4), `"ecosystem":"Homebrew"`, `"ecosystem":"npm"`, 1)
	other := brewRecord("curl", "BREW-curl-in-jq", 5)
	for _, tc := range []struct {
		name        string
		feed        string
		known       map[string]time.Time
		wantIDs     []string
		wantWritten int
		wantSkipped int
		wantErr     bool
	}{
		{name: "complete", feed: feedOf(3, map[string][]string{"jq": {jq1, jq2}, "wget": {wget}}),
			wantIDs: []string{"BREW-jq-1", "BREW-jq-2", "BREW-wget-1"}, wantWritten: 3},
		{name: "only what changed is written", feed: feedOf(3, map[string][]string{"jq": {jq1, jq2}, "wget": {wget}}),
			known:   map[string]time.Time{"BREW-jq-1": time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), "BREW-jq-2": time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)},
			wantIDs: []string{"BREW-jq-1", "BREW-jq-2", "BREW-wget-1"}, wantWritten: 2},
		{name: "meta after the advisories", feed: `{"advisories":{"jq":[` + jq1 + `]},"meta":{"count":1}}`,
			wantIDs: []string{"BREW-jq-1"}, wantWritten: 1},
		// Skipped, but a Homebrew id read stays present, so a copy held of it
		// is not withdrawn.
		{name: "another ecosystem, another formula and a repeat are skipped",
			feed:    feedOf(4, map[string][]string{"jq": {jq1, foreign, other, jq1}}),
			wantIDs: []string{"BREW-jq-1", "BREW-jq-npm", "BREW-curl-in-jq"}, wantWritten: 1, wantSkipped: 3},
		// Another source's id would replace that source's record of the id.
		{name: "an id that is not Homebrew's is skipped and not present",
			feed:    feedOf(2, map[string][]string{"jq": {jq1, strings.Replace(jq2, "BREW-jq-2", "GHSA-xxxx-yyyy-zzzz", 1)}}),
			wantIDs: []string{"BREW-jq-1"}, wantWritten: 1, wantSkipped: 1},
		{name: "count is not the records held", feed: feedOf(4, map[string][]string{"jq": {jq1, jq2}, "wget": {wget}}), wantErr: true},
		{name: "no count", feed: `{"advisories":{"jq":[` + jq1 + `]}}`, wantErr: true},
		{name: "no advisories", feed: `{"meta":{"count":0}}`, wantErr: true},
		{name: "truncated", feed: feedOf(3, map[string][]string{"jq": {jq1, jq2}, "wget": {wget}})[:400], wantErr: true},
		{name: "not an object", feed: `[]`, wantErr: true},
		{name: "a formula's records are not a list", feed: `{"meta":{"count":0},"advisories":{"jq":{}}}`, wantErr: true},
		{name: "trailing data", feed: feedOf(1, map[string][]string{"jq": {jq1}}) + `{}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var written []string
			feed, err := readAdvisories(strings.NewReader(tc.feed), tc.known, func(vs []osv.Vulnerability) error {
				for _, v := range vs {
					written = append(written, v.ID)
				}
				return nil
			})
			if tc.wantErr {
				if !errors.Is(err, ErrMalformedAdvisories) {
					t.Fatalf("err = %v, want ErrMalformedAdvisories", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(feed.ids, tc.wantIDs) {
				t.Errorf("ids = %v, want %v", feed.ids, tc.wantIDs)
			}
			if feed.written != tc.wantWritten || len(written) != tc.wantWritten {
				t.Errorf("written = %d (%v), want %d", feed.written, written, tc.wantWritten)
			}
			if feed.skipped != tc.wantSkipped {
				t.Errorf("skipped = %d, want %d", feed.skipped, tc.wantSkipped)
			}
		})
	}
}

func TestReadAdvisories_TooManySkipped(t *testing.T) {
	var recs []string
	for i := range minSkips + 1 {
		recs = append(recs, `{"id":"`+fmt.Sprint(i)+`","affected":[]}`)
	}
	_, err := readAdvisories(strings.NewReader(feedOf(len(recs), map[string][]string{"jq": recs})), nil, func([]osv.Vulnerability) error { return nil })
	if !errors.Is(err, ErrMalformedAdvisories) {
		t.Fatalf("err = %v, want ErrMalformedAdvisories", err)
	}
}

func TestReadAdvisories_BatchesWrites(t *testing.T) {
	var recs []string
	for i := range advisoryBatch + 1 {
		recs = append(recs, brewRecord("jq", fmt.Sprintf("BREW-jq-%d", i), 1))
	}
	var batches []int
	feed, err := readAdvisories(strings.NewReader(feedOf(len(recs), map[string][]string{"jq": recs})), nil, func(vs []osv.Vulnerability) error {
		batches = append(batches, len(vs))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{advisoryBatch, 1}; !slices.Equal(batches, want) || feed.written != advisoryBatch+1 {
		t.Errorf("batches = %v, written %d, want %v", batches, feed.written, want)
	}
}

func advisoryWorker(store *fakeStore, db *fakeOSV, u *upstream) *AdvisoryWorker {
	return &AdvisoryWorker{
		Store: store, OSV: db,
		Client: &MetadataClient{HTTP: u.srv.Client(), BaseURL: u.srv.URL + "/api/"},
		Now:    func() time.Time { return now },
	}
}

func TestAdvisories_Idle(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inUse    bool
		disabled bool
	}{{name: "no homebrew registry"}, {name: "OSV sync off", inUse: true, disabled: true}} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, _ *http.Request) { t.Error("fetched while idle") }
			db := newFakeOSV()
			db.state.Enabled = !tc.disabled
			if err := advisoryWorker(&fakeStore{inUse: tc.inUse}, db, u).Work(context.Background(), &river.Job[AdvisoryArgs]{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAdvisories_AppliesRevalidatesAndWithdraws(t *testing.T) {
	u := newUpstream(t)
	store := &fakeStore{inUse: true}
	db := newFakeOSV()
	w := advisoryWorker(store, db, u)
	ctx := context.Background()
	body := feedOf(2, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 1), brewRecord("jq", "BREW-jq-2", 2)}})
	u.respond = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/"+AdvisoriesFile {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(body))
	}
	// Each run is an hour after the last, so it is due.
	run := func() {
		t.Helper()
		store.hourPasses()
		if err := w.Work(ctx, &river.Job[AdvisoryArgs]{}); err != nil {
			t.Fatal(err)
		}
	}

	run()
	if got, want := db.live(), []string{"BREW-jq-1", "BREW-jq-2"}; !slices.Equal(got, want) || db.writes != 2 {
		t.Fatalf("first run: live = %v, writes %d", got, db.writes)
	}
	if got := db.records["BREW-jq-1"].Upstream; !slices.Equal(got, []string{"CVE-2026-1"}) {
		t.Errorf("upstream = %v", got)
	}
	if store.gen == nil || store.gen.ETag != `"v1"` || !strings.HasPrefix(store.gen.ContentDigest, "sha256:") {
		t.Fatalf("generation = %+v", store.gen)
	}
	if p := db.progress[0]; p.LastFullSyncAt == nil || !p.ModifiedCursor.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("progress = %+v", p)
	}

	// A 304: only the check is recorded.
	run()
	if db.writes != 2 || len(u.requests) != 2 {
		t.Fatalf("a 304 wrote: writes %d", db.writes)
	}
	if p := db.progress[1]; p.LastFullSyncAt != nil || p.LastCheckedAt == nil {
		t.Errorf("progress after a 304 = %+v", p)
	}

	// Another origin's validators, the same records: nothing is written.
	body = feedOf(2, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 1), brewRecord("jq", "BREW-jq-2", 2)}})
	store.gen.ETag = `"other-origin"`
	run()
	if db.writes != 2 {
		t.Errorf("an unchanged feed wrote %d", db.writes-2)
	}

	// One record changed, one left the feed.
	store.gen.ETag = `"other-origin"`
	body = feedOf(1, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 5)}})
	run()
	if got, want := db.live(), []string{"BREW-jq-1"}; !slices.Equal(got, want) || db.writes != 3 {
		t.Errorf("after a change: live = %v, writes %d", got, db.writes)
	}
}

// A held record the feed now carries in a shape that cannot be read stays live:
// withdrawing it would unblock what it blocks.
func TestAdvisories_AHeldRecordNowUnreadableStaysLive(t *testing.T) {
	u := newUpstream(t)
	store := &fakeStore{inUse: true}
	db := newFakeOSV()
	w := advisoryWorker(store, db, u)
	body := feedOf(2, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 1), brewRecord("jq", "BREW-jq-2", 2)}})
	u.respond = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
	ctx := context.Background()
	if err := w.Work(ctx, &river.Job[AdvisoryArgs]{}); err != nil {
		t.Fatal(err)
	}
	// BREW-jq-2 now names a second package, so it is skipped.
	odd := strings.Replace(brewRecord("jq", "BREW-jq-2", 3), `"affected":[`,
		`"affected":[{"package":{"ecosystem":"Homebrew","name":"yq"}},`, 1)
	body = feedOf(2, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 1), odd}})
	store.hourPasses()
	if err := w.Work(ctx, &river.Job[AdvisoryArgs]{}); err != nil {
		t.Fatal(err)
	}
	if got, want := db.live(), []string{"BREW-jq-1", "BREW-jq-2"}; !slices.Equal(got, want) {
		t.Errorf("live = %v, want %v: an unreadable record was withdrawn", got, want)
	}
	if db.records["BREW-jq-2"].Modified.Day() != 2 {
		t.Errorf("the unreadable version was written: %+v", db.records["BREW-jq-2"].Modified)
	}
}

// The job looks every CheckInterval, and reads the feed only when the last
// read is an hour old, or nothing is held.
func TestAdvisories_ReadsOnlyWhenDue(t *testing.T) {
	u := newUpstream(t)
	body := feedOf(1, map[string][]string{"jq": {brewRecord("jq", "BREW-jq-1", 1)}})
	u.respond = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
	store := &fakeStore{inUse: true}
	db := newFakeOSV()
	w := advisoryWorker(store, db, u)
	ctx := context.Background()
	for range 2 {
		if err := w.Work(ctx, &river.Job[AdvisoryArgs]{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(u.requests) != 1 {
		t.Fatalf("two runs within the hour read the feed %d times", len(u.requests))
	}
	// A store that lost the records reads again at once.
	db.records = map[string]osv.Vulnerability{}
	if err := w.Work(ctx, &river.Job[AdvisoryArgs]{}); err != nil || len(u.requests) != 2 {
		t.Fatalf("with nothing held: %d reads, %v", len(u.requests), err)
	}
}

func TestAdvisories_RejectsWithoutWithdrawing(t *testing.T) {
	var many []string
	for i := range minWithdrawals + 2 {
		many = append(many, brewRecord("jq", fmt.Sprintf("BREW-jq-%d", i), 1))
	}
	for _, tc := range []struct {
		name string
		next string
	}{
		{name: "a feed that drops too many", next: feedOf(1, map[string][]string{"jq": many[:1]})},
		{name: "a malformed feed", next: feedOf(5, map[string][]string{"jq": many[:1]})},
		{name: "a truncated feed", next: feedOf(len(many), map[string][]string{"jq": many})[:2000]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUpstream(t)
			store := &fakeStore{inUse: true}
			db := newFakeOSV()
			w := advisoryWorker(store, db, u)
			body := feedOf(len(many), map[string][]string{"jq": many})
			u.respond = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
			if err := w.Work(context.Background(), &river.Job[AdvisoryArgs]{}); err != nil {
				t.Fatal(err)
			}
			store.hourPasses()
			published := *store.gen
			body = tc.next
			err := w.Work(context.Background(), &river.Job[AdvisoryArgs]{})
			var cancel *river.JobCancelError
			if !errors.As(err, &cancel) {
				t.Fatalf("err = %v, want the job cancelled", err)
			}
			if got := len(db.live()); got != len(many) {
				t.Errorf("live = %d, want all %d kept", got, len(many))
			}
			if *store.gen != published {
				t.Errorf("a refused feed was published: %+v", store.gen)
			}
		})
	}
}

// A refused feed publishes no generation; it is not fetched again until an
// hour has passed, not at every check.
func TestAdvisories_ARefusedFeedWaitsAnHour(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"meta":{"count":3},"advisories":{}}`))
	}
	clock := now
	w := advisoryWorker(&fakeStore{inUse: true}, newFakeOSV(), u)
	w.Now = func() time.Time { return clock }
	var cancel *river.JobCancelError
	if err := w.Work(context.Background(), &river.Job[AdvisoryArgs]{}); !errors.As(err, &cancel) {
		t.Fatalf("err = %v, want the malformed feed refused", err)
	}
	clock = now.Add(CheckInterval)
	if err := w.Work(context.Background(), &river.Job[AdvisoryArgs]{}); err != nil || len(u.requests) != 1 {
		t.Fatalf("a check after a refusal: %v, %d fetches, want none", err, len(u.requests))
	}
	clock = now.Add(AdvisoriesInterval)
	_ = w.Work(context.Background(), &river.Job[AdvisoryArgs]{})
	if len(u.requests) != 2 {
		t.Fatalf("an hour after the refusal: %d fetches in all, want 2", len(u.requests))
	}
}

func TestAdvisories_ThrottledIsRetried(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	err := advisoryWorker(&fakeStore{inUse: true}, newFakeOSV(), u).Work(context.Background(), &river.Job[AdvisoryArgs]{})
	var cancel *river.JobCancelError
	if err == nil || errors.As(err, &cancel) {
		t.Fatalf("err = %v, want a retryable error", err)
	}
}
