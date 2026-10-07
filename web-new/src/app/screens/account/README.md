# Account page (`/account`)

The signed-in person's own page: who they are, how the console looks for them, and the ways they sign in (personal
tokens, browser sessions), plus their recent activity. Route: `routes/_authenticated.account.tsx` (no search params).
Reached from the account menu (top bar), "Profile settings" (`PROFILE_HREF` in `layout/app-layout.tsx`, a router link now).
It is not a sidebar item, so `nav.ts` is unchanged and `currentNavId` gives null for it, as in web/.

web/ split this into `/account/general` (tokens, sessions) and `/account/activity` behind a tab strip, with an identity card
above. Here it is one page with a section list (see Layout). The path is `/account`, not `/account/general`; the old
console keeps its own.

## What the person can do (parity with web/, plus what already existed in this app)

| Section         | Does                                                                                                                                     | API                                                                                   |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| Profile         | Read name, username, user id (copy), organization, organization role, current tenant, tenant role                                        | `GET /me` (already loaded by the shell)                                               |
| Appearance      | Theme (Light, Dark, System), time zone (browser, UTC or any IANA zone)                                                                   | none: this browser's storage (see below)                                              |
| Personal tokens | List (all tenants of the organization), create on a page of its own (name, permissions, registries, lifetime; secret shown once), revoke | `GET/POST /me/tokens`, `DELETE /me/tokens/{id}`, `GET /permissions`, registries lists |
| Sessions        | List, revoke one other session, revoke all other sessions                                                                                | `GET/DELETE /me/sessions`, `DELETE /me/sessions/{id}`                                 |
| Recent activity | Newest first, one action filter, cursor "Load more"                                                                                      | `GET /me/activity` (`action`, `cursor`, `limit`)                                      |

Every route is self service (`internal/api/me_self_service.go`), so the page renders for any role. One action needs a
permission: creating a personal token (`POST /me/tokens`) needs `tokens:self`, which reader, publisher and admin hold and auditor
and security manager don't. Without it, Create token stays in the header as an unavailable button with the reason, an info note in
the section says why and that revoking still works, the empty state offers no Create action, and `?form=token` shows the reason with
"Back to account" instead of the form (and loads no catalog). Listing and revoking your own tokens need nothing.

