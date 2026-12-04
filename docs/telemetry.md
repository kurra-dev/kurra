# Telemetry

Kurra can send a small usage report to the Kurra project once a day. This
is **off by default**: nothing is sent unless you turn it on. This page lists
every field in the report, where it goes and when it is sent, so you can decide
whether to enable it.

## Turning it on or off

| Where         | Enable                    | Disable (the default)      |
| ------------- | ------------------------- | -------------------------- |
| Environment   | `KURRA_TELEMETRY=enabled` | `KURRA_TELEMETRY=disabled` |
| Config file   | `telemetry: enabled`      | `telemetry: disabled`      |
| Helm chart    | `configFile.telemetry: enabled` | `configFile.telemetry: disabled` |

In the config file, any other value stops Kurra at startup. In the
environment, any other value logs a warning and is treated as `disabled`. When the
setting is on, Kurra logs `telemetry enabled` at startup along with the
endpoint it reports to. When it is off, the reporter never starts and Kurra
makes no connection to the collector.

## Why we ask

The report tells us which versions are running, which ecosystems people
actually use and roughly how large deployments get. We use that to decide
what to support, fix and build next. It contains nothing about the packages,
images or users that pass through your deployment.

## Where it goes

One HTTPS `POST` to `https://telemetry.kurra.dev/v1/report` with a JSON body.
The endpoint is fixed in the binary and cannot be changed by configuration.
The request carries an HTTP Basic username,
`kurra_selfhosted_9f2b6e7a4c1d8f3e0a5b7c9d2e4f6a8b`. That value is the same
in every build and is public. It filters out stray traffic and does not
identify you.

## When it's sent

- **First report:** 30–90 seconds after a replica starts. If the deployment
  reported less than an hour ago (for example, after a restart), the first
  report waits until that hour has passed.
- **After that:** about once a day, at a random point 18–30 hours after the
  previous report.
- **On failure:** retried after 1, 2, 4, 8, 16 and 32 minutes, then once an
  hour until a report succeeds.
- Each replica of a deployment reports separately.

A report that fails, or a collector that cannot be reached, never blocks
startup or a package request. The failure is logged at debug level and
nothing else happens.

## What's sent

This is the complete report. The source of truth is `Payload` in
[`internal/telemetry/telemetry.go`](../internal/telemetry/telemetry.go).

```json
{
  "instance_id": "inst_8c1f4a0b9e2d7c6a5f3e1b0d",
  "replica_id": "repl_5b1e0c7d9a2f4e6b8c0d1a3e",
  "deployment_kind": "oss",
  "kurra_version": "v0.9.0",
  "uptime_seconds": 86412,
  "checked_in_at": "2026-12-04T09:14:03Z",
  "counts": {
    "organization_count": 1,
    "tenant_count": 3,
    "upstream_count": 7
  },
  "ecosystems_active": ["npm", "pypi", "docker"]
}
```

| Field               | What it is |
| ------------------- | ---------- |
| `instance_id`       | A random ID generated the first time the deployment reports and stored in its database (`telemetry_state`). All replicas share it. It lets us count deployments without knowing who runs them. |
| `replica_id`        | A random ID generated each time a replica process starts. It is never stored, so it changes on every restart. It lets us count replicas. |
| `deployment_kind`   | `oss` or `enterprise`. |
| `kurra_version`     | The Kurra version that is running. |
| `uptime_seconds`    | How long this replica has been running. |
| `checked_in_at`     | When the report was made, in UTC. |
| `counts`            | The number of organizations, tenants and active mirror registries (upstreams) in the deployment. Only the counts are sent, never names. |
| `ecosystems_active` | Which ecosystems (for example `npm`, `pypi`) received at least one request since the last successful report. It records which ecosystems were used, not how many requests each one served. |

The report schema also defines a `features_enabled` field, but nothing in
Kurra fills it in today, so it never appears in a report. Adding it, or any
new field, requires a change to this page.

### Enterprise builds with a license

An enterprise build that has a license loaded also sends:

```json
"license": {
  "license_id": "lic_…",
  "organization_id": "…",
  "signature": "…"
}
```

These are the license's own ID and the organization it was issued to, which
we already know from issuing the license. `signature` is an HMAC computed with
a secret in the license. It shows that the report comes from a holder of that
license. The secret itself is never sent.

The collector's reply says whether that license has been revoked. When it
has, the license's enterprise features stop working at once and the change is
recorded in the deployment's audit log. **With telemetry
disabled, no revocation check takes place.** The license check-in and the
usage report use the same request, so you can't enable one without the other.

## What's never sent

- The hostnames, domain names or IP addresses of your servers (the collector
  sees the address the request comes from; see below)
- Package, image, chart or module names, versions or digests
- Organization, tenant, registry or user names, emails or IDs (other than
  the enterprise `license.organization_id` above)
- Upstream URLs, request paths, request or response bodies
- Credentials, tokens or configuration values
- Request counts, traffic volumes or any per-request record
- Advisory, policy or audit-log contents

## What the collector keeps

The collector stores each report, with the time it arrived. It keeps only the
fields listed above and discards anything else in the request, such as the
hostname that releases before telemetry became opt-in included. It also keeps
a summary row for each `instance_id` and for each replica.
The collector uses your IP address only to rate-limit requests and doesn't
store it with the reports. As with any HTTPS request, the network path to
the collector can see the IP address.
