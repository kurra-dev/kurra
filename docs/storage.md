# Object storage

kurra has no storage of its own and starts without any. **Every tenant configures its own bucket** before
its registries can serve files: until it does, every request for that tenant that reads or writes a stored file (an
artifact download, a publish, a hosted read) answers `424` with code `bucket_not_configured` and the message "this
tenant has no storage configured; an admin must configure object storage". Metadata a mirror proxies live without
storing it, such as an npm package document, still answers `200`, so a client can resolve versions and then fail on
the download. There is no shared bucket to fall back to.

Three backends are supported: **AWS S3**, self-hosted **RustFS**, and **Google Cloud Storage**. Other S3-compatible
stores will probably work through the same code, but are not claimed.

## A bucket's two addresses

- **endpoint**: where kurra connects to read and write objects. Blank means AWS's regional endpoint.
- **public endpoint** (optional): the address presigned URLs are signed for, which clients use when a registry's
  [delivery mode](delivery-mode.md) is `redirect`. Blank means kurra never presigns for the bucket: every download
  streams through kurra, whatever the delivery mode. On AWS, set it to the regional endpoint
  (`https://s3.<region>.amazonaws.com`) or a VPC endpoint to allow redirects.

They differ when clients reach storage at a different address than kurra does: kurra and RustFS both run in a
Kubernetes cluster and kurra uses the in-cluster service name, while clients come in through an ingress. The public
endpoint must:

- use **https** (a deployment can allow http with `KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT=true`, for dev and test stacks
  only: apt and the go command refuse an https-to-http redirect, and a signed URL sent over http can be read);
- have **no path, query or fragment**: a signature covers the request path, so storage served under a path prefix
  (`https://lb.example.com/storage/`) fails every request with `SignatureDoesNotMatch`. Serve storage at the root of
  its host.

