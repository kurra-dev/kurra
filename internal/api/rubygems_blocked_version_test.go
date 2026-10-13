package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// recordingBlocklist refuses a gem version it is told to and records every
// artifact it was asked about.
type recordingBlocklist struct {
	block string // "<name> <version>" to refuse
	seen  []registry.Artifact
}

func (b *recordingBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.seen = append(b.seen, art)
	if art.Name+" "+art.Version == b.block {
		return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateGovernance}, Reasons: []string{"bad release"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A gem file is checked against the blocklist under the name and version its
// file name gives, a platform gem's version without its platform, so a decision
// for one version reaches every platform build of it.
func TestRubyGemsMirror_BlocklistSeesTheVersionOfAPlatformGem(t *testing.T) {
	for _, file := range []string{"my-gem-1.0.0.gem", "my-gem-1.0.0-java.gem"} {
		deps, _, up := rubygemsIntegrityFixture(t, "", []byte("gem"))
		list := &recordingBlocklist{block: "my-gem 1.0.0"}
		deps.Gateway.Blocklist = list

		rec := getGem(deps, up, file)
		if rec.Code != http.StatusUnavailableForLegalReasons {
			t.Errorf("%s: status = %d, want 451", file, rec.Code)
		}
		found := false
		for _, a := range list.seen {
			found = found || (a.Name == "my-gem" && a.Version == "1.0.0")
		}
		if !found {
			t.Errorf("%s: the blocklist never saw my-gem 1.0.0: %+v", file, list.seen)
		}
	}

	// Another version of the same gem is not refused by that decision.
	deps, _, up := rubygemsIntegrityFixture(t, "", []byte("gem"))
	deps.Gateway.Blocklist = &recordingBlocklist{block: "my-gem 0.9.0"}
	if rec := getGem(deps, up, "my-gem-1.0.0.gem"); rec.Code == http.StatusUnavailableForLegalReasons {
		t.Errorf("a decision for 0.9.0 refused 1.0.0")
	}
}
