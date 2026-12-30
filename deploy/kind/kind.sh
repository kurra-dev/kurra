#!/usr/bin/env bash
# The local stack: `kind.sh up|deps|down|status|logs|token|reset-db`
# (make dev-up / dev-deps / dev-down / dev-status / dev-logs / dev-token /
# db-reset; see deploy/kind/README.md).
#
# Builds the image from the working tree, loads it into a kind cluster beside
# a Traefik ingress, an in-cluster Postgres, rustfs and Valkey, installs
# deploy/helm/kurra with deploy/kind/values.yaml, then mints a dev admin token
# and registers the bootstrap tenant's bucket. Postgres, rustfs and Valkey
# live in deploy/kind/deps/, not in the chart, which bundles nothing stateful;
# they are also published on host ports, so `make run` and `make test-full`
# reach them at the DEV_* defaults of the root Makefile.
#
# Everything the script creates lives in deploy/kind/.work (mode 0700): its own
# kubeconfig, helm config, TLS certificate, the secret keys and the admin
# token. Your ~/.kube/config and helm repositories are never read or written,
# and `down` removes the cluster and that directory.
#
# Variables: KIND_CLUSTER (kurra-kind), KIND_REPLICAS (2), KIND_IMAGE
# (kurra:kind, or kurra:kind-enterprise), KIND_BUILD (1; empty skips the
# docker build and reuses KIND_IMAGE), KIND_HTTP_PORT (80), KIND_HTTPS_PORT
# (443; other values suit host-side clients only, the base URL then carries
# the port), KIND_PG_PORT (5432), KIND_S3_PORT (9000), KIND_VALKEY_PORT
# (6379), KIND_ENV_FILE (the .env to read, see apply_dev_env), KIND_OSV_SYNC
# (empty; 1 turns the OSV advisory sync on, with room for its first import),
# KIND_GCP_SERVICE_ACCOUNT and KIND_GCP_CREDENTIALS (empty; kurra's own Google
# service account and a credentials file for it, which turn on Google Cloud
# Storage buckets), EDITION (oss;
# enterprise builds enterprise/cmd/kurra with the dev license key compiled
# in and runs it with deploy/dev-license/license, which `make dev-up
# EDITION=enterprise` mints first, and Valkey).
#
# Extension hook: when enterprise/deploy/kind/ext.sh exists, it is sourced and
# each of these functions it defines is called at its point:
#   kind_ext_preflight          after the argument checks (preflight)
#   kind_ext_secret_config FILE may append YAML to kurra's secret config file
#   kind_ext_drop_env KEY       returns 0 to keep KEY of the .env from kurra
#   kind_ext_deps               after the dependencies are up (up only)
#   kind_ext_values             before the helm install; may append to the
#                               arrays extra (helm arguments, e.g. -f FILE)
#                               and extra_env, extra_volumes,
#                               extra_volume_mounts (one YAML flow mapping each)
#   kind_ext_ready              extra lines for the ready summary
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

ROOT="$(pwd)"
KIND_DIR="deploy/kind"
EDITION="${EDITION:-oss}"
KIND_CLUSTER="${KIND_CLUSTER:-kurra-kind}"
KIND_REPLICAS="${KIND_REPLICAS:-2}"
KIND_IMAGE="${KIND_IMAGE:-kurra:kind$([ "$EDITION" = oss ] || echo "-${EDITION}")}"
KIND_BUILD="${KIND_BUILD-1}"
KIND_HTTP_PORT="${KIND_HTTP_PORT:-80}"
KIND_HTTPS_PORT="${KIND_HTTPS_PORT:-443}"
KIND_PG_PORT="${KIND_PG_PORT:-5432}"
KIND_S3_PORT="${KIND_S3_PORT:-9000}"
KIND_VALKEY_PORT="${KIND_VALKEY_PORT:-6379}"
KIND_OSV_SYNC="${KIND_OSV_SYNC:-}"
KIND_GCP_SERVICE_ACCOUNT="${KIND_GCP_SERVICE_ACCOUNT:-}"
KIND_GCP_CREDENTIALS="${KIND_GCP_CREDENTIALS:-}"
LICENSE_DIR="deploy/dev-license"