kurra never opens the public endpoint itself: the network between clients and storage is not one it can judge, and
the address may only resolve on client networks. The connection test signs a link and leaves checking it to you (see
[Test connection](#test-connection)).

The proxy or load balancer in front of the public endpoint must pass the `Host` header (the public host) and the path
through unchanged. TLS can end at the load balancer. The public endpoint uses the same addressing style (path-style
or virtual-hosted) and region as the endpoint.

## First bucket on a fresh install

The same RustFS example three ways: kurra reaches RustFS at `http://rustfs.kurra.svc.cluster.local:9000`, clients at
`https://storage.example.com`, bucket `kurra`, region `us-east-1`.

**Console.** Open **Object storage** in the tenant navigation, choose **Access key**, fill in the bucket, region,
endpoint, public endpoint and keys, turn on path-style, save, then **Test connection**.

**API.**

```sh
curl -sS -X PUT "https://kurra.example.com/api/v1/tenants/$TENANT/bucket" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "auth_mode": "static",
    "bucket": "kurra",
    "region": "us-east-1",
    "endpoint": "http://rustfs.kurra.svc.cluster.local:9000",
    "public_endpoint": "https://storage.example.com",
    "force_path_style": true,
    "access_key_id": "…",
    "secret_access_key": "…"
  }'

curl -sS -X POST "https://kurra.example.com/api/v1/tenants/$TENANT/bucket/test-connection" \
  -H "Authorization: Bearer $TOKEN"
```

An endpoint on a private address (an in-cluster service) needs `allow_private_endpoint: true`, which an organization
owner sets (it needs the `network_allowlist:write` permission); loopback, link-local and cloud metadata
addresses (all of `169.254.0.0/16`, `168.63.129.16`, `fd00:ec2::/32`, ...) are always refused. `PUT` needs `bucket:write`, `GET` `bucket:read`, test-connection `bucket:test`.

**Terraform.** The provider's `kurra_bucket` resource will be documented here when the provider is released.

## Test connection

`POST /api/v1/tenants/{tenant_id}/bucket/test-connection` checks the saved configuration, never values from the
request:

- **Endpoint** (`ok`, `reason`): kurra assumes the role (for `assume_role`), checks the bucket exists, reads it, and
  checks the bucket's ownership marker (below), writing it on the first success.
- **Redirects** (`can_presign`): whether the storage can sign download URLs, which registries need to redirect
  downloads to storage. An S3-compatible bucket needs a public endpoint for it.
- **Probe** (`probe`): when the endpoint check passes and `can_presign` is true, kurra presigns a `GET` of the marker
  for the public endpoint and does not request it. `probe.url` is valid until `probe.expires_at`, a few minutes;
  `probe.curl_command` prints the HTTP status of fetching it. Run the command from a client network: `200` proves
  clients can download from storage. The URL is a credential for that one small object; share it only with whoever
  runs the check. `probe` is absent when signing failed.

## One bucket per tenant

- A bucket another tenant already uses is refused with `409` `conflict`. A bucket is identified by its endpoint's host
  (every AWS endpoint counts as one, and so does Google Cloud Storage) and its name.
- Switching a tenant to a different bucket isn't supported. Once the tenant has stored anything (a cached mirror object
  or a published package):
  - the **bucket name** can't change (`409`);
  - a change to the **endpoint, region, auth mode or credentials** is accepted only if kurra can read the bucket's
    ownership marker (the object `.kurra/tenant`, holding the tenant's ID) through the new settings, which proves it is
    the same bucket (a renamed in-cluster service, rotated keys); otherwise `409` names what didn't match;
  - **public endpoint** and **path-style** stay editable;
  - `DELETE /api/v1/tenants/{tenant_id}/bucket` is refused (`409`).
- A tenant without content can change or delete its bucket freely. Every refusal and every accepted change is audited
  (`bucket.refused`, `bucket.set`, `bucket.delete`).
- Object keys are already tenant- or registry-scoped (a Docker mirror's under the tenant ID, everything else under the
  registry's ID), so nothing in the key layout assumes a bucket holds one tenant.

## AWS S3

Two ways in:

- **Assume role** (`auth_mode: "assume_role"`), recommended: kurra assumes a role in the customer's account with an
  external ID it generates, and stores no long-lived secret. The deployment needs its own AWS identity
  (`KURRA_AWS_ASSUMER_ROLE_ARN`, `KURRA_AWS_REGION`); the STS client is created the first time a tenant uses this mode,
  so a deployment without AWS starts cleanly. `PUT` returns `trust_policy` (paste onto the role) and `bucket_policy`
  (paste onto the bucket). The bucket policy grants `s3:ListBucket` on the bucket, so a missing key answers `404` rather
  than `403` (every cache miss relies on that), and `s3:GetObject`, `s3:PutObject` and `s3:DeleteObject` on its
  objects. It also grants `s3:ListBucketMultipartUploads` and `s3:AbortMultipartUpload`, so kurra can abort the
  multipart uploads a crashed write left open ([deploy/README.md](../deploy/README.md#storage)); a bucket policy pasted
  before these were added lacks them, and only that cleanup fails. Sessions last an hour and are refreshed early enough
  that no URL outlives them.
- **Access key** (`auth_mode: "static"`): any S3-compatible endpoint with an access key, which kurra stores encrypted.

The external ID is generated when the bucket is first saved, in either mode, and never changes, a switch between modes
included. A role's trust policy therefore stays valid, and a bucket can move from an access key to a role:

1. `POST /api/v1/tenants/{tenant_id}/bucket/assume-role-policies` with `{"role_arn": "..."}` (needs `bucket:write`)
   returns the `trust_policy` and `bucket_policy` for that role, built from the saved bucket and its external ID. It
   changes nothing. The console shows the same when a static bucket that holds content is switched to a role.
2. Apply both in AWS.
3. `PUT` the bucket with `auth_mode: "assume_role"` and the `role_arn`. If the tenant has content, kurra assumes the
   role and reads the ownership marker before saving; a role it can't assume or read through is refused with `409`, and
   the bucket keeps its access key.

A bucket encrypted with **SSE-KMS** needs the role (or key) to have `kms:Decrypt` (and `kms:GenerateDataKey` to write)
on the key; a client following a presigned URL is authorized by the signer's permissions, so nothing else is needed.

A **public endpoint on AWS** is useful to sign for an S3 interface VPC endpoint host that in-VPC clients resolve.

### Optional bucket policy hardening

Add these statements to the generated bucket policy to bound what a presigned URL can do (the console's Object storage
screen offers them as toggles):

```json
{
  "Sid": "LimitPresignedUrlAge",
  "Effect": "Deny",
  "Principal": "*",
  "Action": "s3:GetObject",
  "Resource": "arn:aws:s3:::BUCKET/*",
  "Condition": { "NumericGreaterThan": { "s3:signatureAge": 900000 } }
},
{
  "Sid": "OnlyFromCorporateNetworks",
  "Effect": "Deny",
  "Principal": "*",
  "Action": "s3:GetObject",
  "Resource": "arn:aws:s3:::BUCKET/*",
  "Condition": { "NotIpAddress": { "aws:SourceIp": ["203.0.113.0/24"] } }
}
```

`s3:signatureAge` is in milliseconds (900000 is 15 minutes). An `aws:SourceIp` condition must list the clients'
egress addresses as well as kurra's.

## Google Cloud Storage

`auth_mode: "gcp_service_account"` reaches a Google Cloud Storage bucket with no stored key. kurra signs in to Google as
itself, with Application Default Credentials:

- GKE Workload Identity: annotate kurra's Kubernetes service account with `iam.gke.io/gcp-service-account`;
- a Compute Engine instance's attached service account;
- on AWS or elsewhere, a Workload Identity Federation credential configuration file named in
  `GOOGLE_APPLICATION_CREDENTIALS`.

It then acts as the tenant's own service account (it impersonates it). The deployment names its own account in
`gcp.service_account` (`KURRA_GCP_SERVICE_ACCOUNT`); empty refuses this mode.

A bucket takes only `bucket` and `service_account`; region, endpoints and keys don't apply. Setup:

1. `POST /api/v1/tenants/{tenant_id}/bucket/gcp-setup` with `{"bucket": "...", "service_account": "..."}` (needs
   `bucket:write`) returns three `gcloud` commands, and changes nothing. The console shows them beside the form. Run
   them as someone who administers the bucket and the service account:
   - grant kurra's account `roles/iam.serviceAccountTokenCreator` on the tenant's service account;
   - grant the tenant's service account `roles/storage.objectUser` on the bucket;
   - upload the **claim object** `.kurra/claim`, holding the tenant's ID.
2. `PUT` the bucket. kurra acts as the service account, reads the claim object, and refuses the bucket (`422`) unless it
   names this tenant. It checks again whenever the bucket or service account changes.

The claim object is the counterpart of AWS's external ID. Any tenant could name a service account that trusts kurra,
and kurra would act as it. Only the bucket's owner can write into it, though, so another tenant can't produce the claim.
Leave the object in place: it is cheap, and the connection test reads it too.

`roles/storage.objectUser` covers everything kurra does: objects, listing, and multipart uploads (kurra sends large
cold files as a multipart upload through GCS's XML API, and aborts the ones a crashed write left open). kurra checks
the bucket by listing one object, so it needs no bucket-level read permission.

Redirects work as on S3. kurra signs V4 URLs for `storage.googleapis.com` as the tenant's service account, through the
IAM Credentials API's `signBlob` (there is no private key to sign with): the Token Creator grant from the setup commands
already allows it, and the `public_endpoint` setting doesn't apply. Each signed URL costs one IAM Credentials call, and
a URL lasts `KURRA_PRESIGN_TTL`; if signing fails, the download streams through kurra instead. A client following a
signed URL is authorized as the service account, so `roles/storage.objectUser` on the bucket is all it needs.

## RustFS

RustFS needs path-style addressing (`force_path_style: true`) and the region it was started with (commonly
`us-east-1`). Virtual-hosted addressing would need wildcard DNS and TLS for `<bucket>.<host>` and RustFS configured with
its server domain.

### Kubernetes

kurra and RustFS in namespace `kurra`, clients outside the cluster:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: rustfs-public
  namespace: kurra
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
    nginx.ingress.kubernetes.io/proxy-buffering: "off"
spec:
  ingressClassName: nginx
  tls:
    - hosts: [storage.example.com]
      secretName: storage-example-com-tls
  rules:
    - host: storage.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: rustfs
                port:
                  number: 9000
```

ingress-nginx forwards the request's `Host` header and path unchanged by default (do not add `rewrite-target` or
`upstream-vhost` annotations); a hand-written nginx needs `proxy_set_header Host $host;` and no path rewrite. The tenant
bucket then holds both addresses: endpoint `http://rustfs.kurra.svc.cluster.local:9000`, public endpoint
`https://storage.example.com` (see [First bucket on a fresh install](#first-bucket-on-a-fresh-install)). Run
test-connection, then the returned `curl_command` from a machine outside the cluster.

## Troubleshooting

- **`SignatureDoesNotMatch`**: something between the client and storage changed the request. The proxy rewrote the
  `Host` header or the path (the public endpoint must be served at the root, with `Host` passed through), a corporate
  proxy rewrote the query string, or the region or path-style setting doesn't match the store.
- **TLS errors**: the public endpoint's certificate must be trusted by clients and cover the public host.
- **Unreachable host or timeouts** from clients: their network can't reach the public endpoint (egress rules, split
  DNS). Allow it, or set the registry's delivery mode to `proxy`.
- **apt or go refuse the redirect**: the public endpoint is plain http; use https.
- **Go clients get `403` from storage while others work**: the go command forwards its kurra `Authorization` header to
  a redirect target on the host it dialed or below it, and storage refuses a request with two kinds of authentication.
  Put storage beside kurra's host (`s3.example.com` for `kurra.example.com`), not under it
  (`s3.kurra.example.com`).
- **`403 AccessDenied`** on presigned URLs: a bucket policy condition (source address, VPC endpoint, signature age)
  refuses the client.
- **`424` `bucket_not_configured`** on every file download or publish (package metadata may still answer): the tenant
  has no bucket yet.
