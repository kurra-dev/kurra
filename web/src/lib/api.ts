// Typed fetch wrapper for kurra's /api/v1 admin API. Hand-written, not
// generated — see the frontend plan §6 (a
// documented follow-up, not done in this pass). Every response shape
// here mirrors internal/api's handlers 1:1 — see ./types.ts.
//
// Always sends credentials so the session cookie (internal/session's
// kurra_session) travels with every request, and the CSRF header
// (session.CSRFHeaderName) on any state-changing verb — see
// internal/api/auth_middleware.go's withAdminAuth and
// the session auth design D4. A bearer-token caller wouldn't need
// either, but the web console only ever authenticates via the session
// cookie, never a token.
import type {
  AdvisoryQuarantineVerdict,
  AllowlistEntry,
  AptUpstream,
  KindedSlugUpstream,
  KindedSlugEcosystem,
  SlugUpstreamKind,
  ArtifactDetail,
  ArtifactDownload,
  ArtifactSummary,
  Bucket,
  BucketTestConnectionResponse,
  PutBucketRequest,
  ChartMetadata,
  Credential,
  CredentialedEcosystem,
  CredentialScheme,
  DefaultStorageInfo,
  Entitlements,
  GovernanceDecision,
  GovernanceOverride,
  Invite,
  ListArtifactsMeta,
  Me,
  MyActivityEvent,
  MyActivityMeta,
  OrgActivityEvent,
  OrgActivityMeta,
  MySession,
  MyToken,
  NetworkAllowlistEntry,
  NotAvailable,
  OCIImageHistoryEntry,
  OCIImageTag,
  OCIManifestEntry,
  Organization,
  OrgMember,
  OrgMembership,
  OrgRole,
  PackageSearchParams,
  PackageSummary,
  PermissionInfo,
  Plan,
  RoleRecord,
  SBOMDownload,
  SBOMStatus,
  SecurityAdvisoryRow,
  SettingsMap,
  SSOConnection,
  SSOProtocol,
  Subscription,
  Tenant,
  Token,
  TokenScope,
  Upstream,
  UsageCounters,
  WorkloadIdentityTrustPolicy,
} from "./types";

const CSRF_HEADER = "X-Kurra-Session";

// SIGN_IN_PATH mirrors main.tsx's router basepath ("/dashboard") — the
// sign-in screen's real URL is /dashboard/, not the bare "/" a router-
// agnostic check would assume. Getting this wrong sends the 401
// handler below into a redirect loop: the sign-in screen's own
// beforeLoad calls api.me() to check whether a session already exists,
// which 401s for every genuinely signed-out visitor — that has to be a
// no-op here, not another navigation away from the page already
// rendering the fix for it.
export const SIGN_IN_PATH = "/dashboard/";

// APIError mirrors internal/api/errors.go's APIError envelope — every
// non-2xx response from /api/v1 shares this shape.
export class APIError extends Error {
  code: string;
  status: number;
  details?: { field: string; message: string }[];

  constructor(
    status: number,
    code: string,
    message: string,
    details?: { field: string; message: string }[],
  ) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

const STATE_CHANGING = new Set(["POST", "PUT", "PATCH", "DELETE"]);

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (STATE_CHANGING.has(method)) headers[CSRF_HEADER] = "1";

  const res = await fetch(path, {
    method,
    headers,
    credentials: "include",
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });

  if (res.status === 401) {
    // The session is gone (never existed, expired, or was revoked
    // elsewhere) — send the browser back to sign-in. A full navigation,
    // not a router push: whatever client-side auth state exists is
    // stale either way, simplest to just reload into the signed-out
    // shell. See lib/auth.tsx.
    if (window.location.pathname !== SIGN_IN_PATH) {
      window.location.href = SIGN_IN_PATH;
    }
    throw new APIError(401, "unauthorized", "session expired");
  }

  if (res.status === 204) {
    return undefined as T;
  }

  const contentType = res.headers.get("content-type") ?? "";
  const data = contentType.includes("application/json")
    ? await res.json()
    : undefined;

  if (!res.ok) {
    const err = data?.error;
    throw new APIError(
      res.status,
      err?.code ?? "unknown",
      err?.message ?? res.statusText,
      err?.details,
    );
  }

  return data as T;
}

// unwrap pulls the {"data": [...]} envelope every list endpoint in
// internal/api/admin.go returns (gin.H{"data": ...}).
function unwrap<T>(resp: { data: T }): T {
  return resp.data;
}

