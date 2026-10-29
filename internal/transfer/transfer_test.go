package transfer

import (
	"errors"
	"fmt"
	"testing"
)

type named struct{ t string }

func (n named) Error() string              { return "named " + n.t }
func (n named) TransferTerminator() string { return n.t }

func TestTerminatorOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want Terminator
		ok   bool
	}{
		{"plain error", errors.New("boom"), "", false},
		{"named", named{"storage_timeout"}, StorageTimeout, true},
		{"wrapped", fmt.Errorf("read: %w", named{"upstream"}), Upstream, true},
		{"unknown name", named{"cosmic_rays"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := TerminatorOf(tc.err)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("TerminatorOf = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTimeout(t *testing.T) {
	for in, want := range map[Terminator]Terminator{
		Storage: StorageTimeout, Upstream: UpstreamTimeout, Client: ClientTimeout,
		Policy: Policy, StorageTimeout: StorageTimeout,
	} {
		if got := in.Timeout(); got != want {
			t.Fatalf("%s.Timeout() = %s, want %s", in, got, want)
		}
	}
}

func TestParseTerminator_AllNamed(t *testing.T) {
	for _, s := range []string{"none", "client", "client_timeout", "upstream", "upstream_timeout", "storage", "storage_timeout", "policy", "integrity", "limit", "shutdown"} {
		if got, ok := ParseTerminator(s); !ok || string(got) != s {
			t.Fatalf("ParseTerminator(%q) = %q, %v", s, got, ok)
		}
	}
}
