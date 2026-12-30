# Quick start: kurra on Google Cloud (Compute Engine + Cloud SQL + Cloud Storage)

This guide runs the Kurra binary on one Compute Engine VM under systemd, with
its database on Cloud SQL for PostgreSQL and its artifacts in a Cloud Storage
bucket. It ends with npm, pip and Docker pulling through Kurra. It takes about
30 minutes, most of it waiting for Cloud SQL.

For Kubernetes, use the Helm chart instead ([deploy/README.md](../deploy/README.md)).
For AWS, see [aws-quickstart.md](aws-quickstart.md).

```
 clients ──HTTP(S)──▶ VM: Kurra (:8080 API + console, :8443 Docker/OCI)
                          │                 │
                          ▼                 ▼
                Cloud SQL PostgreSQL   Cloud Storage bucket (Kurra acts
                (private IP)            as the bucket's service account)
```

## What you need

| Piece          | Requirement                                                                                                                                                                                                                                                                                                                            |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| VM             | Linux x86_64 or arm64 (this guide uses Debian 12), 2 vCPU / 8 GB RAM (`e2-standard-2`). Boot disk of at least 30 GB: the advisory sync spools up to four archives of up to ~800 MB at once, and cold artifacts are spooled to disk too. Attach a **service account** with the `cloud-platform` scope; Kurra signs in to Google as it. |
| PostgreSQL     | **Cloud SQL for PostgreSQL 16 or later**, Enterprise edition. The `pgcrypto` extension is used (Cloud SQL allows it). Password authentication is required: Kurra takes a fixed connection string and does not use Cloud SQL IAM authentication. Size: 2 vCPU / 8 GB with the advisory sync on (the default). A shared-core tier runs out of CPU during the first sync and every request slows to seconds; it is only usable with the sync off. Storage: 20 GB minimum, 50 GB recommended (the advisory data alone is several GB). |
| Cloud Storage  | One bucket per Kurra tenant, in any location, and one service account per bucket.                                                                                                                                                                                                                                                      |
| Network        | The VM can reach the internet (upstream registries, `osv.dev` data, Google APIs) and Cloud SQL's private IP on 5432. Clients can reach the VM on 8080 (and 8443 for Docker).                                                                                                                                                         |

Shell variables used throughout. Set them where you run the commands:

```sh
export PROJECT=$(gcloud config get-value project)
export REGION=europe-west2
export ZONE=europe-west2-a
export KURRA_SA=kurra-server@$PROJECT.iam.gserviceaccount.com     # Kurra's own identity
export BUCKET_SA=kurra-bucket@$PROJECT.iam.gserviceaccount.com    # the identity that holds the bucket
export BUCKET=kurra-$PROJECT
export KURRA_URL=http://<VM external IP>:8080                       # what clients will use
```

The `gcloud` commands below need project-owner-level permissions; run them
from an admin workstation or Cloud Shell, not as the VM's service account
(which needs no roles of its own, see step 6).

## 1. APIs, service accounts and firewall

```sh
gcloud services enable compute.googleapis.com sqladmin.googleapis.com \
  servicenetworking.googleapis.com iamcredentials.googleapis.com storage.googleapis.com

gcloud iam service-accounts create kurra-server --display-name "Kurra server"
gcloud iam service-accounts create kurra-bucket --display-name "Kurra bucket access"

# clients -> Kurra: restrict to your networks
gcloud compute firewall-rules create kurra-clients --network=default \
  --allow=tcp:8080,tcp:8443 --source-ranges=203.0.113.0/24 --target-tags=kurra
```

Kurra signs in as `kurra-server` and acts as `kurra-bucket` to reach the
bucket. They must be two accounts: Kurra refuses a bucket that names its own
service account.

Kurra writes `KURRA_URL` into the documents it serves (npm tarball links,
PyPI file links). Every client, **including tools run on the VM itself**, must
reach that address. If you test from the VM against its external IP, also
allow the VM's own external IP in the firewall rule. A client that can fetch
the package list but then hangs on every download is the symptom.

## 2. Cloud SQL PostgreSQL

A private IP keeps the database off the internet. It needs private services
access on the VPC, once per network:

```sh
gcloud compute addresses create google-managed-services-default --global \
  --purpose=VPC_PEERING --prefix-length=16 --network=default
gcloud services vpc-peerings connect --service=servicenetworking.googleapis.com \
  --ranges=google-managed-services-default --network=default

gcloud sql instances create kurra --region=$REGION \
  --database-version=POSTGRES_17 --edition=ENTERPRISE --tier=db-custom-2-8192 \
  --storage-size=50 --storage-type=SSD \
  --network=default --no-assign-ip --ssl-mode=ENCRYPTED_ONLY \
  --backup-start-time=03:00

gcloud sql users set-password postgres --instance=kurra --password="$(openssl rand -hex 24 | tee postgres-pass)"
DB_HOST=$(gcloud sql instances describe kurra --format='value(ipAddresses[0].ipAddress)')
gcloud sql instances describe kurra --format='value(serverCaCert.cert)' > server-ca.pem
```

`--edition=ENTERPRISE` matters: PostgreSQL 16 and later default to
Enterprise Plus, which refuses `db-custom` tiers.

## 3. Cloud Storage bucket

```sh
gcloud storage buckets create gs://$BUCKET --location=$REGION \
  --uniform-bucket-level-access --public-access-prevention
cat > lifecycle.json <<'EOF'
{"rule":[{"action":{"type":"AbortIncompleteMultipartUpload"},"condition":{"age":1}}]}
EOF
gcloud storage buckets update gs://$BUCKET --lifecycle-file=lifecycle.json
```

The lifecycle rule cleans up multipart uploads a crash left open. Kurra also
aborts its own every 6 hours, but never writes lifecycle rules itself.

## 4. Create the VM and install the binary

```sh
gcloud compute instances create kurra --zone=$ZONE --machine-type=e2-standard-2 \
  --image-family=debian-12 --image-project=debian-cloud --boot-disk-size=30GB \
  --service-account=$KURRA_SA --scopes=cloud-platform --tags=kurra
gcloud compute scp server-ca.pem kurra:~ --zone=$ZONE
gcloud compute ssh kurra --zone=$ZONE
```

On the VM:

```sh
sudo apt-get update && sudo apt-get install -y postgresql-client jq

VERSION=0.0.2-prerelease
curl -fLO https://github.com/kurra-dev/kurra/releases/download/v$VERSION/kurra_${VERSION}_linux_amd64.tar.gz
curl -fLO https://github.com/kurra-dev/kurra/releases/download/v$VERSION/checksums.txt
sha256sum --ignore-missing -c checksums.txt
tar xzf kurra_${VERSION}_linux_amd64.tar.gz

sudo useradd --system --home-dir /var/lib/kurra --shell /usr/sbin/nologin kurra
sudo install -m 0755 kurra bootstrapreset /usr/local/bin/
sudo install -d -o kurra -g kurra -m 0750 /var/lib/kurra /var/lib/kurra/tmp /var/lib/kurra/spool
sudo install -d -m 0751 /etc/kurra
sudo install -m 0644 ~/server-ca.pem /etc/kurra/cloudsql-ca.pem
```

The archive holds `kurra` (the server) and `bootstrapreset` (mints a new
first-run admin token, see step 5). `kurra` has no `--help` or `version`
subcommand: any argument other than `config` starts the server.

Then create a dedicated owner role and database for Kurra, still on the VM
(set the shell variables from the top of this guide there too):

```sh
DB_PASS=$(openssl rand -hex 24)
PGPASSWORD=<postgres password> psql \
  "host=$DB_HOST user=postgres dbname=postgres sslmode=verify-ca sslrootcert=/etc/kurra/cloudsql-ca.pem" <<SQL
CREATE ROLE kurra LOGIN PASSWORD '$DB_PASS';
GRANT kurra TO postgres;
CREATE DATABASE kurra OWNER kurra;
SQL
```

Cloud SQL's server certificate is issued by a per-instance CA and does not
name the private IP, so use `sslmode=verify-ca` with that CA, in `psql` and in
Kurra's URL alike.

## 5. Configure and start

Settings go in two YAML files: one you can share, one with secrets.
`kurra config example` prints every key with its default.