export const api = {
  me: () => request<Me>("GET", "/api/v1/me"),
  // The deployment's own default blob store — see
  // getDefaultStorageHandler's doc. Deployment-wide, not tenant-scoped.
  defaultStorage: () => request<DefaultStorageInfo>("GET", "/api/v1/storage"),
  // The fine-grained permission catalog every role (system or custom) is
  // built from — see internal/api/permissions.go's listPermissionsHandler.
  // Not tenant-scoped, ungated by license or role (decision 9): the web
  // console needs the full catalog to render even an unlicensed tenant's
  // custom-roles upsell panel.
  permissions: () =>
    request<{ data: PermissionInfo[] }>("GET", "/api/v1/permissions").then(
      unwrap,
    ),

  terraform: {
    // Posted by routes/terraform-authorize.tsx once its visitor clicks
    // "Authorize" — see internal/api/terraform_oauth.go's
    // terraformAuthorizeHandler. redirect_uri in the response is the
    // CLI's own loopback listener (with ?code=&state= appended); the
    // caller navigates the browser there, it isn't a route-scoped path
    // like every other response `request` returns.
    authorize: (body: {
      redirect_uri: string;
      state: string;
      client_id: string;
      code_challenge: string;
      code_challenge_method: string;
    }) =>
      request<{ redirect_uri: string }>(
        "POST",
        "/oauth/terraform/authorize",
        body,
      ),
  },

  // Posted by routes/onboarding.tsx and routes/select-organization.tsx —
  // the two screens internal/githubauth.CallbackHandler redirects a
  // signed-out browser to instead of signing straight in (see
  // internal/api/github_onboarding.go's package doc). Every call here
  // carries the signed token from that redirect's ?token= query param
  // rather than a session — there isn't one yet at this point in the
  // flow.
  githubOnboarding: {
    // Read-only: decodes token without consuming it, so the
    // create-organization screen can render "Signed in as <login>"
    // before anything is submitted.
    info: (token: string) =>
      request<{
        login: string;
        name: string;
        avatar_url: string;
        has_existing_membership: boolean;
      }>("GET", `/oauth/github/onboarding?token=${encodeURIComponent(token)}`),
    // Consumes token, creates the organization/tenant (and, for a
    // brand-new identity, the admin user too), and signs in.
    complete: (body: {
      token: string;
      org_name: string;
      tenant_name: string;
    }) => request<{ ok: boolean }>("POST", "/oauth/github/onboarding", body),
  },

  githubSelectOrganization: {
    // Read-only: decodes token without consuming it, and lists every
    // organization this identity currently has live membership in.
    info: (token: string) =>
      request<{
        login: string;
        name: string;
        avatar_url: string;
        organizations: {
          id: string;
          name: string;
          role: string;
          tenant_count: number;
        }[];
      }>(
        "GET",
        `/oauth/github/select-organization?token=${encodeURIComponent(token)}`,
      ),
    // Consumes token and signs into a tenant within organization_id —
    // re-verified server-side, not trusted from the request.
    complete: (body: { token: string; organization_id: string }) =>
      request<{ ok: boolean }>(
        "POST",
        "/oauth/github/select-organization",
        body,
      ),
    // "+ Create a new organization" from the picker: consumes token and
    // mints a fresh onboarding token (carrying this identity's existing
    // user id) so the same onboarding screen/form handles adding an
    // additional organization.
    newOrganization: (token: string) =>
      request<{ onboarding_token: string }>(
        "POST",
        "/oauth/github/select-organization/new-organization",
        { token },
      ),
  },

  tenants: {
    users: (tenantID: string) =>
      request<{ data: import("./types").TenantUser[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/users`,
      ).then(unwrap),
    // Cursor-paginated variant of users() above, for the Users screen's
    // own list — see tokenPage's doc for why this exists alongside the
    // single-page version rather than replacing it (tokens.tsx's
    // "attribute to" picker and rbac.tsx both only need a first page).
    userPage: (tenantID: string, params: { cursor?: string } = {}) => {
      const q = new URLSearchParams();
      if (params.cursor) q.set("cursor", params.cursor);
      const qs = q.toString();
      return request<{
        data: import("./types").TenantUser[];
        meta: ListArtifactsMeta;
      }>("GET", `/api/v1/tenants/${tenantID}/users${qs ? `?${qs}` : ""}`);
    },
    createUser: (tenantID: string, email: string) =>
      request<import("./types").TenantUser>(
        "POST",
        `/api/v1/tenants/${tenantID}/users`,
        { email },
      ),
    // role is a plain string, not Role — validateRoleName (server-side)
    // resolves either a system role or one of this tenant's own Phase 4
    // custom roles; see TenantUser.role's doc.
    setUserRole: (tenantID: string, userID: string, role: string) =>
      request<unknown>(
        "PUT",
        `/api/v1/tenants/${tenantID}/users/${userID}/role`,
        { role },
      ),
    revokeUserSessions: (tenantID: string, userID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/users/${userID}/sessions`,
      ),
    // Permanently deletes userID's account — a User row is scoped to
    // exactly one tenant, so this is a real delete, not a role/access
    // downgrade. See removeTenantUserHandler's doc.
    removeUser: (tenantID: string, userID: string) =>
      request<void>("DELETE", `/api/v1/tenants/${tenantID}/users/${userID}`),

    // Pending GitHub-login invites — see the GitHub invite design.
    // Additive to, not a replacement for, createUser/users above: an
    // invite is the only path that actually grants a future sign-in.
    // Unlike userPage, not paginated — listInvitesHandler returns a bare
    // array, matching tenancy.Store.ListInvites' own unpaginated shape.
    invites: (tenantID: string) =>
      request<Invite[]>("GET", `/api/v1/tenants/${tenantID}/invites`),
    createInvite: (tenantID: string, githubLogin: string, role: string) =>
      request<Invite>("POST", `/api/v1/tenants/${tenantID}/invites`, {
        github_login: githubLogin,
        role,
      }),
    revokeInvite: (tenantID: string, inviteID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/invites/${inviteID}`,
      ),

    // Phase 4 custom-role CRUD (enterprise/customroles/routes.go). GET
    // routes work at any license tier — the five system roles plus this
    // tenant's own custom roles, read-only visibility is harmless; the
    // write routes 403 with a licensing message unless FeatureCustomRoles
    // is on, same posture as the SSO/org-RBAC routes above.
    roles: (tenantID: string) =>
      request<{ data: RoleRecord[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/roles`,
      ).then(unwrap),
    role: (tenantID: string, roleID: string) =>
      request<RoleRecord>("GET", `/api/v1/tenants/${tenantID}/roles/${roleID}`),
    createRole: (
      tenantID: string,
      body: { name: string; description?: string; permissions: string[] },
    ) => request<RoleRecord>("POST", `/api/v1/tenants/${tenantID}/roles`, body),
    // Full replace, not a merge — permissions omitted from body are
    // removed. role_id must be one of this tenant's own custom roles; a
    // system role 409s (immutable at any license tier).
    updateRole: (
      tenantID: string,
      roleID: string,
      body: { name: string; description?: string; permissions: string[] },
    ) =>
      request<RoleRecord>(
        "PUT",
        `/api/v1/tenants/${tenantID}/roles/${roleID}`,
        body,
      ),
    // 409s if role_id is a system role, or still assigned to a membership
    // or token — see rbac.ErrRoleInUse.
    deleteRole: (tenantID: string, roleID: string) =>
      request<void>("DELETE", `/api/v1/tenants/${tenantID}/roles/${roleID}`),

    tokens: (tenantID: string) =>
      request<{ data: Token[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/tokens`,
      ).then(unwrap),
    // Cursor-paginated variant of tokens() above, for the Tokens screen's
    // own list (which needs to page through every token, not just the
    // server's default-limit first page tokens() silently truncates to).
    tokenPage: (tenantID: string, params: { cursor?: string } = {}) => {
      const q = new URLSearchParams();
      if (params.cursor) q.set("cursor", params.cursor);
      const qs = q.toString();
      return request<{ data: Token[]; meta: ListArtifactsMeta }>(
        "GET",
        `/api/v1/tenants/${tenantID}/tokens${qs ? `?${qs}` : ""}`,
      );
    },
    // role is a plain string — see setUserRole's doc.
    createToken: (
      tenantID: string,
      body: { name: string; role: string; user_id?: string },
    ) => request<Token>("POST", `/api/v1/tenants/${tenantID}/tokens`, body),
    revokeToken: (tenantID: string, tokenID: string) =>
      request<void>("DELETE", `/api/v1/tenants/${tenantID}/tokens/${tokenID}`),

    upstreams: (tenantID: string) =>
      request<{ data: Upstream[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/upstreams`,
      ).then(unwrap),
    createUpstream: (
      tenantID: string,
      body: {
        name: string;
        hostname: string;
        upstream_host: string;
        ecosystem: string;
      },
    ) =>
      request<Upstream>("POST", `/api/v1/tenants/${tenantID}/upstreams`, body),
    deleteUpstream: (tenantID: string, upstreamID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}`,
      ),

    // Apt's own tenant-configured upstreams — a separate resource/store
    // from upstreams above (OCI), addressed by slug rather than hostname
    // — see AptUpstream's doc.
    aptUpstreams: (tenantID: string) =>
      request<{ data: AptUpstream[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/apt-upstreams`,
      ).then(unwrap),
    createAptUpstream: (
      tenantID: string,
      body: { name: string; slug: string; upstream_base: string },
    ) =>
      request<AptUpstream>(
        "POST",
        `/api/v1/tenants/${tenantID}/apt-upstreams`,
        body,
      ),
    deleteAptUpstream: (tenantID: string, upstreamID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/apt-upstreams/${upstreamID}`,
      ),

    // Composer/RPM upstreams — same slug-addressed shape as apt, plus kind.
    composerUpstreams: (tenantID: string) =>
      request<{ data: KindedSlugUpstream[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/composer-upstreams`,
      ).then(unwrap),
    rpmUpstreams: (tenantID: string) =>
      request<{ data: KindedSlugUpstream[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/rpm-upstreams`,
      ).then(unwrap),
    createSlugUpstream: (
      tenantID: string,
      ecosystem: KindedSlugEcosystem,
      body: {
        name: string;
        slug: string;
        upstream_base: string;
        kind: SlugUpstreamKind;
      },
    ) =>
      request<KindedSlugUpstream>(
        "POST",
        `/api/v1/tenants/${tenantID}/${ecosystem}-upstreams`,
        body,
      ),
    deleteSlugUpstream: (
      tenantID: string,
      ecosystem: KindedSlugEcosystem,
      upstreamID: string,
    ) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/${ecosystem}-upstreams/${upstreamID}`,
      ),

    credentials: (tenantID: string) =>
      request<{ data: Credential[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/credentials`,
      ).then(unwrap),
    createCredential: (
      tenantID: string,
      body: {
        ecosystem: CredentialedEcosystem;
        upstream_id?: string;
        scheme: CredentialScheme;
        username?: string;
        secret: string;
      },
    ) =>
      request<Credential>(
        "POST",
        `/api/v1/tenants/${tenantID}/credentials`,
        body,
      ),
    deleteCredential: (tenantID: string, credentialID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/credentials/${credentialID}`,
      ),

    bucket: (tenantID: string) =>
      request<Bucket>("GET", `/api/v1/tenants/${tenantID}/bucket`),
    putBucket: (tenantID: string, body: PutBucketRequest) =>
      request<Bucket>("PUT", `/api/v1/tenants/${tenantID}/bucket`, body),
    deleteBucket: (tenantID: string) =>
      request<void>("DELETE", `/api/v1/tenants/${tenantID}/bucket`),
    testBucketConnection: (tenantID: string) =>
      request<BucketTestConnectionResponse>(
        "POST",
        `/api/v1/tenants/${tenantID}/bucket/test-connection`,
      ),

    // enterprise/upstreamaccess — 404s outright on an OSS build (the
    // route family itself is //go:build enterprise), same "feature
    // absent, not merely locked" posture api.APIError already models.
    allowlistEntries: (tenantID: string, upstreamID: string) =>
      request<{ data: AllowlistEntry[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/allowlist`,
      ).then(unwrap),
    addAllowlistEntry: (tenantID: string, upstreamID: string, cidr: string) =>
      request<AllowlistEntry>(
        "POST",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/allowlist`,
        { cidr },
      ),
    removeAllowlistEntry: (
      tenantID: string,
      upstreamID: string,
      cidr: string,
    ) => {
      const q = new URLSearchParams({ cidr });
      return request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/allowlist?${q.toString()}`,
      );
    },
    tokenScopes: (tenantID: string, upstreamID: string) =>
      request<{ data: TokenScope[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/token-scopes`,
      ).then(unwrap),
    addTokenScope: (tenantID: string, upstreamID: string, tokenID: string) =>
      request<TokenScope>(
        "POST",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/token-scopes`,
        { token_id: tokenID },
      ),
    removeTokenScope: (tenantID: string, upstreamID: string, tokenID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/upstreams/${upstreamID}/access/token-scopes/${tokenID}`,
      ),

    usage: (tenantID: string) =>
      request<{ data: UsageCounters[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/usage`,
      ).then(unwrap),

    settings: (tenantID: string) =>
      request<SettingsMap>("GET", `/api/v1/tenants/${tenantID}/settings`),
    putSettings: (tenantID: string, settings: SettingsMap) =>
      request<void>("PUT", `/api/v1/tenants/${tenantID}/settings`, {
        settings,
      }),

    // The tenant's own record (name/slug/max_upstreams/organization_id)
    // — distinct from settings above. Deletion is org-scoped (see
    // internal/api/tenants.go's deleteOrgTenantHandler) — the caller
    // must also pass the tenant's own organization_id, same as the
    // server-side route shape.
    get: (tenantID: string) =>
      request<Tenant>("GET", `/api/v1/tenants/${tenantID}`),
    update: (tenantID: string, name: string) =>
      request<Tenant>("PUT", `/api/v1/tenants/${tenantID}`, { name }),
    delete: (orgID: string, tenantID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/organizations/${orgID}/tenants/${tenantID}`,
      ),

    // Re-scopes the caller's own browser session into tenantID —
    // provided it's in the caller's own organization and they already
    // have an account there (matched server-side by email). The old
    // session is revoked as part of this call — see
    // internal/api/tenant_sessions.go's createTenantSessionHandler.
    // Response omits the session plaintext (it only ever travels via
    // Set-Cookie); tenant_id is enough for the caller to confirm the
    // switch landed where expected.
    switchTo: (tenantID: string) =>
      request<{ tenant_id: string; expires_at: string }>(
        "POST",
        `/api/v1/tenants/${tenantID}/sessions`,
      ),

    // Search over what's actually cached — see internal/api/artifacts.go.
    // One row per (ecosystem, name), not per version — see
    // artifactVersions for the exploded per-version list. Cursor-
    // paginated (contributing/api.md §9); the envelope's `meta` is
    // returned as-is, not unwrapped, since callers need has_more/
    // next_cursor alongside data.
    //
    // params is PackageSearchParams (the plain snake_case fields
    // packageQueryFilter in artifacts.go reads) plus cursor — the package
    // browser's "key:value" search syntax is parsed client-side into these
    // (see lib/search-query.ts) rather than sent as a raw query string.
    // Serialized generically (skip unset/empty, otherwise String(value))
    // instead of one `if` per field: PackageSearchParams already has ~20
    // fields and both only ever grow together.
    artifacts: (
      tenantID: string,
      params: PackageSearchParams & { cursor?: string },
    ) => {
      const q = new URLSearchParams();
      for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== "") q.set(key, String(value));
      }
      const qs = q.toString();
      return request<{ data: PackageSummary[]; meta: ListArtifactsMeta }>(
        "GET",
        `/api/v1/tenants/${tenantID}/artifacts${qs ? `?${qs}` : ""}`,
      );
    },
    // One package's cached versions, most-recently-cached first — backs
    // a detail page's version selector (a package can have thousands of
    // cached versions, so this is cursor-paginated too).
    artifactVersions: (
      tenantID: string,
      params: { ecosystem: string; name: string; cursor?: string },
    ) => {
      const q = new URLSearchParams({
        ecosystem: params.ecosystem,
        name: params.name,
      });
      if (params.cursor) q.set("cursor", params.cursor);
      return request<{ data: ArtifactSummary[]; meta: ListArtifactsMeta }>(
        "GET",
        `/api/v1/tenants/${tenantID}/artifacts/versions?${q.toString()}`,
      );
    },
    // ecosystem/name/path are query parameters, not path segments — see
    // lookupArtifactHandler's doc comment for why (a name/path can
    // itself contain "/"). version is optional — npm/PyPI/docker/helm
    // never set one at all (registry.Artifact.Version's doc); path is
    // the field guaranteed non-empty across every ecosystem.
    artifactLookup: (
      tenantID: string,
      params: {
        ecosystem: string;
        name: string;
        version?: string;
        path: string;
      },
    ) => {
      const q = new URLSearchParams({
        ecosystem: params.ecosystem,
        name: params.name,
        path: params.path,
      });
      if (params.version) q.set("version", params.version);
      return request<ArtifactDetail>(
        "GET",
        `/api/v1/tenants/${tenantID}/artifacts/lookup?${q.toString()}`,
      );
    },
    // Mints a presigned GET url for the artifact's actual bytes in
    // whatever S3-compatible store the tenant resolves to — see
    // downloadArtifactHandler's doc. Same query-parameter convention as
    // artifactLookup; status "not_available" is a normal 200 response
    // (see ArtifactDownload), not an error this throws on.
    artifactDownload: (
      tenantID: string,
      params: {
        ecosystem: string;
        name: string;
        version?: string;
        path: string;
      },
    ) => {
      const q = new URLSearchParams({
        ecosystem: params.ecosystem,
        name: params.name,
        path: params.path,
      });
      if (params.version) q.set("version", params.version);
      return request<ArtifactDownload>(
        "GET",
        `/api/v1/tenants/${tenantID}/artifacts/download?${q.toString()}`,
      );
    },
    // A docker/helm repo's known tags, from internal/ociimage — see
    // internal/api/oci_images.go. This is the source of truth for a
    // container image's "version" (a tag, not a raw digest), since
    // artifactVersions above never sees a manifest that was only ever
    // pulled by tag (see OCIImageTag's doc). Empty for a repo with no
    // known tag, or any non-OCI ecosystem.
    ociImageTags: (
      tenantID: string,
      params: { ecosystem: string; name: string },
    ) => {
      const q = new URLSearchParams({
        ecosystem: params.ecosystem,
        name: params.name,
      });
      return request<{ data: OCIImageTag[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/oci-images/tags?${q.toString()}`,
      );
    },
    // One manifest digest's structure — its config blob, layers, or (a
    // multi-arch index) child manifests. Backs the detail page's Layers
    // panel. Empty for a digest kurra has never actually seen the bytes
    // of.
    ociManifest: (
      tenantID: string,
      params: { ecosystem: string; name: string; digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<{ data: OCIManifestEntry[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/oci-images/manifest?${q.toString()}`,
      );
    },
    // One image config blob's build history — the per-layer "created by"
    // command, extracted the first time kurra downloaded that config blob
    // from upstream. Backs the Layers panel's "Created by" column. Empty
    // for a config digest kurra hasn't downloaded (or downloaded before
    // this was recorded).
    ociImageHistory: (
      tenantID: string,
      params: { ecosystem: string; name: string; config_digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<{ data: OCIImageHistoryEntry[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/oci-images/history?${q.toString()}`,
      );
    },
    // A Helm chart's Chart.yaml-derived fields — history's counterpart
    // for the helm ecosystem, extracted the first time kurra downloaded
    // that same config blob from upstream. Backs the detail page's Chart
    // metadata card. found is false for a config digest kurra hasn't
    // downloaded (or downloaded before this was recorded).
    ociChartMetadata: (
      tenantID: string,
      params: { ecosystem: string; name: string; config_digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<{ found: boolean; data: ChartMetadata }>(
        "GET",
        `/api/v1/tenants/${tenantID}/oci-images/chart-metadata?${q.toString()}`,
      );
    },

    // Enterprise-only — automatic docker/helm SBOM generation (see
    // enterprise/sbom/routes.go). Same posture as ociChartMetadata's
    // "found: false" convention: status "not_available" is a normal 200,
    // not an error this throws on. digest is a manifest digest — see
    // enterprise/sbom.Trigger's doc for why only a manifest (not a blob)
    // ever has an SBOM.
    sbomStatus: (
      tenantID: string,
      params: { ecosystem: string; name: string; digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<SBOMStatus>(
        "GET",
        `/api/v1/tenants/${tenantID}/sbom?${q.toString()}`,
      );
    },
    sbomDownload: (
      tenantID: string,
      params: { ecosystem: string; name: string; digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<SBOMDownload>(
        "GET",
        `/api/v1/tenants/${tenantID}/sbom/download?${q.toString()}`,
      );
    },
    // RoleSecurityManager/RoleAdmin only — see retryHandler's doc.
    sbomRetry: (
      tenantID: string,
      params: { ecosystem: string; name: string; digest: string },
    ) => {
      const q = new URLSearchParams(params);
      return request<SBOMStatus>(
        "POST",
        `/api/v1/tenants/${tenantID}/sbom/retry?${q.toString()}`,
      );
    },

    // Enterprise-only — manual artifact block/quarantine overrides (see
    // enterprise/artifactgovernance/routes.go). Same posture as
    // organizations.memberships/ssoConnections above: called
    // unconditionally, only ever reached on a licensed enterprise build
    // — see EnterprisePanel, which gates the UI these back.
    setArtifactGovernance: (
      tenantID: string,
      body: {
        ecosystem: string;
        name: string;
        version?: string;
        decision: GovernanceDecision;
        reason?: string;
      },
    ) =>
      request<GovernanceOverride>(
        "POST",
        `/api/v1/tenants/${tenantID}/artifacts/governance`,
        body,
      ),
    clearArtifactGovernance: (
      tenantID: string,
      params: { ecosystem: string; name: string; version?: string },
    ) => {
      const q = new URLSearchParams({
        ecosystem: params.ecosystem,
        name: params.name,
      });
      if (params.version) q.set("version", params.version);
      return request<void>(
        "DELETE",
        `/api/v1/tenants/${tenantID}/artifacts/governance?${q.toString()}`,
      );
    },
    // Backs the Governance queue screen (screens/governance.tsx) — every
    // override for the tenant, not scoped to one artifact.
    listArtifactGovernance: (tenantID: string) =>
      request<{ data: GovernanceOverride[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/artifacts/governance`,
      ).then(unwrap),

    // Tenant-wide "Security advisories" list (internal/api/security_advisories.go)
    // — OSS-tier and ungated, cursor-paginated like artifacts above.
    // decision on each row is only ever populated for a licensed org.
    securityAdvisories: (
      tenantID: string,
      params: {
        ecosystem?: string;
        min_severity?: string;
        cursor?: string;
        limit?: number;
      },
    ) => {
      const q = new URLSearchParams();
      for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== "") q.set(key, String(value));
      }
      const qs = q.toString();
      return request<{ data: SecurityAdvisoryRow[]; meta: ListArtifactsMeta }>(
        "GET",
        `/api/v1/tenants/${tenantID}/security/advisories${qs ? `?${qs}` : ""}`,
      );
    },

    // Enterprise-only — every automatic advisory-quarantine verdict this
    // tenant has ever computed, including allow rows (see
    // enterprise/advisoryquarantine/routes.go). Called unconditionally,
    // only ever reached on a licensed enterprise build — same posture as
    // organizations.memberships above.
    listAdvisoryQuarantineVerdicts: (tenantID: string) =>
      request<{ data: AdvisoryQuarantineVerdict[] }>(
        "GET",
        `/api/v1/tenants/${tenantID}/security/advisory-quarantine`,
      ).then(unwrap),
  },

  organizations: {
    // Every organization the caller belongs to, via any of their tenant
    // memberships — member-scoped, not a platform-wide listing. Backs
    // the org/tenant switcher.
    list: () =>
      request<{ data: Organization[] }>("GET", "/api/v1/organizations").then(
        unwrap,
      ),
    // The organization's own record — distinct from settings below.
    get: (orgID: string) =>
      request<Organization>("GET", `/api/v1/organizations/${orgID}`),
    update: (orgID: string, name: string) =>
      request<Organization>("PUT", `/api/v1/organizations/${orgID}`, {
        name,
      }),
    delete: (orgID: string) =>
      request<void>("DELETE", `/api/v1/organizations/${orgID}`),

    // Every tenant in the organization — the org-owner-facing collection
    // backing the Tenants management screen, as opposed to myTenants
    // below (email-matched, backs the switcher).
    listTenants: (orgID: string) =>
      request<{ data: Tenant[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/tenants`,
      ).then(unwrap),
    createTenant: (orgID: string, body: { name: string; slug: string }) =>
      request<Tenant>("POST", `/api/v1/organizations/${orgID}/tenants`, body),
    // Org-scoped rename — distinct from tenants.update below, which only
    // ever works on the caller's own current tenant (see
    // internal/api/tenants.go's updateOrgTenantHandler doc).
    updateTenant: (orgID: string, tenantID: string, name: string) =>
      request<Tenant>(
        "PUT",
        `/api/v1/organizations/${orgID}/tenants/${tenantID}`,
        { name },
      ),

    // Every tenant of orgID where the caller has an account (matched by
    // email server-side) — the set they can switch into via
    // tenants.switchTo. Backs the tenant switcher.
    myTenants: (orgID: string) =>
      request<{ data: Tenant[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/tenants/mine`,
      ).then(unwrap),

    // Every distinct person (by email) with an account somewhere in
    // orgID, each carrying the tenants/roles they already hold — the
    // "add an existing org member" picker's data source. OSS/Core;
    // distinct from the enterprise-only memberships/addMembership pair
    // below (org-level Owner/Auditor/Viewer roles) — this is about
    // ordinary tenant-scoped accounts, not that org-role system.
    orgMembers: (orgID: string) =>
      request<{ data: OrgMember[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/members`,
      ).then(unwrap),
    // Grants email access to tenantID at role — creates their
    // tenant-scoped User row if they don't have one there yet (see
    // internal/api's grantOrgTenantMemberHandler doc), or upserts the
    // role if they already do.
    grantTenantMember: (
      orgID: string,
      tenantID: string,
      body: { email: string; role: string },
    ) =>
      request<{
        user: import("./types").TenantUser;
        membership: { role: string };
      }>(
        "POST",
        `/api/v1/organizations/${orgID}/tenants/${tenantID}/members`,
        body,
      ),

    settings: (orgID: string) =>
      request<SettingsMap>("GET", `/api/v1/organizations/${orgID}/settings`),
    putSettings: (orgID: string, settings: SettingsMap) =>
      request<void>("PUT", `/api/v1/organizations/${orgID}/settings`, {
        settings,
      }),
    entitlements: (orgID: string) =>
      request<Entitlements>(
        "GET",
        `/api/v1/organizations/${orgID}/entitlements`,
      ),

    // The org-wide Activity feed: every tenant-scoped event across every
    // tenant of the organization, plus its own organization-scoped
    // events — see internal/api's listOrgActivityHandler doc for why
    // this differs from audit-events above (org-level-only). tenant_id/
    // actor narrow to one tenant/identity — the feed's own filters.
    activity: (
      orgID: string,
      params: {
        cursor?: string;
        limit?: number;
        tenant_id?: string;
        actor?: string;
        action?: string;
        from?: string;
        to?: string;
      },
    ) => {
      const q = new URLSearchParams();
      for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== "") q.set(key, String(value));
      }
      const qs = q.toString();
      return request<{ data: OrgActivityEvent[]; meta: OrgActivityMeta }>(
        "GET",
        `/api/v1/organizations/${orgID}/activity${qs ? `?${qs}` : ""}`,
      );
    },
    // Builds the org-wide Activity feed's CSV/NDJSON export URL —
    // enterprise/auditexport's bulk-download counterpart to activity()
    // above, gated by entitlement.FeatureAuditExport. Returns a URL
    // string rather than making the request itself: the response is a
    // file, not JSON, so the caller fetches it directly (credentials:
    // "include", same as request()'s own cookie-session auth) and
    // handles the download/error UI itself.
    activityExportURL: (
      orgID: string,
      params: {
        format: "csv" | "ndjson";
        tenant_id?: string;
        actor?: string;
        action?: string;
        from?: string;
        to?: string;
      },
    ) => {
      const q = new URLSearchParams();
      for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== "") q.set(key, String(value));
      }
      return `/api/v1/organizations/${orgID}/activity/export?${q.toString()}`;
    },

    // enterprise/netallowlist — an organization's private-network
    // SSRF-bypass allowlist. See NetworkAllowlistEntry's doc.
    networkAllowlist: (orgID: string) =>
      request<{ data: NetworkAllowlistEntry[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/network-allowlist`,
      ).then(unwrap),
    addNetworkAllowlistEntry: (
      orgID: string,
      body: { prefix: string; description?: string },
    ) =>
      request<NetworkAllowlistEntry>(
        "POST",
        `/api/v1/organizations/${orgID}/network-allowlist`,
        body,
      ),
    removeNetworkAllowlistEntry: (orgID: string, entryID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/organizations/${orgID}/network-allowlist/${entryID}`,
      ),

    // enterprise/workloadidentity — an organization's CI
    // workload-identity trust policies. See
    // WorkloadIdentityTrustPolicy's doc. Does not include the exchange
    // endpoint itself — that's called by a CI workload directly, never
    // from the console.
    trustPolicies: (orgID: string) =>
      request<{ data: WorkloadIdentityTrustPolicy[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/workload-identity/trust-policies`,
      ).then(unwrap),
    createTrustPolicy: (
      orgID: string,
      body: {
        provider: string;
        repository?: string;
        ref?: string;
        environment?: string;
        tenant_id: string;
        role: string;
      },
    ) =>
      request<WorkloadIdentityTrustPolicy>(
        "POST",
        `/api/v1/organizations/${orgID}/workload-identity/trust-policies`,
        body,
      ),
    deleteTrustPolicy: (orgID: string, policyID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/organizations/${orgID}/workload-identity/trust-policies/${policyID}`,
      ),

    // enterprise/saas — a deployment not built with -tags saas (kurra's
    // own self-hosted OSS/enterprise builds never have Stripe wired at
    // all) reports NotAvailable here, same 200 "feature absent, not
    // merely locked" convention as artifactDownload/sbomDownload/etc.
    // rather than a raw 404 the browser's own console/network tab would
    // flag as a real error — see internal/api's
    // RegisterBillingNotAvailable. billing.tsx does the narrowing.
    billingPlans: (orgID: string) =>
      request<{ data: Plan[] } | NotAvailable>(
        "GET",
        `/api/v1/organizations/${orgID}/billing/plans`,
      ),
    billingSubscription: (orgID: string) =>
      request<Subscription | NotAvailable>(
        "GET",
        `/api/v1/organizations/${orgID}/billing/subscription`,
      ),
    billingCheckout: (orgID: string, priceID: string) =>
      request<{ checkout_url: string }>(
        "POST",
        `/api/v1/organizations/${orgID}/billing/checkout`,
        { price_id: priceID },
      ),

    // Enterprise-only — see types.ts's doc on OrgMembership/SSOConnection.
    // Same {"data": [...]} envelope as every OSS list route.
    memberships: (orgID: string) =>
      request<{ data: OrgMembership[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/memberships`,
      ).then(unwrap),
    addMembership: (orgID: string, userID: string, role: OrgRole) =>
      request<OrgMembership>(
        "POST",
        `/api/v1/organizations/${orgID}/memberships`,
        {
          user_id: userID,
          role,
        },
      ),
    removeMembership: (orgID: string, userID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/organizations/${orgID}/memberships/${userID}`,
      ),

    ssoConnections: (orgID: string) =>
      request<{ data: SSOConnection[] }>(
        "GET",
        `/api/v1/organizations/${orgID}/sso-connections`,
      ).then(unwrap),
    // default_role is a plain string — see SSOConnection.default_role's doc.
    createSSOConnection: (
      orgID: string,
      body: {
        protocol: SSOProtocol;
        default_tenant_id: string;
        default_role: string;
        oidc_issuer?: string;
        oidc_client_id?: string;
        oidc_client_secret?: string;
        saml_idp_sso_url?: string;
        saml_idp_entity_id?: string;
        saml_idp_cert_pem?: string;
        saml_sp_entity_id?: string;
      },
    ) =>
      request<SSOConnection>(
        "POST",
        `/api/v1/organizations/${orgID}/sso-connections`,
        body,
      ),
    deleteSSOConnection: (orgID: string, connectionID: string) =>
      request<void>(
        "DELETE",
        `/api/v1/organizations/${orgID}/sso-connections/${connectionID}`,
      ),
  },

  // The Account screen — self-service, any authenticated principal, any
  // role (see internal/api/me_self_service.go). Deliberately separate
  // from the tenant-wide `tenants.tokens`/`tenants.createToken` above:
  // these routes are un-tenant-scoped in the URL (there's no :tenant_id
  // to leak into someone else's), and createToken here takes no role or
  // user_id field at all — the server always mints with the caller's own
  // role and attribution, so there's nothing for the client to even try
  // to override.
  myAccount: {
    // Aggregates across every tenant of the caller's own organization
    // where their identity has an account (internal/api's
    // listMyTokensHandler) — each row already carries its own
    // tenant_name, resolved server-side.
    tokens: () =>
      request<{ data: MyToken[] }>("GET", "/api/v1/me/tokens").then(unwrap),
    createToken: (name: string) =>
      request<Token>("POST", "/api/v1/me/tokens", { name }),
    revokeToken: (tokenID: string) =>
      request<void>("DELETE", `/api/v1/me/tokens/${tokenID}`),

    sessions: () =>
      request<{ data: MySession[] }>("GET", "/api/v1/me/sessions").then(unwrap),
    revokeSession: (sessionID: string) =>
      request<void>("DELETE", `/api/v1/me/sessions/${sessionID}`),
    revokeOtherSessions: () => request<void>("DELETE", "/api/v1/me/sessions"),

    // The Account screen's Activity tab (internal/api's
    // listMyActivityHandler) — aggregated across every tenant of my
    // organization via a real k-way-merged cursor, newest first. Same
    // "returned as-is, not unwrapped" reasoning as artifacts above:
    // callers need meta.has_more/next_cursor/available_actions
    // alongside data.
    activity: (params: {
      cursor?: string;
      limit?: number;
      action?: string;
      from?: string;
      to?: string;
    }) => {
      const q = new URLSearchParams();
      for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== "") q.set(key, String(value));
      }
      const qs = q.toString();
      return request<{ data: MyActivityEvent[]; meta: MyActivityMeta }>(
        "GET",
        `/api/v1/me/activity${qs ? `?${qs}` : ""}`,
      );
    },

    // Mints a fresh onboarding token carrying the caller's own user_id —
    // the org/tenant switcher's "+ Create organization" action. The
    // caller redirects to /dashboard/onboarding?token=... with it,
    // reusing the exact same screen/endpoint select-organization.tsx's
    // own "+ Create a new organization" already drives.
    createOrganizationOnboardingToken: () =>
      request<{ onboarding_token: string }>(
        "POST",
        "/api/v1/me/organizations/onboarding-token",
      ),
  },
};
