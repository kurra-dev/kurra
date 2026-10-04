import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import { CHOICES, choiceById, choiceIdOf } from "./choices";
import {
  addressingFor,
  clientUrl,
  credentialLabel,
  daysToRestore,
  isPurgeable,
  isRestorable,
  retentionEnd,
  validateDisplayName,
  validateRetention,
  validateSlug,
  validateUpstreamUrl,
} from "./registry-model";
import { reg } from "./registries-stub";
import { mergeSettings, settingFields, validateInt } from "./settings-model";

describe("addressing", () => {
  it("is hostname for docker, terraform and OCI helm, path for the rest", () => {
    expect(addressingFor("docker")).toBe("hostname");
    expect(addressingFor("terraform")).toBe("hostname");
    expect(addressingFor("helm", { oci: true })).toBe("hostname");
    expect(addressingFor("helm", {})).toBe("path");
    expect(addressingFor("npm")).toBe("path");
  });

  it("offers helm twice, as a chart repository and as an OCI registry", () => {
    expect(CHOICES).toHaveLength(15);
    expect(choiceById("helm-oci")?.settings).toEqual({ oci: true });
    expect(choiceById("helm")?.settings).toBeUndefined();
    expect(choiceById("nope")).toBeUndefined();
    expect(choiceIdOf({ ecosystem: "helm", settings: { oci: true } })).toBe(
      "helm-oci",
    );
    expect(choiceIdOf({ ecosystem: "npm", settings: {} })).toBe("npm");
  });

  it("builds the URL clients use", () => {
    expect(clientUrl(reg({ id: "a", slug: "acme" }), "https://k.test")).toBe(
      "https://k.test/npm/acme/",
    );
    expect(
      clientUrl(
        reg({ id: "d", ecosystem: "docker", slug: "hub" }),
        "https://k.test",
      ),
    ).toBe("https://hub.registry.test");
  });
});

describe("validation", () => {
  it("requires a lowercase DNS label for a slug", () => {
    expect(validateSlug("", "path")).toBe("required");
    expect(validateSlug("a".repeat(64), "path")).toBe("too-long");
    expect(validateSlug("Acme", "path")).toBe("invalid");
    expect(validateSlug("a_b", "path")).toBe("invalid");
    expect(validateSlug("-a", "path")).toBe("hyphen-edge");
    expect(validateSlug("a-", "path")).toBe("hyphen-edge");
    expect(validateSlug("acme-1", "path")).toBeNull();
  });

  it("holds a hostname slug to the host rules", () => {
    expect(validateSlug("xn--a", "hostname")).toBe("punycode");
    expect(validateSlug("ab--c", "hostname")).toBe("hyphen-pair");
    expect(validateSlug("registry", "hostname")).toBe("reserved");
    expect(validateSlug("www", "hostname")).toBe("reserved");
    // The same words are fine in a path.
    expect(validateSlug("registry", "path")).toBeNull();
    expect(validateSlug("acme", "hostname")).toBeNull();
  });

  it("checks the display name, the upstream URL and the retention", () => {
    expect(validateDisplayName("  ")).toBe("required");
    expect(validateDisplayName("x".repeat(101))).toBe("too-long");
    expect(validateDisplayName("ok")).toBeNull();
    expect(validateUpstreamUrl("")).toBe("required");
    expect(validateUpstreamUrl("ftp://x.test")).toBe("invalid");
    expect(validateUpstreamUrl("https://u:p@x.test")).toBe("invalid");
    expect(validateUpstreamUrl("not a url")).toBe("invalid");
    expect(validateUpstreamUrl("https://" + "a".repeat(2050))).toBe("too-long");
    expect(validateUpstreamUrl("https://registry.npmjs.org")).toBeNull();
    expect(validateRetention("")).toBeNull();
    expect(validateRetention("0")).toBe("range");
    expect(validateRetention("3651")).toBe("range");
    expect(validateRetention("1.5")).toBe("invalid");
    expect(validateRetention("30")).toBeNull();
  });
});