# A cluster other than the default keeps its own state beside it.
WORK="${KIND_WORK:-${ROOT}/${KIND_DIR}/.work}"
[ -n "${KIND_WORK:-}" ] || [ "$KIND_CLUSTER" = "kurra-kind" ] || WORK="${WORK}-${KIND_CLUSTER}"
API_HOST="kurra.local.kurra.dev"
S3_HOST="s3.local.kurra.dev"
TRAEFIK_CHART_VERSION="42.1.3"
# Where the admin token is kept for `make run`-style tooling and the
# functional suite (tests/scripts/lib.sh reads it), gitignored.
TOKEN_FILE="${ROOT}/.dev-admin-token"
# The bootstrap tenant's bucket, made by deps/rustfs-init.yaml. kurra reaches
# rustfs by its Service; clients follow presigned URLs to the ingress host.
BUCKET="kurra-dev"
S3_INTERNAL="http://rustfs.kurra-deps.svc.cluster.local:9000"

# The .env of `make run` holds settings that must not reach the cluster (its
# base URL, TLS file paths, ...), so only these names are passed on: GitHub
# sign-in, SSO re-check mode and telemetry.
DEV_ENV_ALLOW='^KURRA_(GITHUB_[A-Z_]+|SSO_[A-Z_]+|TELEMETRY)$'
DEV_ENV_SUM=""
DEV_ENV_GITHUB=""

# The cluster is addressed only through its own kubeconfig and helm state.
export KUBECONFIG="${WORK}/kubeconfig"
export HELM_CONFIG_HOME="${WORK}/helm/config" HELM_CACHE_HOME="${WORK}/helm/cache" HELM_DATA_HOME="${WORK}/helm/data"

EXT_FILE="${ROOT}/enterprise/deploy/kind/ext.sh"
# shellcheck source=/dev/null
[ ! -f "$EXT_FILE" ] || source "$EXT_FILE"

# ext NAME [ARGS]: runs the extension's hook NAME, if it defines one.
ext() {
  ! declare -F "$1" >/dev/null || "$@"
}

die() {
  echo "kind.sh: $*" >&2
  exit 1
}

cluster_exists() {
  kind get clusters 2>/dev/null | grep -qx "$KIND_CLUSTER"
}

port_in_use() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}

with_port() {
  if [ "$2" = "$3" ]; then echo "$1"; else echo "$1:$2"; fi
}

base_url() {
  with_port "https://${API_HOST}" "$KIND_HTTPS_PORT" 443
}

s3_url() {
  with_port "https://${S3_HOST}" "$KIND_HTTPS_PORT" 443
}

preflight() {
  case "$EDITION" in
    oss) ;;
    enterprise)
      [ -f enterprise/cmd/kurra/main.go ] || die "EDITION=enterprise needs the enterprise/ submodule: make submodule-init"
      [ -s "${LICENSE_DIR}/public.key" ] && [ -s "${LICENSE_DIR}/license" ] ||
        die "EDITION=enterprise needs ${LICENSE_DIR}/public.key and license: make license-generate (make dev-up EDITION=enterprise does it)"
      ;;
    *) die "EDITION=${EDITION} does not run in kind; oss and enterprise do, saas runs as a local process" ;;
  esac
  ext kind_ext_preflight
  local tool
  for tool in docker kind kubectl helm openssl curl jq; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required and was not found on PATH"
  done
  docker info >/dev/null 2>&1 || die "the docker daemon is not reachable"
  [[ "$KIND_REPLICAS" =~ ^[1-9][0-9]*$ ]] || die "KIND_REPLICAS must be a positive integer (got '${KIND_REPLICAS}')"
  if [ -n "$KIND_GCP_SERVICE_ACCOUNT" ] || [ -n "$KIND_GCP_CREDENTIALS" ]; then
    [ -n "$KIND_GCP_SERVICE_ACCOUNT" ] && [ -n "$KIND_GCP_CREDENTIALS" ] ||
      die "KIND_GCP_SERVICE_ACCOUNT and KIND_GCP_CREDENTIALS go together: kurra's service account and a credentials file for it"
    [ -s "$KIND_GCP_CREDENTIALS" ] || die "KIND_GCP_CREDENTIALS: no such file: ${KIND_GCP_CREDENTIALS}"
    jq -e 'type == "object" and has("type")' "$KIND_GCP_CREDENTIALS" >/dev/null 2>&1 ||
      die "KIND_GCP_CREDENTIALS is not a Google credentials file (JSON with a type field): ${KIND_GCP_CREDENTIALS}"
  fi
  if ! cluster_exists; then
    local port
    for port in "$KIND_HTTP_PORT" "$KIND_HTTPS_PORT" "$KIND_PG_PORT" "$KIND_S3_PORT" "$KIND_VALKEY_PORT"; do
      ! port_in_use "$port" || die "host port ${port} is already in use; free it, or set the KIND_*_PORT variable that maps it (see the header of this script)"
    done
  fi
}

