# Onboarding page (`/onboarding#token=...`)

Where the GitHub sign-in sends a browser that has no session yet. Route: `routes/onboarding.tsx` (address fragment `token`, read
by `lib/fragment-token.ts` and removed from the address once read), a child of the root route and deliberately not of
`_authenticated`: there is no session to guard and no app frame to show. The signed, single-use token in the address is the page's
only authority; the lookup sends it in the `X-Kurra-Token` header, never in a URL. Old console equivalent: `web/src/screens/onboarding.tsx`.

## What the person can do

| State                          | Shows                                                                                                  | API                                                    |
| ------------------------------ | ------------------------------------------------------------------------------------------------------ | ------------------------------------------------------ |
| Loading                        | A spinner in the centered card                                                                         | `GET /oauth/github/onboarding` (header `X-Kurra-Token`) |
| Missing, invalid, expired link | "This sign-in link can't be used" and Sign in again (goes to `SIGN_IN_PATH`)                           | the same call answering 400, or no token in the URL    |
| Pending invitation             | Who is signing in, "<inviter> invited you to join <tenant> as <role>", expiry, Accept invitation       | `POST /oauth/github/onboarding/accept-invite`          |
| ...and a secondary action      | "Create your own organization instead" reveals the create form under the invitation                    | `POST /oauth/github/onboarding`                        |
| No invitation                  | The create form (organization name, first tenant name defaulting to Production), with the "already a member" wording variant | `POST /oauth/github/onboarding`        |
| Invite-only deployment (`can_create_organization: false`) | No create form, and no "create instead" action under an invitation. Without an invitation: "No invitation found for this GitHub account" and Sign in again | none |

Success (either POST) is a full navigation to `${APP_BASE}/` (the index route redirects to Search), because the cookie was just set
and nothing cached is valid.

## Rules the page keeps

- The token works once. While a POST is in flight, and after one succeeded, every control is locked (`busy`), so a double click or a
  second route into the other POST cannot spend it twice.
- A 422 on accept-invite, or a 422 without a field list on create, means the token itself was refused: the page swaps to "Your
  sign-in has expired" with Sign in again.
- A 404 on accept-invite means the invitation is gone but the sign-in is still good: the page says so and shows the create form.
- A 403 `forbidden` (no verified email on the GitHub account) shows the server's own message, which is written for a person. A 403
  `quota_exceeded` on accept is the seat limit and has its own sentence. Everything else uses `useApiErrorCopy`.
- Field errors from a 422 (`org_name`, `tenant_name`) are written next to their fields. `api.ts` reads the field list from
  `details` (the /api/v1 name) or `fields` (the OAuth routes' name).

## Files

`onboarding.tsx` (page), `onboarding.messages.ts` (all copy), `../../lib/queries/invites.ts` (calls and hooks),
`../../lib/types-invites.ts` (shapes). Tests: `onboarding.test.tsx` (behavior, axe), `onboarding.pseudo.test.tsx` (copy).
