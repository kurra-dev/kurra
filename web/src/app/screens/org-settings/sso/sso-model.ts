// Pure rules of the single sign-on section: the overlay keys, the tenant grouping and reordering of bindings, and the
// client-side checks that mirror the server's (which stay the authority: every server 422 shows on its field as well).
import { APIError } from "../../../lib/api";
import type {
  SsoBinding,
  SsoConnection,
  SsoProtocol,
} from "../../../lib/types-sso";

export const SSO_READ = "sso_connections:read";
export const SSO_WRITE = "sso_connections:write";
export const ORG_TENANTS_READ = "org_tenants:read";

/** The search params this section owns. Each is one overlay; a pathname change would close them all. */
export const SSO_PARAMS = {
  /** The connection open in the inspector (its id). */
  open: "sso",
  /** The Add connection dialog is open: the protocol it starts on. */
  add: "ssoNew",
  /** The connection open in the Edit dialog. */
  edit: "ssoEdit",
  /** The connection open in the Replace secret dialog. */
  secret: "ssoSecret",
  /** The connection open in the Delete dialog. */
  remove: "ssoDelete",
  /** The connection open in the Link an account dialog. */
  link: "ssoLink",
} as const;

/** Limits shared with the server. */
export const NAME_MAX = 100;
export const MAX_BINDINGS = 200;
export const DEFAULT_SCOPES = "openid profile email";
/** The attribute a new rule starts on. */
export const DEFAULT_ATTRIBUTE = "groups";

export const isProtocol = (v: unknown): v is SsoProtocol =>
  v === "oidc" || v === "saml";

/**
 * The connections in the order the rule views offer them: the ones people sign in through first (enabled, the config
 * file's before others), disabled ones last, each group keeping the server's order.
 */
export function connectionsByUse(
  connections: readonly SsoConnection[],
): SsoConnection[] {
  const rank = (c: SsoConnection) => (c.enabled ? (c.managed ? 0 : 1) : 2);
  return [...connections].sort((a, b) => rank(a) - rank(b));
}

/** Why an absolute https URL is not one, or undefined. */
export function httpsUrlProblem(raw: string): "required" | "https" | undefined {
  const value = raw.trim();
  if (value === "") return "required";
  try {
    const u = new URL(value);
    return u.protocol === "https:" && u.hostname !== "" ? undefined : "https";
  } catch {
    return "https";
  }
}

/** Scopes from a space or comma separated entry, in order and without repeats. */
export function parseScopes(raw: string): string[] {
  const seen = new Set<string>();
  for (const s of raw.split(/[\s,]+/)) if (s !== "") seen.add(s);
  return [...seen];
}

export type ConnectionProblem =
  | "name-required"
  | "name-long"
  | "issuer-required"
  | "issuer-https"
  | "client-id-required"
  | "secret-required"
  | "scopes-openid"
  | "sso-url-required"
  | "sso-url-https"
  | "entity-required"
  | "cert-required";

export interface ConnectionFormValues {
  protocol: SsoProtocol;
  name: string;
  oidc_issuer: string;
  oidc_client_id: string;
  oidc_client_secret: string;
  oidc_scopes: string;
  saml_idp_metadata_xml: string;
  saml_idp_sso_url: string;
  saml_idp_entity_id: string;
  saml_idp_cert_pem: string;
  saml_sp_entity_id: string;
}

/**
 * The checks the form can make before asking the server, by field name (the server's names). `needSecret` is true when
 * creating. Metadata XML, when given, fills the SAML fields the server reads from it, so they are not required here.
 */