preflight_image() {
  [ -n "$KIND_BUILD" ] || docker image inspect "$KIND_IMAGE" >/dev/null 2>&1 ||
    die "KIND_BUILD is empty but ${KIND_IMAGE} does not exist; build it or drop KIND_BUILD="
}

create_cluster() {
  mkdir -p "$WORK"
  chmod 0700 "$WORK"
  if cluster_exists; then
    [ -f "$KUBECONFIG" ] || kind export kubeconfig --name "$KIND_CLUSTER" --kubeconfig "$KUBECONFIG"
    echo "==> kind cluster ${KIND_CLUSTER} already exists"
    return
  fi
  echo "==> Creating kind cluster ${KIND_CLUSTER}"
  sed -e "s/hostPort: 80$/hostPort: ${KIND_HTTP_PORT}/" \
    -e "s/hostPort: 443$/hostPort: ${KIND_HTTPS_PORT}/" \
    -e "s/hostPort: 5432$/hostPort: ${KIND_PG_PORT}/" \
    -e "s/hostPort: 9000$/hostPort: ${KIND_S3_PORT}/" \
    -e "s/hostPort: 6379$/hostPort: ${KIND_VALKEY_PORT}/" \
    "${KIND_DIR}/kind-config.yaml" |
    kind create cluster --name "$KIND_CLUSTER" --config - --kubeconfig "$KUBECONFIG" --wait 180s
}

install_ingress() {
  echo "==> Installing Traefik ${TRAEFIK_CHART_VERSION}"
  helm upgrade --install traefik traefik --repo https://traefik.github.io/charts \
    --version "$TRAEFIK_CHART_VERSION" -n traefik --create-namespace \
    -f "${KIND_DIR}/ingress/traefik-values.yaml" --wait --timeout 240s >/dev/null
}

# Kept across runs: a new key would orphan what the previous one encrypted.
key() {
  local file="${WORK}/$1"
  [ -s "$file" ] || (umask 077 && openssl rand -hex 32 >"$file")
  cat "$file"
}

make_tls() {
  [ -s "${WORK}/tls.crt" ] && [ -s "${WORK}/tls.key" ] && return
  (umask 077 && openssl req -x509 -newkey rsa:2048 -nodes -days 30 \
    -keyout "${WORK}/tls.key" -out "${WORK}/tls.crt" -subj "/CN=${API_HOST}" \
    -addext "subjectAltName=DNS:${API_HOST},DNS:*.local.kurra.dev" \
    -addext "basicConstraints=critical,CA:FALSE" \
    -addext "extendedKeyUsage=serverAuth" >/dev/null 2>&1)
}

apply_secrets() {
  echo "==> Creating the TLS certificate and secrets"
  make_tls
  # kurra-deps also holds the certificate: an ingress reads its secret from its
  # own namespace, and the S3 host (deps/rustfs-ingress.yaml) is served with it.
  local ns
  for ns in kurra kurra-deps; do
    kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
    kubectl -n "$ns" create secret tls kurra-tls --cert="${WORK}/tls.crt" --key="${WORK}/tls.key" \
      --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  done
  # The secret half of kurra's config file (the chart's
  # secretConfigFile.existingSecret, key config.yaml).
  (umask 077 && cat >"${WORK}/secret-config.yaml" <<EOF
security:
  credential_encryption_key: $(key credential-key)
  url_signing_key: $(key url-signing-key)
database:
  url: postgres://kurra:kurra@postgres.kurra-deps.svc.cluster.local:5432/kurra?sslmode=disable
EOF
  )
  ext kind_ext_secret_config "${WORK}/secret-config.yaml"
  kubectl -n kurra create secret generic kurra-secrets --from-file="config.yaml=${WORK}/secret-config.yaml" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl apply -f "${KIND_DIR}/ingress/hsts-off.yaml" >/dev/null
  if [ "$EDITION" = "enterprise" ]; then
    kubectl -n kurra create secret generic kurra-license --from-file="license=${LICENSE_DIR}/license" \
      --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  fi
  # A run without the Google variables takes the credentials away again.
  if [ -n "$KIND_GCP_CREDENTIALS" ]; then
    kubectl -n kurra create secret generic kurra-gcp --from-file="credentials.json=${KIND_GCP_CREDENTIALS}" \
      --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  else
    kubectl -n kurra delete secret kurra-gcp --ignore-not-found >/dev/null
  fi
}