```sh
sudo tee /etc/kurra/config.yaml >/dev/null <<EOF
version: 1
server:
  addr: ":8080"
  environment: prod
  base_url: $KURRA_URL
bootstrap:
  token_file: /var/lib/kurra/bootstrap-admin-token
gcp:
  service_account: $KURRA_SA
spool:
  dir: /var/lib/kurra/spool
database:
  max_open_conns: 32
registry:
  base_domain: registry.example.com   # *.registry.example.com must resolve to this VM
  listen_addr: ":8443"
EOF

sudo tee /etc/kurra/secret.yaml >/dev/null <<EOF
version: 1
database:
  url: postgres://kurra:$DB_PASS@$DB_HOST:5432/kurra?sslmode=verify-ca&sslrootcert=/etc/kurra/cloudsql-ca.pem
security:
  url_signing_key: $(openssl rand -hex 32)
  credential_encryption_key: $(openssl rand -hex 32)
EOF

sudo chown root:kurra /etc/kurra/config.yaml /etc/kurra/secret.yaml
sudo chmod 0640 /etc/kurra/config.yaml /etc/kurra/secret.yaml
sudo -u kurra kurra config check /etc/kurra/config.yaml /etc/kurra/secret.yaml   # prints "ok: ..."
```

Notes on these values:

- **The two security keys must stay the same forever.** Left unset, each
  start mints random ones and silently breaks every credential stored
  before it. Back up `secret.yaml`.
- **`gcp.service_account`** is Kurra's own account, the one attached to the
  VM. Kurra signs in as it through Application Default Credentials (the VM's
  metadata server); no key file is needed. Left empty, Cloud Storage buckets
  are refused.
- **`bootstrap.token_file`**: the default is `./bootstrap-admin-token`,
  relative to the working directory. Set it explicitly.
- **`spool.dir` and `TMPDIR` (below) must be on disk.** The advisory sync and
  cold downloads both spool to the temp directory by default, and some
  images mount `/tmp` as a RAM-backed tmpfs. Kurra warns at start when either
  is on tmpfs.
- **`database.max_open_conns`**: Kurra opens up to this many request
  connections, plus 12 for advisory ingestion and a few for its job queue.
  Keep the total under the instance's `max_connections`, which Cloud SQL sets
  from the tier's memory (400 for the tier above; shared-core tiers allow
  only a few dozen). Kurra logs a warning at start when it isn't.
- **`registry.*`** turns on the second listener that serves Docker, Helm OCI
  and Terraform registries at `<slug>.<base_domain>`. It needs wildcard DNS.
  Leave the section out if you don't need those ecosystems. For a trial with
  no domain, `<external-ip>.sslip.io` works as the base domain.
- **`server.base_url`** must be the exact address clients use, including the
  scheme and port. Kurra writes it into the package links it serves (npm
  tarballs, PyPI files). A client that fetches the metadata by another address
  (say `localhost`) is still sent to this one for the files, and hangs if it
  can't reach it.

The systemd unit:

```sh
sudo tee /etc/systemd/system/kurra.service >/dev/null <<'EOF'
[Unit]
Description=kurra package registry gateway
Wants=network-online.target
After=network-online.target

[Service]
User=kurra
Group=kurra
WorkingDirectory=/var/lib/kurra
Environment=KURRA_CONFIG_FILE=/etc/kurra/config.yaml,/etc/kurra/secret.yaml
Environment=TMPDIR=/var/lib/kurra/tmp
ExecStart=/usr/local/bin/kurra
Restart=on-failure
RestartSec=5
# shutdown drains downloads for up to ~5.5 min with the defaults
TimeoutStopSec=330
LimitNOFILE=65536
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/kurra

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable --now kurra
curl -s localhost:8080/readyz        # {"status":"ok"}
journalctl -u kurra -f               # JSON logs
```

On first start against an empty database Kurra applies its migrations,
creates the default organization and tenant, and writes a one-time admin
token:

```sh
export TOKEN=$(sudo cat /var/lib/kurra/bootstrap-admin-token)
export TENANT=$(curl -s -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/me | jq -r .tenant.id)
```

The token is for the API and package clients; the web console needs a
sign-in method (step 10). It expires after 24 hours if unused. If it's lost,
mint another one, which revokes the old token. The tool needs the same
config:

```sh
sudo -u kurra env KURRA_CONFIG_FILE=/etc/kurra/config.yaml,/etc/kurra/secret.yaml bootstrapreset
```

