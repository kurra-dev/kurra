# Quick start: kurra on AWS (EC2 + RDS + S3)

This guide runs the Kurra binary on one EC2 instance under systemd, with its
database on Amazon RDS for PostgreSQL and its artifacts in an S3 bucket. It
ends with npm, pip and Docker pulling through kurra. This quick start guide will take about 30 minutes,
most of it waiting for RDS.

For Kubernetes, use the Helm chart instead ([deploy/README.md](../deploy/README.md)).

```
 clients ──HTTP(S)──▶ EC2: Kurra (:8080 API + console, :8443 Docker/OCI)
                          │                 │
                          ▼                 ▼
                RDS PostgreSQL         S3 bucket (via sts:AssumeRole,
                (private subnet)        or an access key)
```

## What you need

| Piece        | Requirement                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| ------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| EC2 instance | Linux x86_64 or arm64 (this guide uses Amazon Linux 2023), 2 vCPU / 8 GB RAM. Root volume of at least 30 GB: the advisory sync spools up to four archives of up to ~800 MB at once, and cold artifacts are spooled to disk too. Attach an **IAM instance profile** (role); Kurra uses it to reach S3.                                                                                                                                                                                                                                                                                  |
| PostgreSQL   | **RDS for PostgreSQL 16 or later**. The `pgcrypto` extension is used (RDS allows it). Password authentication is required. **Aurora "express" clusters that only accept IAM authentication do not work**: Kurra takes a fixed connection string and does not mint IAM auth tokens. Size: `db.t4g.medium` or larger with the advisory sync on (the default). A `db.t4g.micro` runs out of CPU credits during the first sync and every request slows to seconds; it is only usable with the sync off. Storage: 20 GB minimum, 50 GB recommended (the advisory data alone is several GB). |
| S3           | One bucket per Kurra tenant, in any region.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| Network      | The instance can reach the internet (upstream registries, `osv.dev` data, STS, S3) and RDS on 5432. Clients can reach the instance on 8080 (and 8443 for Docker).                                                                                                                                                                                                                                                                                                                                                                                                                      |

**On an AWS free-plan account,** RDS refuses any class above micro (`FreeTierRestrictionError`
for `db.t4g.small`). A micro is too small for the advisory sync, so turn the sync off (step 5).
Alternatively, set `advisories.osv.workers: 1` and accept slow requests for the first hours.

Shell variables used throughout. Set them on the instance:

```sh
export AWS_REGION=eu-west-2
export ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
export KURRA_ROLE=kurra-server              # the EC2 instance profile's role name
export BUCKET=kurra-$ACCOUNT_ID-$AWS_REGION
export KURRA_URL=http://<instance public DNS or IP>:8080   # what clients will use
```

The AWS commands below need IAM, S3, RDS and EC2 permissions; run them from
an admin workstation or CloudShell, not with the instance's own role (which
needs no permissions of its own, see step 6).

## 1. Security groups

```sh
VPC_ID=<the instance's VPC>
APP_SG=<the instance's security group>

DB_SG=$(aws ec2 create-security-group --group-name kurra-db \
  --description "Kurra Postgres" --vpc-id $VPC_ID --query GroupId --output text)
aws ec2 authorize-security-group-ingress --group-id $DB_SG \
  --protocol tcp --port 5432 --source-group $APP_SG

# clients -> Kurra: restrict to your networks
aws ec2 authorize-security-group-ingress --group-id $APP_SG --ip-permissions \
  'IpProtocol=tcp,FromPort=8080,ToPort=8080,IpRanges=[{CidrIp=203.0.113.0/24}]' \
  'IpProtocol=tcp,FromPort=8443,ToPort=8443,IpRanges=[{CidrIp=203.0.113.0/24}]'
```

Kurra writes `KURRA_URL` into the documents it serves (npm tarball links,
PyPI file links). Every client, **including tools run on the instance
itself**, must reach that address. If you test from the instance against its
public IP, also allow the instance's own public IP (the traffic hairpins
through the internet gateway). A client that can fetch the package list but
then hangs on every download is the symptom.

## 2. RDS PostgreSQL

