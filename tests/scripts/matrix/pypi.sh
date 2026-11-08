#!/usr/bin/env bash
# PyPI against hosted and mirror registries, with real pip (current and
# 22.1), twine, uv, `uv publish` and Poetry in python:3.11-slim containers.
# Each run creates two hosted registries and two mirrors of a throwaway fake
# index (its files are served from a SECOND port, so the file-host rewrite is
# exercised; kurra never reaches pypi.org: the seeded `pypi` mirror is pointed
# at the fake for the run) and removes them at exit. Every client gets its own
# HOME, config and cache under a temp dir, never the host's. The clients
# themselves are installed once into virtualenvs under $MX_STATE/pytools (the
# only traffic to the public index; delete the directory to reinstall).
#   hosted: twine upload of an sdist and a wheel; pip (JSON) and pip 22.1
#     (HTML) install with Basic credentials; uv pip install, uv lock and
#     `uv publish`; Poetry install and publish; lock and report URLs under
#     /pypi/<slug>/; the PEP 658 .metadata file is served and pip uses it;
#     HEAD and Range on a file; duplicate upload (same bytes 200, other bytes
#     400 and the original stays); strict mode refusal until the name is
#     reserved; yank (unpinned skips, pinned installs, unyank restores);
#     removal and restore; the same name in two hosted registries; an
#     all-removed project is an empty index, not a 404
#   mirror: pip installs with and without an upstream credential (the fake
#     records whether it saw Authorization, and that its file host never
#     does), HTML and JSON representations from either kind of upstream, and
#     the 403 for a name a hosted registry ever published (index, file,
#     .metadata, also for a copy cached before)
#   limits: an oversize upload is 413
#   delivery mode: pip, uv and Poetry install a hosted wheel and a mirrored
#     file without touching storage in proxy mode; in redirect mode the files
#     route answers 307 to a presigned URL (the index and .metadata still
#     stream), the clients follow it with no Authorization and install the
#     same bytes
# Hosted versions cannot be deleted, so each run leaves uniquely named
# projects on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

PY_IMG="python:3.11-slim"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
TOOLS="${MX_STATE}/pytools"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ----------------------------------------------------------------- clients
# tools_run CMD: a container on the default network (it installs from the
# public index) with the tools directory mounted writable.
tools_run() {
  docker run --rm --label "kurra-matrix=${MX_RUN}" -u "$(id -u):$(id -g)" -v "${TOOLS}:/tools" \
    -e HOME=/tmp/home -e PIP_DISABLE_PIP_VERSION_CHECK=1 -e PIP_NO_CACHE_DIR=1 "$PY_IMG" sh -c "mkdir -p /tmp/home && $1"
}
mkdir -p "$TOOLS"
if [ ! -x "${TOOLS}/bin/twine" ] || [ ! -x "${TOOLS}/bin/uv" ] || [ ! -x "${TOOLS}/p221/bin/pip" ]; then
  echo "installing the clients into ${TOOLS} (once)" >&2
  tools_run "rm -rf /tools/* && python -m venv /tools && /tools/bin/pip install -q --upgrade pip && \
    /tools/bin/pip install -q twine build setuptools wheel uv && \
    python -m venv /tools/p221 && /tools/p221/bin/pip install -q pip==22.1" >/dev/null || fail_setup "could not install twine, build, uv and pip 22.1"
fi
if [ ! -x "${TOOLS}/bin/poetry" ]; then
  tools_run "/tools/bin/pip install -q poetry" >/dev/null 2>&1 || echo "poetry could not be installed: its checks are skipped" >&2
fi
HAVE_POETRY=0
[ -x "${TOOLS}/bin/poetry" ] && HAVE_POETRY=1

# py CMD: run `sh -c CMD` in the client image with its own HOME, caches and
# no host config; /work is the shared temp dir, /tools the client venvs.
# uv alone skips certificate verification for kurra (UV_INSECURE_HOST): its
# TLS stack rejects the dev certificate because that is a CA certificate
# used as the server certificate; pip, twine and Poetry verify it for real.
py() {
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -v "${TOOLS}:/tools:ro" -w /work
    -e HOME=/tmp/home -e XDG_CACHE_HOME=/tmp/home/cache -e XDG_CONFIG_HOME=/tmp/home/config
    -e PATH=/tools/bin:/usr/local/bin:/usr/bin:/bin
    -e PIP_CERT=/kurra-cert.pem -e REQUESTS_CA_BUNDLE=/kurra-cert.pem -e PIP_CONFIG_FILE=/dev/null
    -e PIP_DISABLE_PIP_VERSION_CHECK=1 -e PIP_NO_CACHE_DIR=1 -e UV_CACHE_DIR=/tmp/home/uv-cache
    -e NO_COLOR=1 -e "KURRA_PW=${MX_TOKEN}" -e POETRY_VIRTUALENVS_IN_PROJECT=true -e POETRY_CACHE_DIR=/tmp/home/poetry
    -e POETRY_CERTIFICATES_KURRA_CERT=/kurra-cert.pem -e POETRY_HTTP_BASIC_KURRA_USERNAME=x
    -e "POETRY_HTTP_BASIC_KURRA_PASSWORD=${MX_TOKEN}"
    -e UV_INDEX_KURRA_USERNAME=x -e "UV_INDEX_KURRA_PASSWORD=${MX_TOKEN}"
    -e "UV_INSECURE_HOST=localhost:8080 ${MX_STORAGE_HOST}"
    -e "TWINE_USERNAME=__token__" -e "TWINE_PASSWORD=${MX_TOKEN}")
  mx_client py "$PY_IMG" sh -c "mkdir -p /tmp/home && $1"
}

