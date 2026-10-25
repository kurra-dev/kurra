#!/usr/bin/env bash
# Local Kubernetes stack for validating the Helm chart: `kind.sh up|down|status`
# (make kind-up / kind-down / kind-status; see deploy/kind/README.md).
#
# Builds the image from the working tree, loads it into a kind cluster beside
# a Traefik ingress, an in-cluster Postgres and rustfs, and installs
# deploy/helm/kurra with deploy/kind/values.yaml. Postgres and rustfs live in
# deploy/kind/deps/, not in the chart, which bundles nothing stateful.
#
# Everything the script creates lives in deploy/kind/.work (mode 0700): its own
# kubeconfig, helm config, TLS certificate and the secret keys. Your
# ~/.kube/config and helm repositories are never read or written, and `down`
# removes the cluster and that directory.
#
# Variables: KIND_CLUSTER (kurra-kind), KIND_REPLICAS (2), KIND_IMAGE
# (kurra:kind), KIND_BUILD (1; empty skips the docker build and reuses
# KIND_IMAGE), KIND_HTTPS_PORT (443; the host port for HTTPS, other values suit
# host-side clients only), KIND_ENV_FILE (the .env to read, see apply_dev_env),
# EDITION (oss).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

ROOT="$(pwd)"
KIND_DIR="deploy/kind"
KIND_CLUSTER="${KIND_CLUSTER:-kurra-kind}"
KIND_REPLICAS="${KIND_REPLICAS:-2}"
KIND_IMAGE="${KIND_IMAGE:-kurra:kind}"
KIND_BUILD="${KIND_BUILD-1}"
KIND_HTTPS_PORT="${KIND_HTTPS_PORT:-443}"
EDITION="${EDITION:-oss}"

WORK="${ROOT}/${KIND_DIR}/.work"
API_HOST="kurra.local.kurra.dev"
TRAEFIK_CHART_VERSION="42.1.3"

# The .env of `make run` holds settings that must not reach the cluster (its
# base URL, TLS file paths, ...), so only these names are passed on: GitHub
# sign-in, SSO re-check mode and telemetry.
DEV_ENV_ALLOW='^KURRA_(GITHUB_[A-Z_]+|SSO_[A-Z_]+|TELEMETRY)$'
DEV_ENV_SUM=""
DEV_ENV_GITHUB=""

# The cluster is addressed only through its own kubeconfig and helm state.
export KUBECONFIG="${WORK}/kubeconfig"
export HELM_CONFIG_HOME="${WORK}/helm/config" HELM_CACHE_HOME="${WORK}/helm/cache" HELM_DATA_HOME="${WORK}/helm/data"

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

base_url() {
  if [ "$KIND_HTTPS_PORT" = "443" ]; then
    echo "https://${API_HOST}"
  else
    echo "https://${API_HOST}:${KIND_HTTPS_PORT}"
  fi
}

preflight() {
  [ "$EDITION" = "oss" ] || die "EDITION=${EDITION} is not supported yet; only oss runs in kind"
  local tool
  for tool in docker kind kubectl helm openssl; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required and was not found on PATH"
  done
  docker info >/dev/null 2>&1 || die "the docker daemon is not reachable"
  [[ "$KIND_REPLICAS" =~ ^[1-9][0-9]*$ ]] || die "KIND_REPLICAS must be a positive integer (got '${KIND_REPLICAS}')"
  [ -n "$KIND_BUILD" ] || docker image inspect "$KIND_IMAGE" >/dev/null 2>&1 ||
    die "KIND_BUILD is empty but ${KIND_IMAGE} does not exist; build it or drop KIND_BUILD="
  if ! cluster_exists; then
    local port
    for port in 80 "$KIND_HTTPS_PORT"; do
      ! port_in_use "$port" || die "host port ${port} is already in use; free it, or set KIND_HTTPS_PORT for HTTPS (port 80 has no override)"
    done
  fi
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
  sed "s/hostPort: 443/hostPort: ${KIND_HTTPS_PORT}/" "${KIND_DIR}/kind-config.yaml" |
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
  kubectl -n kurra create secret generic kurra-secrets \
    --from-literal=KURRA_CREDENTIAL_ENCRYPTION_KEY="$(key credential-key)" \
    --from-literal=KURRA_URL_SIGNING_KEY="$(key url-signing-key)" \
    --from-literal=KURRA_DATABASE_URL='postgres://kurra:kurra@postgres.kurra-deps.svc.cluster.local:5432/kurra?sslmode=disable' \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl apply -f "${KIND_DIR}/ingress/hsts-off.yaml" >/dev/null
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
  echo "==> Starting Postgres and rustfs"
  # A Job's pod template can't be changed in place; it is safe to run again.
  kubectl -n kurra-deps delete job rustfs-init --ignore-not-found >/dev/null
  kubectl apply -k "${KIND_DIR}/deps" >/dev/null
  kubectl -n kurra-deps rollout status deploy/postgres --timeout=240s >/dev/null
  kubectl -n kurra-deps rollout status deploy/rustfs --timeout=240s >/dev/null
  kubectl -n kurra-deps wait --for=condition=complete job/rustfs-init --timeout=240s >/dev/null
}