# KIND_ENV_FILE, else the repo's .env, else the main checkout's (a git worktree
# has no copy of a gitignored file).
dev_env_file() {
  local f
  for f in "${KIND_ENV_FILE:-}" "${ROOT}/.env" "$(cd "$(git rev-parse --git-common-dir)/.." && pwd)/.env"; do
    if [ -n "$f" ] && [ -f "$f" ]; then
      echo "$f"
      return 0
    fi
  done
  return 0
}

# Passes the allow-listed variables of a local .env to kurra as the Secret
# kurra-dev-env (the chart reads it through extraEnvFrom, optional). The file
# is parsed, never sourced: KEY=VALUE lines, one pair of surrounding quotes
# stripped, no expansion, empty values skipped. Values go through a 0600 file,
# not the command line.
apply_dev_env() {
  local file line key val out="${WORK}/dev.env" keys=()
  DEV_ENV_SUM=""
  DEV_ENV_GITHUB=""
  file="$(dev_env_file)"
  : >"$out"
  chmod 0600 "$out"
  if [ -n "$file" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      [[ "$line" =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]] || continue
      key="${BASH_REMATCH[2]}"
      val="${BASH_REMATCH[3]}"
      [[ "$key" =~ $DEV_ENV_ALLOW ]] || continue
      if declare -F kind_ext_drop_env >/dev/null && kind_ext_drop_env "$key"; then
        continue
      fi
      case "$val" in
        \"*\") val="${val#\"}"; val="${val%\"}" ;;
        \'*\') val="${val#\'}"; val="${val%\'}" ;;
      esac
      [ -n "$val" ] || continue
      printf '%s=%s\n' "$key" "$val" >>"$out"
      keys+=("$key")
      [ "$key" != "KURRA_GITHUB_CLIENT_ID" ] || DEV_ENV_GITHUB=1
    done <"$file"
  fi
  if [ "${#keys[@]}" -eq 0 ]; then
    kubectl -n kurra delete secret kurra-dev-env --ignore-not-found >/dev/null
    rm -f "$out"
    return 0
  fi
  echo "==> Passing ${#keys[@]} variables from ${file} to kurra: ${keys[*]}"
  kubectl -n kurra create secret generic kurra-dev-env --from-env-file="$out" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  DEV_ENV_SUM="$(shasum -a 256 "$out" | cut -c1-16)"
}

apply_deps() {
  echo "==> Starting Postgres, rustfs and Valkey"
  kubectl create namespace kurra-deps --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  # A Job's pod template can't be changed in place; it is safe to run again.
  kubectl -n kurra-deps delete job rustfs-init --ignore-not-found >/dev/null
  kubectl apply -k "${KIND_DIR}/deps" >/dev/null
  local d
  for d in postgres rustfs valkey; do
    kubectl -n kurra-deps rollout status "deploy/$d" --timeout=240s >/dev/null
  done
  kubectl -n kurra-deps wait --for=condition=complete job/rustfs-init --timeout=240s >/dev/null
}

build_and_load() {
  if [ -n "$KIND_BUILD" ]; then
    echo "==> Building ${KIND_IMAGE} (${EDITION}) from the working tree"
    local args=()
    if [ "$EDITION" = "enterprise" ]; then
      args+=(--build-arg MAIN_PKG=./enterprise/cmd/kurra --build-arg "GO_BUILD_TAGS=enterprise devlicense"
        --build-arg "GO_LDFLAGS=-X github.com/kurra-dev/kurra/enterprise/internal/license.devPublicKeyBase64=$(cat "${LICENSE_DIR}/public.key")")
    fi
    docker build -f deploy/Dockerfile -t "$KIND_IMAGE" ${args[@]+"${args[@]}"} .
  else
    echo "==> Reusing ${KIND_IMAGE}"
  fi
  kind load docker-image "$KIND_IMAGE" --name "$KIND_CLUSTER" >/dev/null
}

# yaml_list KEY ITEM...: a values-file list, nothing when there are no items.
yaml_list() {
  local key="$1"
  shift
  [ "$#" -gt 0 ] || return 0
  echo "${key}:"
  printf '  - %s\n' "$@"
}

install_kurra() {
  echo "==> Installing kurra (${KIND_REPLICAS} replicas)"
  # The image tag never changes, so its id in the pod template is what makes a
  # rebuilt image roll the pods.
  local image_id extra=() extra_env=() extra_volumes=() extra_volume_mounts=()
  image_id="$(docker image inspect -f '{{.Id}}' "$KIND_IMAGE")"
  # A changed .env must roll the pods, which read it only at start.
  [ -z "$DEV_ENV_SUM" ] || extra+=(--set-string "podAnnotations.dev-env-checksum=${DEV_ENV_SUM}")
  # The first import spools and decodes several archives at once per replica.
  [ -z "$KIND_OSV_SYNC" ] || extra+=(--set "configFile.advisories.osv.sync_enabled=true" --set-string "resources.limits.memory=1536Mi")
  # The enterprise build reads its license from the kurra-license Secret and
  # shares its runtime through the stack's Valkey.
  if [ "$EDITION" = "enterprise" ]; then
    cat >"${WORK}/values-enterprise.yaml" <<EOF
configFile:
  license:
    file: /etc/kurra-license/license
  valkey:
    addr: valkey.kurra-deps.svc.cluster.local:6379
EOF
    extra+=(-f "${WORK}/values-enterprise.yaml")
    extra_volumes+=("{name: kurra-license, secret: {secretName: kurra-license}}")
    extra_volume_mounts+=("{name: kurra-license, mountPath: /etc/kurra-license, readOnly: true}")
  fi
  # Google Cloud Storage buckets: kurra signs in to Google with the mounted
  # credentials and impersonates each tenant's service account.
  if [ -n "$KIND_GCP_SERVICE_ACCOUNT" ]; then
    extra+=(--set-string "configFile.gcp.service_account=${KIND_GCP_SERVICE_ACCOUNT}"
      --set-string "podAnnotations.gcp-credentials-checksum=$(shasum -a 256 "$KIND_GCP_CREDENTIALS" | cut -c1-16)")
    extra_env+=("{name: GOOGLE_APPLICATION_CREDENTIALS, value: /etc/kurra-gcp/credentials.json}")
    extra_volumes+=("{name: kurra-gcp, secret: {secretName: kurra-gcp}}")
    extra_volume_mounts+=("{name: kurra-gcp, mountPath: /etc/kurra-gcp, readOnly: true}")
  fi
  ext kind_ext_values
  # A list in a later values file replaces the earlier one, so the lists are
  # written once, from everything added to them.
  {
    yaml_list extraEnv ${extra_env[@]+"${extra_env[@]}"}
    yaml_list extraVolumes ${extra_volumes[@]+"${extra_volumes[@]}"}
    yaml_list extraVolumeMounts ${extra_volume_mounts[@]+"${extra_volume_mounts[@]}"}
  } >"${WORK}/values-lists.yaml"
  [ ! -s "${WORK}/values-lists.yaml" ] || extra+=(-f "${WORK}/values-lists.yaml")
  helm upgrade --install kurra deploy/helm/kurra -n kurra -f "${KIND_DIR}/values.yaml" \
    --set "replicaCount=${KIND_REPLICAS}" \
    --set-string "image.repository=${KIND_IMAGE%:*}" --set-string "image.tag=${KIND_IMAGE##*:}" \
    --set-string "configFile.server.base_url=$(base_url)" \
    --set-string "podAnnotations.kind-image-id=${image_id}" \
    ${extra[@]+"${extra[@]}"} \
    --wait --timeout 300s >/dev/null
}

# Through the ingress, with the certificate verified. --resolve keeps the check
# independent of DNS for the *.local.kurra.dev names.
api() {
  curl -fsS --max-time 20 --cacert "${WORK}/tls.crt" \
    --resolve "${API_HOST}:${KIND_HTTPS_PORT}:127.0.0.1" "$@"
}

health() {
  api --max-time 5 "$(base_url)/healthz" 2>/dev/null
}

wait_healthy() {
  echo "==> Waiting for $(base_url)/healthz through the ingress"
  for _ in $(seq 1 45); do
    health >/dev/null && return
    sleep 2
  done
  kubectl -n kurra get pods >&2 || true
  die "kurra did not answer through the ingress; see: make dev-logs"
}

a_pod() {
  kubectl -n kurra get pods -l app.kubernetes.io/instance=kurra --field-selector=status.phase=Running \
    -o jsonpath='{.items[0].metadata.name}'
}

token_works() {
  api -o /dev/null -H "Authorization: Bearer $1" "$(base_url)/api/v1/me" 2>/dev/null
}

# The bootstrap tenant's admin token, kept in .work and copied to
# .dev-admin-token at the repo root. kurra's own first-start token lives in one
# pod and is lost on a rollout, so a fresh one is minted whenever the kept one
# no longer verifies.
mint_token() {
  local tok="" pod
  [ -s "${WORK}/admin-token" ] && tok="$(cat "${WORK}/admin-token")"
  if [ -z "$tok" ] || ! token_works "$tok"; then
    echo "==> Minting the dev admin token"
    pod="$(a_pod)"
    [ -n "$pod" ] || die "no running kurra pod to mint a token in"
    kubectl -n kurra exec "$pod" -- /bootstrapreset --force >/dev/null
    tok="$(kubectl -n kurra exec "$pod" -- cat /var/lib/kurra/bootstrap-admin-token)"
    [ -n "$tok" ] || die "bootstrapreset wrote no token"
    (umask 077 && printf '%s' "$tok" >"${WORK}/admin-token")
  fi
  (umask 077 && printf '%s' "$tok" >"$TOKEN_FILE")
}

# The bootstrap tenant's bucket: kurra reaches rustfs by its Service, clients
# follow presigned URLs to the ingress host. An upsert, safe to repeat. The
# private address passes because the stack sets KURRA_ALLOW_PRIVATE_UPSTREAMS
# (values.yaml); the bucket's own allow_private_endpoint needs an org owner.
register_bucket() {
  local tok tenant had
  tok="$(cat "${WORK}/admin-token")"
  tenant="$(api -H "Authorization: Bearer $tok" "$(base_url)/api/v1/me" | jq -r '.tenant.id')"
  [ -n "$tenant" ] && [ "$tenant" != "null" ] || die "the admin token names no tenant"
  had=1
  api -o /dev/null -H "Authorization: Bearer $tok" "$(base_url)/api/v1/tenants/${tenant}/bucket" 2>/dev/null || had=""
  echo "==> Registering the ${BUCKET} bucket on tenant ${tenant}"
  jq -n --arg bucket "$BUCKET" --arg endpoint "$S3_INTERNAL" --arg public "$(s3_url)" \
    '{bucket: $bucket, region: "us-east-1", auth_mode: "static", endpoint: $endpoint, public_endpoint: $public,
      force_path_style: true, access_key_id: "kurra", secret_access_key: "kurra123"}' |
    api -o /dev/null -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" \
      --data-binary @- "$(base_url)/api/v1/tenants/${tenant}/bucket" ||
    die "registering the bucket failed; see: make dev-logs"
  # Each replica caches a tenant's bucket lookup for 30s (bucket.Resolver),
  # "none" included, and nothing tells the other replicas; a tenant that
  # just got its bucket answers 424 until then.
  if [ -z "$had" ]; then
    echo "==> Waiting 31s for every replica to look the bucket up"
    sleep 31
  fi
}

print_ready() {
  echo ""
  echo "==> Ready: $(base_url)  (${EDITION}, ${KIND_REPLICAS} replicas, certificate ${KIND_DIR}/.work/tls.crt)"
  echo "    Dev admin token: ${TOKEN_FILE} (tests/scripts/lib.sh reads it; valid 24h, dev-up renews it)"
  echo "    Web UI: $(base_url)/dashboard/ — trust ${KIND_DIR}/.work/tls.crt with 'make setup-dev' first"
  echo "    Storage: bucket ${BUCKET} on rustfs, presigned URLs at $(s3_url)"
  [ -z "$KIND_GCP_SERVICE_ACCOUNT" ] || echo "    Google Cloud Storage buckets: on, kurra signs in as ${KIND_GCP_SERVICE_ACCOUNT}"
  echo "    kubectl:  export KUBECONFIG=${KIND_DIR}/.work/kubeconfig"
  [ -z "$DEV_ENV_GITHUB" ] || echo "    GitHub sign-in is on: the OAuth App's callback URL must be $(base_url)/oauth/github/callback"
  ext kind_ext_ready
  echo "    Tear down: make dev-down"
}

cmd_up() {
  preflight
  preflight_image
  create_cluster
  install_ingress
  apply_secrets
  apply_dev_env
  apply_deps
  ext kind_ext_deps
  build_and_load
  install_kurra
  wait_healthy
  mint_token
  register_bucket
  print_ready
}

# The dependencies alone, published on the host ports, for `make run` and
# `make test-full`.
cmd_deps() {
  preflight
  create_cluster
  apply_deps
  echo ""
  echo "==> Ready: Postgres on localhost:${KIND_PG_PORT}, rustfs on localhost:${KIND_S3_PORT} (bucket ${BUCKET}), Valkey on localhost:${KIND_VALKEY_PORT}"
  echo "    Tear down: make dev-down"
}

cmd_down() {
  if cluster_exists; then
    echo "==> Deleting kind cluster ${KIND_CLUSTER}"
    kind delete cluster --name "$KIND_CLUSTER" --kubeconfig "$KUBECONFIG" >/dev/null 2>&1 ||
      kind delete cluster --name "$KIND_CLUSTER" >/dev/null
  fi
  # The root copy goes only if it is this cluster's, not another cluster's.
  if [ -f "$TOKEN_FILE" ] && [ -f "${WORK}/admin-token" ] && cmp -s "$TOKEN_FILE" "${WORK}/admin-token"; then
    rm -f -- "$TOKEN_FILE"
  fi
  rm -rf -- "${WORK:?}"
}

cmd_status() {
  cluster_exists || die "no kind cluster named ${KIND_CLUSTER}; run make dev-up"
  [ -f "$KUBECONFIG" ] || kind export kubeconfig --name "$KIND_CLUSTER" --kubeconfig "$KUBECONFIG"
  kubectl get pods -A -o wide | grep -vE '^(kube-system|local-path-storage) ' || true
  kubectl -n kurra get ingress 2>/dev/null || true
  echo ""
  if health; then echo "  <- $(base_url)/healthz"; else echo "$(base_url)/healthz is not answering"; fi
}

# logs [service] [lines]: kurra's pods by default; postgres, rustfs, valkey or
# traefik otherwise.
cmd_logs() {
  local svc="${1:-kurra}" n="${2:-200}"
  cluster_exists || die "no kind cluster named ${KIND_CLUSTER}"
  case "$svc" in
    kurra) kubectl -n kurra logs -l app.kubernetes.io/instance=kurra --all-containers --prefix --tail="$n" ;;
    traefik) kubectl -n traefik logs -l app.kubernetes.io/name=traefik --prefix --tail="$n" ;;
    postgres | rustfs | valkey) kubectl -n kurra-deps logs "deploy/$svc" --tail="$n" ;;
    *) die "unknown service ${svc}: kurra, traefik, postgres, rustfs or valkey" ;;
  esac
}