describe("lifecycle", () => {
  const removed = reg({
    id: "r",
    state: "removed",
    deleted_at: "2026-03-01T00:00:00Z",
    retention_days: 10,
  });
  it("ends retention a whole number of UTC days after removal", () => {
    expect(retentionEnd(removed)?.toISOString()).toBe(
      "2026-03-11T00:00:00.000Z",
    );
    expect(retentionEnd(reg({ id: "a" }))).toBeUndefined();
  });
  it("is restorable only inside the window, and counts the days left", () => {
    const inside = new Date("2026-03-05T12:00:00Z");
    const after = new Date("2026-03-11T00:00:00Z");
    expect(isRestorable(removed, inside)).toBe(true);
    expect(daysToRestore(removed, inside)).toBe(6);
    expect(isRestorable(removed, after)).toBe(false);
    expect(daysToRestore(removed, after)).toBe(0);
  });
  it("can purge a removed registry and one whose purge did not finish", () => {
    expect(isPurgeable(removed)).toBe(true);
    expect(isPurgeable(reg({ id: "a" }))).toBe(false);
    expect(isPurgeable(reg({ id: "p", state: "purged" }))).toBe(true);
    expect(
      isPurgeable(
        reg({
          id: "p",
          state: "purged",
          content_deleted_at: "2026-03-02T00:00:00Z",
        }),
      ),
    ).toBe(false);
  });
  it("names a credential without its secret", () => {
    const c = {
      id: "c",
      tenant_id: "t1",
      name: "ci",
      scheme: "basic" as const,
      username: "bot",
      created_at: "",
      updated_at: "",
    };
    expect(credentialLabel(c)).toBe("ci (Basic, bot)");
    expect(
      credentialLabel({ ...c, scheme: "bearer", username: undefined }),
    ).toBe("ci (Bearer)");
    expect(credentialLabel({ ...c, scheme: "raw", username: undefined })).toBe(
      "ci (Raw)",
    );
  });
});

// The copy in these helpers resolves against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

describe("settings", () => {
  it("says on the fetch mode that Direct skips scanning and policy", () => {
    const [mode] = settingFields("docker", "mirror", {});
    if (mode?.type !== "select") throw new Error("expected a select");
    expect(mode.label).toBe("Fetch mode");
    expect(mode.options.map((o) => o.label)).toEqual([
      "Cache first (default)",
      "Direct (skips scanning and policy)",
    ]);
    expect(mode.help).toMatch(/skips scanning and policy/);
  });

  it("offers per-ecosystem fields by kind", () => {
    const keys = (eco: string, kind: "mirror" | "hosted", s = {}) =>
      settingFields(eco, kind, s).map((f) => f.key);
    expect(keys("docker", "mirror")).toEqual(["blob_fetch_mode"]);
    expect(keys("docker", "hosted")).toEqual([
      "gc_grace_hours",
      "untagged_retention_days",
    ]);
    expect(keys("terraform", "mirror")).toEqual(["module_passthrough"]);
    expect(keys("terraform", "hosted")).toEqual([]);
    expect(keys("helm", "mirror")).toEqual(["merge_pruned_versions"]);
    expect(keys("helm", "mirror", { oci: true })).toEqual([]);
    expect(keys("maven", "hosted")).toEqual([
      "version_policy",
      "signature_policy",
    ]);
    expect(keys("pypi", "hosted")).toEqual(["attestations"]);
    expect(keys("apt", "hosted")).toEqual(["signing", "valid_until_days"]);
    expect(keys("rpm", "hosted")).toEqual(["signing"]);
    expect(keys("apk", "hosted")).toEqual(["signing"]);
    expect(keys("npm", "hosted")).toEqual([]);
  });

  it("merges only what changed and keeps keys the page does not edit", () => {
    const r = reg({
      id: "a",
      ecosystem: "apt",
      kind: "hosted",
      settings: { signing: "none", origin: "Acme", architectures: ["amd64"] },
    });
    const fields = settingFields("apt", "hosted", r.settings);
    expect(
      mergeSettings(r, fields, { signing: "none", valid_until_days: "" }),
    ).toBeUndefined();
    expect(
      mergeSettings(r, fields, { signing: "tenant", valid_until_days: "30" }),
    ).toEqual({
      signing: "tenant",
      origin: "Acme",
      architectures: ["amd64"],
      valid_until_days: 30,
    });
    // Clearing an int removes its key.
    const withDays = {
      ...r,
      settings: { ...r.settings, valid_until_days: 30 },
    };
    expect(
      mergeSettings(withDays, fields, {
        signing: "none",
        valid_until_days: "",
      }),
    ).toEqual({ signing: "none", origin: "Acme", architectures: ["amd64"] });
  });

  it("validates a whole number inside the field's bounds", () => {
    const [days] = settingFields("apt", "hosted", {}).slice(1);
    expect(validateInt("", days!)).toBeNull();
    expect(validateInt("0", days!)).toBe("range");
    expect(validateInt("366", days!)).toBe("range");
    expect(validateInt("x", days!)).toBe("invalid");
    expect(validateInt("365", days!)).toBeNull();
  });
});
