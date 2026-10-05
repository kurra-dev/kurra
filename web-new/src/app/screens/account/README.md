# Account page (`/account`)

The signed-in person's own page: who they are, how the console looks for them, and the ways they sign in (personal
tokens, browser sessions), plus their recent activity. Route: `routes/_authenticated.account.tsx` (no search params).
Reached from the account menu (top bar), "Profile settings" (`PROFILE_HREF` in `layout/app-layout.tsx`, a router link now).
It is not a sidebar item, so `nav.ts` is unchanged and `currentNavId` gives null for it, as in web/.

web/ split this into `/account/general` (tokens, sessions) and `/account/activity` behind a tab strip, with an identity card
above. Here it is one page with a section list (see Layout). The path is `/account`, not `/account/general`; the old
console keeps its own.

## What the person can do (parity with web/, plus what already existed in this app)

| Section         | Does                                                                               | API                                                   |
| --------------- | ---------------------------------------------------------------------------------- | ----------------------------------------------------- |
| Profile         | Read name, username, role, user id (copy), organization, current tenant            | `GET /me` (already loaded by the shell)               |
| Appearance      | Theme (Light, Dark, System), time zone (browser, UTC or any IANA zone)             | none: this browser's storage (see below)              |
| Personal tokens | List (all tenants of the organization), create by name (secret shown once), revoke | `GET/POST /me/tokens`, `DELETE /me/tokens/{id}`       |
| Sessions        | List, revoke one other session, revoke all other sessions                          | `GET/DELETE /me/sessions`, `DELETE /me/sessions/{id}` |
| Recent activity | Newest first, one action filter, cursor "Load more"                                | `GET /me/activity` (`action`, `cursor`, `limit`)      |

No permission gates any of it: every route is self service and open to any role (`internal/api/me_self_service.go`), so the
page renders for a viewer. There is nothing to hide, and no permission empty state.

Kept from web/: every action above, the "This session" mark, no revoke for the current session (the server answers 403; the
account menu's Sign out is the way to end it), the personal-token rule "no role to pick, it carries your own permissions" (in the
section description), the secret shown exactly once.

New: Appearance (theme and time zone already existed in this app as an account-menu toggle and a per-page control on
Activity; they gain a home and "System"), date filter dropped (see Dropped), the section list.

Recent activity has the date range again: the shared period picker of Organization > Activity (presets Last hour, 24 hours, 7
and 30 days, plus a custom range, with the time zone control, all reused from `screens/activity/filters.tsx`). The default is the
same, **Last 24 hours**, for consistency; an empty default window offers "Show the last 30 days". Filters are page state, not URL.
Nothing from web/ is missing.

Not built because the API cannot do it: editing name, username or avatar (identity comes from the sign-in provider and there is
no update endpoint), changing email, notification preferences, per-token role or expiry choice (`POST /me/tokens` takes only
`name`), renaming a token, two-factor or password settings, deleting one's own account.

## Layout

Page header (list variant: title, description, no actions) > a two-column grid: sections at the left, `anchor-nav` at the
right (ANC: one list per page, 4 to 8 items, sticky; folds to a disclosure under the `cq-lg` container width, above the
sections). Five sections, each a plain `section-header` whose title is an `AnchorTarget` (link text equals heading, ANC-01),
its description, at most one ghost action (SCH-03):

1. **Profile**: `panel` with `avatar` (paired with the name), then a `description-list` (grid). Read only: a note says the
   identity comes from the sign-in provider (DSC-06: no edit action here because there is nothing to edit).
2. **Appearance**: `panel` (flush) around a `settings-row-group` with `apply="immediate"` (SET-01, SET-04): every row applies the
   moment it changes, so there is no Save button and no unsaved-changes guard to raise; the result is announced through the
   single live region (`useAnnounce`, keys `account:theme` and `account:zone`). Theme is a `segmented-control` (3 fixed
   options); time zone is a `combobox` (remote variant fed by a local filter: 420 zones is over the Select and static
   Combobox limits, SEL-01 and CMB-05).
3. **Personal tokens**: `table` (registry). Action: Create token in the header, and in the empty state. Create is a
   `create-edit-form` dialog (1 field, so a dialog, CEF-01; name required, inline `field` error, unsaved guard for free) whose
   next step is `secret-reveal` (masked, Reveal, Copy, acknowledge before Done, dismiss guard). Revoke is a `confirm-dialog`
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
"Sessions are not available" instead of an error. Mutation errors: token create keeps the dialog open and shows the server's
message at the form; revoking all other sessions keeps its confirmation open with an inline error; revoking one session toasts the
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
- **`POST /me/tokens`** takes a name and an optional `expires_in_days`; no narrower role. A token always carries the person's whole role.
- **`GET /me/tokens`** has no `last_used_ip`; `expires_at` is only present when the token has an expiry.
- **Sessions** have no location and no device name beyond the raw User-Agent; the routes 404 without a session store.
- **`/me/activity`** has no total, so no count and no page range; the actor is always the person, so no Actor column.
- **The current tenant in the token dialog** is `me.tenant`; the create response names no tenant.

## Files

`account.tsx` (page, layout, zone state), `section.tsx`, `profile.tsx`, `appearance.tsx`, `tokens.tsx`, `sessions.tsx`,
`my-activity.tsx`, `user-agent.ts`, `account.messages.ts` (all copy); `lib/queries/account.ts`, `lib/types-account.ts`.
Tests: `account.test.tsx` (mocked API: load, theme, zone, create with validation and secret, create failure, revoke, typed
revoke, revoke failure, list error and retry, sessions, revoke, 404, activity filter and load more, axe),
`user-agent.test.ts`, `layout/theme.test.tsx`; `e2e/app/account.spec.ts` with `e2e/app/fixtures/account.ts` (mocked API).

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

## Create token dialog

One dialog, two steps. Step 1: title "Create personal token", a required Name field and an Expires in (days) field, tenant tag. Step 2 replaces the whole content
(`ownHeader`): title "Token created", one warning ("This token is shown only once. Copy it now and store it securely."), the masked
token with Copy and Reveal on the field row, a labelled summary (Name, Permissions "Same as your account", Expires), the
acknowledgement checkbox, and Done as the only primary action, unavailable with a reason until the box is ticked. Escape, the close
button and the scrim are refused until then (secret-reveal OSR-06), with the checkbox focused and a warning. One toast, from the dialog.

## Token lifetime

`POST /me/tokens` takes an optional whole number `expires_in_days` (at least 1, at most the effective `token_max_lifetime_days`, the
tenant's value capped by the organization's); omitted, the server applies that effective value, or no expiry when none is set. Above
the ceiling, or not a whole number of at least 1, is a 422 with `details` naming `expires_in_days`. `GET /me` carries
`token_lifetime: { default_days, max_days }` for the current tenant, absent when no expiry is configured.

The create dialog's second field (`token-lifetime-field.tsx`, `token-lifetime.ts`) is "Expires in (days)": default and maximum from
`me.token_lifetime`, checked in the client, the shown value always sent, a server 422 mapped onto the field. Without `token_lifetime`
(no expiry configured, or a server that predates it) the field is optional and unbounded: blank sends the name only, a value is sent
as is. On an older server that value is ignored, and the reveal summary (the real `expires_at`) tells the truth. The table's Expires
column and the reveal summary show the real expiry ("Never", or the time with an Expired or Expires soon word, within 7 days).
