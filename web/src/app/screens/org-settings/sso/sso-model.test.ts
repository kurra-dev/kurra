import { describe, expect, it } from "vitest";

import type { SsoMappingRule } from "../../../lib/types-sso";
import {
  daysUntil,
  groupRules,
  httpsUrlProblem,
  parseClaimLines,
  parseScopes,
  targetField,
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

describe("rule groups", () => {
  const rule = (
    id: string,
    attribute: string,
    value: string,
    tenant: string,
    role: string,
  ): SsoMappingRule => ({
    id,
    organization_id: "o",
    connection_id: "c",
    attribute,
    match: "exact",
    value,
    tenant_id: tenant,
    role,
    created_at: "2026-03-14T10:00:00Z",
  });
  const names: Record<string, string> = { t1: "Platform", t2: "Payments" };

  it("puts one value's tenants in one group, ordered by tenant name then role", () => {
    const groups = groupRules(
      [
        rule("1", "groups", "eng", "t1", "reader"),
        rule("2", "groups", "ops", "t1", "admin"),
        rule("3", "groups", "eng", "t2", "publisher"),
        rule("4", "dept", "eng", "t1", "reader"),
        rule("5", "groups", "eng", "t1", "auditor"),
      ],
      (id) => names[id] ?? id,
    );
    expect(groups.map((g) => [g.attribute, g.value])).toEqual([
      ["dept", "eng"],
      ["groups", "eng"],
      ["groups", "ops"],
    ]);
    expect(groups[1]?.rules.map((r) => r.id)).toEqual(["3", "5", "1"]);
  });

  it("keeps a value that looks like another group's key apart", () => {
    const groups = groupRules(
      [
        rule("1", "a", "b,c", "t1", "reader"),
        rule("2", "a,b", "c", "t1", "reader"),
      ],
      (id) => id,
    );
    expect(groups).toHaveLength(2);
  });
});

describe("the sample sign-in", () => {
  it("collects name=value lines, repeats of a name, and values holding =", () => {
    expect(
      parseClaimLines("groups=eng\n\ngroups=on-call\nurl=https://x/?a=b\r\n"),
    ).toEqual({
      attributes: { groups: ["eng", "on-call"], url: ["https://x/?a=b"] },
      badLines: [],
    });
  });

  it("reports the lines that are not name=value", () => {
    expect(parseClaimLines("groups=a\noops\n=x\ny=").badLines).toEqual([
      2, 3, 4,
    ]);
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

  it("reads a rule target's field name from the server's details", () => {
    expect(targetField("targets[2].tenant_id")).toEqual({
      index: 2,
      field: "tenant_id",
    });
    expect(targetField("targets[0].role")).toEqual({ index: 0, field: "role" });
    expect(targetField("targets")).toBeUndefined();
  });
});
