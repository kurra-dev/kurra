#!/usr/bin/env bash
# Fair-queuing validation on the kind stack: `kindfq.sh deploy|status|images`
# (make kind-fq-deploy / kind-fq-status; see tests/kindfq/README.md).
#
# deploy builds (or reuses, by commit) the kurra image for the chosen edition
# and tree, builds the fake upstream / load generator image, applies the fake
# upstream, HAProxy and Valkey in the kindfq namespace, and upgrades the kurra
# release to the chosen configuration. It reuses the kind cluster that
# deploy/kind/kind.sh made, and its .work directory (kubeconfig, helm state).
#
# Variables (all KFQ_*; defaults in brackets):
#   KFQ_EDITION [oss]       oss or enterprise (enterprise layers the dev license)
#   KFQ_IMAGE [head]        head (this working tree) or base (KFQ_BASE_REF)
#   KFQ_BASE_REF [baeffa51] the BASE commit, built from a temporary worktree
#   KFQ_REPLICAS [1]        kurra replicas
#   KFQ_ROUTING [haproxy]   haproxy, roundrobin or traefik (recorded; kind-fq-run reads it)
#   KFQ_TOTAL [64]          KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL
#   KFQ_PER_HOST []         KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST (empty: kurra's default)
#   KFQ_HOST_LIMITS []      KURRA_UPSTREAM_HOST_LIMITS (JSON)
#   KFQ_QUEUE_WAIT []       KURRA_UPSTREAM_QUEUE_WAIT
#   KFQ_FQ [on]             KURRA_UPSTREAM_FAIR_QUEUING on or off (head only)
#   KFQ_SPOOL_BUDGET []     KURRA_SPOOL_BUDGET_BYTES, bytes (empty: the chart's 4 GiB)
#   KFQ_QUOTA_WINDOW []     KURRA_DEV_QUOTA_WINDOW, e.g. 6m; builds with the devquota tag
#   KFQ_DEVQUOTA []         1 builds with the devquota tag without setting a window
#   KFQ_VALKEY []           1 sets KURRA_VALKEY_ADDR (default: 1 for enterprise, else off)
#   KFQ_MEMORY [640Mi]      kurra's memory limit
#   KFQ_TENANT_CONCURRENCY []  KURRA_TENANT_CONCURRENCY_LIMIT, the deployment default
#   KFQ_DB_CONNS [60/N]     KURRA_DB_MAX_OPEN_CONNS per replica (the stack's Postgres allows 100)
#   KFQ_EXTRA_ENV []        more kurra env, NAME=value pairs separated by spaces
#   KIND_CLUSTER [kurra-kind], KIND_WORK [the main checkout's deploy/kind/.work]
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
ROOT="$(pwd)"

KFQ_EDITION="${KFQ_EDITION:-oss}"
KFQ_IMAGE="${KFQ_IMAGE:-head}"
KFQ_BASE_REF="${KFQ_BASE_REF:-baeffa51}"
KFQ_REPLICAS="${KFQ_REPLICAS:-1}"
KFQ_ROUTING="${KFQ_ROUTING:-haproxy}"
KFQ_TOTAL="${KFQ_TOTAL:-64}"
KFQ_PER_HOST="${KFQ_PER_HOST:-}"
KFQ_HOST_LIMITS="${KFQ_HOST_LIMITS:-}"
KFQ_QUEUE_WAIT="${KFQ_QUEUE_WAIT:-}"
KFQ_FQ="${KFQ_FQ:-on}"
KFQ_SPOOL_BUDGET="${KFQ_SPOOL_BUDGET:-}"
KFQ_QUOTA_WINDOW="${KFQ_QUOTA_WINDOW:-}"
KFQ_DEVQUOTA="${KFQ_DEVQUOTA:-}"
KFQ_MEMORY="${KFQ_MEMORY:-640Mi}"
KFQ_TENANT_CONCURRENCY="${KFQ_TENANT_CONCURRENCY:-}"
KFQ_EXTRA_ENV="${KFQ_EXTRA_ENV:-}"
KIND_CLUSTER="${KIND_CLUSTER:-kurra-kind}"
if [ -z "${KFQ_VALKEY:-}" ]; then
  if [ "$KFQ_EDITION" = "enterprise" ]; then KFQ_VALKEY=1; else KFQ_VALKEY=0; fi
fi
[ -z "$KFQ_QUOTA_WINDOW" ] || KFQ_DEVQUOTA=1

