# PyPI: authentication and authorization

`withPypiAuth` requires the kurra token as the HTTP Basic **password**
(username ignored/arbitrary). This matches `pip`'s `user:token@host`
index-URL convention; `pip` has no native bearer-token support for a
custom index. Verified live against a real `pip install`. No RBAC beyond
token validity: PyPI's fetch path is entirely read-only.

## Outbound credential

A tenant can configure an outbound credential for the `pypi` ecosystem
(typically `Scheme:"basic"`, `Username:"__token__"`, matching PyPI's own
API-token convention) so kurra's fetch to `files.pythonhosted.org` is
authenticated. Attached only on the cached file path: the live-proxied
simple-index request is always anonymous, same gap as
[npm](../npm/auth.md).
