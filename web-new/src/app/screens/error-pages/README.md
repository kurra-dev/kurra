# Status pages (404, 401, 403, 500, 503)

The pages people see when something is wrong at the level of the whole page: no such address, no session, no access, an
unexpected error, no server. They are not in the wireframes, so they are composed from the design system's rules: one h1 that
takes focus, a plain sentence, a primary then a secondary action, sentence case, no jargon, no stack traces.

Code lives here, in `screens/error-pages/`, not in `components/`: they depend on the router, the session and the app's own
copy, and the design-system component layer stays free of those. `ErrorPage` is the one shared piece (`error-page.tsx`); the
per-status pages (`pages.tsx`) compose it.

## The five pages

| Status | Title                              | Primary      | Secondary | Notes                                                                                                 |
| ------ | ---------------------------------- | ------------ | --------- | ----------------------------------------------------------------------------------------------------- |
| 404    | Page not found                     | Go to Search | Go back   |                                                                                                       |
| 401    | You're signed out                  | Sign in      |           | A real link to `/dashboard/sign-in?next=<current path>` (`signInUrl`). Never redirects by itself. |
| 403    | You don't have access to this page | Go to Search | Go back   | Names the area (a `NAV_ITEMS` id) and the permission when the caller has them.                        |
| 500    | Something went wrong               | Reload page  | Go back   | A copyable reference: `<id> <UTC time> <path>`. The real error goes to `console.error` only.          |
| 503    | kurra can't reach the server       | Try again    |           | Also 502, 504 and a request that got no answer. "Changes you already saved are not affected."         |

One 404 variant: the sign-in callback sends a person who belongs to several organizations to
`/dashboard/select-organization?token=...`, a page this app does not have. That exact path shows "Choosing an
organization isn't available yet" with a Sign in link instead of "Page not found" (`isSelectOrganization` in `pages.tsx`;
the token in the address is never shown). Remove it when the real page lands.

Every page: the status code as a mono caption ("Error 404", not a heading), one h1 that takes focus on mount
(`tabIndex={-1}`), a document title per status ("Page not found | kurra"), restored on unmount. No `role="alert"`: these are
whole pages, not messages that appear in an existing one. Actions are real buttons and links, 44px on coarse pointers (button
tokens), and the layout is a single column that reflows to 320px.

Go back uses history when there is any, else goes to Search (a page opened in a new tab has nothing to go back to).

## Two chromes

- **bare**: a canvas with the logo mark and the product name, its own `<main>`, no menu. Used when there is no session context:
  an address outside the app frame while signed out, the 401 page, and any error above the authenticated layout (including the
  session call failing, so the pre-auth 500 and 503).
- **shell**: the content only, drawn in the app frame's content area so the menu stays usable. The frame already owns `<main>`.
  Used for everything that happens below the authenticated layout.

The chrome is not a prop people have to remember: `AppLayout` mounts `ShellChromeProvider`, and `ErrorPage` reads it
(`useErrorChrome`). An error page rendered anywhere under the frame is in-shell, anywhere else bare. `chrome="bare"` forces it
(the frame uses this when it gives way to the 503 page, because it cannot build its menu).

## Wiring

- `router.ts`: `defaultErrorComponent: RouteError` and `defaultNotFoundComponent: NotFoundRoute`. A route's error replaces
  only that route's content, so under `/_authenticated` it renders inside the frame (shell) and above it bare.
- `RouteError` maps by `statusOf(error)`: APIError 401 to the 401 page, 403 (or a `ForbiddenError`) to 403, 404 to 404,
  502/503/504 and `NetworkError` to 503, anything else to 500. The 503 Try again resets the boundary and runs
  `router.invalidate()`.
- Root `notFoundComponent: RootNotFound`: an address that matches no route has run no layout guard, so it asks for the cached
  identity. Signed in: the 404 inside `AppLayout`. Not signed in: bare. (It renders nothing for the moment the identity call is
  pending.)
- `_authenticated` has `notFoundComponent: NotFoundRoute` so a `notFound()` thrown by a page draws in the frame.
- `_focused` (no frame) keeps the bare chrome for everything.
- Sign-in guards are unchanged for a 401: `ensureMe` returns null only for 401 and the layouts still leave to sign-in with
  `next`. Any other failure of the identity call now throws, so a server outage shows the 503 page instead of bouncing a signed
  in person to sign-in. The query client's own 401 handling for page queries is untouched.
- `lib/api.ts`: a `fetch` that never gets an answer throws `NetworkError` (not a bare `TypeError`, which a render bug also is);
  `isOutage(error)` is true for it and for 502/503/504.

### Route-level permission (403)

`requirePermission(me, permission, navId?)` in `lib/guards.ts` throws a `ForbiddenError`; call it from a route's `beforeLoad`
(the parent's `me` is in `context`):

```ts
beforeLoad: ({ context }) =>
  requirePermission(context.me, "governance:read", "governance"),
```

It is applied to the routes whose menu item has a permission in `layout/nav.ts` and that exist in this app: Governance,
Security advisories and Policies (`governance:read`). Settings and Tenants are not built here yet; add the call when their routes
land. The menu still hides what a person can't use, and pages keep their own in-page forbidden states for 403 answers from the
API. The guard is UX; the server is the gate.

### Backend down (503) for pages

- The frame's own queries (`me` in the guard, organizations and tenants in `AppLayout`) already show the 503 page.
- A page adopts it with `OutageGate`, no rewrite needed:

  ```tsx
  <OutageGate error={query.error} onRetry={() => void query.refetch()}>
    {existing generic error state}
  </OutageGate>
  ```

  or `isOutage(error)` from `lib/api` when it only needs the test. Pages are not converted in this change.

## The 500 reference

`buildReference(id, time, pathname)`: an 8 hex character random id, UTC time to the second, and the path. Never the query string
or hash (they can hold tokens), never the error message or stack. `redactPath` also replaces a path segment of 32 or more opaque
characters (not a UUID) with `...`. The real error is logged with the same reference, so a person who copies it gives support the
line to look for. There is no reporting hook in the app today; `console.error` is the one place to add one.

## Copy and tests

All copy is in `error-pages.messages.ts` (explicit ids, comments), localized, and the folder is in
`eslint-rules/i18n-migrated.js`. Tests: `error-pages.test.tsx` (each page, focus, titles, chromes, redaction, no stack in the DOM),
`error-pages.pseudo.test.tsx` (pseudo-locale), `../../router.test.tsx` (wiring through the real route tree),
`e2e/app/error-pages.spec.ts` (mocked 401/403/500/502/503, axe in both themes, 320px, keyboard, 44px).

## Deliberately out of scope

- **429** (rate limited) and an **offline** page: not built; the shared API error copy still covers rate limits inline.
- The **Go server's own raw error responses** (non-API paths, a missing asset): untouched.
- Illustrations: the bare canvas carries the logo only.
- Converting every page's error state to `OutageGate`.
- Sign-in has no page of its own in this app yet; the 401 page hands off to the existing one.
