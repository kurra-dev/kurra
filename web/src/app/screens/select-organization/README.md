# Select organization page (`/select-organization#token=...`)

Where the GitHub sign-in sends a person whose GitHub account belongs to several kurra organizations. Route:
`routes/select-organization.tsx` (address fragment `token`, read by `lib/fragment-token.ts`), a child of the root route and deliberately not of `_authenticated`: there is no
session to guard and no app frame to show. Old console equivalent: `web/src/screens/select-organization.tsx`.

## Functional requirements

Parameters: `token`, a signed one-time token the sign-in callback minted (`internal/githubauth` `SignSelectOrganizationToken`). It carries
the GitHub subject, email, login, name and avatar, expires after 15 minutes, and is not tied to a session or a user id.

Token handling:

- Read once from the address fragment into memory (a fragment is never sent to the server, a proxy or a referrer). The route then
  replaces the history entry with the same path without the fragment (router history `replace`), so the address bar, back button,
  screenshots and copy and paste never hold it. The lookup sends it in the `X-Kurra-Token` header, never in a URL.
- Never rendered, logged, put in a query key, data attribute, test id, title or error text. Sent only to the three endpoints below.
- A reload after that has no token and shows the unusable-link state, with Sign in again. That is the intended trade.
- Reading the list does not use the token up. Choosing an organization, and Create an organization, each use it up (single use, the
  server records its nonce before it does anything else).

| State                       | Shows                                                                                                    | API                                                                              |
| --------------------------- | -------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------- |
| Loading                     | A spinner in the centered card                                                                           | `GET /oauth/github/select-organization` (header `X-Kurra-Token: T`)              |
| Missing, malformed, expired | "This sign-in link can't be used" and Sign in again (`SIGN_IN_PATH`)                                     | the same call answering 400, or no token at all (no call is made)                |
| Lookup failed otherwise     | "Couldn't load your organizations", the reason from `useApiErrorCopy`, Try again, Sign in again          | the same call answering 5xx, 429 or no answer                                    |
| List                        | Who is signing in, "member of N organizations", the organizations sorted by name, Create an organization | `{ login, name, avatar_url, organizations: [{ id, name, role, tenant_count }] }` |
| Empty list                  | A sentence saying the account belongs to none now; Create an organization becomes the primary action     | same                                                                             |

An organization row is a button: its tile with initials, the name, then "role, N tenants" (just the tenant count when the role is empty).
There is one primary action on the page at most. The rows are the choice; Create an organization is secondary, unless the list is
empty. One organization is shown as a choice like any other: nothing picks it for the person, because choosing spends the token.

What each action does:

- Choose an organization: `POST /oauth/github/select-organization` with `{ token, organization_id }`. The server re-checks membership,
  sets the session cookie and answers `{ ok: true }`. The page then does a full navigation to `${APP_BASE}/` (the cookie was just set and
  nothing cached is valid; the index route sends the person on). The target is fixed: the server sends no address back and the page never
  navigates to anything it was handed.
- Create an organization: `POST /oauth/github/select-organization/new-organization` with `{ token }`. The server answers
  `{ onboarding_token }`; the page does a full navigation to `${APP_BASE}/onboarding#token=<encoded>`, where the Onboarding page (with
  "already a member" wording) asks for the organization and tenant names. Signup being disabled, a seat limit or a missing verified email
  show up there, not here, because this call only mints a token.

Errors:

- 422 on either POST: the token was refused (used, invalid, expired). The card becomes "Your sign-in has expired" with Sign in again.
- 404 on choosing: the person no longer belongs to that organization. The token is already spent, so the card becomes "That organization
  isn't available" with Sign in again.
- Anything else (403, 429, 5xx, no answer): an inline error with the reason from `useApiErrorCopy`; the list stays and can be tried
  again. A retry after the server consumed the token comes back as 422 and ends in the expired state.
- An answer to Create an organization with no token ends in the expired state rather than navigating.

Double submit: while a POST is in flight, and after one succeeded, every row and the Create button are locked, so a second click or the
other action cannot spend the token twice. Locked rows use `aria-disabled` (not `disabled`) so keyboard focus is not lost.

Focus and layout: the h1 takes focus when the list, the dead end or the failure appears. Rows and buttons are at least 44px high. One
column, 320px safe, light and dark from the tokens. No motion beyond the shared spinner.

Layout decision: the old page was a centered card on the bare canvas with no brand region, so this keeps that placement and uses the same
bare-canvas card as Onboarding (the sign-in page keeps its brand region by the owner's decision; this page is not a sign-in form).

Audit: the endpoints write no event of their own; the session is created through the shared sign-in path (`SignInAfterOnboarding`), which
records the session creation with the GitHub login as the handle.

## Files

`select-organization.tsx` (page), `select-organization.messages.ts` (all copy), `../../lib/queries/select-organization.ts` (calls and
hooks, shapes). Tests: `select-organization.test.tsx` (behavior, axe), `select-organization.pseudo.test.tsx` (copy);
`e2e/app/select-organization.spec.ts`.
