# PyPI cache test

Validates cachegate's PyPI pull-through cache using the real `pip` client.
`pip` has no native bearer-token support for a custom index, so the token
goes in the index URL as the HTTP Basic password (see
the architecture doc's design decisions) — there's no config file here,
just an env var, so nothing token-shaped ends up checked into the repo.

See `../README.md` first for how to start the server and get a token.

## Run

```sh
cd tests/pypi
python3 -m venv venv
export PIP_INDEX_URL="http://x:${CACHEGATE_TOKEN}@localhost:8080/pypi/simple/"
venv/bin/pip install --no-cache-dir -r requirements.txt   # cache miss
```

Run again — `--no-cache-dir` keeps pip from skipping the network itself,
so this is a real second round-trip through cachegate:

```sh
venv/bin/pip install --no-cache-dir --force-reinstall -r requirements.txt   # cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"pypi"`
with `CacheHitCount >= 1`.
