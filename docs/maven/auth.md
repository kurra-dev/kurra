# Maven: authentication and authorization

`withMavenAuth` requires HTTP Basic (password = kurra token): the
long-established `~/.m2/settings.xml` `<server><username>/<password>`
convention Maven's `wagon-http` transport sends for a private repository.
Maven and Gradle send credentials only after a challenge, so a 401 carries
`WWW-Authenticate: Basic`. No RBAC beyond token validity: the fetch path is
read-only.

## Outbound credential

A tenant can configure an outbound credential for the `maven` ecosystem
(`Scheme:"basic"`, matching Maven's own inbound convention) so
kurra's fetch to `repo1.maven.org` (or a private repository, if
reconfigured) is authenticated. Attached only on the cache-through
artifact path and on the live-proxied `maven-metadata.xml` request
(`FetchMetadataLive`). If a configured credential cannot be resolved, the
fetch fails with 502 rather than falling back to anonymous.