# ---------------------------------------------------------------- fixtures
SA="mx-py-a-${RUNID}"
SB="mx-py-b-${RUNID}"
SM="mx-py-m-${RUNID}"
SC="mx-py-c-${RUNID}"
LIB="mxpy${RUNID}-lib"
UVP="mxpy${RUNID}-uvpub"
POP="mxpy${RUNID}-popub"
YK="mxpy${RUNID}-yank"
RM="mxpy${RUNID}-rm"
GONE="mxpy${RUNID}-gone"
BIG="mxpy${RUNID}-big"
STRICT="mxzpy${RUNID}-strict"
UPJ="mxupj${RUNID}"
UPH="mxuph${RUNID}"
SHADOW="mxshadow${RUNID}"
URL_A="${MX_BASE}/pypi/${SA}"
URL_B="${MX_BASE}/pypi/${SB}"
URL_M="${MX_BASE}/pypi/${SM}"
URL_C="${MX_BASE}/pypi/${SC}"
mod() { printf '%s' "${1//-/_}"; }
# idx SLUG: a Basic-credential index URL; $KURRA_PW expands inside the container.
idx() { printf 'https://x:$KURRA_PW@localhost:8080/pypi/%s/simple/' "$1"; }

# Fake upstream: an index port and a files port, both reached by kurra through
# the host gateway (allowlisted by stack.sh).
FAKE_CT="kurra-matrix-fakepypi-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-pypi-index.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "${UPJ}:json" "${UPH}:html" "${SHADOW}:json" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake index did not start"
curl -sf -o /dev/null -X PUT -d "http://host.docker.internal:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake index"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

# The seeded pypi mirror points at pypi.org, which the public-name guardrail
# would probe on every first upload: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="pypi" and .slug=="pypi") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded pypi mirror"
REPOINT_BODY="{\"upstream_url\":\"${UPSTREAM_URL}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "$REPOINT_BODY" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded pypi mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://pypi.org\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-py-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"__token__\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"pypi\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"pypi\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"pypi\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"pypi\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "mxpy${RUNID}-*")" = 201 ] || fail_setup "reserve mxpy${RUNID}-*"
# Registry B publishes names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
# SHADOW is served by the mirrors' upstream, so publishing it needs the override.
OVERRIDE_BODY="{\"ecosystem\":\"pypi\",\"name\":\"${SHADOW}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=pypi&name=${SHADOW}'"

# ----------------------------------------------------------------- helpers
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
http() { # EXPECTED CURL_ARGS...: assert the status, Basic password = admin token
  local want="$1"
  shift
  mx_status "$want" -u "x:${MX_TOKEN}" "$@"
}
fetch_sha() { mx_curl -f -u "x:${MX_TOKEN}" "$1" | sha256; } # URL
admin() { # METHOD PATH [BODY] -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"
}
index() { # URL-BASE NAME [ACCEPT]
  mx_curl -f -u "x:${MX_TOKEN}" -H "Accept: ${3:-application/vnd.pypi.simple.v1+json}" "$1/simple/$2/"
}

# build_proj DIR NAME VERSION [VALUE] [BLOB]: a tiny project built into
# DIR/dist as an sdist and a wheel with the real build frontend. With BLOB
# set, the package also ships a 2 MiB incompressible file.
build_proj() {
  local m dir="$WORK/$1"
  m="$(mod "$2")"
  rm -rf "$dir"
  mkdir -p "$dir"
  printf '[build-system]\nrequires = ["setuptools"]\nbuild-backend = "setuptools.build_meta"\n\n[project]\nname = "%s"\nversion = "%s"\nrequires-python = ">=3.8"\ndescription = "matrix"\n\n' "$2" "$3" >"$dir/pyproject.toml"
  if [ -n "${5:-}" ]; then
    mkdir -p "$dir/${m}"
    : >"$dir/${m}/__init__.py"
    dd if=/dev/urandom of="$dir/${m}/blob.bin" bs=1024 count=2048 2>/dev/null
    printf '[tool.setuptools]\npackages = ["%s"]\n[tool.setuptools.package-data]\n%s = ["*.bin"]\n' "$m" "$m" >>"$dir/pyproject.toml"
  else
    printf 'VERSION = "%s"\nVALUE = %s\n' "$3" "${4:-1}" >"$dir/${m}.py"
    printf '[tool.setuptools]\npy-modules = ["%s"]\n' "$m" >>"$dir/pyproject.toml"
  fi
  py "cd $1 && python -m build --no-isolation --sdist --wheel" >"$WORK/build-$1.log" 2>&1 || { cat "$WORK/build-$1.log"; fail_setup "build of $2 $3"; }
}
wheel_of() { basename "$(ls "$WORK/$1/dist/"*.whl)"; } # DIR
sdist_of() { basename "$(ls "$WORK/$1/dist/"*.tar.gz)"; }

# upload DIR URL [TWINE-ARGS] [FILES]: real twine; credentials from the env.
upload() {
  py "cd $1 && twine upload --non-interactive --disable-progress-bar ${3:-} --repository-url ${2}/legacy/ ${4:-dist/*}"
}
# pip_target PIP TARGET SLUG SPEC [PIP-ARGS]: install into a fresh target dir.
pip_target() {
  py "rm -rf /work/$2 && $1 install --no-deps --target /work/$2 --index-url $(idx "$3") $4 ${5:-}"
}
PIP221=/tools/p221/bin/pip
# has_module TARGET MODULE EXPECTED: "<VALUE> <VERSION>" printed by the module.
has_module() {
  local got
  got="$(py "PYTHONPATH=/work/$1 python -c 'import $2; print($2.VALUE, $2.VERSION)'")" || return 1
  [ "$got" = "$3" ] || { echo "module printed '${got}', expected '$3'"; return 1; }
}
has_upstream_module() { # TARGET MODULE
  [ "$(py "PYTHONPATH=/work/$1 python -c 'import $2; print($2.VALUE)'")" = upstream ]
}
admin_pkg() { printf '%s/registries/%s/pypi-packages/%s' "$T" "$REG_A" "$1"; } # NAME[/...]