export function validateConnection(
  v: ConnectionFormValues,
  needSecret: boolean,
): Record<string, ConnectionProblem> {
  const out: Record<string, ConnectionProblem> = {};
  const name = v.name.trim();
  if (name === "") out.name = "name-required";
  else if ([...name].length > NAME_MAX) out.name = "name-long";
  if (v.protocol === "oidc") {
    const issuer = httpsUrlProblem(v.oidc_issuer);
    if (issuer === "required") out.oidc_issuer = "issuer-required";
    else if (issuer) out.oidc_issuer = "issuer-https";
    if (v.oidc_client_id.trim() === "")
      out.oidc_client_id = "client-id-required";
    if (needSecret && v.oidc_client_secret === "")
      out.oidc_client_secret = "secret-required";
    if (!parseScopes(v.oidc_scopes).includes("openid"))
      out.oidc_scopes = "scopes-openid";
  } else if (v.saml_idp_metadata_xml.trim() === "") {
    const sso = httpsUrlProblem(v.saml_idp_sso_url);
    if (sso === "required") out.saml_idp_sso_url = "sso-url-required";
    else if (sso) out.saml_idp_sso_url = "sso-url-https";
    if (v.saml_idp_entity_id.trim() === "")
      out.saml_idp_entity_id = "entity-required";
    if (v.saml_idp_cert_pem.trim() === "")
      out.saml_idp_cert_pem = "cert-required";
  }
  return out;
}

/** One tenant's bindings: the explicit ones in match order, then its catch-all. */
export interface TenantBindings {
  tenant: SsoBinding["tenant"];
  explicit: SsoBinding[];
  catchAll?: SsoBinding;
}

/** Groups bindings by tenant, ordered by tenant name; inside a tenant by position, the catch-all apart. */
export function groupBindings(
  bindings: readonly SsoBinding[],
): TenantBindings[] {
  const groups = new Map<string, TenantBindings>();
  for (const b of bindings) {
    const group = groups.get(b.tenant.id) ?? { tenant: b.tenant, explicit: [] };
    if (b.catch_all) group.catchAll = b;
    else group.explicit.push(b);
    groups.set(b.tenant.id, group);
  }
  return [...groups.values()]
    .map((g) => ({
      ...g,
      explicit: [...g.explicit].sort((a, b) => a.position - b.position),
    }))
    .sort(
      (a, b) =>
        a.tenant.name.localeCompare(b.tenant.name, "en") ||
        a.tenant.id.localeCompare(b.tenant.id, "en"),
    );
}

/** The ids with `id` moved one place up (-1) or down (1), or undefined when it cannot move that way. */
export function moveBinding(
  ids: readonly string[],
  id: string,
  by: -1 | 1,
): string[] | undefined {
  const at = ids.indexOf(id);
  const to = at + by;
  if (at < 0 || to < 0 || to >= ids.length) return undefined;
  const next = [...ids];
  next[at] = ids[to] as string;
  next[to] = id;
  return next;
}

/** One tenant's bindings, or none: the explicit ones in match order and its catch-all. */
export function tenantBindings(
  bindings: readonly SsoBinding[],
  tenantId: string,
): Omit<TenantBindings, "tenant"> {
  const group = groupBindings(bindings).find((g) => g.tenant.id === tenantId);
  return group ?? { explicit: [] };
}

/** Days until a certificate expires (negative once expired), or undefined without an expiry. */
export function daysUntil(
  iso: string | undefined,
  now: Date,
): number | undefined {
  if (!iso) return undefined;
  const at = new Date(iso).getTime();
  if (Number.isNaN(at)) return undefined;
  return Math.floor((at - now.getTime()) / 86_400_000);
}

/** The server's field errors by field name; its own wording is the message (it names what is wrong). */
export function serverFields(error: unknown): Record<string, string> {
  if (!(error instanceof APIError) || error.status !== 422) return {};
  const out: Record<string, string> = {};
  for (const d of error.details ?? []) out[d.field] = d.message;
  return out;
}

/** Field name of a binding target in the server's details: `targets[1].role` gives {index 1, field "role"}. */
export function targetField(
  field: string,
): { index: number; field: "tenant_id" | "role" } | undefined {
  const m = /^targets\[(\d+)\]\.(tenant_id|role)$/.exec(field);
  return m && m[1] && m[2]
    ? { index: Number(m[1]), field: m[2] as "tenant_id" | "role" }
    : undefined;
}