MAIN_CHECKOUT="$(cd "$(git rev-parse --git-common-dir)/.." && pwd)"
KIND_WORK="${KIND_WORK:-${MAIN_CHECKOUT}/deploy/kind/.work}"
STATE="${ROOT}/bin/kindfq/state"
NODE="${KIND_CLUSTER}-control-plane"
NS=kindfq

export KUBECONFIG="${KIND_WORK}/kubeconfig"
export HELM_CONFIG_HOME="${KIND_WORK}/helm/config" HELM_CACHE_HOME="${KIND_WORK}/helm/cache" HELM_DATA_HOME="${KIND_WORK}/helm/data"

die() {
  echo "kindfq.sh: $*" >&2
  exit 1
}

preflight() {
  local tool
  for tool in docker kind kubectl helm go git; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
  done
  [ -f "$KUBECONFIG" ] || die "no kubeconfig at ${KUBECONFIG}; run make dev-up in the main checkout, or set KIND_WORK"
  kind get clusters 2>/dev/null | grep -qx "$KIND_CLUSTER" || die "no kind cluster ${KIND_CLUSTER}; run make dev-up first"
  case "$KFQ_EDITION" in oss | enterprise) ;; *) die "KFQ_EDITION must be oss or enterprise" ;; esac
  case "$KFQ_IMAGE" in head | base) ;; *) die "KFQ_IMAGE must be head or base" ;; esac
  case "$KFQ_ROUTING" in haproxy | roundrobin | traefik) ;; *) die "KFQ_ROUTING must be haproxy, roundrobin or traefik" ;; esac
  case "$KFQ_FQ" in on | off) ;; *) die "KFQ_FQ must be on or off" ;; esac
  [[ "$KFQ_REPLICAS" =~ ^[1-9][0-9]*$ ]] || die "KFQ_REPLICAS must be a positive integer"
  if [ "$KFQ_EDITION" = "enterprise" ]; then
    [ -s "${MAIN_CHECKOUT}/deploy/dev-license/public.key" ] || die "the enterprise build needs ${MAIN_CHECKOUT}/deploy/dev-license/public.key"
    kubectl -n kurra get secret kurra-license >/dev/null 2>&1 || die "the enterprise build needs the kurra-license secret in namespace kurra"
  fi
  mkdir -p "$STATE"
  chmod 0700 "$STATE"
}

# node_has_image reports whether the kind node already holds an image.
node_has_image() {
  docker exec "$NODE" crictl inspecti "docker.io/library/$1" >/dev/null 2>&1
}

load_image() {
  if node_has_image "$1"; then
    return
  fi
  echo "==> Loading $1 into ${KIND_CLUSTER}"
  kind load docker-image "$1" --name "$KIND_CLUSTER" >/dev/null
}

# --- the fake upstream / load generator image ------------------------------

AGENT_TAG=""
build_agent() {
  local dir="${ROOT}/bin/kindfq/agent" arch sum
  mkdir -p "$dir"
  arch="$(docker info --format '{{.Architecture}}')"
  case "$arch" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; esac
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "${dir}/kfq-agent" ./tests/kindfq/cmd/kfq-agent
  sum="$(cat "${dir}/kfq-agent" tests/kindfq/deploy/agent.Dockerfile | shasum -a 256 | cut -c1-12)"
  AGENT_TAG="kfq-agent:${sum}"
  if ! docker image inspect "$AGENT_TAG" >/dev/null 2>&1; then
    echo "==> Building ${AGENT_TAG}"
    docker build -q -f tests/kindfq/deploy/agent.Dockerfile -t "$AGENT_TAG" "$dir" >/dev/null
  fi
  load_image "$AGENT_TAG"
}

# --- the kurra image -------------------------------------------------------

KURRA_TAG=""
KURRA_COMMIT=""
build_args() {
  local tags=""
  if [ "$KFQ_EDITION" = "enterprise" ]; then
    tags="enterprise devlicense"
    BUILD_ARGS+=(--build-arg MAIN_PKG=./enterprise/cmd/kurra)
    BUILD_ARGS+=(--build-arg "GO_LDFLAGS=-X github.com/kurra-dev/kurra/enterprise/internal/license.devPublicKeyBase64=$(cat "${MAIN_CHECKOUT}/deploy/dev-license/public.key")")
  fi
  [ "$KFQ_DEVQUOTA" != "1" ] || tags="${tags:+$tags }devquota"
  [ -z "$tags" ] || BUILD_ARGS+=(--build-arg "GO_BUILD_TAGS=${tags}")
}

