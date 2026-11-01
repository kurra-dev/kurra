package registry

import (
	"strings"

	"golang.org/x/net/idna"
)

// hostAliases names each public upstream known by several hosts by one of
// them, so they share one key.
var hostAliases = map[string]string{
	"registry-1.docker.io": "docker.io",
	"index.docker.io":      "docker.io",
	"registry.yarnpkg.com": "registry.npmjs.org",
	"registry.npmjs.org":   "registry.npmjs.org",
	"docker.io":            "docker.io",
}

// HostKey is the canonical key of an upstream host, as an adapter's
// UpstreamHost gives it: lowercased, in punycode, without a trailing dot or
// HTTPS's default port, and named as hostAliases names it. Every limit and
// window kept per upstream host is keyed by it.
func HostKey(hostport string) string {
	if !canonicalASCII(hostport) {
		host, port := splitHostPort(hostport)
		host = strings.TrimSuffix(host, ".")
		if ascii, err := idna.Lookup.ToASCII(host); err == nil && ascii != "" {
			host = ascii
		} else {
			host = strings.ToLower(host)
		}
		hostport = host
		if port != "" && port != "443" {
			hostport += ":" + port
		}
	}
	if alias, ok := hostAliases[hostport]; ok {
		return alias
	}
	return hostport
}

// IsAliasedHost reports whether key is a public upstream hostAliases names,
// the only hosts a metric may be labelled with.
func IsAliasedHost(key string) bool {
	_, ok := hostAliases[key]
	return ok
}

// canonicalASCII reports whether s needs no change: ASCII without capitals,
// no trailing dot on its host and no :443.
func canonicalASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 || 'A' <= c && c <= 'Z' {
			return false
		}
		if c == '.' && (i == len(s)-1 || s[i+1] == ':') {
			return false
		}
	}
	return !strings.HasSuffix(s, ":443")
}

// splitHostPort splits a trailing numeric port off s, keeping an IPv6
// literal's brackets on the host.
func splitHostPort(s string) (host, port string) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 || i == len(s)-1 {
		return s, ""
	}
	for _, c := range s[i+1:] {
		if c < '0' || c > '9' {
			return s, ""
		}
	}
	if strings.IndexByte(s[:i], ':') >= 0 && !strings.HasSuffix(s[:i], "]") {
		return s, "" // an IPv6 literal without brackets has no port
	}
	return s[:i], s[i+1:]
}