```sh
aws rds create-db-subnet-group --db-subnet-group-name kurra \
  --db-subnet-group-description kurra --subnet-ids <two or more subnet ids>

aws rds create-db-instance --db-instance-identifier kurra \
  --engine postgres --engine-version 17.9 \
  --db-instance-class db.t4g.medium --allocated-storage 50 --storage-type gp3 \
  --storage-encrypted --no-publicly-accessible \
  --master-username kurra_admin --master-user-password "$(openssl rand -hex 24 | tee master-pass)" \
  --db-name kurra --db-subnet-group-name kurra --vpc-security-group-ids $DB_SG \
  --backup-retention-period 7

aws rds wait db-instance-available --db-instance-identifier kurra
DB_HOST=$(aws rds describe-db-instances --db-instance-identifier kurra \
  --query 'DBInstances[0].Endpoint.Address' --output text)
```

On the instance, install a client and the RDS CA bundle, then create a
dedicated owner role for Kurra:

```sh
sudo dnf install -y postgresql17
sudo install -d -m 0751 /etc/kurra
sudo curl -fsSo /etc/kurra/rds-ca.pem https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem

DB_PASS=$(openssl rand -hex 24)
PGPASSWORD=<master password> psql \
  "host=$DB_HOST user=kurra_admin dbname=kurra sslmode=verify-full sslrootcert=/etc/kurra/rds-ca.pem" <<SQL
CREATE ROLE kurra LOGIN PASSWORD '$DB_PASS';
GRANT kurra TO kurra_admin;
ALTER DATABASE kurra OWNER TO kurra;
ALTER SCHEMA public OWNER TO kurra;
SQL
```

The RDS CA is not in the system trust store, so `sslmode=verify-full` needs
`sslrootcert` pointing at the bundle, in `psql` and in Kurra's URL alike.

## 3. S3 bucket

```sh
aws s3api create-bucket --bucket $BUCKET \
  --create-bucket-configuration LocationConstraint=$AWS_REGION
aws s3api put-public-access-block --bucket $BUCKET --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
aws s3api put-bucket-lifecycle-configuration --bucket $BUCKET --lifecycle-configuration \
  '{"Rules":[{"ID":"abort-incomplete-uploads","Status":"Enabled","Filter":{},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":1}}]}'
```

The lifecycle rule cleans up multipart uploads a crash left open. Kurra also
aborts its own every 6 hours, but never writes lifecycle rules itself.

## 4. Install the binary

```sh
VERSION=0.0.1-prerelease
curl -fLO https://github.com/kurra-dev/kurra/releases/download/v$VERSION/kurra_${VERSION}_linux_amd64.tar.gz
curl -fLO https://github.com/kurra-dev/kurra/releases/download/v$VERSION/checksums.txt
sha256sum --ignore-missing -c checksums.txt
tar xzf kurra_${VERSION}_linux_amd64.tar.gz

sudo useradd --system --home-dir /var/lib/kurra --shell /sbin/nologin kurra
sudo install -m 0755 kurra bootstrapreset /usr/local/bin/
sudo install -d -o kurra -g kurra -m 0750 /var/lib/kurra /var/lib/kurra/tmp /var/lib/kurra/spool
```

The archive holds `kurra` (the server) and `bootstrapreset` (mints a new
first-run admin token, see step 5). `kurra` has no `--help` or `version`
subcommand: any argument other than `config` starts the server.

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
aws:
  region: $AWS_REGION
  assumer_role_arn: arn:aws:iam::$ACCOUNT_ID:role/$KURRA_ROLE
spool:
  dir: /var/lib/kurra/spool
database:
  max_open_conns: 32
registry:
  base_domain: registry.example.com   # *.registry.example.com must resolve to this instance
  listen_addr: ":8443"
EOF

sudo tee /etc/kurra/secret.yaml >/dev/null <<EOF
version: 1
database:
  url: postgres://kurra:$DB_PASS@$DB_HOST:5432/kurra?sslmode=verify-full&sslrootcert=/etc/kurra/rds-ca.pem
security:
  url_signing_key: $(openssl rand -hex 32)
  credential_encryption_key: $(openssl rand -hex 32)
EOF

