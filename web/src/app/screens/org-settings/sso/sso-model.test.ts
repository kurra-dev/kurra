import { describe, expect, it } from "vitest";

import type { SsoBinding, SsoConnection } from "../../../lib/types-sso";
import {
  connectionsByUse,
  daysUntil,
  groupBindings,
  httpsUrlProblem,
  moveBinding,
  parseScopes,
  targetField,
  tenantBindings,
  validateConnection,
  type ConnectionFormValues,
} from "./sso-model";

const form = (over: Partial<ConnectionFormValues>): ConnectionFormValues => ({
  protocol: "oidc",
  name: "Okta",
  oidc_issuer: "https://idp.example.com",
  oidc_client_id: "client",
  oidc_client_secret: "secret",
  oidc_scopes: "openid profile",
  saml_idp_metadata_xml: "",
  saml_idp_sso_url: "",
  saml_idp_entity_id: "",
  saml_idp_cert_pem: "",
  saml_sp_entity_id: "",
  ...over,
});

describe("https URLs", () => {
  it("accepts an absolute https URL and names what is wrong otherwise", () => {
    expect(httpsUrlProblem("https://idp.example.com/x")).toBeUndefined();
    expect(httpsUrlProblem("  ")).toBe("required");
    expect(httpsUrlProblem("http://idp.example.com")).toBe("https");
    expect(httpsUrlProblem("idp.example.com")).toBe("https");
    expect(httpsUrlProblem("https://")).toBe("https");
  });
});

describe("scopes", () => {
  it("splits on spaces and commas and drops repeats", () => {
    expect(parseScopes("openid, profile  email openid")).toEqual([
      "openid",
      "profile",
      "email",
    ]);
    expect(parseScopes("")).toEqual([]);
  });
});

describe("connection validation", () => {
  it("accepts a complete OpenID Connect form", () => {
    expect(validateConnection(form({}), true)).toEqual({});
  });

  it("names every missing OpenID Connect field", () => {
    expect(
      validateConnection(
        form({
          name: " ",
          oidc_issuer: "",
          oidc_client_id: "",
          oidc_client_secret: "",
          oidc_scopes: "profile",
        }),
        true,
      ),
    ).toEqual({
      name: "name-required",
      oidc_issuer: "issuer-required",
      oidc_client_id: "client-id-required",
      oidc_client_secret: "secret-required",
      oidc_scopes: "scopes-openid",
    });
  });

  it("does not ask for the secret when editing", () => {
    expect(validateConnection(form({ oidc_client_secret: "" }), false)).toEqual(
      {},
    );
  });

  it("bounds the name by characters, not bytes", () => {
    expect(validateConnection(form({ name: "é".repeat(100) }), true)).toEqual(
      {},
    );
    expect(validateConnection(form({ name: "é".repeat(101) }), true).name).toBe(
      "name-long",
    );
  });

  it("asks for the three SAML fields unless metadata is pasted", () => {
    const saml = form({ protocol: "saml" });
    expect(validateConnection(saml, true)).toEqual({
      saml_idp_sso_url: "sso-url-required",
      saml_idp_entity_id: "entity-required",
      saml_idp_cert_pem: "cert-required",
    });
    expect(
      validateConnection({ ...saml, saml_idp_metadata_xml: "<x/>" }, true),
    ).toEqual({});
    expect(
      validateConnection({ ...saml, saml_idp_sso_url: "http://x" }, true)
        .saml_idp_sso_url,
    ).toBe("sso-url-https");
  });
});

describe("tenant bindings", () => {
  const names: Record<string, string> = { t1: "Platform", t2: "Payments" };
  const bind = (id: string, tenant: string, position: number): SsoBinding => ({
    id,
    connection_id: "c",
    tenant: { id: tenant, name: names[tenant] ?? tenant },
    attribute: position === 0 ? "" : "groups",
    value: position === 0 ? "" : "eng",
    catch_all: position === 0,
    position,
    role: { id: "reader", name: "reader" },
    created_at: "2026-03-14T10:00:00Z",
    updated_at: "2026-03-14T10:00:00Z",
  });

  it("groups by tenant name, explicit bindings by position, the catch-all apart", () => {
    const groups = groupBindings([
      bind("a", "t1", 2),
      bind("b", "t1", 0),
      bind("c", "t2", 1),
      bind("d", "t1", 1),
    ]);
    expect(groups.map((g) => g.tenant.name)).toEqual(["Payments", "Platform"]);
    expect(groups[1]?.explicit.map((b) => b.id)).toEqual(["d", "a"]);
    expect(groups[1]?.catchAll?.id).toBe("b");
    expect(groups[0]?.catchAll).toBeUndefined();
  });

  it("moves one binding a place up or down, and not past either end", () => {
    expect(moveBinding(["a", "b", "c"], "b", -1)).toEqual(["b", "a", "c"]);
    expect(moveBinding(["a", "b", "c"], "b", 1)).toEqual(["a", "c", "b"]);
    expect(moveBinding(["a", "b"], "a", -1)).toBeUndefined();
    expect(moveBinding(["a", "b"], "b", 1)).toBeUndefined();
    expect(moveBinding(["a"], "x", 1)).toBeUndefined();
  });

  it("picks one tenant's bindings, or none", () => {
    const all = [bind("a", "t1", 2), bind("b", "t1", 0), bind("c", "t2", 1)];
    expect(tenantBindings(all, "t1").explicit.map((b) => b.id)).toEqual(["a"]);
    expect(tenantBindings(all, "t1").catchAll?.id).toBe("b");
    expect(tenantBindings(all, "t9")).toEqual({ explicit: [] });
  });
});

describe("helpers", () => {
  it("counts days to an expiry", () => {
    const now = new Date("2026-03-14T00:00:00Z");
    expect(daysUntil("2026-03-24T00:00:00Z", now)).toBe(10);
    expect(daysUntil("2026-03-10T00:00:00Z", now)).toBeLessThan(0);
    expect(daysUntil(undefined, now)).toBeUndefined();
    expect(daysUntil("nope", now)).toBeUndefined();
  });

  it("reads a binding target's field name from the server's details", () => {
    expect(targetField("targets[2].tenant_id")).toEqual({
      index: 2,
      field: "tenant_id",
    });
    expect(targetField("targets[0].role")).toEqual({ index: 0, field: "role" });
    expect(targetField("targets")).toBeUndefined();
  });
});

describe("connectionsByUse", () => {
  const c = (id: string, enabled: boolean, managed: boolean) =>
    ({ id, enabled, managed }) as SsoConnection;
  it("puts the config file's enabled connection first and disabled ones last", () => {
    const ordered = connectionsByUse([
      c("old", false, false),
      c("console", true, false),
      c("file", true, true),
      c("saml", false, true),
    ]);
    expect(ordered.map((x) => x.id)).toEqual([
      "file",
      "console",
      "old",
      "saml",
    ]);
  });
});