The first start also begins syncing OSV advisory data: about 1.3 GB
downloaded and several GB written to Postgres over the first hour or more.
Requests are served meanwhile, but on a small database they are slow until
it finishes. Kurra logs a warning when the import starts, and each ecosystem
it finishes logs `osvingest: bootstrap complete` with how many remain. To
ease the load, set `advisories: {osv: {workers: 1}}` to import one ecosystem
at a time. To leave it off for a trial, add
`advisories: {osv: {sync_enabled: false}}` to `config.yaml`.

## 6. Connect the tenant's bucket

Until a tenant has a bucket, its artifact downloads fail with `424
bucket_not_configured`. Kurra stores no key for a Cloud Storage bucket: it
acts as the bucket's service account (`kurra-bucket`), which Kurra's own
account may impersonate.

Ask Kurra for the setup commands, on the VM. This changes nothing:

```sh
curl -s -X POST localhost:8080/api/v1/tenants/$TENANT/bucket/gcp-setup \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d "{\"bucket\": \"$BUCKET\", \"service_account\": \"$BUCKET_SA\"}" \
  | jq -r '.commands[]'
```

It prints three `gcloud` commands. Run them on your admin workstation or in
Cloud Shell:

1. Let `kurra-server` impersonate `kurra-bucket`
   (`roles/iam.serviceAccountTokenCreator`).
2. Give `kurra-bucket` access to the bucket's objects
   (`roles/storage.objectUser`).
3. Upload `.kurra/claim`, a small file holding the tenant's ID. Only someone
   who can write to the bucket can create it, so it proves the bucket is
   this tenant's.

Then save the bucket, on the VM:

```sh
curl -s -X PUT localhost:8080/api/v1/tenants/$TENANT/bucket \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{
    \"auth_mode\": \"gcp_service_account\",
    \"bucket\": \"$BUCKET\",
    \"service_account\": \"$BUCKET_SA\"
  }"
```

Kurra reads the claim file as `kurra-bucket` and refuses the bucket (`422`)
unless it names this tenant. A Cloud Storage bucket takes only `bucket` and
`service_account`: `region`, the endpoints and the key fields are refused.
IAM grants can take a minute or two to apply. Until they do, the `PUT`
answers `422` with "Kurra's service account can't act as the bucket's
service account": wait and retry.