Kept from web/: every action above, the "This session" mark, no revoke for the current session (the server answers 403; the
account menu's Sign out is the way to end it), the secret shown exactly once. Changed: a personal token no longer carries the
person's whole role. It holds the permissions chosen when it is created, never more than the person holds (see Create token page).

New: Appearance (theme and time zone already existed in this app as an account-menu toggle and a per-page control on
Activity; they gain a home and "System"), date filter dropped (see Dropped), the section list.

Recent activity has the date range again: the shared period picker of Organization > Activity (presets Last hour, 24 hours, 7
and 30 days, plus a custom range, with the time zone control, all reused from `screens/activity/filters.tsx`). The default is the
same, **Last 24 hours**, for consistency; an empty default window offers "Show the last 30 days". Filters are page state, not URL.
Nothing from web/ is missing.

Not built because the API cannot do it: editing name, username or avatar (identity comes from the sign-in provider and there is
no update endpoint), changing email, notification preferences, renaming a token, changing a token's permissions or registries
after it is created (revoke it and create another), two-factor or password settings, deleting one's own account.

## Layout

Page header (list variant: title, description, no actions) > a two-column grid: sections at the left, `anchor-nav` at the
right (ANC: one list per page, 4 to 8 items, sticky; folds to a disclosure under the `cq-lg` container width, above the
sections). Five sections, each a plain `section-header` whose title is an `AnchorTarget` (link text equals heading, ANC-01),
its description, at most one ghost action (SCH-03):

1. **Profile**: `panel` with `avatar` (paired with the name), then a `description-list` (grid). Read only: a note says the
   identity comes from the sign-in provider (DSC-06: no edit action here because there is nothing to edit). Each role sits
   under its scope: Organization role after Organization (`org_role` from `/me`, named as on Organization members: Owner,
   Auditor or Viewer; "None" when null; the row is left out when an older server doesn't send the field), Tenant role after
   Current tenant (`role`, the raw role name, which may be a custom role's).
2. **Appearance**: `panel` (flush) around a `settings-row-group` with `apply="immediate"` (SET-01, SET-04): every row applies the
   moment it changes, so there is no Save button and no unsaved-changes guard to raise; the result is announced through the
   single live region (`useAnnounce`, keys `account:theme` and `account:zone`). Theme is a `segmented-control` (3 fixed
   options); time zone is a `combobox` (remote variant fed by a local filter: 420 zones is over the Select and static
   Combobox limits, SEL-01 and CMB-05).
3. **Personal tokens**: `table` (registry), with Permissions (a count) and Registries ("All registries" or a count) columns in
   place of the role. Action: Create token in the header, and in the empty state; it opens the create token page (below), and the
   new token's secret is shown by `secret-reveal` in a dialog once the page closes. Revoke is a `confirm-dialog`
   (CFM): one click when the token has not been used in the last 24 hours, typed name when it has (G-58 uses
   `credentialLastUsedAt`). Tokens are listed across every tenant of the organization with the tenant name (the API does this).
4. **Sessions**: `table` (registry). Revoking one session is immediate with a toast (it only ever affects the person; nothing to undo
   but signing in again); "Revoke other sessions" is a one-click `confirm-dialog`, shown only when there is another session.
   The device is "Chrome on macOS" from the raw User-Agent (`user-agent.ts`, ported from web/; unknown strings show raw).
5. **Recent activity**: `table` (ledger) with a filter in its toolbar (a radio `dropdown-menu`: the options are the API's
   `available_actions`, any count, so not a Select), a filtered-empty and a first-use empty state, and "Load more" (the feed has
   a forward cursor and no total, so no pagination footer). Actions read as in Organization > Activity (`formatAuditAction`).

Times use `lib/timestamp.tsx` in the person's chosen zone, exact UTC on hover and focus (G-43); changing the zone in Appearance
redraws them at once (one `useTimeZonePreference` in the page, resolved once and passed down).

## Invitations (sixth section, second on the page)

`invitations.tsx`, copy in `invitations.messages.ts`. A `table` (registry) of `GET /me/invites`: tenant in organization, role, invited
by, expires, Accept and Decline. Accept (`POST /me/invites/{id}/accept`) invalidates the list, identity, organizations and tenants,
then shows a success notice with "Switch to <tenant>" (`POST /tenants/{id}/sessions`, then a full navigation to the app root) and "Stay
here". Decline is a one-click `confirm-dialog` (`POST /me/invites/{id}/decline`): it can't be undone from here. Errors: 404 reads
as gone, 403 `forbidden` shows the server's message (no verified email), 403 `quota_exceeded` is the seat limit. The account menu's
Account item also says how many invitations are waiting. See the handoff notes.

## States

Loading: each table's own skeleton. Error: each table's error row with Try again (one automatic retry for a 5xx, none for a 4xx).
Empty: tokens (first use, with the Create action), sessions (no data), activity (first use, or "no activity for this action"
with Clear filters). Sessions 404: the server has no session store (the routes are only mounted with one), so the section shows
"Sessions are not available" instead of an error. Mutation errors: token create keeps the page and every choice and shows the reason at
the form (a refused permission names its keys, a refused lifetime or registry lands on its field); revoking all other sessions keeps its confirmation open with an inline error; revoking one session toasts the
error. Success: toast (`Created token ...`, `Revoked token ...`, `Revoked session ...`); secrets are never in a toast, announcement or
the DOM while masked.

## Theme and time zone live in this browser

There is no per-person preference in the API, so both are `localStorage` (`kurra-theme`, shared with the old console;
`kurra:time-zone`, shared with Activity). They do not follow the person to another browser; the descriptions say so.
`layout/theme.ts` gained `preference` and `setPreference` ("system" removes the stored value so the tokens follow
`prefers-color-scheme`) and broadcasts a change, so the account menu's toggle and this page never disagree.

## API gaps

- **No profile endpoint**: nothing to edit; a `PATCH /me` (display name, avatar) would add a real Profile form (per-section save,
  `inline-edit` for the name).
- **No per-person preferences** (theme, time zone, density, language): storing them server side would make them follow the person.
- **`POST /me/tokens`** takes a name, `permissions` (required), optional `registry_ids`, and a lifetime (`expires_in_days` or `never_expires`).
  A token's scope can't be changed after creation: there is no update endpoint.
- **`GET /me/tokens`** has no `last_used_ip`; `expires_at` is only present when the token has an expiry. It lists a token's scope
  (permission keys and registry ids), but the table shows only counts: the names of the registries are not resolved.
- **Sessions** have no location and no device name beyond the raw User-Agent; the routes 404 without a session store.
- **`/me/activity`** has no total, so no count and no page range; the actor is always the person, so no Actor column.
- **The current tenant on the create page and in the reveal dialog** is `me.tenant`; the create response names no tenant.

## Files

`account.tsx` (page, layout, zone state, switching to the create page, holding the new token for the reveal), `account-state.ts`
(the `form` search parameter), `section.tsx`, `profile.tsx`, `appearance.tsx`, `tokens.tsx` (list and revoke), `token-form.tsx` (the
create page), `token-model.ts` (what a token may be given, the starting sets, setting selections aside), `token-registries.tsx`,
`token-lifetime.ts` and `token-lifetime-field.tsx`, `token-reveal.tsx`, `sessions.tsx`, `my-activity.tsx`, `user-agent.ts`; copy in
`account.messages.ts`, `tokens.messages.ts` and `token-scope.messages.ts`; `lib/queries/account.ts`, `lib/types-account.ts`,
`lib/use-navigation-blocker.ts`. The permission picker and its grouping are the role form's (`screens/roles`).
Tests: `account.test.tsx` (mocked API: load, theme, zone, the create page with its validation, registries, lifetime and failures,
the one-time secret dialog, revoke, typed revoke, list error and retry, sessions, 404, activity filter and load more, axe),
`token-model.test.ts`, `token-lifetime.test.tsx`, `account.pseudo.test.tsx`, `user-agent.test.ts`, `layout/theme.test.tsx`;
`e2e/app/account.spec.ts` with `e2e/app/fixtures/account.ts` (mocked API).

## Bounded tables (how each list paginates, and why)

Before: `GET /me/tokens` and `GET /me/sessions` return every row in one response (the API has no cursor), and both tables drew
every row in the page (`virtualize={false}`), so 500 tokens made a 500 row page. Recent activity fetched 25 per request with
Load more, but the rows accumulated in one unbounded table, so many Load mores also grew the page.

Now every table is a bounded region: `scroll="self"` (R-30) with a `max-h-[28rem]` (`bounded.ts`), so the table scrolls inside
itself with a sticky header, and `virtualize` is left at `"auto"` (R-29): above 200 rows only the visible rows are in the DOM.
Tokens and sessions are small in practice and unpaginated by the API, so a bounded region beats client paging (nothing to
page through, search-by-eye keeps working). Recent activity keeps 25 per request with Load more (the feed is cursor based with
no total) in the same bounded region, the button in the table footer outside the scroller. Tested with 600 rows each.

## Sticky table header (the detach bug)

Cause: three tables in one page scope. In `scroll="page"` a table registers its header as a `column-header` sticky region in the
ambient `StickyScope`, and the store stacks every region of the same kind (`sticky-store.ts`, `offset += height`), so header 2
stuck at header 1's height and header 3 at both, instead of at the top. A header therefore stopped short of the top and rows
scrolled through the gap above it. Organization > Activity has one table, so it never showed. Fix here: each table is its own
`scroll="self"` region with its own `StickyScope`, so its header is at the top of its own region. The e2e measures it (header top
equals region top before and after the region and the page scroll; the header is the element hit at its own centre). The shared
store is unchanged; see HANDOFFS for the follow-up it needs.

## Row detail

A row expands (toggle with `aria-expanded`, full width region) to the same grid as Organization > Activity (`my-row-detail.tsx`
reuses its `Raw` box): time once (exact UTC on hover), raw action code (no copy), tenant, resource (with Copy), details. No actor
because `/me/activity` has none.

## Create token page (`?form=token`)

A page, not a dialog: the form has far more than five controls (CEF-01, DRW-10), so it follows the role form. `form=token` in the
search replaces the section list with an object-variant header ("Create personal token") and the form (`create-edit-form`, page
container, a tenant chip, a sticky action bar). Opening it pushes a history entry; Cancel and a successful create replace it. Leaving
with edits asks first, through the router blocker (`lib/use-navigation-blocker.ts`); a clean form closes silently. Fields, in order:

1. **Name** (required).
2. **Registries**: a `multi-select` of the tenant's live mirrors and hosted registries, grouped by ecosystem. None chosen means every
   registry of the tenant, including ones created later; the placeholder says "All registries" and the help says so.
3. **Days until expiry**, and "Never expires" only while no maximum is set (see Token lifetime).
4. **Permissions**: a "Start from" choice (Install and pull, which is the default, Install, pull, and publish, or No permissions), a
   count, and the role form's grouped, filterable `PermissionPicker`.

What a token may be given (`token-model.ts`, all of it also enforced by the server): only permissions the person holds themselves,
and, once any registry is chosen, only permissions whose `scope` is `registry` in `GET /permissions` (an older server's
`registry_scoped` flag when there is no `scope`; the client keeps no list of its own). A selected permission that a chosen registry
rules out is set aside, not lost: a warning names it, and clearing the registries brings it back. Nothing selected is "Choose at
least one permission." as a form error. The starting sets come from each key's `verb_class` in the catalog, never from its name:
Install and pull is every registry permission of class `pull`; Install, pull, and publish adds class `publish`. A `delete` class
permission is never in a starting set, even for an admin; it has to be chosen by hand.

The same form creates a service principal's token (`../service-principals/mint-token.tsx`): the caller passes a narrower
catalog, its own help text (`copy`), a `note` above the list and `explainError` for refusals only a principal has.

Errors keep the page and every choice. A refused permission (403 `permission_escalation`) names its keys under "Can't create this
token"; a refused registry or lifetime (422) lands on its own field, in kurra's wording; anything else shows the reason from
`useApiErrorCopy`. The catalog failing to load shows an error with Try again.

## The new token's secret

Creating closes the page and opens one dialog (`token-reveal.tsx`, `secret-reveal`): title "Token created", one warning ("This token is
shown once..."), the masked token with Copy and Reveal on the field row, a labelled summary (Name, Scope, Expires), the acknowledgement
checkbox, and Done as the only primary action, unavailable with a reason until the box is ticked. Escape, the close button and the
scrim are refused until then (secret-reveal OSR-06). Scope reads from what the server recorded, for example "2 permissions on 1
registry" or "12 permissions on all registries". One toast, from the form.

## Token lifetime

A token that doesn't say gets 90 days, or the tenant's effective `token_max_lifetime_days` (the tenant's value capped by the
organization's) when that is shorter. `POST /me/tokens` takes `expires_in_days` (a whole number of at least 1, at most that maximum
when one is set, else any) or `never_expires` (only while no maximum is set, never with `expires_in_days`); the 422s name the field.
`GET /me` carries `token_lifetime: { default_days, max_days }` for the current tenant, with `max_days` absent when no maximum is set.

The lifetime field (`token-lifetime-field.tsx`, `token-lifetime.ts`) shows "Days until expiry" with the default filled in, checked in
the client, and always sends the value shown. With no maximum it adds a "Never expires" checkbox, and choosing it takes the days
field away rather than greying it out. With a maximum the checkbox isn't offered. A server 422 on either field is mapped onto the
days field. The table's Expires column and the secret dialog show the real expiry ("No expiry", or the time with an Expired or
Expires soon word, within 7 days).