# --------------------------------------------------------------- versions
mx_check "pip (current) client" expect_output '^pip (2[3-9]|[3-9][0-9])\.' py "pip --version"
mx_check "pip 22.1 client (asks for the HTML index only)" expect_output '^pip 22\.1 ' py "$PIP221 --version"
mx_check "twine client" expect_output 'twine version' py "twine --version"
mx_check "uv client" expect_output '^uv ' py "uv --version"
if [ "$HAVE_POETRY" = 1 ]; then
  mx_check "Poetry client" expect_output 'Poetry' py "poetry --version"
else
  mx_skip "Poetry client" "not installed"
fi

# ------------------------------------------------- hosted A: twine upload
build_proj p-lib "$LIB" 1.0
LIBMOD="$(mod "$LIB")"
WHEEL="$(wheel_of p-lib)"
SDIST="$(sdist_of p-lib)"
mx_check "twine upload of an sdist and a wheel to the hosted registry" upload p-lib "$URL_A"
mx_check "twine upload of the same files again is a no-op that succeeds (200)" upload p-lib "$URL_A"
two_files() {
  index "$URL_A" "$LIB" | jq -e --arg w "$WHEEL" --arg s "$SDIST" '[.files[].filename] | sort == ([$w,$s] | sort)' >/dev/null
}
mx_check "the JSON index lists the sdist and the wheel exactly once" two_files

# ------------------------------------------------------------ pip installs
pip_current() { pip_target pip a-pip "$SA" "${LIB}==1.0" && has_module a-pip "$LIBMOD" '1 1.0'; }
mx_check "pip install through --index-url with Basic credentials (JSON index)" pip_current
pip_221() { pip_target "$PIP221" a-pip221 "$SA" "${LIB}==1.0" && has_module a-pip221 "$LIBMOD" '1 1.0'; }
mx_check "pip 22.1 install through --index-url with Basic credentials (HTML index)" pip_221
pip_sdist() { pip_target pip a-sdist "$SA" "${LIB}==1.0" "--no-binary :all: --no-build-isolation" && has_module a-sdist "$LIBMOD" '1 1.0'; }
mx_check "pip installs the sdist (built locally) from the file route" pip_sdist
mx_check "pip's install report names URLs under /pypi/<slug>/files/ (what a lock records)" \
  expect_output "\"url\": \"${URL_A}/files/${LIB}/" \
  py "pip install --quiet --dry-run --ignore-installed --no-deps --report - --index-url $(idx "$SA") ${LIB}==1.0"
html_pep503() { index "$URL_A" "$LIB" 'text/html' | grep -q "href=\"${URL_A}/files/${LIB}/"; }
mx_check "the HTML index links files under /pypi/<slug>/files/<name>/" html_pep503

# ------------------------------------------------------------------- uv
UVENV=/work/uvenv
mx_check "uv venv" py "uv venv -q --python /usr/local/bin/python ${UVENV}"
uv_install() { py "uv pip install --python ${UVENV}/bin/python --reinstall --no-deps --index-url $(idx "$1") $2" \
  && py "PYTHONPATH= ${UVENV}/bin/python -c 'import $3; print($3.VALUE, $3.VERSION)'" | grep -q "$4"; }
mx_check "uv pip install through --index-url with Basic credentials" uv_install "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mkdir -p "$WORK/uvp"
printf '[project]\nname = "uvconsumer"\nversion = "0.1.0"\nrequires-python = ">=3.8"\ndependencies = ["%s==1.0"]\n\n[[tool.uv.index]]\nname = "kurra"\nurl = "%s/simple/"\ndefault = true\n' \
  "$LIB" "https://localhost:8080/pypi/${SA}" >"$WORK/uvp/pyproject.toml"
uv_lock() {
  py "cd uvp && uv lock && uv sync --no-install-project" || return 1
  grep -q "registry = \"https://localhost:8080/pypi/${SA}/simple/\"" "$WORK/uvp/uv.lock" || { echo "uv.lock has no registry under /pypi/${SA}/simple/:"; grep -n 'registry\|url' "$WORK/uvp/uv.lock"; return 1; }
  grep -q "url = \"${URL_A}/files/${LIB}/" "$WORK/uvp/uv.lock" || { echo "uv.lock file URLs are not under ${URL_A}/files/:"; grep -n 'url' "$WORK/uvp/uv.lock"; return 1; }
  ! grep -q "$MX_TOKEN" "$WORK/uvp/uv.lock" || { echo "uv.lock contains the token"; return 1; }
}
mx_check "uv lock and uv sync: the lockfile's registry and file URLs are under /pypi/<slug>/" uv_lock

build_proj p-uv "$UVP" 1.0
mx_check "uv publish uploads an sdist and a wheel" \
  py "cd p-uv && uv publish --publish-url ${URL_A}/legacy/ --username __token__ --password \$KURRA_PW dist/*"
uv_pub_install() { uv_install "$SA" "${UVP}==1.0" "$(mod "$UVP")" '1 1.0'; }
mx_check "uv pip installs the project that uv publish uploaded" uv_pub_install

