package netallowlist

import (
	"context"
	"net"
	"testing"

	"github.com/kurra-dev/kurra/internal/netguard"
)

// nat64Local builds the RFC 6052 /48 form of 64:ff9b:1::/48 that embeds v4.
func nat64Local(t *testing.T, v4 string) string {
	t.Helper()
	ip := net.ParseIP(v4).To4()
	b := net.ParseIP("64:ff9b:1::").To16()
	b[6], b[7], b[9], b[10] = ip[0], ip[1], ip[2], ip[3]
	return net.IP(b).String()
}

// No allowlist entry may approve the local host or a control-plane address,
// including in a spelling the entry's own range happens to cover.
func TestSecaudit_AllowlistNeverApprovesLoopbackOrMetadata(t *testing.T) {
	netguard.SetAllowPrivate(false)
	store := newFakeStore()
	resolver := &Resolver{Store: store}
	netguard.SetPrivateNetworkAllowlistResolver(resolver)
	defer netguard.SetPrivateNetworkAllowlistResolver(nil)

	ctx := context.Background()
	for _, prefix := range []string{"64:ff9b:1::/48", "10.0.0.0/8", "fc00::/8", "fe80::/10", "224.0.0.0/4"} {
		norm, err := ParsePrefix(prefix)
		if err != nil {
			t.Logf("entry %s refused: %v", prefix, err)
			continue
		}
		if _, err := store.AddEntry(ctx, "org", norm, "", ""); err != nil {
			t.Fatal(err)
		}
		t.Logf("entry %s accepted as %s", prefix, norm)
	}
	resolver.Invalidate("org")

	for _, target := range []string{"127.0.0.1", "169.254.169.254", "0.0.0.0", "::1"} {
		spellings := []string{target}
		if net.ParseIP(target).To4() != nil {
			spellings = append(spellings, nat64Local(t, target))
		}
		for _, host := range spellings {
			if netguard.IsSafeHostForOrg(ctx, "org", host) {
				t.Errorf("org allowlist admits %s (spelling of %s)", host, target)
			}
		}
	}
}
