# Background jobs page (`/organization/jobs`)

Organization > Background jobs: kurra's River job system as one screen. Queue counts, the periodic jobs (such as the
advisory sync) with their last and next run, and every job as a ledger with a drawer for one job. Route:
`routes/_authenticated.organization.jobs.tsx` (`validateSearch` = `validateJobsSearch`). `Jobs` takes plain props
(`search`, `onSearchChange`), so it tests without a router. Nav: `organization.jobs` in `layout/nav.ts`, gated on
`org_jobs:read`.

## Layout

Page header > scope banner (organization scope only) > toolbar (queue, state and kind filters, Refresh, applied chips) >
queue strip > periodic jobs (deployment scope only) > jobs ledger (cursor pagination in the footer). A job opens in an
inspector drawer.

| Element       | Component                                                                                     |
| ------------- | --------------------------------------------------------------------------------------------- |
| Header        | `page-header` (list variant)                                                                  |
| Scope notice  | `banner` (info)                                                                               |
| Filter bar    | `toolbar` (sticky), three `ToolbarFilter`s with the shared multi-select, one `ToolbarAction`  |
| Queues        | `stat-tile` strips of at most four tiles; each tile is a button that toggles the queue filter |
| Queue control | `dropdown-menu` row trigger per queue (below the tiles), `confirm-dialog` for Pause, `toast`  |
| Periodic jobs | `table` ledger, `confirm-dialog` for Run now                                                  |
| Jobs          | `table` ledger, `pagination` (cursor, page size), `JobStatePill`                              |
| Job drawer    | `drawer` inspector, `description-list`, `code-block` (arguments, traces), `timeline` (errors) |
| Unavailable   | `empty-state` `no-permission`; empty and filtered-empty through the table's `empty`           |

## Data

All under `/api/v1/organizations/{org}` (`internal/api/jobs.go`): `GET /job-queues`, `POST /job-queues/{queue}/pause|resume`,
`GET /job-kinds`, `GET /jobs?queue&state&kind&cursor&limit` (comma lists, newest first), `GET /jobs/{id}`,
`POST /jobs/{id}/retry|cancel`, `GET /periodic-jobs`, `POST /periodic-jobs/{kind}/runs`. Every response carries
`meta.scope`: `deployment` (every job) or `organization` (a deployment with several organizations: only the jobs of the
organization's tenants). Queries: `lib/queries/jobs.ts`, all keyed under `["org-jobs", orgID]`, so one invalidation
refreshes queues, list, periodic jobs and an open job after any write. Types are hand-written in `lib/types-jobs.ts`.

## Access

`org_jobs:read` (owner, auditor) shows the page; without it the page asks for nothing and shows the no-access state (a
403 does too). `org_jobs:write` (owner) adds Retry, Cancel, Run now and Pause or Resume. In organization scope the
periodic jobs and queue menus are hidden and not requested: the server answers 403 to them there.

## URL

`queue`, `state`, `kind` (comma lists; an unknown state is dropped), `after` (cursor), `limit` and `job` (the open
drawer's id). The drawer is URL state, so a link opens it and Back closes it. A filter or page-size change drops `after`.
The page trail and page size work as on Activity (`usePageTrail`, `usePageSize` with `org-jobs`).

## Job state pill

Tones follow the verdict and severity tokens and the word is always shown: running and available info; pending and
scheduled neutral; retrying warning; completed success; cancelled muted (dashed border); discarded danger.

## Retry and cancel

`job-actions.ts` holds the rules: Retry is blocked while the job is running or available; Cancel is blocked once it has a
finalized time. A blocked button stays focusable and its tooltip says why. A 409 (the job changed state since it
loaded) reads as a plain sentence in the confirmation. Success toasts and refreshes everything under the organization.

## Periodic jobs

Interval is humanised from `interval_seconds`. Last run shows the state and the finished (else created) time of the last
job, with a Details link that opens its drawer; next run is the server's estimate. Run now starts one extra run and does
not change the schedule.
