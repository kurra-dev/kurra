# Sign-in page (`/sign-in?next=...&error=...`)

Where a signed-out person starts: the page that continues with GitHub or the instance's single sign-on. Route: `routes/sign-in.tsx`, a child of the root route and
deliberately not of `_authenticated`: there is no session to guard and no app frame to show (no menu, no shell).

## Layout

The page keeps the composition of the old console's sign-in page, built from this app's tokens, type, logo, buttons and ecosystem tiles.
This is an owner decision that overrides the "bare canvas, logo only" guidance for this page.

- Two regions side by side from 1024px wide (this app clears the default breakpoints, so the class is `min-[1024px]:`). Left, the brand region (`aside`, `data-slot="sign-in-brand"`, 60% wide, `bg-subtle`),
  top to bottom: the shared logo (`BareHeader`), the tagline, the ecosystem list (shared `EcosystemTile`, named, small), and `kurra.dev`
  at the foot. Right, the sign-in region (`main`, vertically centred, 340px column), top to bottom: heading, supporting sentence,
  the one primary button, the two notes.
- Below 1024px the brand region is hidden (tagline, chips and footer go with it) and the logo moves above the sign-in column so the
  page never loses its identity.
- The ecosystem chips are a labelled list ("Supported package registries") of plain text tiles: no links, buttons or tab stops.
- Alerts (callback failure, provider check) sit in the sign-in column between the sentence and the button.

## The flow as it works

1. A guard (`_authenticated`, `_focused`, the index route, the 401 status page, the Terraform authorize page, sign out, the onboarding
   dead ends) sends the browser to `/dashboard/sign-in?next=<address>` (`signInUrl` in `lib/paths.ts`).
2. The page asks `GET /oauth/providers` (public) which methods exist. GitHub configured: the primary button is a plain link to
   `/oauth/github/login?next=<address>`. A self-hosted server whose config file sets `auth.mode` to `oidc` or `saml` lists one
   `sso` entry instead (`name`, `login_url: /sso/<connection id>/login`): the primary button links there (steps 3 to 5 then belong
   to the single sign-on login, not `internal/githubauth`). Not configured: a notice and no button.
3. `internal/githubauth` `LoginHandler` stores a validated `next` in a short-lived HttpOnly cookie (`isSafeRedirectPath`: a path, no
   scheme, no host, no `//`, no backslash) and redirects to GitHub with a random `state` (also a cookie).
4. `CallbackHandler` checks `state`, exchanges the code, reads the identity, then provisions:
   - signed in: session cookie set, redirect to the validated `next`, else `/dashboard/`;
   - new person, no organization: `/dashboard/onboarding#token=...` (this app's Onboarding page; the token is in the fragment so it
     reaches no server, proxy or log);
   - member of several organizations: `/dashboard/select-organization#token=...` (this app's Select organization page, see
     `screens/select-organization`).
5. A failure goes back to this page when `next` points into the console (`/dashboard/...`, or the old `/dashboard-new/...`):
   `/dashboard/sign-in?error=<code>&next=<address>`. Anyone else (the Terraform bridge, no `next`) gets the unchanged plain responses.

## Requirements

| Case                                        | Shows                                                                                                              |
| ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| Checking providers                          | Heading and sentence at once, a spinner with "Checking sign-in options" where the button will be                   |
| GitHub configured                           | Primary link "Continue with GitHub" to the login endpoint with `next`; two short notes; no other primary action    |
| Single sign-on configured                   | Primary link "Continue with <name>" ("Continue with single sign-on" without a name) to `/sso/<id>/login`; one note |
| Both listed                                 | The single sign-on link first, GitHub as a secondary link below it                                                 |
| Single sign-on path not `/sso/<uuid>/login` | The entry is ignored (the page reads as if the server never listed it)                                             |
| No method configured                        | Warning "Sign-in isn't set up" saying who can fix it; no button                                                    |
| The provider check failed                   | Error "Couldn't check sign-in options" with Try again (repeats the check)                                          |
| `?error=<code>`                             | An error alert above the button with the code's own title and sentence; the button stays (it is the retry)         |
| Unknown code                                | The generic "Something went wrong"; the raw value is never shown, put in an attribute or used in a link            |
| Dev build and a `-tags devlogin` server     | An extra "Development sign-in" section listing the seeded personas; signing in as one moves to `next`              |

Error codes (set by the callback, mapped in `sign-in.messages.ts`): `access_denied` (declined on GitHub), `provider_error` (any other
error GitHub reports), `invalid_state` (missing or mismatched state: expired or started elsewhere), `exchange_failed` (code
refused), `identity_failed` (GitHub account details unavailable), `signup_disabled` (no account and self-signup is off),
`email_required` (no verified email), `seat_limit` (organization full), `internal` (server error).

## Rules the page keeps

- `next` is a path into this app and nothing else (`consoleNextPath`: `/dashboard` prefix; an old `/dashboard-new` prefix is
  accepted and mapped to `/dashboard` so stale cookies and links keep working; no dot segments even when percent-encoded, no backslash, tab/newline/CR stripped, never the sign-in page itself). The route
  validates it once; the page only ever receives the sanitized value. The server validates it again.
- The login link is built from the provider id, never from a path the server sent. The single sign-on path is accepted only when
  it matches `^/sso/[0-9a-f-]{36}/login$`, and the link is rebuilt from the connection id it holds.
- A signed-in visit does not show the page: a full navigation to `next`, else the app's home (Search).
- One primary action. The heading takes focus on load; the next Tab stop is the sign-in link. Errors use the shared inline alert,
  plain words, sentence case, no em dashes. The document title is "Sign in | Kurra".
- Dev sign-in lives in `src/app/dev/sign-in-dev-login.tsx`, imported only behind `import.meta.env.DEV`, so a production bundle has
  neither the code nor any credential. It shows only when the persona endpoints answer.

## Files

`sign-in.tsx` (page), `sign-in.messages.ts` (all copy and the code map), `providers.ts` (provider query, login link),
`../../lib/next-path.ts` (`consoleNextPath`), `../../lib/paths.ts` (`SIGN_IN_PATH`, `signInUrl`), `../../lib/guards.ts`
(`leaveSignInIfSignedIn`), `../error-pages/bare-header.tsx` (the shared logo). Tests: `sign-in.test.tsx`, `sign-in.pseudo.test.tsx`,
`e2e/app/sign-in.spec.ts`. Backend: `internal/githubauth/failure.go`, `internal/api/auth_providers.go`.
