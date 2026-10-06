# Terraform CLI login page (`/terraform-authorize`)

The browser step of `terraform login` and `tofu login`: a signed-in person approves or denies the command line tool, and the
browser hands the answer to the tool's listener on their own computer. Route: `routes/_focused.terraform-authorize.tsx`
(search params: the five login parameters below). Old console equivalent: `web/src/screens/terraform-authorize.tsx`.

It is a focused task page: signed in, but no app frame. `routes/_focused.tsx` is a pathless layout with the same sign-in
guard as `_authenticated` (and `AuthProvider`) and no `AppLayout`; any later shell-less authenticated page goes under it.

## The flow (server side, `internal/api/terraform_oauth.go`)

1. The CLI reads `/.well-known/terraform.json` from the registry host. `login.v1` names a `client` (`kurra-terraform-cli`, or
   `kurra-terraform-cli:<registry host>` for a registry hostname), the `authz` and `token` endpoints on the console host, and
   `ports` 10000 to 10010.
2. The CLI opens `GET /oauth/terraform/authz?redirect_uri&state&client_id&code_challenge&code_challenge_method` in the browser.
   The server validates it (below) and redirects to this page with the same five parameters, rebuilt from the validated
   values. The redirect always targets this console: `/dashboard-new/terraform-authorize`.
3. This page asks the person. Approve: `POST /oauth/terraform/authorize` (session cookie plus the `X-Kurra-Session` header)
   with the five parameters, plus the lifetime and, for a login that names no registry, the registries chosen on the page. The
   server validates again, checks the signed-in person's tenant owns the registry when the client id names one, checks the person
   holds `tokens:self` (a login mints a personal token) and `terraform:pull` themselves, and answers `{ redirect_uri }`: the CLI's callback with `code` and `state` added. The code is
   an HMAC-signed, five minute, single use value carrying the person's tenant, role, user id, the callback, the client id, the PKCE
   challenge, the registries and the lifetime. It is minted at approval, not when the page loads.
4. The browser goes to that callback. The CLI calls `POST /oauth/terraform/token` with the code and its PKCE verifier. Only then
   does the server create the token: an ordinary personal token named `terraform login`, in the person's tenant, holding the
   `terraform:pull` permission and nothing else, limited to the registry when the login named one, and living for the chosen
   lifetime (90 days, or the tenant's lower maximum, when none is chosen).

Server rules the page relies on and must not weaken: `redirect_uri` is `http` on `127.0.0.1`, `localhost` or `::1` with a port from
10000 to 10010; PKCE with `S256` and a challenge of at least 43 characters; a non-empty `state`; a known `client_id`; the code is
single use and expires; the token request must repeat the same `redirect_uri` and `client_id` and prove the verifier.

## Parameters and checks (`request.ts`)

| Parameter               | Rule (mirrors the server)                                                                | If it fails                    |
| ----------------------- | ---------------------------------------------------------------------------------------- | ------------------------------ |
| `redirect_uri`          | plain `http`, host `127.0.0.1`, `localhost` or `[::1]`, port 10000 to 10010, no userinfo | "isn't on this computer"       |
| `state`                 | present (echoed back untouched, never shown)                                             | "missing required information" |
| `client_id`             | `kurra-terraform-cli`, or that plus `:<lowercase registry host>`                         | "doesn't recognize"            |
| `code_challenge`        | present, at least 43 characters                                                          | "security check"               |
| `code_challenge_method` | `S256`                                                                                   | "security check"               |

The page is stricter than the server on the callback (no backslash, whitespace or userinfo, so a browser can never read it as
another host). Why the page checks at all: the server checks on approve, but **deny never reaches the server**, so this check is
the only thing between the page and a navigation. Nothing is ever navigated to unless `parseCallback` accepted it.

## What the person sees

An invalid request shows no consent, no Authorize or Deny, makes no API call and navigates nowhere: the heading "This login
request can't be used", one sentence for the reason (written per case, and the callback one says nothing was approved), and one
way out, "Open kurra" (the console home). A valid request shows, in this order:

- Who is signed in (name, organization), so a person on the wrong account notices.
- The heading "Authorize Terraform CLI" (it takes focus on load), and one sentence: a terminal asks for access because someone ran
  `terraform login` or `tofu login`, continue only if that was you.
- A description list, "What you're approving": application (Terraform or OpenTofu command line), registry (only when the client id
  names one), tenant, and scope ("Install modules and providers, with the `terraform:pull` permission"). It no longer lists the
  signed-in person's role: the token holds one permission whatever the role. It still doesn't list the token name or where the
  result is sent.
- When the person lacks `terraform:pull`, a warning before approving says authorizing will fail and who to ask. Authorize stays
  available (it is not disabled), and the server's refusal is explained if they go ahead. Lacking `tokens:self` (auditor, security
  manager) gets its own warning, which takes precedence, and the server's 403 `forbidden` is explained in the same words.
