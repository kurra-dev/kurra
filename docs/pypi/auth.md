# PyPI: authentication and authorization

`withPypiAuth` requires the kurra token as the HTTP Basic **password**
(username ignored/arbitrary). This matches `pip`'s `user:token@host`
index-URL convention; `pip` has no native bearer-token support for a
custom index. Verified live against a real `pip install`, `uv` and `twine`
(`twine upload -u __token__ -p <token>`).

After authentication, `api.ResolveRegistry` maps `/pypi/<slug>/` to one of
the token's own tenant's PyPI registries (404 if there is none, in plain
text) and checks the permission the request needs: reads (GET) need only a
valid token; `POST /legacy/` needs `pypi:publish`. The hosted-registry
license is checked per upload inside the handler, so a lapsed organization
keeps reading its hosted content and can still remove releases.

## Outbound credential

A mirror registry can reference a shared upstream credential
(`upstream_credential_id`; typically `basic` with username `__token__`,
matching PyPI's own API-token convention, or `bearer`/`raw` for a private
index). It is attached to the live-proxied simple-index request
(`FetchMetadataLiveStale`) and to file fetches from the upstream's own host,
and never sent to another host that the index names for files. A mirror with
no credential fetches anonymously; a configured credential that cannot be
resolved (missing, another tenant's, cannot be decrypted, lookup error)
fails the request with 502 and no upstream request is made.