# A head build from a tree with uncommitted changes to what the image holds
# is tagged by the change too, so it is rebuilt whenever the tree changes.
tree_suffix() {
  local paths=(cmd internal web/src web/package.json go.mod go.sum docs/openapi deploy/Dockerfile)
  [ "$KFQ_EDITION" = "oss" ] || paths+=(enterprise)
  if [ -n "$(git status --porcelain -- "${paths[@]}")" ]; then
    echo "-dirty$( (git diff HEAD -- "${paths[@]}"; git -C enterprise diff HEAD 2>/dev/null) | shasum -a 256 | cut -c1-8)"
  fi
}

build_kurra() {
  local ctx="$ROOT" ent_commit="" suffix="" ref=HEAD content
  if [ "$KFQ_IMAGE" = "base" ]; then
    ref="$KFQ_BASE_REF"
  else
    suffix="$(tree_suffix)"
  fi
  KURRA_COMMIT="$(git rev-parse --short=12 "$ref")"
  # Tagged by the trees the image is built from, not the commit, so a commit
  # that touches only tests or docs reuses the image.
  content="$(git ls-tree "$ref" -- cmd internal web go.mod go.sum docs/openapi deploy/Dockerfile | shasum -a 256 | cut -c1-12)"
  if [ "$KFQ_EDITION" = "enterprise" ]; then
    if [ "$KFQ_IMAGE" = "base" ]; then
      ent_commit="$(git rev-parse "${KFQ_BASE_REF}:enterprise" | cut -c1-8)"
    else
      ent_commit="$(git -C enterprise rev-parse --short=8 HEAD)"
    fi
  fi
  KURRA_TAG="kurra-kfq:${KFQ_EDITION}-t${content}${ent_commit:+-e$ent_commit}${suffix}"
  [ "$KFQ_DEVQUOTA" != "1" ] || KURRA_TAG="${KURRA_TAG}-dq"
  if docker image inspect "$KURRA_TAG" >/dev/null 2>&1; then
    echo "==> Reusing ${KURRA_TAG}"
    load_image "$KURRA_TAG"
    return
  fi
  BUILD_ARGS=()
  build_args
  local base_tree="${ROOT}/bin/kindfq/base-tree" ent_branch=""
  if [ "$KFQ_IMAGE" = "base" ]; then
    git worktree remove --force "$base_tree" 2>/dev/null || true
    git worktree add -q --detach "$base_tree" "$KFQ_BASE_REF"
    trap 'git -C "${ROOT}/enterprise" worktree remove --force "${ROOT}/bin/kindfq/base-tree/enterprise" 2>/dev/null || true; git -C "$ROOT" worktree remove --force "${ROOT}/bin/kindfq/base-tree" 2>/dev/null || true' EXIT
    if [ "$KFQ_EDITION" = "enterprise" ]; then
      rmdir "${base_tree}/enterprise" 2>/dev/null || true
      git -C enterprise worktree add -q --detach "${base_tree}/enterprise" "$(git rev-parse "${KFQ_BASE_REF}:enterprise")"
    fi
    ctx="$base_tree"
  else
    ent_branch="$(git -C enterprise branch --show-current 2>/dev/null || true)"
  fi
  echo "==> Building ${KURRA_TAG} from ${KFQ_IMAGE} (${KURRA_COMMIT})"
  docker build -f "${ctx}/deploy/Dockerfile" -t "$KURRA_TAG" ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} "$ctx"
  if [ "$KFQ_IMAGE" = "base" ]; then
    git -C enterprise worktree remove --force "${base_tree}/enterprise" 2>/dev/null || true
    git worktree remove --force "$base_tree"
    trap - EXIT
  elif [ -n "$ent_branch" ] && [ -z "$(git -C enterprise branch --show-current)" ]; then
    git -C enterprise checkout -q "$ent_branch"
  fi
  load_image "$KURRA_TAG"
}

# --- in-cluster pieces -----------------------------------------------------

apply_stack() {
  echo "==> Applying the fake upstream, HAProxy and Valkey (namespace ${NS})"
  kubectl apply -f tests/kindfq/deploy/namespace.yaml >/dev/null
  kubectl apply -f tests/kindfq/deploy/fakeup.yaml -f tests/kindfq/deploy/haproxy.yaml -f tests/kindfq/deploy/valkey.yaml >/dev/null
  # The manifest names a placeholder image; apply leaves the image set here
  # alone, since the manifest's own value does not change.
  kubectl -n "$NS" set image deploy/fakeup "agent=${AGENT_TAG}" >/dev/null
  # A changed haproxy.cfg needs a restart to be read.
  local cfgsum
  cfgsum="$(kubectl -n "$NS" get configmap haproxy -o jsonpath='{.data.haproxy\.cfg}' | shasum -a 256 | cut -c1-12)"
  kubectl -n "$NS" patch deploy haproxy --type merge -p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"kfq-config\":\"${cfgsum}\"}}}}}" >/dev/null
}

