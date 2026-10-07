# Policies page (`/compliance/policies`)

Route: `routes/_authenticated.compliance.policies.tsx` (search param `level=organization`, absent means this tenant). Nav item
`compliance.policies` (`implemented: true`), section Compliance, gated by `governance:read` like the rest of the section.

## Functional requirements (from web/ and the API)

**web/ (`web/src/screens/policies.tsx`)** is a placeholder: a page header ("Custom rules for how kurra evaluates and enforces
artifacts") and a dashed "Roadmap" empty state saying an OPA-style policy engine for allow/quarantine/block rules is not built.
It calls no endpoint, has no filters, actions, gates or states. The old Compliance tab strip also listed it.

**What the backend really offers as "policy" today** is the settings bag (`tenancy.EffectiveSettings`), which the old console
surfaces only inside Organization > Tenants > tenant settings (`web/src/screens/tenant-settings.tsx`,
`components/advisory-quarantine-section.tsx`, `OrgVulnerabilityFloorSection`). That is the content this page now owns:

| Policy                                                                                      | Keys                                                                                                                | Merge rule (internal/tenancy)                                                                                                                |
| ------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| Vulnerability enforcement, per source (npm advisories; OSV.dev for Cargo, Go, Maven, NuGet) | `*_enabled`, `*_severity` (quarantine at), `*_block_severity`, `*_block_first_pull`, `*_fail_closed`                | the four severities are a floor (a lower tenant value is raised to the organization's); the booleans: the organization's value wins when set |
| Ecosystem access                                                                            | `disabled_ecosystems` (list; only ecosystems with one fixed upstream: npm, pypi, nuget, go, cargo, maven, rubygems) | the organization's list replaces the tenant's whole list when present                                                                        |
| Minimum release age (entitlement `minimum_age`)                                             | `min_age_days`, `min_age_overrides` (ecosystem to days; npm, pypi, maven, nuget, go, cargo, rubygems, composer), `min_age_unknown_action` (`block` default, `allow`), `min_age_security_fix_bypass` (`off` default, `auto`; never `approval`) | all four are a floor the tenant may only tighten (`tenancy/minage.go`): the larger days, per-ecosystem maximum, `block` and `off` win; a looser tenant write is a 422 with per-field messages |

Data and gates the old UI used, all kept:

- Tenant read `GET /tenants/{t}/settings?include=own` (`settings:read`) answers `{effective, own}`: the merged view and the
  tenant's own unmerged map, so a role with `settings:write` can edit without `org_tenants:read`. Without the parameter (the old
  console) the answer is still the flat merged map; a 422 for any other `include` value. Servers that predate `include=own` ignore it
  and answer the flat map: the page then falls back to the tenant's `settings` in `GET /organizations/{o}/tenants`
  (`org_tenants:read`), and with neither the form is read-only (`normalizeTenantSettings` tells the shapes apart). Tenant write
  `PUT` (replaces the tenant's own map; `settings:write`; same tenant as the session only, `SameAdminTenant`). Org read/write `GET/PUT /organizations/{o}/settings`
  (`org_settings:read/write`, owner role to write). Entitlement `advisory_quarantine` gates the vulnerability groups (old UI: a locked
  `EnterprisePanel` with an upsell); ecosystem access is ungated. PUT validates severity floors (422 with per-field messages) and
  audits (`tenant_settings.update`, `organization_settings.update`); a build without the advisory check never evaluates the vulnerability keys.
- Old UI behaviours: turning a source on writes both thresholds (defaults high and critical) so the shown values are what is
  enforced; a threshold below the org floor is unselectable and shows "your organization requires at least X"; the org floor is shown
  read-only on the tenant; editing is only for the tenant you are in; a live "what this does" preview strip (severity to decision).
- Edge cases: writing a merged read back would copy org values into the tenant (hence the raw map); an org list present, even empty,
  overrides every tenant list; a block threshold below the quarantine one is ignored by the server (`SeverityThreshold.Evaluate`).

Not supported by the API, so not built: custom allow/deny rules, a rule language, per-package or per-license policy, policy
versions or history, dry run against cached data, per-tenant org-floor exceptions, an unset for an organization boolean
(there are no organization booleans here by design).

## Design

The page is the tenant's **enforcement policy**, one form built from `settings-inheritance` (SIH, SET), so inheritance, save and
discard, the unsaved-changes guard, reset with Undo and the comparison table come with it:

- Page header (list variant) with the description; below it a scope switch (`segmented-control`, "This tenant" or "Organization")
  shown only to people who may read org settings and tenants. The level is in the URL, so a link opens the right scope. Both
  keys come only from an organization role (owner, auditor or viewer; only owner writes): a link to the organization level opened
  without one shows this tenant's policies with an info alert saying so, and no organization route is called.
- **Tenant level**: groups npm advisories, OSV.dev, Minimum release age, Ecosystem access. Each row says where its value comes from (Inherited, Overridden,
  Set by Organization chips); the organization's value is always written under the row. Override edits a draft; Save changes and
  Discard appear in a sticky bar only while dirty; Reset to inherited applies at once with a toast and Undo.
  Severity is a four-segment control (SEL-01) whose options below the organization's minimum are unavailable with a reason.
- **Minimum release age** (four rows, one id each: `minage.days|overrides|unknown|bypass`): Minimum age is a number input in days
  (empty or 0 removes the key; at tenant level its minimum is the organization's days, with the "your organization requires at
  least X days" note and a validation message below it). Longer wait per ecosystem is one row whose value is the encoded
  override map: a compact list of ecosystems that have a value plus an "Add an ecosystem" menu, never the other ecosystems
  (docker, helm, apt, rpm, apk, terraform give no trustworthy publish time); each row's minimum is the larger of the
  organization's days and its override, and a row the organization sets can't be removed. Unknown age (block or allow) and
  Security fix bypass (off or automatic, no approval mode) are two-option controls at tenant level, locked when the
  organization says block or off, and selects with "Not set" at organization level. The tenant's own map is written from
  the draft but only with what the tenant sets: an ecosystem the organization alone raises is never copied in, and an empty
  list removes the key. Weakening (lowering or removing days or an override, block to allow, off to automatic) asks for the
  confirmation. Without `minimum_age` a locked empty state names the feature and plan, as for advisory checks.
- **Organization level**: the four minimums (Select with "No minimum", which removes the key) and the same ecosystem switches. Each row
  says how many tenants set their own value ("Applies to 3 tenants, 1 override").
- Risky changes: a change that weakens enforcement on a tenant (source off, fail-closed off, a laxer threshold, an ecosystem allowed
  again) opens a confirm dialog before it is saved (one click, CFM); any organization change opens a typed confirmation (the
  organization's name, G-58 more than one tenant) that names the rows and the tenant count. The server audits both writes; the dialog
  says so. Reset has Undo instead of a dialog (SIH-04).
- Validation is client side where the server would be silent (block below quarantine) or late (below the floor) and always shows the
  server's own message (422 details) in the form's alert, keeping the draft.
- States: loading spinner, error alert with retry (one retry for 5xx, none for 4xx), no `settings:read` (no-permission empty state),
  no write permission (the whole form read-only with a reason), no entitlement (locked empty states replace the vulnerability groups
  and, for `minimum_age`, the release age group; ecosystem access stays), org values hidden from the role (info alert), tenant raw map unreadable (older server and no `org_tenants:read`: read-only, never writes merged).
- Dropped from the old page: the placeholder "Roadmap" banner (replaced by real content). Dropped from the old tenant settings: the
  live severity preview strip (the Quarantine and Block rows and their help carry the same meaning; revisit with a `verdict-pill`
  strip if wanted; the pill shows decisions) and the raw JSON editor.

## Files

`policies.tsx` (page, data, save and confirm flow), `policy-model.ts` (keys, merge rules, rows from settings, next settings from
rows, weakening test; unit tested), `policy-groups.tsx` (rows to `SettingGroup`s), `policy-controls.tsx`, `policies.messages.ts`,
`policies-state.ts` (`validateSearch`), queries in `lib/queries/policies.ts`, types in `lib/types-policies.ts`.
Tests: `policy-model.test.ts`, `policies.test.tsx`, `e2e/app/policies.spec.ts` (fixtures in `e2e/app/fixtures/policies.ts`).