cmd_token() {
  cluster_exists || die "no kind cluster named ${KIND_CLUSTER}; run make dev-up"
  mint_token
  echo "==> Dev admin token in ${TOKEN_FILE}"
}

# An empty database: Postgres keeps its data in the pod, so a new pod starts
# empty; kurra then migrates and bootstraps again on its own restart.
cmd_reset_db() {
  cluster_exists || die "no kind cluster named ${KIND_CLUSTER}; run make dev-up"
  echo "==> Replacing the Postgres pod"
  kubectl -n kurra-deps rollout restart deploy/postgres >/dev/null
  kubectl -n kurra-deps rollout status deploy/postgres --timeout=240s >/dev/null
  if kubectl -n kurra get deploy kurra >/dev/null 2>&1; then
    echo "==> Restarting kurra against the empty database"
    kubectl -n kurra rollout restart deploy/kurra >/dev/null
    kubectl -n kurra rollout status deploy/kurra --timeout=300s >/dev/null
    rm -f "${WORK}/admin-token"
    wait_healthy
    mint_token
    register_bucket
    print_ready
  fi
}

case "${1:-}" in
  up) cmd_up ;;
  deps) cmd_deps ;;
  down) cmd_down ;;
  status) cmd_status ;;
  logs) shift; cmd_logs "$@" ;;
  token) cmd_token ;;
  reset-db) cmd_reset_db ;;
  *) die "usage: kind.sh up|deps|down|status|logs [service] [lines]|token|reset-db" ;;
esac