# ----------------------------------------------------------------- Poetry
if [ "$HAVE_POETRY" = 1 ]; then
  mkdir -p "$WORK/popr"
  printf '[tool.poetry]\nname = "poconsumer"\nversion = "0.1.0"\ndescription = ""\nauthors = ["m <m@example.com>"]\npackage-mode = false\n\n[tool.poetry.dependencies]\npython = ">=3.9,<4"\n%s = "1.0"\n\n[[tool.poetry.source]]\nname = "kurra"\nurl = "https://localhost:8080/pypi/%s/simple/"\npriority = "primary"\n' \
    "$LIB" "$SA" >"$WORK/popr/pyproject.toml"
  poetry_install() {
    py "cd popr && poetry install --no-root" || return 1
    py "cd popr && .venv/bin/python -c 'import $LIBMOD; print($LIBMOD.VALUE, $LIBMOD.VERSION)'" | grep -q '1 1.0' || return 1
    grep -q "/pypi/${SA}/simple" "$WORK/popr/poetry.lock" || { echo "poetry.lock has no /pypi/${SA}/simple source:"; grep -n 'url\|reference' "$WORK/popr/poetry.lock"; return 1; }
  }
  mx_check "poetry install from the hosted registry: lock source under /pypi/<slug>/simple" poetry_install

  POMOD="$(mod "$POP")"
  mkdir -p "$WORK/popub/${POMOD}"
  printf 'VALUE = 1\nVERSION = "1.0"\n' >"$WORK/popub/${POMOD}/__init__.py"
  printf '[tool.poetry]\nname = "%s"\nversion = "1.0"\ndescription = "matrix"\nauthors = ["m <m@example.com>"]\npackages = [{include = "%s"}]\n\n[tool.poetry.dependencies]\npython = ">=3.9,<4"\n\n[build-system]\nrequires = ["poetry-core"]\nbuild-backend = "poetry.core.masonry.api"\n' \
    "$POP" "$POMOD" >"$WORK/popub/pyproject.toml"
  poetry_publish() {
    py "cd popub && poetry build -q && POETRY_REPOSITORIES_KURRA_URL=${URL_A}/legacy/ poetry publish -r kurra" || return 1
    pip_target pip po-pip "$SA" "${POP}==1.0" && has_module po-pip "$POMOD" '1 1.0'
  }
  mx_check "poetry publish uploads, and pip installs the result" poetry_publish
else
  mx_skip "poetry install from the hosted registry" "poetry not installed"
  mx_skip "poetry publish" "poetry not installed"
fi

# ------------------------------------------------------- .metadata (PEP 658)
meta_url="${URL_A}/files/${LIB}/${WHEEL}.metadata"
meta_served() {
  mx_curl -f -u "x:${MX_TOKEN}" "$meta_url" | grep -Eqi "^Name: ${LIB}\$" || { echo "no Name: ${LIB} in the .metadata body"; return 1; }
  index "$URL_A" "$LIB" | jq -e --arg w "$WHEEL" '.files[] | select(.filename == $w) | .["core-metadata"] != null' >/dev/null
}
mx_check "the wheel's .metadata is served and the index advertises core-metadata" meta_served
http_404() { http 404 "${URL_A}/files/${LIB}/${SDIST}.metadata"; }
mx_check "an sdist has no .metadata (404)" http_404
mx_check "pip fetches the .metadata, not the wheel, to resolve" \
  expect_output "${WHEEL}\.metadata" py "pip install -vv --dry-run --ignore-installed --no-deps --index-url $(idx "$SA") ${LIB}==1.0"

# --------------------------------------------------------- HEAD and Range
WHEEL_SIZE="$(wc -c <"$WORK/p-lib/dist/${WHEEL}" | tr -d ' ')"
WHEEL_SHA="$(sha256 <"$WORK/p-lib/dist/${WHEEL}")"
FILE_URL="${URL_A}/files/${LIB}/${WHEEL}"
head_file() {
  local h
  h="$(mx_curl -I -u "x:${MX_TOKEN}" "$FILE_URL" | tr -d '\r')"
  printf '%s' "$h" | head -n 1 | grep -q ' 200' || { echo "HEAD status: $(printf '%s' "$h" | head -n 1)"; return 1; }
  printf '%s' "$h" | grep -Eqi "^content-length: ${WHEEL_SIZE}\$" || { echo "no Content-Length ${WHEEL_SIZE}"; printf '%s\n' "$h"; return 1; }
  printf '%s' "$h" | grep -Eqi '^accept-ranges: bytes$' || { echo "no Accept-Ranges: bytes"; return 1; }
}
mx_check "HEAD on a hosted file: 200 with Content-Length and Accept-Ranges" head_file
range_file() {
  local out
  out="$(mx_curl -u "x:${MX_TOKEN}" -H 'Range: bytes=0-9' -D - -o /dev/null -w '%{http_code} %{size_download}' "$FILE_URL" | tr -d '\r')"
  printf '%s' "$out" | grep -q '206 10$' || { echo "range answered: ${out}"; return 1; }
  printf '%s' "$out" | grep -Eqi "^content-range: bytes 0-9/${WHEEL_SIZE}\$" || { echo "no Content-Range: bytes 0-9/${WHEEL_SIZE}"; return 1; }
}
mx_check "Range on a hosted file: 206 with 10 bytes and Content-Range" range_file
mx_check "an unsatisfiable Range is 416" http 416 -H 'Range: bytes=999999999-' "$FILE_URL"

# ------------------------------------------------------ duplicate uploads
build_proj p-lib2 "$LIB" 1.0 2
mx_check_fails "different bytes under an existing filename: twine is refused with 400" '400 Bad Request' upload p-lib2 "$URL_A"
mx_check_fails "the 400 body says the file already exists (twine --verbose)" 'already exists' upload p-lib2 "$URL_A" --verbose
same_wheel() { [ "$(fetch_sha "$FILE_URL")" = "$WHEEL_SHA" ] || { echo "wheel changed after the rejected upload"; return 1; }; }
mx_check "the original wheel is byte-identical after the rejected upload" same_wheel
# No real client sends a wrong digest, so that refusal is replayed on the wire.
docker cp "$WORK/p-lib/dist/${WHEEL}" "${MX_CURL_CT}:/tmp/lib.whl"
wrong_digest() {
  mx_status 400 -X POST -u "x:${MX_TOKEN}" -F ":action=file_upload" -F "protocol_version=1" \
    -F "name=${LIB}" -F "version=1.0" -F "filetype=bdist_wheel" -F "pyversion=py3" \
    -F "sha256_digest=$(printf '0%.0s' $(seq 1 64))" -F "content=@/tmp/lib.whl;filename=${LIBMOD}-1.0-1-py3-none-any.whl" "${URL_A}/legacy/"
}
mx_check "a wrong client digest is rejected (400, replayed on the wire)" wrong_digest
mx_check "the wrong-digest upload stored nothing" http 404 "${URL_A}/files/${LIB}/${LIBMOD}-1.0-1-py3-none-any.whl"