Leave the grants and the claim file in place: without them Kurra loses
access to the bucket. The full reference is in
[Object storage](storage.md#google-cloud-storage).

### Test it

```sh
curl -s -X POST localhost:8080/api/v1/tenants/$TENANT/bucket/test-connection \
  -H "Authorization: Bearer $TOKEN" | jq '{ok, reason, can_presign}'
# {"ok": true, "reason": null, "can_presign": true}
```

`ok: true` means Kurra read and wrote the bucket (it leaves a
`.kurra/tenant` ownership marker next to the claim file). `can_presign: true`
means registries can redirect downloads to Cloud Storage (step 8).

## 7. Point clients at Kurra

Every tenant starts with mirrors of the public registries. List them, with
their slugs:

```sh
curl -s -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/tenants/$TENANT/registries \
  | jq -r '.data[] | "\(.ecosystem)\t\(.slug)\t\(.upstream_url)"'
```

Each route takes an API token the way its client sends it: most accept a
bearer token or the HTTP Basic password (any username), npm a bearer token
only, Cargo the bare token as the `Authorization` header, and pip (PyPI),
apt, RPM and Alpine the Basic password only. The snippets below use the
right one. The bootstrap token works for a first test; create real, scoped
tokens for teams.

**npm** (`.npmrc`):

```ini
registry=http://kurra.example.com:8080/npm/npmjs/
//kurra.example.com:8080/npm/npmjs/:_authToken=${KURRA_TOKEN}
```

**pip**:

```sh
pip install --index-url "http://kurra:$KURRA_TOKEN@kurra.example.com:8080/pypi/pypi/simple/" requests
```

Over plain HTTP pip ignores the index unless you add `--trusted-host
kurra.example.com` (it then reports "No matching distribution"). Use TLS
instead (step 9).

**Docker** (needs the `registry.*` settings from step 5). The Docker Hub
mirror's slug is `docker-hub-<suffix>`, as listed above:

```sh
echo "$KURRA_TOKEN" | docker login docker-hub-abc123.registry.example.com -u kurra --password-stdin
docker pull docker-hub-abc123.registry.example.com/library/alpine:3.21
```

Docker requires TLS for any host other than `localhost`. Without it, list
the host under `insecure-registries` in `/etc/docker/daemon.json` (testing
only) and include the port (`:8443`).

Each ecosystem's own client setup is under [docs/](.), for example
[docs/npm/README.md](npm/README.md).

## 8. Optional: download straight from Cloud Storage

By default every byte streams through Kurra (delivery mode `proxy`). In
`redirect` mode Kurra answers a request for a large cached artifact with a
`307` to a short-lived signed URL on `storage.googleapis.com`, and the client
downloads from Cloud Storage directly, which takes the transfer off the VM.
Use it when clients can reach `storage.googleapis.com` over HTTPS; keep
`proxy` for build networks that may only reach Kurra.

A Cloud Storage bucket needs no public endpoint: Kurra signs URLs as
`kurra-bucket` through the IAM Credentials API, which the Token Creator grant
from step 6 already allows. Check that clients can reach storage first:

```sh
curl -s -X POST localhost:8080/api/v1/tenants/$TENANT/bucket/test-connection \
  -H "Authorization: Bearer $TOKEN" | jq -r '.probe.curl_command'
```

Kurra never fetches the URL itself: run the printed command from a client
machine, where `200` proves clients can download from Cloud Storage. The URL
is a credential for one small object, so don't paste it anywhere public.

Then switch registries to `redirect`, one at a time:

```sh
REG=$(curl -s -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/tenants/$TENANT/registries \
  | jq -r '.data[] | select(.slug=="npmjs") | .id')
curl -s -X PATCH localhost:8080/api/v1/tenants/$TENANT/registries/$REG \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"settings":{"delivery_mode":"redirect"}}' | jq .delivery
# {"mode":"redirect","source":"registry","effective":"redirect"}
```

Or set `delivery_mode` for every registry of the tenant with `PUT
/api/v1/tenants/$TENANT/settings`. An `effective` of `proxy` comes with a
`reason` (for example, the ecosystem's clients can't follow a redirect).

What redirects, and what still streams:

- Only artifact files (npm tarballs, wheels and sdists, OCI layer blobs, ...)
  of at least `delivery.redirect_min_bytes` (1 MiB).
- Only once cached: the first request for a file streams through Kurra
  while Kurra stores it; later requests redirect.
- Metadata, indexes, manifests and small files always stream, and so does
  everything for Yarn 1, which would send its registry token to storage.

A signed URL is valid for `delivery.presign_ttl` (15 minutes). Each one costs
an IAM Credentials API call, which counts against that API's quota; if
signing fails, the download streams through Kurra instead.

## 9. Before real use

- **TLS.** Put an external Application Load Balancer with a Google-managed
  certificate in front (HTTPS 443 → the VM's port 8080 through an instance
  group, and a second backend or host rule for `*.registry.example.com` →
  8443). Set `server.base_url` to the `https://` address and
  `server.trusted_proxies` to the load balancer's ranges (`35.191.0.0/16`
  and `130.211.0.0/22`), and close 8080/8443 to everything but those ranges.
  Two timeouts matter:
  - The backend service timeout (30 s by default) is how long Kurra may take
    to send a whole response. A large or cold artifact that takes longer is
    cut off mid-download, and the client sees a truncated `200`. Raise it,
    for example `--timeout=3600s`; the change takes a few minutes to reach
    every front end. A slow client is not affected: the load balancer
    buffers the response.
  - The load balancer keeps connections to the VM open for up to 10 minutes,
    longer than Kurra's `server.http.idle_timeout` (2m). Set that to `620s`
    so Kurra doesn't close a connection the load balancer is about to reuse.

  Alternatively Kurra terminates TLS itself with
  `server.tls_cert_file`/`tls_key_file` and
  `registry.tls_cert_file`/`tls_key_file` (the latter covering
  `*.registry.example.com`).
- **Backups.** Cloud SQL automated backups cover the database. Keep
  `secret.yaml` (above all the two security keys) somewhere safe: a restored
  database is useless without them.
- **Upgrades.** Replace `/usr/local/bin/kurra` and run
  `sudo systemctl restart kurra`; migrations run at start. Read the release
  notes first: no upgrade path is guaranteed between pre-releases.