sudo chown root:kurra /etc/kurra/*.yaml && sudo chmod 0640 /etc/kurra/*.yaml
sudo -u kurra kurra config check /etc/kurra/config.yaml /etc/kurra/secret.yaml   # prints "ok: ..."
```

Notes on these values:

- **The two security keys must stay the same forever.** Left unset, each
  start mints random ones and silently breaks every credential stored
  before it. Back up `secret.yaml`.
- **`bootstrap.token_file`**: the default is `./bootstrap-admin-token`,
  relative to the working directory. Set it explicitly.
- **`spool.dir` and `TMPDIR` (below) must be on disk.** On Amazon Linux 2023
  `/tmp` is a RAM-backed tmpfs, and the advisory sync and cold downloads
  both spool to the temp directory by default. Kurra warns at start when
  either is on tmpfs.
- **`database.max_open_conns`**: Kurra opens up to this many request
  connections, plus 12 for advisory ingestion and a few for its job queue.
  The default of 64 is more than a small RDS class allows (a
  `db.t4g.micro` has `max_connections` 79). Keep the total under the
  instance's `max_connections`; Kurra logs a warning at start when it
  isn't.
- **`registry.*`** turns on the second listener that serves Docker, Helm OCI
  and Terraform registries at `<slug>.<base_domain>`. It needs wildcard DNS.
  Leave the section out if you don't need those ecosystems. For a trial with
  no domain, `<public-ip>.sslip.io` works as the base domain.
- **`server.base_url`** must be the exact address clients use, including the
  scheme and port. Kurra writes it into the package links it serves (npm
  tarballs, PyPI files). A client that fetches the metadata by another address
  (say `localhost`) is still sent to this one for the files, and hangs if it
  can't reach it. That includes tools on the instance itself: traffic to its
  own public IP goes out through the internet gateway and back, so the
  security group must allow that IP too.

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
sign-in method (step 10). It expires after 24 hours if unused. If it's lost, mint another one,
which revokes the old token. The tool needs the same config:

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
bucket_not_configured`. There are two ways for Kurra to authenticate. A
bucket that starts with an access key can move to a role later, content and
all ([Object storage](storage.md#aws-s3)).

### Recommended: assume a role (no stored secret)

Kurra uses the instance profile to call `sts:AssumeRole` into a bucket role,
with an external ID it generates. Create the role with a placeholder trust
policy, register it, then replace the policies with the ones Kurra returns:

```sh
aws iam create-role --role-name kurra-bucket --assume-role-policy-document "{
  \"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",
  \"Principal\":{\"AWS\":\"arn:aws:iam::$ACCOUNT_ID:role/$KURRA_ROLE\"},
  \"Action\":\"sts:AssumeRole\",\"Condition\":{\"StringEquals\":{\"sts:ExternalId\":\"placeholder\"}}}]}"

curl -s -X PUT localhost:8080/api/v1/tenants/$TENANT/bucket \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{
    \"auth_mode\": \"assume_role\",
    \"bucket\": \"$BUCKET\",
    \"region\": \"$AWS_REGION\",
    \"role_arn\": \"arn:aws:iam::$ACCOUNT_ID:role/kurra-bucket\"
  }" > bucket.json

jq -r .trust_policy  bucket.json > trust.json
jq -r .bucket_policy bucket.json > bucket-policy.json
aws iam update-assume-role-policy --role-name kurra-bucket --policy-document file://trust.json
aws s3api put-bucket-policy --bucket $BUCKET --policy file://bucket-policy.json
```

The bucket policy grants the role what Kurra needs. Neither the bucket role
nor the instance role needs an identity policy of its own, because the
same-account trust policy names the instance role. If the bucket uses
SSE-KMS with a customer key, also grant the bucket role `kms:Decrypt` and
`kms:GenerateDataKey` on the key.

### Alternative: an access key

```sh
aws iam create-user --user-name kurra-s3
aws iam put-user-policy --user-name kurra-s3 --policy-name kurra-bucket --policy-document "{
 \"Version\":\"2012-10-17\",\"Statement\":[
  {\"Effect\":\"Allow\",\"Action\":[\"s3:ListBucket\",\"s3:ListBucketMultipartUploads\"],\"Resource\":\"arn:aws:s3:::$BUCKET\"},
  {\"Effect\":\"Allow\",\"Action\":[\"s3:GetObject\",\"s3:PutObject\",\"s3:DeleteObject\",\"s3:AbortMultipartUpload\"],\"Resource\":\"arn:aws:s3:::$BUCKET/*\"}]}"
read AK SK < <(aws iam create-access-key --user-name kurra-s3 \
  --query 'AccessKey.[AccessKeyId,SecretAccessKey]' --output text)

curl -s -X PUT localhost:8080/api/v1/tenants/$TENANT/bucket \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{
    \"auth_mode\": \"static\", \"bucket\": \"$BUCKET\", \"region\": \"$AWS_REGION\",
    \"access_key_id\": \"$AK\", \"secret_access_key\": \"$SK\"
  }"
```

Kurra stores the secret encrypted with `credential_encryption_key`.

### Test it

```sh
curl -s -X POST localhost:8080/api/v1/tenants/$TENANT/bucket/test-connection \
  -H "Authorization: Bearer $TOKEN"
# {"ok":true,"can_presign":false,"public_endpoint":{"status":"cannot_presign",...}}
```

`ok: true` means Kurra read and wrote the bucket (it leaves a
`.kurra/tenant` ownership marker). `cannot_presign` is expected: downloads
stream through Kurra unless you set a `public_endpoint` and switch a
registry to redirect delivery (step 8).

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
apt, RPM and Alpine the Basic password only. The
snippets below use the right one. The bootstrap token works for a first
test; create real, scoped tokens for teams.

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

## 8. Optional: download straight from S3

By default every byte streams through Kurra (delivery mode `proxy`). In
`redirect` mode Kurra answers a request for a large cached artifact with a
`307` to a short-lived presigned S3 URL, and the client downloads from S3
directly, which takes the transfer off the instance. Use it when clients can
reach S3 over HTTPS; keep `proxy` for build networks that may only reach
Kurra.

Give the bucket a public endpoint. A `PUT` replaces the whole configuration,
so resend every field; the public endpoint can be changed even after the
tenant has content, and the external ID is kept:

```sh
curl -s -X PUT localhost:8080/api/v1/tenants/$TENANT/bucket \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{
    \"auth_mode\": \"assume_role\",
    \"bucket\": \"$BUCKET\",
    \"region\": \"$AWS_REGION\",
    \"role_arn\": \"arn:aws:iam::$ACCOUNT_ID:role/kurra-bucket\",
    \"public_endpoint\": \"https://s3.$AWS_REGION.amazonaws.com\"
  }" | jq '{public_endpoint, can_presign}'      # can_presign: true

curl -s -X POST localhost:8080/api/v1/tenants/$TENANT/bucket/test-connection \
  -H "Authorization: Bearer $TOKEN" | jq -r '.public_endpoint.status, .public_endpoint.curl_command'
```

The status should be `signed`. Kurra never fetches the URL itself: run the
printed `curl_command` from a client machine, where `200` proves clients can
download from S3. The URL is a credential for one small object, so don't
paste it anywhere public.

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
`reason` (no public endpoint, or the ecosystem's clients can't follow a
redirect).

What redirects, and what still streams:

- Only artifact files (npm tarballs, wheels and sdists, OCI layer blobs, ...)
  of at least `delivery.redirect_min_bytes` (1 MiB).
- Only once cached: the first request for a file streams through Kurra
  while Kurra stores it; later requests redirect.
- Metadata, indexes, manifests and small files always stream, and so does
  everything for Yarn 1, which would send its registry token to S3.

A presigned URL is valid for `delivery.presign_ttl` (15 minutes; at most 45
minutes for a bucket reached through an assumed role, whose session lasts an
hour). To bound what a leaked URL can do, add a deny on signature age to the
bucket policy, merged into the statements Kurra generated:

```sh
aws s3api get-bucket-policy --bucket $BUCKET --query Policy --output text \
| jq --arg b "$BUCKET" '.Statement += [{
    "Sid": "LimitPresignedUrlAge", "Effect": "Deny", "Principal": "*",
    "Action": "s3:GetObject", "Resource": "arn:aws:s3:::\($b)/*",
    "Condition": {"NumericGreaterThan": {"s3:signatureAge": 900000}}}]' > policy.json
aws s3api put-bucket-policy --bucket $BUCKET --policy file://policy.json
```

`s3:signatureAge` is in milliseconds; keep it at least the presign TTL. An
`aws:SourceIp` or `aws:SourceVpce` condition must allow your clients, not
only Kurra, since they are the ones fetching from S3.

Go module clients forward their Kurra `Authorization` header to a redirect
target on the same host or below it, and S3 refuses a request with two kinds
of authentication. The regional S3 endpoint is never under Kurra's host, so
this only matters if you put S3 behind a custom domain: keep it beside
Kurra's host (`s3.example.com` for `kurra.example.com`), not under it.

## 9. Before real use

- **TLS.** Put an Application Load Balancer with an ACM certificate in
  front (HTTPS 443 → instance 8080, and a second listener or host rule for
  `*.registry.example.com` → 8443), set `server.base_url` to the `https://`
  address and `server.trusted_proxies` to the VPC CIDR, and close 8080/8443
  to everything but the load balancer. Keep the ALB idle timeout below
  Kurra's `server.http.idle_timeout` (2m). Alternatively Kurra terminates TLS
  itself with `server.tls_cert_file`/`tls_key_file` and
  `registry.tls_cert_file`/`tls_key_file` (the latter covering
  `*.registry.example.com`).
- **Backups.** RDS automated backups cover the database. Keep `secret.yaml`
  (above all the two security keys) somewhere safe: a restored database is
  useless without them.
- **Upgrades.** Replace `/usr/local/bin/kurra` and `systemctl restart
Kurra`; migrations run at start. Read the release notes first: no upgrade
  path is guaranteed between pre-releases.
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
   look without TLS, tunnel to the instance
   (`ssh -L 8080:localhost:8080 ec2-user@<instance>`) and set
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

| Symptom                                                                         | Cause                                                                                                                                                                  |
| ------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `connect database: dial tcp 127.0.0.1:5432`                                     | No config was read: `KURRA_CONFIG_FILE` isn't set (for example running `bootstrapreset` or `kurra` by hand).                                                           |
| `SSL error: certificate verify failed`                                          | `sslrootcert=/etc/kurra/rds-ca.pem` missing from the URL.                                                                                                              |
| `PAM authentication failed`                                                     | An Aurora cluster that accepts IAM authentication only; use a password-authenticated RDS instance.                                                                     |
| Clients get metadata but hang on downloads                                      | `server.base_url` isn't reachable from the client (security group, or the instance testing against its own public IP).                                                 |
| Every request takes seconds                                                     | The database is CPU-starved, typically a burstable class during the first advisory sync (`CPUCreditBalance` 0 in CloudWatch). Use a larger class or turn the sync off. |
| Console shows "Sign-in isn't set up"                                            | No `auth.mode` is configured (step 10).                                                                                                                                |
| Console sign-in returns to the sign-in page                                     | `server.base_url` is plain `http://` on an address other than `localhost`, so the browser drops the session cookie (step 10).                                         |
| `424 bucket_not_configured`                                                     | The tenant has no bucket yet (step 6).                                                                                                                                 |
| `409` switching a bucket from `static` to `assume_role`                         | The tenant has content and Kurra couldn't read the bucket through the role. Apply the policies from `POST .../bucket/assume-role-policies` first, then retry.          |
| `assume_role` refused with "this deployment has no AWS assumer role configured" | `aws.assumer_role_arn` isn't set.                                                                                                                                      |
| Test connection fails with `AccessDenied`                                       | The trust policy or bucket policy from the `PUT` response wasn't applied, or IAM hasn't propagated yet (wait ~10 s).                                                   |
| Downloads never redirect                                                        | The bucket has no `public_endpoint`, the file is under 1 MiB, or it is a first (cold) request. Check the registry's `delivery.effective` and `reason`.                 |
| `403 AccessDenied` from S3 on a redirect                                        | A bucket policy condition (signature age, source IP, VPC endpoint) refuses the client.                                                                                  |
| `SignatureDoesNotMatch` from S3 on a redirect                                   | A proxy between the client and S3 rewrote the URL's query string or `Host` header.                                                                                      |