# -------------------------------------------------------------- strict mode
build_proj p-strict "$STRICT" 1.0
mx_check_fails "strict mode: twine is refused with 403 for a name no reservation covers" '403 Forbidden' upload p-strict "$URL_A"
mx_check_fails "strict mode: twine --verbose prints the body naming the missing reservation" 'reserv.*strict mode|strict mode' upload p-strict "$URL_A" --verbose
mx_check_fails "strict mode: uv publish prints the body without a flag" 'strict mode' \
  py "cd p-strict && uv publish --publish-url ${URL_A}/legacy/ --username __token__ --password \$KURRA_PW dist/*"
http_strict_404() { http 404 "${URL_A}/simple/${STRICT}/"; }
mx_check "nothing was stored by the refused uploads (404)" http_strict_404
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  upload p-strict "$URL_A" && pip_target pip strict-pip "$SA" "${STRICT}==1.0"
}
mx_check "after reserving the name, the strict-mode upload succeeds and installs" add_strict_reservation

# --------------------------------------------------------------------- yank
build_proj p-yk1 "$YK" 1.0
build_proj p-yk2 "$YK" 1.1
YKMOD="$(mod "$YK")"
mx_check "upload the project used for yank (1.0)" upload p-yk1 "$URL_A"
mx_check "upload the project used for yank (1.1)" upload p-yk2 "$URL_A"
yank_flow() {
  [ "$(admin POST "$(admin_pkg "${YK}/1.1/yank")" '{"reason":"matrix yank"}')" = 200 ] || { echo "yank failed"; return 1; }
  index "$URL_A" "$YK" | jq -e '[.files[] | select(.filename | contains("-1.1")) | .yanked] | length > 0 and all(. == "matrix yank")' >/dev/null \
    || { echo "1.1's files are not marked yanked"; return 1; }
  pip_target pip y-un "$SA" "$YK" && has_module y-un "$YKMOD" '1 1.0' || { echo "an unpinned install did not skip the yanked 1.1"; return 1; }
  local out
  out="$(pip_target pip y-pin "$SA" "${YK}==1.1" 2>&1)" || { echo "$out"; return 1; }
  printf '%s' "$out" | grep -qi 'yanked' || { echo "no yank warning printed:"; echo "$out"; return 1; }
  has_module y-pin "$YKMOD" '1 1.1' || { echo "the pinned install did not install 1.1"; return 1; }
  [ "$(admin POST "$(admin_pkg "${YK}/1.1/unyank")")" = 200 ] || { echo "unyank failed"; return 1; }
  pip_target pip y-after "$SA" "$YK" && has_module y-after "$YKMOD" '1 1.1' || { echo "after unyank an unpinned install did not pick 1.1"; return 1; }
}
mx_check "yank: an unpinned install skips the release, a pinned one installs it with a warning, unyank restores" yank_flow

# ---------------------------------------------------------- remove, restore
build_proj p-rm "$RM" 1.0
RMMOD="$(mod "$RM")"
mx_check "upload the project used for removal" upload p-rm "$URL_A"
mx_check "a pinned install of the project works before removal" pip_target pip rm-before "$SA" "${RM}==1.0"
remove_flow() {
  [ "$(admin DELETE "$(admin_pkg "${RM}/1.0")")" = 204 ] || { echo "removal failed"; return 1; }
  http 404 "${URL_A}/files/${RM}/$(wheel_of p-rm)" || return 1
  local out
  out="$(pip_target pip rm-gone "$SA" "${RM}==1.0" 2>&1)" && { echo "install succeeded after removal"; return 1; }
  printf '%s' "$out" | grep -Eqi 'No matching distribution|Could not find a version' || { echo "$out"; return 1; }
}
mx_check "removal: the file is a 404 and a pinned install fails" remove_flow
restore_flow() {
  [ "$(admin POST "$(admin_pkg "${RM}/1.0/restore")")" = 200 ] || { echo "restore failed"; return 1; }
  pip_target pip rm-back "$SA" "${RM}==1.0" && has_module rm-back "$RMMOD" '1 1.0'
}
mx_check "restore: the admin restore route brings the release back for a pinned install" restore_flow

# ------------------------------------------------- independent hosted names
build_proj p-lib-b "$LIB" 2.0
mx_check "upload the same project name to hosted registry B (2.0)" upload p-lib-b "$URL_B"
independent() {
  index "$URL_A" "$LIB" | jq -e '.versions | index("1.0") != null and index("2.0") == null' >/dev/null || { echo "A lists: $(index "$URL_A" "$LIB" | jq -c .versions)"; return 1; }
  index "$URL_B" "$LIB" | jq -e '.versions == ["2.0"]' >/dev/null || { echo "B lists: $(index "$URL_B" "$LIB" | jq -c .versions)"; return 1; }
  pip_target pip b-pip "$SB" "$LIB" && has_module b-pip "$LIBMOD" '1 2.0'
}
mx_check "the same name in two hosted registries is two independent projects" independent

