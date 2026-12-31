# Policies pages (`/compliance/policies`, `/organization/policies`)

One screen, two routes, one level each (`level` prop):

- **This tenant**: `routes/_authenticated.compliance.policies.tsx`, nav item `compliance.policies`, section Compliance, gated by
  `governance:read` like the rest of the section. An old `?level=organization` link redirects to the organization page.
- **Organization**: `routes/_authenticated.organization.policies.tsx`, nav item `organization.policies` (`org_settings:read`),
  section Organization. No route guard: without `org_settings:read` and `org_tenants:read` (every organization role holds
  both) the page shows its own no-access state and calls nothing.

## Functional requirements (from web/ and the API)

**web/ (`web/src/screens/policies.tsx`)** is a placeholder: a page header ("Custom rules for how kurra evaluates and enforces
artifacts") and a dashed "Roadmap" empty state saying an OPA-style policy engine for allow/block rules is not built.
It calls no endpoint, has no filters, actions, gates or states. The old Compliance tab strip also listed it.

**What the backend really offers as "policy" today** is the settings bag (`tenancy.EffectiveSettings`), which the old console
surfaces only inside Organization > Tenants > tenant settings (`web/src/screens/tenant-settings.tsx`). That is the content this page owns:

| Policy                                                                                     | Keys                                                                                                                                                                                                                                                                                         | Merge rule (internal/tenancy)                                                                                                                                                                                                                                                                   |
| ------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Advisory blocking (one set, applied to every advisory source: npm advisories and OSV data) | `advisory_block_enabled`, `advisory_block_severity`, `advisory_block_first_pull`, `advisory_fail_closed`                                                                                                                                                                                     | the severity is a floor (a lower tenant value is raised to the organization's); the booleans: the organization's value wins when set                                                                                                                                                            |
| Ecosystem access                                                                           | `disabled_ecosystems` (list; only ecosystems with one fixed upstream: npm, pypi, nuget, go, cargo, maven, rubygems)                                                                                                                                                                          | the organization's list replaces the tenant's whole list when present                                                                                                                                                                                                                           |
| Name reputation                                                                            | `reputation_action` (`warn` default, `block`)                                                                                                                                                                                                                                                | the organization's `block` is a floor (`tenancy/reputation.go`); a tenant `warn` under it is a 422                                                                                                                                                                                              |
| Minimum release age                                                                        | `min_age_days` (7 when unset, `0` off), `min_age_overrides` (ecosystem to days; npm, pypi, maven, nuget, go, cargo, rubygems, composer), `min_age_unknown_action` (`block` default, `allow`), `min_age_security_fix_bypass` (`auto` default, `off`; never `approval`)                        | all four are a floor the tenant may only tighten (`tenancy/minage.go`): the larger days, per-ecosystem maximum, `block` and `off` win; the default 7 days is no floor; a looser tenant write is a 422 with per-field messages                                                                   |
| Upstream verification (entitlement `registry_signatures`)                                  | `signature_policy` (`off` default, `warn`, `require`), `signature_policy_overrides` (ecosystem to mode; npm, go, nuget, maven, apt, rpm, apk, terraform, helm; the list comes from the server's coverage table)                                                                              | both are a floor the tenant may only tighten (`tenancy/signature.go`): the stricter mode wins, per base and per ecosystem (the effective mode for an ecosystem is the stricter of its own and the base); a looser tenant write is a 422                                                         |
| Build attestation (entitlement `registry_signatures`)                                      | `attestation_policy` and `attestation_policy_overrides` (same modes; ecosystems npm, pypi, rubygems, docker, helm), `attestation_scope` (list of package-name patterns that must have an attestation), `attestation_publishers` (list of patterns matched against the signer's workflow URI) | the modes are floors like the signature ones; the scope lists of the organization and the tenant are added together; the publisher lists both apply, so a tenant list can only narrow (`tenancy/attestation.go`). `*` is the only wildcard; at most 200 patterns of at most 256 characters each |

Data and gates the old UI used, all kept:

- Tenant read `GET /tenants/{t}/settings?include=own` (`settings:read`) answers `{effective, own}`: the merged view and the
  tenant's own unmerged map, so a role with `settings:write` can edit without `org_tenants:read`. Without the parameter (the old
  console) the answer is still the flat merged map; a 422 for any other `include` value. Tenant write
  `PUT` (replaces the tenant's own map; `settings:write`; same tenant as the session only, `SameAdminTenant`). Org read/write `GET/PUT /organizations/{o}/settings`
  (`org_settings:read/write`, owner role to write). Entitlement `advisory_block` gates the vulnerability groups (old UI: a locked
  `EnterprisePanel` with an upsell); ecosystem access is ungated. PUT validates severity floors (422 with per-field messages) and
  audits (`tenant_settings.update`, `organization_settings.update`); a build without the advisory check never evaluates the vulnerability keys.
- Old UI behaviours: turning advisory blocking on writes the threshold (default high) so the shown values are what is
  enforced; a threshold below the org floor is unselectable and shows "your organization requires at least X"; the org floor is shown
  read-only on the tenant; editing is only for the tenant you are in; a live "what this does" preview strip (severity to decision).
- Edge cases: writing a merged read back would copy org values into the tenant (hence the raw map); an org list present, even empty,
  overrides every tenant list.

Not supported by the API, so not built: custom allow/deny rules, a rule language, per-package or per-license policy, policy
versions or history, dry run against cached data, per-tenant org-floor exceptions, an unset for an organization boolean
(there are no organization booleans here by design).

## Design

The page is the tenant's **enforcement policy**, one form built from `settings-inheritance` (SIH, SET), so the standing of
each row, save and discard, the unsaved-changes guard, "Use organization minimum" with Undo come with it. The
organization's value is a minimum a tenant can only tighten, never a default it overrides; the copy says so throughout:

- Page header (list variant) with a description per level. Each page shows one level only, no scope switch: the tenant page
  reads the tenant's settings and the organization's (for its minimums, when readable), the organization page the
  organization's settings and its tenants' (for the override counts). Only an organization role (owner, auditor or viewer)
  gives the organization keys, and only owner writes.
- **Tenant level**: groups Security advisories (block on advisories, block at or above severity, check on first pull, fail closed; one set for every advisory source), Minimum release age, Ecosystem access. A row that follows the organization has no chip;
  the others say "Stricter here", "Below organization minimum" or "Set by organization". Under each control, with the
  organization glyph, is "Organization minimum: X" ("Organization: Allowed" for an ecosystem, "Organization requires attestations for" and
  "Organization allows" for the two pattern lists). Controls are edited in place (a draft); Save changes and Discard appear
  in a sticky bar only while dirty; "Use organization minimum" removes the tenant's value at once with a toast and Undo.
  Severity is a four-segment control (SEL-01)
  whose options below the organization's minimum are unavailable with a reason.
- **Below the minimum**: a tenant value stored before the organization raised its minimum (severity, minimum days, the two
  verification modes) has no effect and the server refuses any tenant write that still holds it. The row warns, naming
  both values, and the next save of the tenant's map drops it (`applyTenantChanges`).
- **New and lookalike packages** (one Panel, so a fully licensed page stays at five): Lookalike names first, then the
  four minimum release age rows.
- **Minimum release age** (four rows, one id each: `minage.days|overrides|unknown|bypass`): Minimum age is a number input in days
  (empty removes the key, so the organization's days or the default 7 apply; 0 is stored and turns the check off; an
  organization with no value shows "Not set (7 days)"; at tenant level its minimum is the organization's days, with a
  validation message below it). Longer wait per ecosystem is one row whose value is the encoded
  override map: a compact list of ecosystems that have a value plus an "Add an ecosystem" menu, never the other ecosystems
  (docker, helm, apt, rpm, apk, terraform give no trustworthy publish time); each row's minimum is the larger of the
  organization's days and its override, and a row the organization sets can't be removed. Unknown age (block or allow) and
  Security fix bypass (off or automatic, no approval mode) are two-option controls at tenant level, locked when the
  organization says block or off (Unknown age also while the organization requires an age and leaves it unset; the
  bypass defaults to automatic), and selects with "Not set" at organization level. The tenant's own map is written from
  the draft but only with what the tenant sets: an ecosystem the organization alone raises is never copied in, and an empty
  list removes the key. Weakening (lowering or removing days or an override, block to allow, off to automatic) asks for the
  confirmation.
- **Name reputation** (`reputation.action`): Lookalike names, Warn or Block at tenant level (locked when the organization
  says block), and a select with "Not set" at organization level. Lifting the organization's block asks for the
  confirmation.
- **Upstream verification** (`sig.mode`, `sig.overrides`) and **Build attestation** (`att.mode`, `att.overrides`, `att.scope`,
  `att.publishers`), shown between New and lookalike packages and Ecosystem access at both levels and gated by `registry_signatures`
  (a locked empty state replaces both groups without it). A mode is a three-option segmented control (Off, Warn, Require):
  Off records and shows the result, Warn lets the version through with a warning in the log, Require blocks it. At tenant
  level every option below the organization's mode is unavailable;
  per-ecosystem modes are the compact "ecosystem + mode, Add an ecosystem" list, each row's floor being the larger of the
  organization's base and its own entry (a row the organization sets can't be removed; Off is not offered, it changes
  nothing). Attestation Require only demands an attestation for packages on the scope list, but always refuses one that
  fails to verify or comes from a publisher that isn't allowed. The two pattern lists are add/remove lists (Enter or Add;
  empty, repeated and oversized patterns are refused before they are sent). The scope list shows the organization's patterns
  as entries a tenant can't remove and writes only the tenant's additions; the publisher list is the tenant's own list (the
  organization's is quoted under the row), written as typed, except that a list identical to the organization's is not
  copied in. Lowering a mode, taking out a scope pattern, adding a publisher to a non-empty list or clearing it counts as
  weakening and asks for the confirmation; adding the first publisher narrows and does not.
- **Organization level**: the severity minimum (Select with "No minimum", which removes the key) and the same ecosystem switches. Each row
  says how many tenants set their own value ("Applies to 3 tenants, 1 sets its own value").
- Risky changes: a change that weakens enforcement on a tenant (advisory blocking off, fail-closed off, a laxer threshold, an ecosystem allowed
  again) opens a confirm dialog before it is saved (one click, CFM); any organization change opens a typed confirmation (the
  organization's name, G-58 more than one tenant) that names the rows and the tenant count. The server audits both writes; the dialog
  says so. Reset has Undo instead of a dialog (SIH-04).
- Validation is client side where the server would answer late (below the floor) and always shows the
  server's own message (422 details) in the form's alert, keeping the draft.
- States: loading spinner, error alert with retry (one retry for 5xx, none for 4xx), no `settings:read` (no-permission empty state),
  no write permission (the whole form read-only with a reason), no entitlement (locked empty states replace the vulnerability groups
  and, for `minimum_age`, the release age group; ecosystem access stays), org values hidden from the role (info alert).
- **Coverage**: below the form, a read-only table of which ecosystems each control covers (`control-coverage-table.tsx`). A cell
  is a tick (covered), a tick with "In part", a marked "Gap" (the ecosystem offers it and kurra does not use it) or a dash (the
  ecosystem has no such mechanism). A check that needs something first carries a glyph on its own line under the tick, a key (public keys
  the tenant registers) or a globe (the upstream is the public registry), explained once under the table for the needs the
  table shows (`coverage-need-glyph.ts`). The server's note is listed for each partly covered cell and each gap. The lists the rows offer (`MIN_AGE_ECOSYSTEMS`,
  `SIGNATURE_ECOSYSTEMS`, `ATTESTATION_ECOSYSTEMS`) and the ecosystems the help text names come from the same table, read from
  `lib/control-coverage.gen.json`, which a Go test writes from the server's `internal/controlcoverage` (the console is embedded
  in the server, so it is never older). Nothing on the page lists an ecosystem by hand.
- Dropped from the old page: the placeholder "Roadmap" banner (replaced by real content). Dropped from the old tenant settings: the
  live severity preview strip and the raw JSON editor.

## Files

`policies.tsx` (page, data, save and confirm flow), `policy-model.ts` (keys, merge rules, rows from settings, next settings from
rows, weakening test; unit tested), `verification-model.ts` (the same for the upstream verification and build attestation
rows, called from `policy-model.ts`), `policy-groups.tsx` (rows to `SettingGroup`s), `policy-controls.tsx`, `policies.messages.ts`,
`policies-state.ts` (`validateSearch`), queries in `lib/queries/policies.ts`, types in `lib/types-policies.ts`.
Tests: `policy-model.test.ts`, `verification-model.test.ts`, `policies.test.tsx`, `e2e/app/policies.spec.ts` (fixtures in `e2e/app/fixtures/policies.ts`).