DB_NAME=""
SECRET=""
ensure_db() {
  DB_NAME="kurra_kfq_${KFQ_EDITION}"
  SECRET="kurra-kfq-${KFQ_EDITION}"
  local exists
  exists="$(kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra -tAc "SELECT 1 FROM pg_database WHERE datname='${DB_NAME}'")"
  if [ "$exists" != "1" ]; then
    echo "==> Creating database ${DB_NAME}"
    kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra -qc "CREATE DATABASE ${DB_NAME}" >/dev/null
  fi
  # The kind stack's secret config file (its keys), with this edition's own
  # database.
  local dir
  dir="$(mktemp -d "${STATE}/secret.XXXXXX")"
  (
    umask 077
    kubectl -n kurra get secret kurra-secrets -o jsonpath='{.data.config\.yaml}' | base64 -d |
      sed "s#^  url: .*#  url: postgres://kurra:kurra@postgres.kurra-deps.svc.cluster.local:5432/${DB_NAME}?sslmode=disable#" >"${dir}/config.yaml"
  )
  grep -q "/${DB_NAME}?" "${dir}/config.yaml" || die "kurra-secrets has no database url to point at ${DB_NAME}; run make dev-up"
  kubectl -n kurra create secret generic "$SECRET" --from-file="config.yaml=${dir}/config.yaml" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  rm -rf -- "$dir"
}

ENV_PAIRS=()
env_pairs() {
  ENV_PAIRS=("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL=${KFQ_TOTAL}")
  # The stack's Postgres allows 100 connections and keeps its data on an
  # emptyDir, so it cannot be restarted with more; the replicas' request
  # pools share 60 of them, the rest is left for River and the others.
  local conns="${KFQ_DB_CONNS:-$((60 / KFQ_REPLICAS))}"
  [ "$conns" -ge 6 ] || conns=6
  ENV_PAIRS+=("KURRA_DB_MAX_OPEN_CONNS=${conns}" "KURRA_DB_MAX_IDLE_CONNS=${conns}")
  [ -z "$KFQ_PER_HOST" ] || ENV_PAIRS+=("KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST=${KFQ_PER_HOST}")
  [ -z "$KFQ_HOST_LIMITS" ] || ENV_PAIRS+=("KURRA_UPSTREAM_HOST_LIMITS=${KFQ_HOST_LIMITS}")
  [ -z "$KFQ_QUEUE_WAIT" ] || ENV_PAIRS+=("KURRA_UPSTREAM_QUEUE_WAIT=${KFQ_QUEUE_WAIT}")
  [ "$KFQ_FQ" = "on" ] || ENV_PAIRS+=("KURRA_UPSTREAM_FAIR_QUEUING=false")
  [ -z "$KFQ_QUOTA_WINDOW" ] || ENV_PAIRS+=("KURRA_DEV_QUOTA_WINDOW=${KFQ_QUOTA_WINDOW}")
  [ "$KFQ_VALKEY" != "1" ] || ENV_PAIRS+=("KURRA_VALKEY_ADDR=valkey.${NS}.svc.cluster.local:6379")
  [ -z "$KFQ_TENANT_CONCURRENCY" ] || ENV_PAIRS+=("KURRA_TENANT_CONCURRENCY_LIMIT=${KFQ_TENANT_CONCURRENCY}")
  [ "$KFQ_EDITION" = "oss" ] || ENV_PAIRS+=("KURRA_LICENSE_FILE=/etc/kurra-license/license")
  local p
  for p in $KFQ_EXTRA_ENV; do
    [[ "$p" == *=* ]] || die "KFQ_EXTRA_ENV entries are NAME=value (got '${p}')"
    ENV_PAIRS+=("$p")
  done
}

# yaml_quote writes a double-quoted YAML scalar.
yaml_quote() {
  local s="${1//\\/\\\\}"
  printf '"%s"' "${s//\"/\\\"}"
}