# -------------------------------------------------------- all-removed project
build_proj p-gone "$GONE" 1.0
mx_check "upload the project that is removed entirely" upload p-gone "$URL_A"
all_removed() {
  [ "$(admin DELETE "$(admin_pkg "${GONE}")")" = 204 ] || { echo "project removal failed"; return 1; }
  index "$URL_A" "$GONE" | jq -e '.files == [] and .versions == []' >/dev/null || { echo "index: $(index "$URL_A" "$GONE")"; return 1; }
  index "$URL_A" "$GONE" 'text/html' | grep -q '<a ' && { echo "the HTML index still has links"; return 1; }
  http 200 -H 'Accept: text/html' "${URL_A}/simple/${GONE}/"
}
mx_check "a project with every release removed answers 200 with an empty index" all_removed
mx_check "a name that was never uploaded is a 404, not a fall-through" http 404 "${URL_A}/simple/mxnever-${RUNID}/"
mx_check_fails "pip finds no version of the all-removed project" 'No matching distribution|Could not find a version' pip_target pip gone-pip "$SA" "$GONE"

# ----------------------------------------------------------------- mirrors
mirror_json() { # URL-BASE NAME
  index "$1" "$2" | jq -e --arg p "$1/files/$2/http/host.docker.internal:${FILES_PORT}/packages/" '.files | length == 1 and all(.url | startswith($p))' >/dev/null
}
mx_check "a mirror's JSON index rewrites file URLs to its files route, keeping the file host" mirror_json "$URL_M" "$UPJ"
mirror_content_types() {
  mx_curl -D - -o /dev/null -u "x:${MX_TOKEN}" -H 'Accept: application/vnd.pypi.simple.v1+json' "${URL_M}/simple/${UPJ}/" | grep -Eqi '^content-type: application/vnd.pypi.simple.v1\+json' || { echo "JSON not served"; return 1; }
  mx_curl -D - -o /dev/null -u "x:${MX_TOKEN}" -H 'Accept: text/html' "${URL_M}/simple/${UPJ}/" | grep -Eqi '^content-type: text/html' || { echo "HTML not served"; return 1; }
}
mx_check "a mirror serves the JSON and the HTML representation of a JSON upstream" mirror_content_types
mirror_html_upstream() {
  mx_curl -D - -o /dev/null -u "x:${MX_TOKEN}" -H 'Accept: application/vnd.pypi.simple.v1+json' "${URL_M}/simple/${UPH}/" | grep -Eqi '^content-type: application/vnd.pypi.simple.v1\+json' \
    || { echo "an HTML-only upstream is not converted to JSON"; return 1; }
  mirror_json "$URL_M" "$UPH"
}
mx_check "a mirror converts an HTML-only upstream to JSON for the client" mirror_html_upstream

