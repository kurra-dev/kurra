package storage

import "strings"

// contentTypes maps the file extensions of package artifacts to the media
// type they are served with. Longest suffix wins, so ".tar.gz" beats ".gz".
var contentTypes = []struct{ suffix, mediaType string }{
	{".tar.gz", "application/gzip"},
	{".tgz", "application/gzip"},
	{".gz", "application/gzip"},
	{".whl", "application/zip"},
	{".zip", "application/zip"},
	{".jar", "application/java-archive"},
	{".war", "application/java-archive"},
	{".pom", "application/xml"},
	{".xml", "application/xml"},
	{".json", "application/json"},
	{".nupkg", "application/zip"},
	{".gem", "application/octet-stream"},
	{".crate", "application/gzip"},
	{".deb", "application/vnd.debian.binary-package"},
	{".rpm", "application/x-rpm"},
	{".drpm", "application/x-rpm"},
	{".apk", "application/octet-stream"},
	{".asc", "text/plain"},
	{".sha1", "text/plain"},
	{".sha256", "text/plain"},
	{".sha512", "text/plain"},
	{".md5", "text/plain"},
}

// ContentTypeFor is the media type an object stored under key is served
// with, judged by its file extension; application/octet-stream when the key
// has none we know, as content-addressed keys do.
func ContentTypeFor(key string) string {
	lower := strings.ToLower(key)
	for _, ct := range contentTypes {
		if strings.HasSuffix(lower, ct.suffix) {
			return ct.mediaType
		}
	}
	return "application/octet-stream"
}
