# Organization settings (`/organization/settings`)

One page of sections for what applies to the whole organization: who it is, how people and machines get into it, and the
limits every tenant lives under. Route: `routes/_authenticated.organization.settings.tsx` (no search params of its own yet;
sections that add or edit things in drawers and dialogs add theirs). Nav item `organization.settings`, gated by
`org_settings:read`, which the owner, auditor and viewer organization roles all hold, so every organization role sees the page
and only owners change it.

web/ stacked everything on one long page (name, role panel, SSO, vulnerability floor, allowlist, workload identity, a danger
zone). Here the page is a registry of sections (see Section registry), drawn in the Account page's layout: page header, the
sections on the left, a sticky section list (`anchor-nav`) on the right that folds into a disclosure at narrow widths. No tabs.

## What the person can do

| Section            | Does                                                                             | API                                                                |
| ------------------ | -------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| General            | Read the organization's id (copy) and created date; rename it                    | `GET`, `PUT /organizations/{o}`                                    |
| Operational limits | Read and set the token lifetime ceiling and the workload identity token lifetime | `GET`, `PATCH /organizations/{o}/settings`, `GET .../entitlements` |

- **Rename** (`organizations:write`, owner): the name is trimmed, 1 to 80 characters (the same rules as the server, which also
  answers 422 on `name`; the form shows either on the field). Saving announces "Organization renamed to ...", refreshes the
  identity and the organization list (the shell shows the name), and is audited with the old and new name.
- **Token lifetime ceiling** (`token_max_lifetime_days`, `org_settings:write`): whole days, 1 or more; empty means no ceiling
  (tokens may live any length or never expire). It is the longest any token in any tenant may live; a tenant may set a shorter
  ceiling of its own, never a longer one (the server refuses it).
- **Workload identity token lifetime** (`workload_identity_token_ttl_seconds`): whole seconds, 60 to 3600; empty means 900 (15
  minutes). Tokens already issued keep their lifetime. When the plan lacks workload identity the row stays, locked, naming the
  feature (SET-08).
- Both limits save together with Save changes; only the keys that changed are sent, an emptied field removes its key. A server
  422 on a key shows on that row.
- Unsaved changes: Save changes and Discard changes appear once a form is dirty ("Unsaved changes"); leaving the page (menu,
  back) with unsaved changes asks inline (Keep editing, Discard changes), and reloading warns through the browser.

Read-only: without `organizations:write` the name is read-only with the reason; without `org_settings:write` the limits are
read-only with the reason, and a note at the top says so once. Without `org_settings:read` the page shows its own no-access
state (the menu hides the link, a direct visit gets the state) and asks for nothing.

Not here, on purpose: seats and plan numbers (Usage and plan), vulnerability floors, minimum release age and ecosystem access
(Compliance, Policies: Settings links nowhere to them but says where they live), delivery mode and session lifetimes (not on
this page yet), the organization roles (Organization members), tenants (Tenants). There is **no delete organization**: the
concept and the API route were removed. The organization record has no slug, so none is shown.

## One map, two pages

Policies and this page edit the same organization settings map (`GET/PUT/PATCH /organizations/{o}/settings`). `PUT` replaces
the whole map, so a page that wrote its copy back would erase what the other saved. Both pages now save with `PATCH` (merge: a
key present is set, a `null` value removes it, an absent key is untouched) and share one query entry
(`policyKeys.orgSettings`), so each always shows what the other saved. `lib/settings-patch.ts` turns "the map the page showed"
and "the map the person wants" into the patch (`diffSettings`). A server without `PATCH` (404 or 405) gets the same change as a
fresh read, merge and `PUT` (`policyApi.patchOrgSettings`).

## Layout and states