up_install() { pip_target "$1" "$2" "$3" "$4" && has_upstream_module "$2" "$5"; } # PIP TARGET SLUG SPEC MODULE
mx_check "pip install from a mirror without a credential (JSON upstream)" up_install pip m-pip-j "$SM" "$UPJ" "$UPJ"
mx_check "pip install from a mirror without a credential (HTML-only upstream)" up_install pip m-pip-h "$SM" "$UPH" "$UPH"
mx_check "pip 22.1 install from a mirror (HTML index, converted from a JSON upstream)" up_install "$PIP221" m-221-j "$SM" "$UPJ" "$UPJ"
mx_check "pip 22.1 install from a mirror (HTML upstream)" up_install "$PIP221" m-221-h "$SM" "$UPH" "$UPH"
uv_mirror() {
  py "uv pip install --python ${UVENV}/bin/python --reinstall --no-deps --index-url $(idx "$SM") ${UPJ}" \
    && [ "$(py "${UVENV}/bin/python -c 'import $(mod "$UPJ"); print($(mod "$UPJ").VALUE)'")" = upstream ]
}
mx_check "uv pip install from a mirror" uv_mirror
# The public-name guardrail also probes every mirror (with its credential) when
# a name is first uploaded, so only requests for the fake's own projects count.
no_auth_seen() { ! fake_requests | jq -r '.[]' | grep -E "/simple/(${UPJ}|${UPH})/|/packages/" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the fake no Authorization header" no_auth_seen
mirror_metadata() {
  local u
  u="$(index "$URL_M" "$UPJ" | jq -r '.files[0].url')"
  mx_curl -f -u "x:${MX_TOKEN}" "${u}.metadata" | grep -q "^Name: ${UPJ}"
}
mx_check "the files route serves the upstream file's .metadata" mirror_metadata

mx_check "pip install from a mirror with an upstream credential" up_install pip c-pip-j "$SC" "$UPJ" "$UPJ"
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -q "^GET /simple/${UPJ}/ auth=yes" || { echo "the index request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep '/packages/' | grep -q 'auth=yes' || { echo "the credential reached the file host:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the index and never to the file host" credential_seen

# ------------------------------------------------------- ever-hosted deny
SHADOW_FILE_URL_FILE="${WORK}/shadow-url"
cache_shadow() {
  pip_target pip sh-pre "$SM" "$SHADOW" "" && has_upstream_module sh-pre "$(mod "$SHADOW")" \
    && index "$URL_M" "$SHADOW" | jq -r '.files[0].url' >"$SHADOW_FILE_URL_FILE" && [ -s "$SHADOW_FILE_URL_FILE" ]
}
mx_check "the mirror serves, and caches, a public name before a hosted registry publishes it" cache_shadow
build_proj p-shadow "$SHADOW" 1.0
mx_check "publish that name to hosted registry B (override recorded)" upload p-shadow "$URL_B"
shadow_denied() {
  local slug base url
  url="$(cat "$SHADOW_FILE_URL_FILE")"
  for slug in "$SM" "$SC" pypi; do
    base="${MX_BASE}/pypi/${slug}"
    http 403 -H 'Accept: application/vnd.pypi.simple.v1+json' "${base}/simple/${SHADOW}/" || return 1
    # The cached file and its .metadata live under the first mirror's route.
    http 403 "${url/${URL_M}/${base}}" || return 1
    http 403 "${url/${URL_M}/${base}}.metadata" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry published: index, cached file and .metadata" shadow_denied
mx_check_fails "pip finds no version of that name on the mirror" 'No matching distribution|Could not find a version' pip_target pip sh-post "$SM" "$SHADOW"

# -------------------------------------------------------------- oversize
build_proj p-big "$BIG" 1.0 1 blob
mx_check_fails "twine upload of a ~2 MiB wheel is rejected with 413 (the stack sets 1 MiB)" '413' upload p-big "$URL_A" "" 'dist/*.whl'
mx_check "the rejected oversize project was not stored (404)" http 404 "${URL_A}/simple/${BIG}/"

# ================================================================ delivery mode
# Hosted registry A (LIB 1.0 wheel) and the mirror (UPJ, cached above).
mx_dlv_restore "$REG_A" "$REG_M"
MIRROR_FILE_URL="$(index "$URL_M" "$UPJ" | jq -r '.files[0].url')"
UPSTREAM_FILE_URL="http://localhost:${FILES_PORT}/packages/${MIRROR_FILE_URL#*/packages/}"
UPSTREAM_FILE_SHA="$(curl -sf "$UPSTREAM_FILE_URL" | mx_sha256)"
dl_known() { [ -n "$MIRROR_FILE_URL" ] && [ -n "$UPSTREAM_FILE_SHA" ]; }
mx_check "delivery: the mirrored file URL and the upstream's hash are known" dl_known

# dl_pip PIP SLUG SPEC MODULE EXPECTED: an install into a fresh target.
dl_pip() {
  local t="dl-$RANDOM$RANDOM"
  pip_target "$1" "$t" "$2" "$3" || return 1
  if [ "$4" = upstream ]; then has_upstream_module "$t" "$5"; else has_module "$t" "$4" "$5"; fi
}
dl_uv() { # SLUG SPEC MODULE EXPECTED-OUTPUT-REGEX
  uv_install "$1" "$2" "$3" "$4"
}
dl_uv_mirror() {
  py "uv pip install --python ${UVENV}/bin/python --reinstall --no-deps --index-url $(idx "$SM") ${UPJ}" \
    && [ "$(py "${UVENV}/bin/python -c 'import $(mod "$UPJ"); print($(mod "$UPJ").VALUE)'")" = upstream ]
}
if [ "$HAVE_POETRY" = 1 ]; then
  mkdir -p "$WORK/popr-m"
  printf '[tool.poetry]\nname = "pomirror"\nversion = "0.1.0"\ndescription = ""\nauthors = ["m <m@example.com>"]\npackage-mode = false\n\n[tool.poetry.dependencies]\npython = ">=3.9,<4"\n%s = "1.0"\n\n[[tool.poetry.source]]\nname = "kurra"\nurl = "https://localhost:8080/pypi/%s/simple/"\npriority = "primary"\n' \
    "$UPJ" "$SM" >"$WORK/popr-m/pyproject.toml"
fi
dl_poetry() { # DIR MODULE EXPECTED
  py "cd $1 && rm -rf .venv poetry.lock && poetry install --no-root" || return 1
  [ "$(py "cd $1 && .venv/bin/python -c 'import $2; print($2.VALUE)'")" = "$3" ]
}

mx_check "delivery proxy: pip installs a hosted wheel, storage untouched" mx_dlv_proxy "$REG_A" dl_pip pip "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery proxy: pip 22.1 installs a hosted wheel, storage untouched" mx_dlv_proxy "$REG_A" dl_pip "$PIP221" "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery proxy: uv installs a hosted wheel, storage untouched" mx_dlv_proxy "$REG_A" dl_uv "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery proxy: pip installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_pip pip "$SM" "$UPJ" upstream "$UPJ"
mx_check "delivery proxy: uv installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_uv_mirror
if [ "$HAVE_POETRY" = 1 ]; then
  mx_check "delivery proxy: poetry installs a hosted wheel, storage untouched" mx_dlv_proxy "$REG_A" dl_poetry popr "$LIBMOD" 1
  mx_check "delivery proxy: poetry installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_poetry popr-m "$(mod "$UPJ")" upstream
else
  mx_skip "delivery: poetry, proxy and redirect" "poetry not installed"
fi

mx_check "delivery redirect: the hosted wheel answers 307 to storage" mx_dlv_307 "$REG_A" -u "x:${MX_TOKEN}" "$FILE_URL"
mx_check "delivery redirect: the mirror's file answers 307 to storage" mx_dlv_307 "$REG_M" -u "x:${MX_TOKEN}" "$MIRROR_FILE_URL"
dl_streams() {
  mx_expect_streamed -u "x:${MX_TOKEN}" -H 'Accept: application/vnd.pypi.simple.v1+json' "${URL_A}/simple/${LIB}/" \
    && mx_expect_streamed -u "x:${MX_TOKEN}" "$meta_url" \
    && mx_status 401 "$FILE_URL"
}
mx_check "delivery redirect: the index and .metadata stream (200) and an unauthenticated file GET is 401" dl_streams
mx_check "delivery redirect: the hosted wheel's bytes through the redirect are what was uploaded" \
  mx_dlv_bytes "$WHEEL_SHA" -u "x:${MX_TOKEN}" "$FILE_URL"
mx_check "delivery redirect: the mirror's file bytes through the redirect are the upstream's" \
  mx_dlv_bytes "$UPSTREAM_FILE_SHA" -u "x:${MX_TOKEN}" "$MIRROR_FILE_URL"
mx_check "delivery redirect: pip installs a hosted wheel from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_pip pip "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery redirect: pip 22.1 installs a hosted wheel from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_pip "$PIP221" "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery redirect: uv installs a hosted wheel from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_uv "$SA" "${LIB}==1.0" "$LIBMOD" '1 1.0'
mx_check "delivery redirect: pip installs through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_pip pip "$SM" "$UPJ" upstream "$UPJ"
mx_check "delivery redirect: uv installs through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_uv_mirror
if [ "$HAVE_POETRY" = 1 ]; then
  mx_check "delivery redirect: poetry installs a hosted wheel from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_poetry popr "$LIBMOD" 1
  mx_check "delivery redirect: poetry installs through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_poetry popr-m "$(mod "$UPJ")" upstream
fi

# ============================================================ blocked versions
# A manually blocked version stays in the console, its file download is refused
# with 451, and the index marks its files yanked with the reason.
BLK="mxpy${RUNID}-blk"
BLKMOD="$(mod "$BLK")"
build_proj p-blk1 "$BLK" 1.0
build_proj p-blk2 "$BLK" 1.1
mx_on_exit "mx_unblock pypi true '${BLK}' 1.1"
upload p-blk1 "$URL_A" >/dev/null 2>&1 || fail_setup "upload ${BLK} 1.0"
upload p-blk2 "$URL_A" >/dev/null 2>&1 || fail_setup "upload ${BLK} 1.1"
BLK_WHEEL="$(wheel_of p-blk2)"
blk_picks() { # WANT: an unpinned install gets WANT
  pip_target pip blk-pick "$SA" "$BLK" && has_module blk-pick "$BLKMOD" "1 $1"
}
mx_check "blocked: an unpinned install picks 1.1 before the block" blk_picks 1.1
blk_set() { [ "$(mx_block pypi true "$BLK" 1.1)" = 201 ]; }
blk_clear() { [ "$(mx_unblock pypi true "$BLK" 1.1)" = 204 ]; }
mx_check "blocked: block 1.1" blk_set
mx_check "blocked: an unpinned install skips the blocked 1.1 and gets 1.0" blk_picks 1.0
blk_pin() { pip_target pip blk-pin "$SA" "${BLK}==1.1"; }
mx_check_fails "blocked: a pinned install of 1.1 fails with the 451" '451|unavailable for legal reasons' blk_pin
blk_download() {
  mx_status 451 -u "x:${MX_TOKEN}" "${URL_A}/files/${BLK}/${BLK_WHEEL}" || return 1
  mx_curl -u "x:${MX_TOKEN}" "${URL_A}/files/${BLK}/${BLK_WHEEL}" | grep -q "$MX_BLOCK_REASON" || { echo "451 body lacks the reason"; return 1; }
}
mx_check "blocked: the file download is 451 and the body carries the reason" blk_download
blk_index() {
  index "$URL_A" "$BLK" | jq -e --arg r "$MX_BLOCK_REASON" \
    '[.files[] | select(.filename | contains("-1.1")) | .yanked] | length > 0 and all(type == "string" and contains($r))' >/dev/null \
    || { index "$URL_A" "$BLK" | jq -c '[.files[] | {filename, yanked}]'; return 1; }
}
mx_check "blocked: the index marks 1.1's files yanked with the reason" blk_index
mx_check "blocked: unblock 1.1" blk_clear
mx_check "blocked: after the unblock an unpinned install gets 1.1 again" blk_picks 1.1

# The mirror's package is overridden apart from a hosted one; its only version
# is yanked with the reason, so an unpinned install finds no candidate.
mx_on_exit "mx_unblock pypi false '${UPJ}' 1.0"
MBLK_FILE_URL="$(index "$URL_M" "$UPJ" | jq -r '.files[0].url')"
mblk_set() { [ "$(mx_block pypi false "$UPJ" 1.0)" = 201 ]; }
mblk_clear() { [ "$(mx_unblock pypi false "$UPJ" 1.0)" = 204 ]; }
mx_check "blocked mirror: block the upstream project's 1.0" mblk_set
mblk_index() { # ACCEPT: every file of 1.0 is yanked with the reason
  local body
  body="$(index "$URL_M" "$UPJ" "$1")" || return 1
  if [ "$1" = text/html ]; then
    printf '%s' "$body" | grep -q 'data-yanked=' && printf '%s' "$body" | grep -q "$MX_BLOCK_REASON" \
      || { printf '%s\n' "$body"; return 1; }
  else
    printf '%s' "$body" | jq -e --arg r "$MX_BLOCK_REASON" \
      '.files | length > 0 and all(.yanked | type == "string" and contains($r))' >/dev/null \
      || { printf '%s' "$body" | jq -c '[.files[] | {filename, yanked}]'; return 1; }
  fi
}
mx_check "blocked mirror: the JSON index marks 1.0's files yanked with the reason" mblk_index application/vnd.pypi.simple.v1+json
mx_check "blocked mirror: the HTML index marks 1.0's files yanked with the reason" mblk_index text/html
mblk_unpinned() { pip_target pip mblk-pick "$SM" "$UPJ"; }
mx_check_fails "blocked mirror: an unpinned install finds no unyanked candidate" 'No matching distribution|Could not find a version' mblk_unpinned
mblk_pinned() { pip_target pip mblk-pin "$SM" "${UPJ}==1.0"; }
mx_check_fails "blocked mirror: a pinned install of 1.0 fails with the 451" '451|unavailable for legal reasons' mblk_pinned
mblk_download() {
  mx_status 451 -u "x:${MX_TOKEN}" "$MBLK_FILE_URL" || return 1
  mx_curl -u "x:${MX_TOKEN}" "$MBLK_FILE_URL" | grep -q "$MX_BLOCK_REASON" || { echo "451 body lacks the reason"; return 1; }
}
mx_check "blocked mirror: the file download is 451 and the body carries the reason" mblk_download
mx_check "blocked mirror: unblock 1.0" mblk_clear
mblk_back() { pip_target pip mblk-back "$SM" "$UPJ" && has_upstream_module mblk-back "$UPJ"; }
mx_check "blocked mirror: after the unblock an unpinned install works again" mblk_back

mx_finish
