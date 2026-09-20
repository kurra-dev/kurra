# GitHub login — flows

Every flow below shares the same first three round trips (browser →
kurra → GitHub → kurra); what differs is what `provision` decides to do
once it has resolved `(subject, email, profile)` from the GitHub API.
See [auth.md](auth.md#provisioning-what-provision-decides) for the
decision table this diverges on.

## Step 0: the OAuth round trip every flow starts with

```mermaid
sequenceDiagram
    participant Br as Browser
    participant CG as kurra
    participant GH as github.com / api.github.com

    Br->>CG: GET /oauth/github/login[?next=...]
    CG->>CG: state = randomToken(); set kurra_github_oauth_state cookie
    CG->>CG: if next is app-relative, set kurra_github_oauth_next cookie
    CG-->>Br: 302 -> github.com/login/oauth/authorize?client_id=...&redirect_uri=...&scope=read:user user:email&state=...

    Br->>GH: follows redirect (GitHub's own login/consent UI)
    GH-->>Br: 302 -> {KURRA_BASE_URL}/oauth/github/callback?code=...&state=...

    Br->>CG: GET /oauth/github/callback?code=...&state=...
    CG->>CG: validate state cookie == state param; clear both one-time cookies
    CG->>GH: POST /login/oauth/access_token (client_id, client_secret, code, redirect_uri)
    GH-->>CG: {"access_token": "..."}
    CG->>GH: GET /user (Authorization: Bearer <access_token>)
    GH-->>CG: {"id": 12345, "login": "octocat", "email": null, ...}
    Note over CG,GH: email is private -> fetch it separately
    CG->>GH: GET /user/emails
    GH-->>CG: [{"email":"a@example.com","primary":true,"verified":true}, ...]
    Note over CG: subject="12345", email, profile{Login,Name,AvatarURL} resolved
```

Everything from here on picks up right after that last step, inside
`provision`.

## First login, fixed-tenant deployment (`KURRA_GITHUB_DEFAULT_TENANT_ID` set)

```mermaid
sequenceDiagram
    participant CG as kurra
    participant DB as Postgres

    CG->>DB: GetIdentity(external_subject="12345") -> not found
    CG->>DB: FindPendingInviteByLogin("octocat") -> not found
    Note over CG: Config.DefaultTenantID is set -> provisionIntoDefaultTenant
    CG->>DB: CreateUser(DefaultTenantID, "a@example.com")
    CG->>DB: AddMembership(user, DefaultTenantID, DefaultRole)
    CG->>DB: CreateIdentity("12345", user.ID, profile)
    CG->>DB: CreateSession(user.ID, DefaultTenantID, ...) -> plaintext, session row
    CG-->>CG: set kurra_session cookie (Secure, HttpOnly, SameSite=Lax)
    CG-->>CG: 302 -> next cookie, or /dashboard/
```

## First login, matched by a pending invite

Checked *before* the fixed-tenant/self-signup branch, regardless of
which mode is configured — a pre-authorized invite (created via the
admin API, keyed by GitHub login) skips both interactive screens
entirely and resolves synchronously, the same shape as the fixed-tenant
path above but sourcing tenant/role from the invite instead of `Config`:

```mermaid
sequenceDiagram
    participant CG as kurra
    participant DB as Postgres

    CG->>DB: GetIdentity(external_subject="12345") -> not found
    CG->>DB: FindPendingInviteByLogin("octocat") -> Invite{TenantID, Role}
    CG->>DB: CreateUser(invite.TenantID, "a@example.com")
    CG->>DB: AddMembership(user, invite.TenantID, invite.Role)
    CG->>DB: CreateIdentity("12345", user.ID, profile)
    CG->>DB: ConsumeInvite(invite.ID)
    CG->>DB: CreateSession(...) -> kurra_session cookie
    CG-->>CG: 302 -> next cookie, or /dashboard/
```

## First login, self-signup deployment (`KURRA_GITHUB_ALLOW_SIGNUP=true`, no fixed tenant)

No invite, no fixed tenant to join — `provision` can't resolve a
tenant synchronously, so it hands the browser off to an interactive
screen instead of guessing an organization name:

```mermaid
sequenceDiagram
    participant Br as Browser
    participant CG as kurra
    participant DB as Postgres

    CG->>DB: GetIdentity / FindPendingInviteByLogin -> both not found
    Note over CG: AllowSignup, DefaultTenantID empty -> ErrOnboardingRequired
    CG->>CG: token = SignOnboardingToken({subject, email, login, name, avatar_url})
    CG-->>Br: 302 -> /dashboard/onboarding?token=...

    Br->>CG: GET /oauth/github/onboarding?token=...
    CG-->>Br: 200 {login, name, avatar_url, has_existing_membership: false}
    Note over Br: renders "Signed in as octocat" + org/tenant name form

    Br->>CG: POST /oauth/github/onboarding {token, org_name, tenant_name}
    CG->>CG: ParseAndConsumeOnboardingToken(token) — rejects reused/expired
    CG->>DB: CreateOrganization(org_name, slug)
    CG->>DB: CreateTenant(organization.ID, tenant_name, slug)
    CG->>DB: CreateUser(tenant.ID, email)
    CG->>DB: AddMembership(user, tenant.ID, RoleAdmin)
    CG->>DB: CreateIdentity("12345", user.ID, profile)
    CG->>DB: CreateSession(...) -> kurra_session cookie
    CG-->>Br: 200 {"ok": true} (Set-Cookie: kurra_session)
    Note over Br: client navigates to /dashboard/packages on 200
```

The organization's creator is always made `RoleAdmin` of it — this path
ignores `KURRA_GITHUB_DEFAULT_ROLE` entirely, which only applies on the
fixed-tenant path above.

## Returning login, one organization

Identical through the OAuth round trip; the only difference is what
`provision` does once the identity is known:

```mermaid
sequenceDiagram
    participant CG as kurra
    participant DB as Postgres

    CG->>DB: GetIdentity("12345") -> Identity{TenancyUserID: "u1"}
    CG->>DB: GetUser("u1") -> User{TenantID: "t1"}
    CG->>DB: ListOrganizationsForUser("u1", limit=2) -> 1 record
    CG->>DB: CreateSession("u1", "t1", ...) -> kurra_session cookie
    CG-->>CG: 302 -> next cookie, or /dashboard/
```

No new `tenancy.User`, `Membership`, or `github_identities` row is
created — only a fresh session — but the identity's `external_login`/
`name`/`avatar_url` columns *are* refreshed from the GitHub profile on
every login (`UpdateProfile`, best-effort — a failure here is logged and
doesn't fail the login).

## Returning login, more than one organization

A user whose live memberships span more than one organization (invited
elsewhere, or having created an additional org from the switcher) can't
be signed into "the" tenant unambiguously:

```mermaid
sequenceDiagram
    participant Br as Browser
    participant CG as kurra
    participant DB as Postgres

    CG->>DB: GetIdentity("12345") -> Identity{TenancyUserID: "u1"}
    CG->>DB: GetUser("u1")
    CG->>DB: ListOrganizationsForUser("u1", limit=2) -> 2+ records
    Note over CG: ErrSelectOrganizationRequired
    CG->>CG: token = SignSelectOrganizationToken({user_id, subject, email, login, ...})
    CG-->>Br: 302 -> /dashboard/select-organization?token=...

    Br->>CG: GET /oauth/github/select-organization?token=...
    CG->>DB: ListOrganizationsForUser + CountTenantsForOrg + GetMembership per org
    CG-->>Br: 200 {login, name, avatar_url, organizations: [{id, name, role, tenant_count}, ...]}
    Note over Br: renders an organization picker

    Br->>CG: POST /oauth/github/select-organization {token, organization_id}
    CG->>CG: ParseAndConsumeSelectOrganizationToken(token)
    CG->>DB: ListTenantsForUserInOrg(user_id, organization_id, limit=1) — re-verified server-side
    CG->>DB: CreateSession(user_id, tenant.ID, ...) -> kurra_session cookie
    CG-->>Br: 200 {"ok": true} (Set-Cookie: kurra_session)
```

Multi-*tenant* membership **within** one organization doesn't trigger
this screen — that's what the ordinary org/tenant switcher already
covers once signed in.

## "+ Create a new organization" from the select-organization screen

The picker's escape hatch for "none of these, I want a new one" reuses
the onboarding screen rather than duplicating its form:

```mermaid
sequenceDiagram
    participant Br as Browser
    participant CG as kurra

    Br->>CG: POST /oauth/github/select-organization/new-organization {token}
    CG->>CG: ParseAndConsumeSelectOrganizationToken(token) — this token is now spent
    CG->>CG: onboarding_token = SignOnboardingToken({..., ExistingUserID: t.UserID})
    CG-->>Br: 200 {"onboarding_token": "..."}
    Br->>Br: navigate to /dashboard/onboarding?token=<onboarding_token>
```

From here it's the same `POST /oauth/github/onboarding` as the
brand-new-signup flow above, except `CompleteOnboarding` sees
`ExistingUserID` set and only runs `AddMembership(ExistingUserID,
newTenant.ID, RoleAdmin)` — it does **not** create a second
`tenancy.User`/`github_identities` row for the same GitHub subject
(`Identity` is keyed 1:1 by subject).

An already-signed-in user reaches the same onboarding screen a third
way, with no GitHub round trip at all: the org/tenant switcher's own
"+ Create organization" action calls `POST
/api/v1/me/organizations/onboarding-token`, which mints an
`OnboardingToken` with `ExistingUserID` set directly from the caller's
current session.

## Failure partway through

Any failure before `provision` is called — bad `state`, GitHub denying
authorization, a failed code exchange, a failed GitHub API call — stops
the flow with the plain-text status codes in
[api.md](api.md#failure-responses), before any database write happens
at all.

A failure *during* provisioning or session creation (a database error
between `CreateUser` and `CreateSession`, or between
`ParseAndConsumeOnboardingToken` and `CreateSession`) is different: the
earlier writes may already have committed even though the browser only
ever sees a generic `500` error page (`writeInternalErrorPage` — a
fixed, branded HTML page; the real error is logged server-side, never
shown). This is self-healing, not a stuck state:

- On the fixed-tenant/invite path, retrying `GET /oauth/github/login`
  re-runs the whole OAuth exchange, and `provision` takes the
  *returning-login* branch this time — `GetIdentity` finds the row
  already written, and only `CreateSession` runs.
- On the self-signup path, a failure between `CreateOrganization` and
  `CreateSession` leaves an orphaned organization with no session
  issued — since `OnboardingToken`/`SelectOrganizationToken` are
  single-use, the operator has to log in again from scratch, which
  finds `GetIdentity` still unset (no `CreateIdentity` call ever
  succeeded), and either lands in a fresh onboarding attempt (a second
  organization) or a pending invite if one was set up in the meantime.
