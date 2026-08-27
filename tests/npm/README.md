# npm cache test

Validates cachegate's npm pull-through cache using the real `npm` client.
`.npmrc` here points npm at cachegate and reads the auth token from
`$CACHEGATE_TOKEN` (npm expands `${VAR}` in `.npmrc` natively).

See `../README.md` first for how to start the server and get a token.

## Run

```sh
cd tests/npm
rm -rf node_modules package-lock.json
npm install   # cache miss — fetched from registry.npmjs.org through cachegate
```

That proves real npm tooling can auth and install through cachegate.
To confirm the *cache* specifically hit, re-request the same tarball
directly — `npm cache clean --force` looks like it should force a real
second round-trip, but npm's own client-side caching is layered enough
that it's not reliable for this (confirmed: a cleaned-cache reinstall
still didn't reach cachegate a second time), so don't rely on it here:

```sh
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/npm/left-pad/-/left-pad-1.3.0.tgz
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"npm"`
with `CacheHitCount >= 1`.
