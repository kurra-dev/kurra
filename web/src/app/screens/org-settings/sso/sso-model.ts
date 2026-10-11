// Pure rules of the single sign-on section: the overlay keys, grouping rules for the mapping editor, the sample-login
// parser of the evaluator, and the client-side checks that mirror the server's (which stay the authority: every server
// 422 shows on its field as well).
import type {
  SsoConnection,
  SsoMappingRule,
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
  /** The connection open in the Default access dialog. */
  defaults: "ssoDefault",
  /** The mapping dialog is open on the connection in `sso`: "new". */
  map: "ssoMap",
  /** Prefills the mapping dialog with an existing attribute and value (a new tenant for the same value). */
  mapAttribute: "ssoMapAttr",
  mapValue: "ssoMapValue",
  /** The rule open in the Remove mapping dialog (its id). */
  unmap: "ssoUnmap",
} as const;

export const SSO_PARAM_KEYS: readonly string[] = Object.values(SSO_PARAMS);

/** Limits shared with the server. */
export const NAME_MAX = 100;
export const MAX_TARGETS = 20;
/** Pairs one add mapping dialog holds (a dialog holds at most 5 fields: value, attribute and these); more are added to the value afterwards. */
export const MAX_PAIRS = 3;
export const MAX_RULES = 200;
export const DEFAULT_SCOPES = "openid profile email";

export const isProtocol = (v: unknown): v is SsoProtocol =>
  v === "oidc" || v === "saml";

/** The mapping dialog's "no tenant chosen yet" value. */
export const NO_TENANT = "";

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
  | "cert-required"
  | "default-tenant"
  | "default-role";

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

/** The rules of one attribute value: what the mapping editor draws as one row of chips. */
export interface RuleGroup {
  key: string;
  attribute: string;
  value: string;
  rules: SsoMappingRule[];
}

/**
 * Groups rules by attribute and value (one value, several tenants and roles), ordered by attribute then value; inside a
 * group by tenant name then role, so the same data always draws the same way.
 */
export function groupRules(
  rules: readonly SsoMappingRule[],
  tenantName: (tenantId: string) => string,
): RuleGroup[] {
  const groups = new Map<string, RuleGroup>();
  for (const rule of rules) {
    const key = JSON.stringify([rule.attribute, rule.value]);
    const group = groups.get(key) ?? {
      key,
      attribute: rule.attribute,
      value: rule.value,
      rules: [],
    };
    group.rules.push(rule);
    groups.set(key, group);
  }
  const text = (a: string, b: string) => a.localeCompare(b, "en");
  return [...groups.values()]
    .map((g) => ({
      ...g,
      rules: [...g.rules].sort(
        (a, b) =>
          text(tenantName(a.tenant_id), tenantName(b.tenant_id)) ||
          text(a.role, b.role),
      ),
    }))
    .sort((a, b) => text(a.attribute, b.attribute) || text(a.value, b.value));
}

export interface ParsedClaims {
  attributes: Record<string, string[]>;
  /** 1-based numbers of lines that are not `name=value`. */
  badLines: number[];
}

/**
 * The evaluator's sample login: one `name=value` per line, the first `=` splits (a value may contain `=`); a name given
 * on several lines holds each of its values, as a claim that is a list does. Blank lines are skipped.
 */
export function parseClaimLines(raw: string): ParsedClaims {
  const attributes: Record<string, string[]> = {};
  const badLines: number[] = [];
  raw.split(/\r?\n/).forEach((line, i) => {
    if (line.trim() === "") return;
    const at = line.indexOf("=");
    const name = at < 0 ? "" : line.slice(0, at).trim();
    const value = at < 0 ? "" : line.slice(at + 1).trim();
    if (name === "" || value === "") {
      badLines.push(i + 1);
      return;
    }
    (attributes[name] ??= []).push(value);
  });
  return { attributes, badLines };
}

/** The connection's default mapping, when it has one. */
export function defaultMapping(
  conn: Pick<SsoConnection, "default_tenant_id" | "default_role">,
): { tenantId: string; role: string } | undefined {
  return conn.default_tenant_id && conn.default_role
    ? { tenantId: conn.default_tenant_id, role: conn.default_role }
    : undefined;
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

/** Field name of a rule target in the server's details: `targets[1].role` gives {index 1, field "role"}. */
export function targetField(
  field: string,
): { index: number; field: "tenant_id" | "role" } | undefined {
  const m = /^targets\[(\d+)\]\.(tenant_id|role)$/.exec(field);
  return m && m[1] && m[2]
    ? { index: Number(m[1]), field: m[2] as "tenant_id" | "role" }
    : undefined;
}