build_and_load() {
  if [ -n "$KIND_BUILD" ]; then
    echo "==> Building ${KIND_IMAGE} from the working tree"
    docker build -f deploy/Dockerfile -t "$KIND_IMAGE" .
  else
    echo "==> Reusing ${KIND_IMAGE}"
  fi
  kind load docker-image "$KIND_IMAGE" --name "$KIND_CLUSTER" >/dev/null
}

install_kurra() {
  echo "==> Installing kurra (${KIND_REPLICAS} replicas)"
  # The image tag never changes, so its id in the pod template is what makes a
  # rebuilt image roll the pods.
  local image_id extra=()
  image_id="$(docker image inspect -f '{{.Id}}' "$KIND_IMAGE")"
  # A changed .env must roll the pods, which read it only at start.
  [ -z "$DEV_ENV_SUM" ] || extra+=(--set-string "podAnnotations.dev-env-checksum=${DEV_ENV_SUM}")
  helm upgrade --install kurra deploy/helm/kurra -n kurra -f "${KIND_DIR}/values.yaml" \
    --set "replicaCount=${KIND_REPLICAS}" \
    --set-string "env.baseURL=$(base_url)" \
    --set-string "podAnnotations.kind-image-id=${image_id}" \
    ${extra[@]+"${extra[@]}"} \
    --wait --timeout 300s >/dev/null
}

# Through the ingress, with the certificate verified. --resolve keeps the check
# independent of DNS for the *.local.kurra.dev names.
health() {
  curl -fsS --max-time 5 --cacert "${WORK}/tls.crt" \
    --resolve "${API_HOST}:${KIND_HTTPS_PORT}:127.0.0.1" "$(base_url)/healthz" 2>/dev/null
}

wait_healthy() {
  echo "==> Waiting for $(base_url)/healthz through the ingress"
  for _ in $(seq 1 45); do
    health >/dev/null && return
    sleep 2
  done
  kubectl -n kurra get pods >&2 || true
  die "kurra did not answer through the ingress; see: KUBECONFIG=${KUBECONFIG} kubectl -n kurra logs deploy/kurra"
}

cmd_up() {
  preflight
  create_cluster
  install_ingress
  apply_secrets
  apply_dev_env
  apply_deps
  build_and_load
  install_kurra
  wait_healthy
  echo ""
  echo "==> Ready: $(base_url)  (${KIND_REPLICAS} replicas, certificate ${KIND_DIR}/.work/tls.crt)"
  echo "    kubectl:  export KUBECONFIG=${KIND_DIR}/.work/kubeconfig"
  [ -z "$DEV_ENV_GITHUB" ] || echo "    GitHub sign-in is on: the OAuth App's callback URL must be $(base_url)/oauth/github/callback"
  echo "    Tear down: make kind-down"
}

cmd_down() {
  if cluster_exists; then
    echo "==> Deleting kind cluster ${KIND_CLUSTER}"
    kind delete cluster --name "$KIND_CLUSTER" --kubeconfig "$KUBECONFIG" >/dev/null 2>&1 ||
      kind delete cluster --name "$KIND_CLUSTER" >/dev/null
  fi
  rm -rf -- "${WORK:?}"
}

cmd_status() {
  cluster_exists || die "no kind cluster named ${KIND_CLUSTER}; run make kind-up"
  [ -f "$KUBECONFIG" ] || kind export kubeconfig --name "$KIND_CLUSTER" --kubeconfig "$KUBECONFIG"
  kubectl get pods -A -o wide | grep -vE '^(kube-system|local-path-storage) ' || true
  kubectl -n kurra get ingress
  echo ""
  if health; then echo "  <- $(base_url)/healthz"; else echo "$(base_url)/healthz is not answering"; fi
}

case "${1:-}" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) cmd_status ;;
  *) die "usage: kind.sh up|down|status" ;;
esac
