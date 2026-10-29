# Run kurra in kind

Runs the Helm chart (`deploy/helm/kurra`) against a real Kubernetes in a local
[kind](https://kind.sigs.k8s.io) cluster, so the chart, the probes, the
ingress and the hostname-addressed registry listener are exercised, not just
rendered (`make helm-lint`). The image is built from this working tree.

```sh
make kind-up      # create the cluster and a working kurra (a few minutes the first time)
make kind-status  # pods, ingress, and whether kurra answers through it
make kind-down    # delete the cluster and deploy/kind/.work
```

## Prerequisites

`docker`, `kind`, `kubectl`, `helm` and `openssl` on your PATH, and host ports
80 and 443 free (the ingress listens there). Nothing else: the script keeps its
own kubeconfig and helm state under `deploy/kind/.work`, so your
`~/.kube/config` and helm repositories are never touched.

## What it sets up

| Piece | Where | Notes |
|---|---|---|
| kind cluster `kurra-kind` | `kind-config.yaml` | one node, host ports 80 and 443 |
| Traefik | `ingress/traefik-values.yaml` | pinned chart version in `kind.sh` |
| Postgres, rustfs, the `kurra-dev` and `kurra-org` buckets | `deps/` | the chart's bundled Postgres and rustfs are switched off (`values.yaml`), so kurra reaches these as external services |
| kurra | `values.yaml` | 2 replicas, image `kurra:kind` loaded into the cluster |
| TLS certificate, keys | `.work/` | self-signed for `kurra.local.kurra.dev` and `*.local.kurra.dev` |

`*.local.kurra.dev` is public DNS for `127.0.0.1`, so `https://kurra.local.kurra.dev`
and hostname-addressed registries such as `https://<slug>.local.kurra.dev`
reach the cluster with no `/etc/hosts` change. Trust `.work/tls.crt` to verify
the certificate:

```sh
curl --cacert deploy/kind/.work/tls.crt https://kurra.local.kurra.dev/healthz
```

Containers on the `kind` docker network reach the same URLs on port 443 of the
node's address (`--add-host kurra.local.kurra.dev:<node ip>`), which is how
the in-cluster clients in later checks avoid `localhost`.

## Variables

| Variable | Default | |
|---|---|---|
| `KIND_REPLICAS` | `2` | kurra replicas |
| `KIND_BUILD` | `1` | set empty to reuse the existing `kurra:kind` image instead of building |
| `KIND_HTTPS_PORT` | `443` | host port for HTTPS; any other value suits clients on the host only, because the base URL then carries the port |
| `KIND_CLUSTER` | `kurra-kind` | cluster name |

Re-running `make kind-up` rebuilds, reloads and upgrades the release; the
image id is a pod annotation, so a rebuilt image rolls the pods. Only
`EDITION=oss` runs in kind for now.

## Notes on the values

- `env.allowPrivateUpstreams` is on. A headless cluster has no organization
  owner (that needs a GitHub or SSO sign-in), and only an owner can approve a
  private bucket endpoint, so this lets the bootstrap token register the
  in-cluster rustfs. Do not copy it to a real deployment.
- `registryListener.port` is `8443`, not the chart default of 443. Traefik
  treats a Service port of 443 as HTTPS and would speak TLS to the plain-HTTP
  listener, which answers 500.
- The OSV, EPSS and KEV syncs are off so the stack comes up in minutes.
- `ingress/traefik-values.yaml` sets the `web` and `websecure` entrypoints'
  `respondingTimeouts.readTimeout` to `0s`: Traefik's default of 60s caps how
  long reading a whole request may take and cuts any longer upload, while kurra
  already fails a body that stalls (`KURRA_HTTP_BODY_IDLE_TIMEOUT`). Their
  `lifeCycle` keeps accepting for 5s after a Traefik pod is told to stop
  (`requestAcceptGraceTimeout`) and then lets requests in flight finish for up
  to 300s (`graceTimeOut`, 10s by default), matching kurra's own drain
  (`shutdown.drainTimeout`), with `deployment.terminationGracePeriodSeconds:
  320` so Kubernetes waits for it. With one Traefik replica on host ports, a
  replacement pod only starts once the old one has exited, so a Traefik
  rollout with downloads in flight takes up to that long. Traefik streams
  responses and ignores kurra's `X-Accel-Buffering` hint (see the chart
  README's "Ingress buffering and timeouts").
- `ingress/hsts-off.yaml` makes Traefik answer `Strict-Transport-Security:
  max-age=0` on every host. kurra sends HSTS whenever its base URL is HTTPS
  and has no switch for it, and a browser that has pinned the host refuses a
  self-signed certificate with no way to click through. `max-age=0` stops new
  pins; a pin the browser already holds (from an earlier visit over a trusted
  certificate) is only cleared once, by hand: in Chrome open
  `chrome://net-internals/#hsts` and delete `kurra.local.kurra.dev` (and
  `local.kurra.dev` if you ever visited it), in Firefox "Forget About This
  Site". Trusting `.work/tls.crt` in your OS or browser avoids the problem
  altogether.

## Settings from your `.env`

`kind-up` reads the `.env` you use for `make run` (the repo's own, or, in a git
worktree, the main checkout's; `KIND_ENV_FILE=path` picks another) and passes
a short allow-list of it to kurra as the Secret `kurra-dev-env`: `KURRA_GITHUB_*`
(sign-in with GitHub), `KURRA_SSO_*` and `KURRA_TELEMETRY`. The rest of that
file is about your host (the base URL, TLS file paths, S3 and tracing
settings) and is deliberately not passed. The file is parsed, not sourced: one
`KEY=VALUE` per line, one pair of surrounding quotes stripped, nothing
expanded, empty values skipped. The names it passed are printed; values never
are. Changing the file and re-running `make kind-up` rolls the pods.

With `KURRA_GITHUB_CLIENT_ID` and `_CLIENT_SECRET` set, "Sign in with GitHub"
works, which gives the cluster a real organization owner (the owner-only
features, like approving a private storage endpoint, need one). A GitHub OAuth
App has a single callback URL, so use a separate app for this cluster, or
switch the URL on your existing one: `https://kurra.local.kurra.dev/oauth/github/callback`.
With `KURRA_GITHUB_ALLOW_SIGNUP=true` a first sign-in creates its own
organization and tenant, which then needs its own bucket (a tenant's storage
is its own setting).

## Getting a token

The bootstrap admin token exists only in the pod that won the first start and
is lost on a rollout. Mint a fresh one from any pod:

```sh
export KUBECONFIG=deploy/kind/.work/kubeconfig
kubectl -n kurra exec deploy/kurra -- /bootstrapreset
kubectl -n kurra exec deploy/kurra -- cat /var/lib/kurra/bootstrap-admin-token
```

## Storage

The bucket is a per-tenant setting, and a bucket belongs to one tenant (kurra
stamps it with a marker and refuses a second tenant). rustfs has two:
`kurra-dev` for the bootstrap tenant and `kurra-org` for the tenant a first
GitHub sign-in creates. Register one with `PUT /api/v1/tenants/{id}/bucket`, or
in the console's Storage screen:

| Field | Value |
|---|---|
| Endpoint | `http://rustfs.kurra-deps.svc.cluster.local:9000` |
| Public endpoint | `https://s3.local.kurra.dev` |
| Bucket | `kurra-dev` or `kurra-org` |
| Region | `us-east-1` |
| Access key / secret | `kurra` / `kurra123` |
| Path-style addressing, allow private endpoint | on |

The public endpoint is the address presigned URLs are signed for, so clients on
your machine can follow a redirect straight to rustfs (`deps/rustfs-ingress.yaml`
publishes it through the ingress on the HTTPS port). It serves the same
self-signed certificate as kurra, so trusting `.work/tls.crt` covers it. kurra
never requests the public endpoint (the test only signs a link, for you to try
from a client network), so nothing in the cluster has to resolve or trust it.
With `KIND_HTTPS_PORT` other than 443 the address needs that port.

The S3 API takes `kurra` / `kurra123` directly too, for example
`AWS_CA_BUNDLE=deploy/kind/.work/tls.crt AWS_ACCESS_KEY_ID=kurra AWS_SECRET_ACCESS_KEY=kurra123 aws --endpoint-url https://s3.local.kurra.dev --region us-east-1 s3 ls`.