- Choices, each with a default so approving without touching them is the safe path: **Registries** (only for a login that names no
  registry; none chosen means all; a login for a registry host is limited to that registry, so the page doesn't offer it) and
  **Days until expiry** (the default from `GET /me` `token_lifetime`, at most its `max_days`; "Never expires" only while there is no
  maximum, and choosing it takes the days field away). Errors show on the field after the first Authorize.
- A note: the token is created when the command line collects it, and can be revoked under Account, Personal tokens.
- One primary action, "Authorize Terraform CLI", and a secondary "Deny access".

## Outcomes

| Action / event                                        | What happens                                                                                                                                                                                        | CLI is told                      |
| ----------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------- |
| Authorize, 200                                        | The answer is accepted only if it is a valid callback on the same origin and path as the request; the browser goes there. The page shows "Access authorized. Returning to your terminal." and locks | callback with `code` and `state` |
| Authorize, answer points elsewhere                    | Error alert, no navigation, can retry                                                                                                                                                               | nothing                          |
| Deny                                                  | No request. The browser goes to the callback with `error=access_denied` and the `state` (RFC 6749 4.1.2.1)                                                                                          | `error=access_denied`            |
| 401 on authorize                                      | Full navigation to sign-in with `next` set to this exact address, parameters included                                                                                                               | nothing (the CLI keeps waiting)  |
| 422 on a lifetime or registry                         | The error on that field, in kurra's wording; the page stays and the person can change it and try again                                                                                              | nothing                          |
| 403 `permission_escalation` (lacks `terraform:pull`)  | Alert "Can't authorize Terraform CLI" saying the person can only give permissions they hold; can retry                                                                                              | nothing                          |
| 403 `forbidden` without `tokens:self`                 | Alert "Can't authorize Terraform CLI" saying the role lacks `tokens:self` and a tenant admin can grant it; can retry                                                                                | nothing                          |
| 400, or 422 on anything else                          | The "can't be used" page with "kurra refused the request"; no retry                                                                                                                                 | nothing                          |
| 403 (signed in to another tenant than the registry's) | Alert showing the server's own sentence (it is written for a person); can retry, and the tenant chooser is there                                                                                    | nothing                          |
| 404, 5xx, network                                     | Alert with the shared `useApiErrorCopy` wording; can retry                                                                                                                                          | nothing                          |

There is no expired state on the page: the code is minted at approval, so the page itself does not age. If the CLI has stopped
listening (it timed out), the browser's own "can't connect to localhost" page is what the person sees; the page cannot detect it.
A code the CLI collects after five minutes, or twice, is refused by the token endpoint and the CLI reports it.

## Not signed in, and tenants

Cold load of the deep link: the `_focused` guard calls `GET /me`; on failure it does a full navigation to
`/dashboard/?next=<this address>` (the classic console's sign-in, same session cookie), and the full query string survives
because `next` carries the whole path and search. After sign-in the person lands back on the page.

A person who belongs to several tenants of the organization gets a "Tenant for the token" chooser (`GET
/organizations/{org}/tenants/mine`). The token belongs to the session's tenant, so choosing another one posts
`POST /tenants/{id}/sessions` (the same switch as the shell) and reloads the same address, parameters included. The help text
says plainly that this also switches the tenant they work in. A person with one tenant sees the tenant as a row, no chooser.

## Security properties kept

- No open redirect: callback validated before display, before approve (server and page) and before deny; the server's answer is
  re-validated against the request; `state` is only ever put in a query string through `URLSearchParams`.
- Code interception: PKCE S256 is mandatory and enforced by the server; the code reaches only a loopback listener on this
  computer. The page never shows or stores the code, the challenge or the state (not in the DOM, title, storage or logs).
- CSRF: the approve call carries `X-Kurra-Session`; the server rejects a session call without it. A link can pre-fill the
  request but only a click on Authorize can approve it, and focus starts on the heading so Enter cannot approve by accident.
- Consent clarity: the person sees the account, tenant, registry and scope, and the lifetime and registries as choices, before
  approving, and denying tells the CLI.
- Double submit: both buttons lock while a request is in flight and after success or deny (`busy`), so one click is one code.
- Clickjacking: the SPA is served with the console CSP (`internal/api/spa.go`); the page adds no framing.

## Copy and i18n

All copy is in `terraform-authorize.messages.ts` (Lingui `t` with explicit ids and translator comments, ICU `plural`; the
catalogs are `src/locales/*/app.po`, refreshed with `npm run i18n:extract`). The folder is registered in
`eslint-rules/i18n-migrated.js`, so `lingui/no-unlocalized-strings` is an error here. Sentence case, no em dashes, buttons are a
verb plus an object, errors say what happened then what to do, no raw ids (the user id is not shown; the registry host and
`localhost:10000` are data). Error bodies come from `useApiErrorCopy`. `terraform login` and `tofu login` are commands and stay
as typed.

## Files

`terraform-authorize.tsx` (page), `request.ts` (parameter and callback checks, the two navigation targets),
`terraform-authorize.messages.ts` (all copy; the lifetime and registries copy and fields are shared with the create token page:
`../account/token-lifetime.ts`, `../account/token-registries.tsx`, `../account/token-scope.messages.ts`),
`../../lib/queries/terraform.ts` (the approve call), `../../routes/_focused.tsx`
(shell-less guard layout), `../../routes/_focused.terraform-authorize.tsx` (route). Tests: `request.test.ts` (callback and
target rules), `terraform-authorize.test.tsx` (behavior, navigation spy, axe), `terraform-authorize.pseudo.test.tsx` (copy);
e2e: `e2e/app/terraform-authorize.spec.ts`.
