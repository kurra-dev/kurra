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

A tenant can configure an outbound credential for the `pypi` ecosystem
(typically `Scheme:"basic"`, `Username:"__token__"`, matching PyPI's own
API-token convention) so kurra's fetch to `files.pythonhosted.org` is
authenticated. Attached on the cached file path and on the live-proxied
simple-index request (`FetchMetadataLiveStale`). If a configured credential
cannot be resolved, the fetch fails with 502 rather than falling back to
anonymous.