Page header (list variant) > optional notes (read-only, "not available on this edition") > grid of sections and the section
list. Each section is `section.tsx`: an h2 `AnchorTarget` (link text equals heading, ANC-01), a description, the content. The
list counts 4 to 8 sections (ANC); the registry holds fewer until the access sections land, so it is typed past that rule in
`org-settings.tsx` with a comment. Save-mode forms use `save-form.tsx` (a flush `panel` > `form-layout` > `settings-row-group`
with `apply="save"`, a footer with the unsaved status, Discard and Save, and the router guard). One page-level guard serves all
sections: each reports dirty/clean, a router-blocked navigation goes straight through when nothing is dirty and otherwise the
dirty form's inline guard asks.

## Section registry (the contract for pieces B, C and D)

`sections.ts` exports `ORG_SETTINGS_SECTIONS`, an ordered list of `OrgSettingsSection` (`section-access.ts`). The page draws,
orders, gates and links every section from it. To add a section:

1. Make a folder next to this one's files: `org-settings/<piece>/` with the section component, its `*.messages.ts` (own
   catalog entries, ids prefixed `org-settings.<piece>.`), its model, its tests. Do not edit another piece's files.
2. Add **one entry** to `ORG_SETTINGS_SECTIONS` (one line of imports, one object):

```ts
{
  id: "network-allowlist",          // the anchor and #fragment; stable, other pages link to it
  label: msg({ id: "...", message: "Network allowlist", comment: "..." }),        // heading and list entry
  description: msg({ id: "...", message: "...", comment: "..." }),                  // one sentence under the heading
  requires: { permission: "network_allowlist:read", entitlement: "private_network_allowlist", edition: ["enterprise"] },
  component: NetworkAllowlist,       // (props: OrgSettingsSectionProps) => ReactNode
}
```

What the page does with `requires` (`sectionStatus`, in this order):

- `permission` missing from the person's keys: the section is **left out** (no heading, no list entry, nothing requested).
- `edition` set and the build's edition (`edition` on the entitlements response: `oss`, `enterprise`, `saas`) not in it: the
  section is **replaced by one info note** ("X isn't available on kurra's hosted service."), no section. An older server sends no
  `edition`: nothing is hidden for it.
- `entitlement` set and the plan lacks that flag: the section stays as the **locked state** (`EmptyState variant="locked"`,
  naming `lockedFeature` or the label, Contact sales). The component is not rendered, so it never requests anything. While the
  plan is unknown (loading, or not readable) nothing is locked and the server decides.
- Otherwise the component renders under the heading.

`OrgSettingsSectionProps`: `sectionId`, `navigationBlocker` (hand it to `SaveForm`) and `onDirtyChange(dirty)` (call it from an
effect when the section gains or loses unsaved changes; a section with no save-mode form can ignore it).

Rules for sections: read the data with its own queries (`lib/queries/<piece>.ts`); write the organization settings map only
through `usePatchOrgSettings` (never `PUT`); open drawers and dialogs through search params on this one path (a pathname change
closes overlays); a destructive control never goes inside a settings row (SET-07). `settingsSectionHref(id)` gives the address
of a section (`/dashboard/organization/settings#<id>`) and is `undefined` until the section is registered: screens that link
into a section use it (the mirrors page links to `NETWORK_ALLOWLIST_SECTION` this way, so the link appears when that section
lands). Single sign-on must be able to map one IdP attribute to one or many (tenant, role) pairs: nothing here assumes a single
default tenant or role per connection. Also update the nav item's keywords (`layout/nav.ts`) when a section adds searchable
terms.

## Tests

`org-settings.test.tsx` (sections by permission, plan and edition; General rename with validation and server errors; limits
save, validation, PATCH body, the no-PATCH fallback, read-only, locked, error; the unsaved guard), `org-settings-model.test.ts`
(status rules, name and limits models, section links), `lib/settings-patch.test.ts`, `org-settings.pseudo.test.tsx` (no
untranslated text). End to end: `e2e/app/org-settings.spec.ts` (axe light and dark, section list jump, sticky list, narrow
disclosure, rename, patch, read-only, no access) with `e2e/app/fixtures/org-settings.ts`; the shell spec expects Settings as a link.
