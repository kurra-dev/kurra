# npm cache test

Validates kurra's npm pull-through cache using the real `npm` client.
`.npmrc` here points npm at kurra and reads the auth token from
`$KURRA_TOKEN` (npm expands `${VAR}` in `.npmrc` natively).

See `../README.md` first for how to start the server and get a token.

## Run

```sh
cd tests/npm
rm -rf node_modules package-lock.json
# Node keeps its own CA list, so it doesn't trust the dev stack's self-signed
# certificate even after `make setup-dev`; a fresh --cache keeps npm's own
# cache from answering instead of kurra.
NODE_EXTRA_CA_CERTS=../../deploy/kind/.work/tls.crt npm install --cache "$(mktemp -d)"   # cache miss through kurra
```

Without `NODE_EXTRA_CA_CERTS`, every request fails with
`DEPTH_ZERO_SELF_SIGNED_CERT`; npm retries for about a minute per package and
then installs from its own cache, so the install looks hung and never reaches
kurra.

That proves real npm tooling can auth and install through kurra.
To confirm the *cache* specifically hit, re-request the same tarball
directly — `npm cache clean --force` looks like it should force a real
second round-trip, but npm's own client-side caching is layered enough
that it's not reliable for this (confirmed: a cleaned-cache reinstall
still didn't reach kurra a second time), so don't rely on it here:

```sh
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $KURRA_TOKEN" \
  https://kurra.local.kurra.dev/npm/npmjs/left-pad/-/left-pad-1.3.0.tgz
```

`npmjs` is the slug of the tenant's default npm mirror registry; every
npm URL is `/npm/<slug>/...`.

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"npm"`
with `CacheHitCount >= 1`.