write_values() {
  local f="${STATE}/values-env.yaml" p
  {
    echo "# Written by tests/kindfq/kindfq.sh deploy; do not edit."
    echo "extraEnv:"
    for p in "${ENV_PAIRS[@]}"; do
      echo "  - name: ${p%%=*}"
      echo "    value: $(yaml_quote "${p#*=}")"
    done
    if [ "$KFQ_EDITION" = "enterprise" ]; then
      echo "extraVolumes:"
      echo "  - name: kurra-license"
      echo "    secret: {secretName: kurra-license}"
      echo "extraVolumeMounts:"
      echo "  - {name: kurra-license, mountPath: /etc/kurra-license, readOnly: true}"
    fi
  } >"$f"
}

install_kurra() {
  local extra=() sum
  if [ -n "$KFQ_SPOOL_BUDGET" ]; then
    local gib=$(((KFQ_SPOOL_BUDGET + 1073741824 + 1073741823) / 1073741824 + 1))
    extra+=(--set "spool.budgetBytes=${KFQ_SPOOL_BUDGET}" --set-string "spool.sizeLimit=${gib}Gi")
  fi
  sum="$(cat "${STATE}/values-env.yaml" | shasum -a 256 | cut -c1-12)"
  echo "==> Upgrading kurra: ${KFQ_EDITION}/${KFQ_IMAGE}, ${KFQ_REPLICAS} replicas, ${KURRA_TAG}"
  helm upgrade --install kurra deploy/helm/kurra -n kurra \
    -f deploy/kind/values.yaml -f tests/kindfq/deploy/values.yaml -f "${STATE}/values-env.yaml" \
    --set "replicaCount=${KFQ_REPLICAS}" \
    --set-string "image.tag=${KURRA_TAG#kurra-kfq:}" \
    --set-string "secretConfigFile.existingSecret=${SECRET}" \
    --set-string "resources.limits.memory=${KFQ_MEMORY}" \
    --set-string "podAnnotations.kfq-env=${sum}" \
    ${extra[@]+"${extra[@]}"} \
    --wait --timeout 600s >/dev/null
  kubectl -n kurra rollout status deploy/kurra --timeout=300s >/dev/null
}

wait_stack() {
  kubectl -n "$NS" rollout status deploy/fakeup --timeout=180s >/dev/null
  kubectl -n "$NS" rollout status deploy/haproxy --timeout=180s >/dev/null
  kubectl -n "$NS" rollout status deploy/valkey --timeout=180s >/dev/null
}

write_state() {
  local env_json="{" sep="" p
  for p in "${ENV_PAIRS[@]}"; do
    local v="${p#*=}"
    v="${v//\\/\\\\}"
    env_json+="${sep}\"${p%%=*}\":\"${v//\"/\\\"}\""
    sep=","
  done
  env_json+="}"
  cat >"${STATE}/deploy.json" <<EOF
{
  "edition": "${KFQ_EDITION}",
  "image": "${KFQ_IMAGE}",
  "commit": "${KURRA_COMMIT}",
  "image_tag": "${KURRA_TAG}",
  "agent_tag": "${AGENT_TAG}",
  "replicas": ${KFQ_REPLICAS},
  "routing": "${KFQ_ROUTING}",
  "valkey": $([ "$KFQ_VALKEY" = "1" ] && echo true || echo false),
  "devquota": $([ "$KFQ_DEVQUOTA" = "1" ] && echo true || echo false),
  "fair_queuing": "${KFQ_FQ}",
  "memory_limit": "${KFQ_MEMORY}",
  "spool_budget": "${KFQ_SPOOL_BUDGET}",
  "database": "${DB_NAME}",
  "env": ${env_json},
  "kubeconfig": "${KUBECONFIG}",
  "deployed_at_ms": $(($(date +%s) * 1000))
}
EOF
}

cmd_deploy() {
  preflight
  build_agent
  build_kurra
  apply_stack
  ensure_db
  env_pairs
  write_values
  install_kurra
  wait_stack
  write_state
  echo "==> Deployed: ${KFQ_EDITION}/${KFQ_IMAGE} x${KFQ_REPLICAS}, routing ${KFQ_ROUTING} (state ${STATE}/deploy.json)"
}

cmd_images() {
  preflight
  build_agent
  build_kurra
}

cmd_status() {
  [ -f "${STATE}/deploy.json" ] && cat "${STATE}/deploy.json"
  kubectl -n kurra get pods -o wide
  kubectl -n "$NS" get pods -o wide
}

case "${1:-}" in
  deploy) cmd_deploy ;;
  images) cmd_images ;;
  status) cmd_status ;;
  *) die "usage: kindfq.sh deploy|images|status" ;;
esac
