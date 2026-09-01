# GitHub login — flows

## First login: new GitHub account, no existing identity

```mermaid
sequenceDiagram
    participant Br as Browser
    participant CG as kurra
    participant GH as github.com / api.github.com
    participant DB as Postgres

    Br->>CG: GET /oauth/github/login
    CG->>CG: state = randomToken(); set kurra_github_oauth_state cookie
    CG-->>Br: 302 -> github.com/login/oauth/authorize?client_id=...&redirect_uri=...&state=...

    Br->>GH: follows redirect (GitHub's own login/consent UI)
    GH-->>Br: 302 -> {KURRA_BASE_URL}/oauth/github/callback?code=...&state=...

    Br->>CG: GET /oauth/github/callback?code=...&state=...
    CG->>CG: validate state cookie == state param; clear cookie (one-time use)
    CG->>GH: POST /login/oauth/access_token (client_id, client_secret, code, redirect_uri)
    GH-->>CG: {"access_token": "..."}
    CG->>GH: GET /user (Authorization: Bearer <access_token>)
    GH-->>CG: {"id": 12345, "email": null}
    Note over CG,GH: email is private -> fetch it separately
    CG->>GH: GET /user/emails
    GH-->>CG: [{"email":"a@example.com","primary":true,"verified":true}, ...]

    CG->>DB: GetIdentity(external_subject="12345")
    DB-->>CG: not found

    CG->>DB: CreateUser(DefaultTenantID, "a@example.com")
    DB-->>CG: tenancy.User{ID: "u1"}
    CG->>DB: AddMembership(u1, DefaultTenantID, DefaultRole)
    CG->>DB: CreateIdentity(external_subject="12345", tenancy_user_id="u1")
    CG->>DB: CreateToken(DefaultTenantID, "", "github-login", DefaultRole, "u1")
    DB-->>CG: auth.Token{Plaintext: "cg_..."}

    CG-->>Br: 200 (HTML page or JSON, per Accept — see api.md) — token shown once
```

## Returning login: same GitHub account, second time

Identical up through the `GET /user` call — the only difference is what
happens once the identity is known:

```mermaid
sequenceDiagram
    participant CG as kurra
    participant DB as Postgres

    Note over CG: subject = "12345", resolved the same way as above
    CG->>DB: GetIdentity(external_subject="12345")
    DB-->>CG: Identity{TenancyUserID: "u1"}
    CG->>DB: CreateToken(DefaultTenantID, "", "github-login", DefaultRole, "u1")
    DB-->>CG: auth.Token{Plaintext: "cg_... (a NEW token)"}
    CG-->>CG: renders the new token — the user/membership/identity rows are untouched
```

No new `tenancy.User`, `Membership`, or `github_identities` row is
created — only a fresh `auth.Token`. The account's provisioned
tenant/role can't drift between logins (both are read from
`KURRA_GITHUB_DEFAULT_TENANT_ID`/`_DEFAULT_ROLE` at mint time, not from
anything stored on the identity row), but if an operator changes those
env vars and restarts, the *next* login for an already-provisioned
account still mints into the account's **original** membership — the
`AddMembership` call only ever runs once, at `CreateIdentity` time.
Changing a provisioned user's role/tenant after the fact is an ordinary
admin-API operation, the same as for any other user.

## Failure partway through

Any failure — bad `state`, GitHub denying authorization, a failed code
exchange, or a failed GitHub API call — stops the flow before any
database write happens at all, with the status codes in
[api.md](api.md#failure-responses).

A failure *during* provisioning (a database error between `CreateUser`
and `CreateToken`) is different: `CreateUser`, `AddMembership`, and
`CreateIdentity` may already have committed even though the browser
only ever sees a `500`. This is self-healing, not a stuck state — the
GitHub account is now provisioned (`GetIdentity` will find it), just
without a token in hand yet. Retrying the login (`GET
/oauth/github/login` again) re-runs the whole OAuth exchange, and
`provision` takes the *returning-login* branch this time: `GetIdentity`
finds the row `CreateIdentity` already wrote, and only `CreateToken`
runs — no duplicate user, no re-inserted identity row, no error from
retrying.
