# Maven — authentication and authorization

`withMavenAuth` requires HTTP Basic (password = cachegate token) — the
long-established `~/.m2/settings.xml` `<server><username>/<password>`
convention Maven's `wagon-http` transport sends for a private repository.
High confidence (an established convention, unlike NuGet's genuinely
guessed Bearer choice) but, same as NuGet, **unverified against a real
`mvn`** — no real Maven client was available in any environment this was
built in; see `tests/maven/README.md`. No RBAC beyond token validity —
the fetch path is read-only.

## Outbound credential

A tenant can configure an outbound credential for the `maven` ecosystem
(`Scheme:"basic"`, matching Maven's own inbound convention) so
cachegate's fetch to `repo1.maven.org` — or a private repository, if
reconfigured — is authenticated. Attached only on the cache-through
artifact path; the live-proxied `maven-metadata.xml` request is always
anonymous, same gap as every other fixed-upstream ecosystem here.
