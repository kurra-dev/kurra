package netguard

import (
	"net/url"
	"testing"
)

// Spellings of loopback, metadata and private targets must all be refused by
// the guard, whatever the URL parser or resolver would make of them.
func TestSecaudit_HostSpellingsRefused(t *testing.T) {
	SetAllowPrivate(false)
	SetPrivateNetworkAllowlistResolver(nil)
	for _, h := range []string{
		"127.0.0.1", "127.1", "0x7f.1", "0x7f000001", "2130706433", "017700000001", "0177.0.0.1",
		"::1", "[::1]", "::ffff:127.0.0.1", "::ffff:7f00:1", "0:0:0:0:0:ffff:7f00:1", "::127.0.0.1", "::7f00:1",
		"64:ff9b::7f00:1", "64:ff9b:1::7f00:1", "2002:7f00:1::", "localhost", "LOCALHOST.", "a.localhost", "localhost..",
		"169.254.169.254", "169.254.169.254.", "::ffff:a9fe:a9fe", "64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::", "fd00:ec2::254",
		"100.100.100.200", "168.63.129.16", "metadata.google.internal", "metadata.google.internal.", "instance-data.ec2.internal",
		"0.0.0.0", "0", "::", "::ffff:0:0", "fe80::1", "ff02::1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "100.64.0.1", "fc00::1",
		"::ffff:10.0.0.1", "[::ffff:10.0.0.1]", "0xa.0.0.1", "10.1", "1.1.1.1.1", "00.0.0.0",
	} {
		if IsSafeHost(h) {
			t.Errorf("IsSafeHost(%q) = true, want refused", h)
		}
	}
}

// What url.Parse hands the guard is what the HTTP client dials.
func TestSecaudit_URLParseHostConfusion(t *testing.T) {
	SetAllowPrivate(false)
	SetPrivateNetworkAllowlistResolver(nil)
	for _, raw := range []string{
		"http://127.0.0.1%2f.good.com/",
		"http://good.com@127.0.0.1/",
		"http://good.com:80@127.0.0.1/",
		"http://127.0.0.1#@good.com/",
		"http://127.0.0.1?@good.com/",
		"http://[::1]:80/",
		"http://[::ffff:127.0.0.1]/",
		"http://127.0.0.1\\@good.com/",
		"http://0x7f.0.0.1/",
		"http://127.0.0.1./",
		// Fullwidth digits ("http://１２７.０.０.１/") pass this config-time check but
		// the dial guard refuses them (registry TestSecaudit_DialRefuses...).
	} {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if IsSafeURL(raw) {
			t.Errorf("IsSafeURL(%q) = true (host %q), want refused", raw, u.Hostname())
		}
	}
}
