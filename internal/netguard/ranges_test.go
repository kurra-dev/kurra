package netguard

import (
	"net"
	"testing"
)

func TestClassifyIP(t *testing.T) {
	tests := []struct {
		ip   string
		want ipClass
	}{
		// public
		{"8.8.8.8", ipSafe},
		{"100.63.255.255", ipSafe},
		{"100.128.0.0", ipSafe},
		{"2606:4700::1111", ipSafe},
		{"64:ff9b::808:808", ipSafe}, // NAT64 of 8.8.8.8
		{"2002:808:808::1", ipSafe},  // 6to4 of 8.8.8.8
		{"::ffff:8.8.8.8", ipSafe},

		// private, approvable
		{"10.0.0.1", ipPrivate},
		{"172.16.0.1", ipPrivate},
		{"192.168.1.1", ipPrivate},
		{"100.64.0.1", ipPrivate},
		{"100.127.255.254", ipPrivate},
		{"100.100.100.199", ipPrivate},
		{"100.100.100.201", ipPrivate},
		{"fd00::1", ipPrivate},
		{"::ffff:10.0.0.1", ipPrivate},
		{"::ffff:100.64.0.1", ipPrivate},
		{"64:ff9b::a00:1", ipPrivate},          // NAT64 of 10.0.0.1
		{"64:ff9b::6440:1", ipPrivate},         // NAT64 of 100.64.0.1
		{"2002:a00:1::1", ipPrivate},           // 6to4 of 10.0.0.1
		{"64:ff9b:1:a00:0:100:0:0", ipPrivate}, // local-use NAT64 of 10.0.0.1
		{"64:ff9b:1:808:8:800:0:0", ipPrivate}, // local-use NAT64 of 8.8.8.8 stays private

		{"fd20:ce::1", ipPrivate},    // only fd20:ce::254 is bound
		{"::ffff:0:808:808", ipSafe}, // translated 8.8.8.8

		// cloud metadata: no setting reaches these
		{"100.100.100.200", ipMetadata},
		{"::ffff:100.100.100.200", ipMetadata},
		{"64:ff9b::6464:64c8", ipMetadata}, // NAT64 of 100.100.100.200
		{"2002:6464:64c8::1", ipMetadata},  // 6to4 of 100.100.100.200
		{"169.254.169.254", ipMetadata},
		{"::ffff:169.254.169.254", ipMetadata},
		{"64:ff9b::a9fe:a9fe", ipMetadata},           // NAT64 of 169.254.169.254
		{"2002:a9fe:a9fe::1", ipMetadata},            // 6to4 of 169.254.169.254
		{"64:ff9b:1:a9fe:0:a900:fe00:0", ipMetadata}, // local-use NAT64 of 169.254.169.254
		{"::ffff:0:a9fe:a9fe", ipMetadata},           // translated 169.254.169.254
		{"::a9fe:a9fe", ipMetadata},                  // IPv4-compatible 169.254.169.254
		{"192.0.0.192", ipMetadata},
		{"168.63.129.16", ipMetadata},
		{"::ffff:168.63.129.16", ipMetadata},
		{"64:ff9b::a83f:8110", ipMetadata},
		{"2002:a83f:8110::1", ipMetadata},
		{"::ffff:0:a83f:8110", ipMetadata},
		{"169.254.170.2", ipMetadata},
		{"169.254.170.23", ipMetadata},
		{"169.254.169.253", ipMetadata},
		{"169.254.0.23", ipMetadata},
		{"fd00:ec2::254", ipMetadata},
		{"fd00:ec2::253", ipMetadata},
		{"fd00:ec2::1", ipMetadata},
		{"fd20:ce::254", ipMetadata},

		// hard blocked
		{"127.0.0.1", ipHard},
		{"::1", ipHard},
		{"0.0.0.0", ipHard},
		{"0.1.2.3", ipHard},
		{"::", ipHard},
		{"fe80::1", ipHard},
		{"224.0.0.1", ipHard},
		{"ff02::1", ipHard},
		{"192.0.0.1", ipHard},
		{"192.0.2.10", ipHard},
		{"2001:db8::1", ipHard},
		{"3fff::1", ipHard},
		{"100::1", ipHard},
		{"fec0::1", ipHard},
		{"198.18.0.1", ipHard},
		{"198.19.255.255", ipHard},
		{"198.51.100.7", ipHard},
		{"203.0.113.7", ipHard},
		{"240.0.0.1", ipHard},
		{"255.255.255.255", ipHard},
		{"::ffff:127.0.0.1", ipHard},
		{"::127.0.0.1", ipHard}, // IPv4-compatible
		{"::8.8.8.8", ipHard},
		{"64:ff9b::7f00:1", ipHard},          // NAT64 of 127.0.0.1
		{"64:ff9b::c000:201", ipHard},        // NAT64 of 192.0.2.1
		{"64:ff9b:1:7f00:0:100:0:0", ipHard}, // local-use NAT64 of 127.0.0.1
		{"2002:7f00:1::1", ipHard},           // 6to4 of 127.0.0.1
		{"2001::1", ipHard},                  // Teredo
		{"2001:0:4136:e378:8000:63bf:3fff:fdd2", ipHard},
	}
	for _, tc := range tests {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("bad test ip %q", tc.ip)
		}
		if got := classifyIP(ip); got != tc.want {
			t.Errorf("classifyIP(%s) = %d, want %d", tc.ip, got, tc.want)
		}
		if got, want := isSafeIP(ip), tc.want == ipSafe; got != want {
			t.Errorf("isSafeIP(%s) = %v, want %v", tc.ip, got, want)
		}
		if got, want := IsHardBlockedIP(ip), tc.want >= ipHard; got != want {
			t.Errorf("IsHardBlockedIP(%s) = %v, want %v", tc.ip, got, want)
		}
		if got, want := IsCloudMetadataIP(ip), tc.want == ipMetadata; got != want {
			t.Errorf("IsCloudMetadataIP(%s) = %v, want %v", tc.ip, got, want)
		}
	}
}

