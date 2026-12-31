# The dev stack: kurra in kind

The local dev stack runs the Helm chart (`deploy/helm/kurra`) against a real
Kubernetes in a local [kind](https://kind.sigs.k8s.io) cluster, so the chart,
the probes, the ingress and the hostname-addressed registry listener are
exercised, not just rendered (`make helm-lint`). The image is built from this
working tree. CI's functional job runs the same stack.

```sh
make dev-up       # the cluster, Traefik, Postgres, rustfs, Valkey and a working kurra (a few minutes the first time)
make setup-dev    # trust its certificate (macOS keychain), once
make dev-status   # pods, ingress, and whether kurra answers through it
make dev-logs     # kurra's log (SVC=traefik|postgres|rustfs|valkey, N=lines)
make dev-token    # mint the dev admin token again (.dev-admin-token; dev-up does it)
make db-reset     # an empty database, and kurra bootstrapped again on it
make dev-down     # delete the cluster, deploy/kind/.work and its .dev-admin-token
make dev-deps     # the dependencies alone, for `make run` and `make test-full`
```

## Prerequisites

`docker`, `kind`, `kubectl`, `helm`, `openssl`, `curl` and `jq` on your PATH,
and the host ports below free. Nothing else: the script keeps its own
kubeconfig and helm state under `deploy/kind/.work`, so your `~/.kube/config`
and helm repositories are never touched.

## What it sets up

| Piece | Where | Notes |
|---|---|---|
| kind cluster `kurra-kind` | `kind-config.yaml` | one node; host ports 80, 443 (ingress), 5432, 9000, 6379 (dependencies) |
| Traefik | `ingress/traefik-values.yaml` | pinned chart version in `kind.sh` |
| Postgres, rustfs, Valkey, the `kurra-dev` and `kurra-org` buckets | `deps/` | the chart's bundled Postgres and rustfs are switched off (`values.yaml`), so kurra reaches these as external services; published on the node's ports too, which is where `make run` and `make test-full` find them (the root Makefile's `DEV_*` defaults) |
| kurra | `values.yaml` | 2 replicas, image `kurra:kind` loaded into the cluster |
| TLS certificate, keys, admin token | `.work/` | self-signed for `kurra.local.kurra.dev` and `*.local.kurra.dev` |
| The bootstrap tenant's bucket | registered by `kind.sh` | `kurra-dev` on rustfs, with presigned URLs at `https://s3.local.kurra.dev` |

`*.local.kurra.dev` is public DNS for `127.0.0.1`, so `https://kurra.local.kurra.dev`
and hostname-addressed registries such as `https://<slug>.local.kurra.dev`
reach the cluster with no `/etc/hosts` change. `make setup-dev` trusts
`.work/tls.crt`; without that, pass it to curl:

```sh
curl --cacert deploy/kind/.work/tls.crt https://kurra.local.kurra.dev/healthz
```

Containers on the `kind` docker network reach the same URLs on port 443 of the
node's address (`--add-host kurra.local.kurra.dev:<node ip>`), which is how
`tests/scripts/lib.sh`'s `real_client` runs the functional suite's client
images.

## Variables

| Variable | Default | |
|---|---|---|
| `KIND_REPLICAS` | `2` | kurra replicas |
| `KIND_BUILD` | `1` | set empty to reuse the existing `kurra:kind` image instead of building (CI loads the image it already built) |
| `KIND_HTTP_PORT`, `KIND_HTTPS_PORT` | `80`, `443` | host ports for the ingress; another HTTPS port suits clients on the host only, because the base URL then carries the port |
| `KIND_PG_PORT`, `KIND_S3_PORT`, `KIND_VALKEY_PORT` | `5432`, `9000`, `6379` | host ports for the dependencies |
| `KIND_CLUSTER` | `kurra-kind` | cluster name; another name keeps its state in `.work-<name>` |
| `KIND_ENV_FILE` | `.env` | the `.env` whose GitHub/SSO/telemetry settings are passed on |
| `KIND_OSV_SYNC` | empty | `1` turns the OSV advisory sync on and raises kurra's memory limit to 1.5 GiB for its first import |
| `KIND_GCP_SERVICE_ACCOUNT`, `KIND_GCP_CREDENTIALS` | empty | kurra's own Google service account and a credentials file for it; together they turn on Google Cloud Storage buckets (see below) |

### Google Cloud Storage buckets

A real deployment signs kurra in to Google without a key (GKE Workload Identity, or a Workload Identity Federation
file; see [docs/storage.md](../../docs/storage.md#google-cloud-storage)). kind has neither, so the stack takes a
credentials file for kurra's own service account. Tenants still use no key: kurra impersonates their service accounts.

The file can be your own gcloud login acting as kurra's service account, which needs no service account key (new Google
Cloud organizations refuse keys by default, `constraints/iam.disableServiceAccountKeyCreation`):

```sh
gcloud services enable storage.googleapis.com iamcredentials.googleapis.com
gcloud iam service-accounts create kurra-dev
gcloud iam service-accounts add-iam-policy-binding kurra-dev@PROJECT.iam.gserviceaccount.com \
  --member=user:YOU@EXAMPLE.COM --role=roles/iam.serviceAccountTokenCreator
# Writes ~/.config/gcloud/application_default_credentials.json, replacing your own; run a plain
# `gcloud auth application-default login` afterwards to put yours back.
gcloud auth application-default login --impersonate-service-account=kurra-dev@PROJECT.iam.gserviceaccount.com
cp ~/.config/gcloud/application_default_credentials.json deploy/kind/.work/gcp-credentials.json
make dev-up EDITION=enterprise KIND_IDP=oidc \
  KIND_GCP_SERVICE_ACCOUNT=kurra-dev@PROJECT.iam.gserviceaccount.com \
  KIND_GCP_CREDENTIALS=deploy/kind/.work/gcp-credentials.json
```

A service account key file for `kurra-dev` works too, where keys are allowed. The file lands in Secret `kurra-gcp`; a
`dev-up` without the two variables deletes it and turns the mode off. The file holds your gcloud refresh token: it lives
only in `.work` and the cluster, and `gcloud auth application-default revoke` ends it. The bootstrap tenant already
holds content on rustfs and can't move buckets, so try GCS on a second tenant.

A second stack beside the first needs every port changed, for example
`KIND_CLUSTER=two KIND_HTTP_PORT=8080 KIND_HTTPS_PORT=8443 KIND_PG_PORT=15432 KIND_S3_PORT=19000 KIND_VALKEY_PORT=16379 make dev-up`;
the functional suite then takes the same `KIND_CLUSTER` and `KIND_HTTPS_PORT`
to find it.

Re-running `make dev-up` rebuilds, reloads and upgrades the release; the
image id is a pod annotation, so a rebuilt image rolls the pods.
`make dev-up EDITION=enterprise` mints a fully-featured dev license
(`deploy/dev-license`, see `enterprise/make`), builds `enterprise/cmd/kurra`
with that key compiled in as `kurra:kind-enterprise`, and runs it with the
license (Secret `kurra-license`) and the stack's Valkey; plain `make dev-up`
puts the OSS build back on the same database. saas runs as a local process
(`make run EDITION=saas`) against `make dev-deps`.

## Notes on the values

- `configFile.security.allow_private_upstreams` is on. A headless cluster has no organization
  owner (that needs a GitHub or SSO sign-in), and only an owner can approve a
  private bucket endpoint, so this lets the admin token register the
  in-cluster rustfs. Do not copy it to a real deployment.
- `registryListener.port` is `8443`, not the chart default of 443. Traefik
  treats a Service port of 443 as HTTPS and would speak TLS to the plain-HTTP
  listener, which answers 500.
- The OSV sync is off so the stack comes up in minutes; the EPSS and KEV
  syncs, a few MB each, stay on. `KIND_OSV_SYNC=1` turns the OSV sync on;
  its first import downloads several GB (more again with the enterprise
  build's image families) and takes a while to fill the database.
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

`dev-up` reads the `.env` you use for `make run` (the repo's own, or, in a git
worktree, the main checkout's; `KIND_ENV_FILE=path` picks another) and passes
a short allow-list of it to kurra as the Secret `kurra-dev-env`: `KURRA_GITHUB_*`
(sign-in with GitHub), `KURRA_SSO_*` and `KURRA_TELEMETRY`. The rest of that
file is about your host (the base URL, TLS file paths, S3 and tracing
settings) and is deliberately not passed. The file is parsed, not sourced: one
`KEY=VALUE` per line, one pair of surrounding quotes stripped, nothing
expanded, empty values skipped. The names it passed are printed; values never
are. Changing the file and re-running `make dev-up` rolls the pods.

With `KURRA_GITHUB_CLIENT_ID` and `_CLIENT_SECRET` set, "Sign in with GitHub"
works, which gives the cluster a real organization owner (the owner-only
features, like approving a private storage endpoint, need one). A GitHub OAuth
App has a single callback URL, so use a separate app for this cluster, or
switch the URL on your existing one: `https://kurra.local.kurra.dev/oauth/github/callback`.
The cluster runs one organization. The first GitHub account to sign in after
a fresh `make dev-up` becomes its owner. After that an account signs in only
with an invite or when a `KURRA_GITHUB_JOIN_*` rule admits it
(`KURRA_GITHUB_ALLOW_SIGNUP` is ignored outside SaaS).

## The admin token

`make dev-up` mints a 24-hour admin token for the bootstrap tenant (through
`/bootstrapreset` in a pod) and writes it to `.dev-admin-token` at the repo
root, which the functional suite reads; `make dev-token` mints another when
it has expired. The one kurra itself writes on first start lives in the pod
that won the start and is lost on a rollout.

## Storage

The bucket is a per-tenant setting, and a bucket belongs to one tenant (kurra
stamps it with a marker and refuses a second tenant). rustfs has two:
`kurra-dev`, which `make dev-up` registers for the bootstrap tenant, and
`kurra-org` for the tenant a first GitHub sign-in creates. Register that one
with `PUT /api/v1/tenants/{id}/bucket`, or in the console's Storage screen:

| Field | Value |
|---|---|
| Endpoint | `http://rustfs.kurra-deps.svc.cluster.local:9000` |
| Public endpoint | `https://s3.local.kurra.dev` |
| Bucket | `kurra-org` |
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
`AWS_CA_BUNDLE=deploy/kind/.work/tls.crt AWS_ACCESS_KEY_ID=kurra AWS_SECRET_ACCESS_KEY=kurra123 aws --endpoint-url https://s3.local.kurra.dev --region us-east-1 s3 ls`,
and `make run` reaches rustfs on `localhost:9000`.

## Extending the stack

An edition can add to the stack through the extension hook described at the
top of `kind.sh`.