- **Metrics.** `server.metrics_addr: "127.0.0.1:9090"` exposes Prometheus
  metrics and pprof, unauthenticated: bind it privately.

## 10. Sign in to the web console

The bootstrap token works for the API and package clients only. Nobody can
sign in to the console at `$KURRA_URL/dashboard/` until a sign-in method is
configured: GitHub in this build (the enterprise build can use OIDC or SAML
instead). Creating a second tenant also needs this, because only an
organization owner can do that.

1. **Serve Kurra over HTTPS** (step 9). The session cookie is always
   `Secure`, so over plain `http://` the browser drops it and sign-in loops
   back to the sign-in page. Kurra warns about this at start. For a quick
   look without TLS, tunnel to the VM
   (`gcloud compute ssh kurra --zone=$ZONE -- -L 8080:localhost:8080`) and set
   `server.base_url: http://localhost:8080`. Package clients on other hosts
   can't use that address, so switch it back afterwards.
2. **Register a GitHub OAuth App** (Settings → Developer settings → OAuth
   Apps) with callback URL `<server.base_url>/oauth/github/callback`. GitHub
   redirects the browser rather than calling Kurra, so a private address
   works. Full details: [docs/oidc/github/README.md](oidc/github/README.md).
3. **Configure it** and restart:

   ```yaml
   # config.yaml
   auth:
     mode: github
     github:
       client_id: <client id>
   ```

   ```yaml
   # secret.yaml
   auth:
     github:
       client_secret: <client secret>
   ```

4. **Sign in yourself first.** While the organization has no owner, the
   first account to sign in becomes its owner and an admin of the default
   tenant. Others join by invitation or by the `auth.github.join.*` rules.

## Troubleshooting

| Symptom                                                         | Cause                                                                                                                                                         |
| --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `connect database: dial tcp 127.0.0.1:5432`                     | No config was read: `KURRA_CONFIG_FILE` isn't set (for example running `bootstrapreset` or `kurra` by hand).                                                  |
| `server certificate for "...sql.goog" ... does not match host name` | The URL uses `sslmode=verify-full`: use `verify-ca`.                                                                                                     |
| `certificate verify failed`                                     | `sslrootcert=/etc/kurra/cloudsql-ca.pem` is missing from the URL.                                                                                              |
| `gcloud sql instances create` refuses the tier                  | `--edition=ENTERPRISE` is missing: PostgreSQL 16+ default to Enterprise Plus, which takes only its own tiers.                                                  |
| Clients get metadata but hang on downloads                      | `server.base_url` isn't reachable from the client (firewall rule, or the VM testing against its own external IP).                                             |
| Every request takes seconds                                     | The database is CPU-starved, typically a shared-core tier during the first advisory sync. Use a larger tier or turn the sync off.                             |
| Console shows "Sign-in isn't set up"                            | No `auth.mode` is configured (step 10).                                                                                                                        |
| Console sign-in returns to the sign-in page                     | `server.base_url` is plain `http://` on an address other than `localhost`, so the browser drops the session cookie (step 10).                                |
| `424 bucket_not_configured`                                     | The tenant has no bucket yet (step 6).                                                                                                                         |
| "this deployment has no Google service account configured"      | `gcp.service_account` isn't set in `config.yaml`.                                                                                                              |
| "This deployment has no Google credentials to sign in with."    | Kurra found no Application Default Credentials: the VM has no service account attached.                                                                        |
| The bucket `PUT` says Kurra's account can't act as the service account | The Token Creator grant from the setup commands is missing or hasn't applied yet (wait a minute or two).                                                |
| The bucket `PUT` refuses the bucket with `422`                  | The claim file is missing or names another tenant: run the setup commands from step 6 for this tenant.                                                        |
| Access denied from Google APIs even with the grants in place    | The VM was created without the `cloud-platform` scope. Stop it and set `--scopes=cloud-platform` with `gcloud compute instances set-service-account`.         |
| Downloads never redirect                                        | The file is under 1 MiB, or it is a first (cold) request. Check the registry's `delivery.effective` and `reason`.                                            |
| Large downloads end early with a truncated file behind the load balancer | The backend service timeout is still the default 30 s (step 9).                                                                                       |