func TestIsLocalHostIP(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "0.0.0.0": true, "::1": true, "::": true,
		"::ffff:127.0.0.1": true, "64:ff9b::7f00:1": true, "2002:7f00:1::1": true,
		"64:ff9b:1:7f00:0:100::": true, "64:ff9b:1::": true, "::7f00:1": true,
		"10.0.0.1": false, "8.8.8.8": false, "64:ff9b:1:a00:0:100::": false,
		"64:ff9b::a00:1": false, "fe80::1": false, "fd00::1": false,
	} {
		if got := IsLocalHostIP(net.ParseIP(host)); got != want {
			t.Errorf("IsLocalHostIP(%s) = %v, want %v", host, got, want)
		}
	}
}

func TestIsSafeHost_NewRangesLiteral(t *testing.T) {
	for host, want := range map[string]bool{
		"100.64.0.1": false, "100.100.100.200": false, "64:ff9b::7f00:1": false,
		"2002:7f00:1::1": false, "198.18.0.1": false, "8.8.8.8": true,
	} {
		if got := IsSafeHost(host); got != want {
			t.Errorf("IsSafeHost(%s) = %v, want %v", host, got, want)
		}
	}
}

func TestIsPrivateApprovableHost_NewRanges(t *testing.T) {
	for host, want := range map[string]bool{
		"100.64.0.1": true, "10.0.0.1": true, "64:ff9b::a00:1": true,
		"100.100.100.200": false, "198.51.100.1": false, "240.0.0.1": false,
		"2001::1": false, "64:ff9b::7f00:1": false,
	} {
		if got := IsPrivateApprovableHost(host); got != want {
			t.Errorf("IsPrivateApprovableHost(%s) = %v, want %v", host, got, want)
		}
	}
}
