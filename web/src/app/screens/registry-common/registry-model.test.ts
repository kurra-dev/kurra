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
import { REGISTRY_ECOSYSTEMS } from "../../lib/types-registries";
import { reg } from "./registries-stub";
import {
  deliveryField,
  fieldValue,
  mergeSettings,
  settingFields,
  validateInt,
  type DeliveryContext,
} from "./settings-model";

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

  it("offers the advisory release on apt and rpm mirrors", () => {
    const keys = (eco: string, kind: "mirror" | "hosted") =>
      settingFields(eco, kind, {}).map((f) => f.key);
    expect(keys("apt", "mirror")).toEqual(["osv_release"]);
    expect(keys("rpm", "mirror")).toEqual(["osv_release"]);
    // Alpine's release comes from the path of each package, so it has no setting.
    expect(keys("apk", "mirror")).toEqual([]);

    const [apt] = settingFields("apt", "mirror", {});
    if (apt?.type !== "select") throw new Error("expected a select");
    expect(apt.options.map((o) => o.value)).toEqual([
      "none",
      "Debian:11",
      "Debian:12",
      "Debian:13",
    ]);
    expect(apt.unset).toBe("none");
    expect(apt.default).toBe("none");
    expect(apt.options.find((o) => o.value === "Debian:12")?.label).toBe(
      "Debian 12",
    );

    const [rpm] = settingFields("rpm", "mirror", {});
    if (rpm?.type !== "select") throw new Error("expected a select");
    expect(rpm.options.map((o) => o.value)).toEqual([
      "none",
      "Rocky Linux:8",
      "Rocky Linux:9",
      "Rocky Linux:10",
      "AlmaLinux:8",
      "AlmaLinux:9",
      "AlmaLinux:10",
    ]);
  });

  it("keeps a release the server holds that the list does not offer", () => {
    const held = { osv_release: "Debian:14" };
    const [field] = settingFields("apt", "mirror", held);
    if (field?.type !== "select") throw new Error("expected a select");
    expect(field.options.map((o) => o.value)).toContain("Debian:14");
    expect(fieldValue(held, field)).toBe("Debian:14");
  });

  it("sets and clears the advisory release without touching other settings", () => {
    const r = reg({
      id: "m",
      ecosystem: "apt",
      kind: "mirror",
      settings: { architectures: ["amd64"] },
    });
    const fields = settingFields("apt", "mirror", r.settings);
    expect(mergeSettings(r, fields, { osv_release: "none" })).toBeUndefined();
    expect(mergeSettings(r, fields, { osv_release: "Debian:12" })).toEqual({
      architectures: ["amd64"],
      osv_release: "Debian:12",
    });
    const set = { ...r, settings: { ...r.settings, osv_release: "Debian:12" } };
    expect(mergeSettings(set, fields, { osv_release: "none" })).toEqual({
      architectures: ["amd64"],
    });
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

describe("delivery mode", () => {
  const redirectable: DeliveryContext = {
    capability: { redirect: true },
    inherited: "proxy",
    storage: "ready",
  };
  const delivery = (ctx: Partial<DeliveryContext> = {}) => {
    const field = deliveryField({ ...redirectable, ...ctx });
    if (field.type !== "select") throw new Error("expected a select");
    return field;
  };
  const optionOf = (field: ReturnType<typeof delivery>, value: string) =>
    field.options.find((o) => o.value === value)!;

  it("is the last control of every ecosystem and kind, and only with a delivery context", () => {
    const ecosystems = [...REGISTRY_ECOSYSTEMS];
    for (const ecosystem of ecosystems)
      for (const kind of ["mirror", "hosted"] as const) {
        for (const settings of ecosystem === "helm" ? [{}, { oci: true }] : [{}]) {
          const without = settingFields(ecosystem, kind, settings);
          const fields = settingFields(ecosystem, kind, settings, redirectable);
          expect(fields.map((f) => f.key)).toEqual([
            ...without.map((f) => f.key),
            "delivery_mode",
          ]);
          expect(without.map((f) => f.key)).not.toContain("delivery_mode");
        }
      }
  });

  it("offers inherit (with what it inherits), proxy and redirect, and inherit is the default", () => {
    const field = delivery({ inherited: "redirect" });
    expect(field.label).toBe("Delivery mode");
    expect(field.options.map((o) => o.label)).toEqual([
      "Inherit from tenant (currently: Redirect to storage) (default)",
      "Proxy through kurra",
      "Redirect to storage",
    ]);
    expect(field.default).toBe("inherit");
    expect(
      delivery({ inherited: "proxy" }).options[0]!.label,
    ).toBe("Inherit from tenant (currently: Proxy through kurra) (default)");
    expect(delivery({ inherited: undefined }).options[0]!.label).toBe(
      "Inherit from tenant (default)",
    );
  });

  it("says what redirect needs and that changes are audited", () => {
    const { help } = delivery();
    expect(help).toMatch(/over https/);
    expect(help).toMatch(/egress rules/);
    expect(help).toMatch(/recorded in the audit log/);
  });

  it("is disabled, with the server's reason, on a registry that can only proxy", () => {
    const field = delivery({
      capability: {
        redirect: false,
        proxy_only_reason: "apk clients can't follow a redirect",
      },
    });
    expect(field.disabled).toBe(true);
    expect(field.help).toBe(
      "This registry always streams through kurra. apk clients can't follow a redirect.",
    );
    expect(optionOf(field, "redirect").disabled).toBe(true);
  });

  it("closes the redirect option, and points at Object storage, when storage can't presign or is missing", () => {
    for (const storage of ["cannot-presign", "none"] as const) {
      const field = delivery({ storage });
      expect(field.disabled).toBeUndefined();
      expect(optionOf(field, "redirect").disabled).toBe(true);
      expect(optionOf(field, "proxy").disabled).toBeUndefined();
      expect(field.link?.to).toBe("storage");
    }
    expect(delivery({ storage: "cannot-presign" }).help).toMatch(
      /storage can't create presigned URLs/,
    );
    expect(delivery({ storage: "none" }).help).toMatch(
      /no object storage yet/,
    );
  });

  it("leaves redirect open when storage can't be read here, and the server decides on save", () => {
    const field = delivery({ storage: "unknown", inherited: undefined });
    expect(optionOf(field, "redirect").disabled).toBe(false);
    expect(field.link).toBeUndefined();
  });

  it("shows the capability's warnings", () => {
    const field = delivery({
      capability: { redirect: true, warnings: ["Clients must reach storage"] },
    });
    expect(field.notes).toEqual(["Clients must reach storage."]);
  });

  it("reads inherit when the key is unset, and the key's value otherwise", () => {
    const field = delivery();
    expect(fieldValue({}, field)).toBe("inherit");
    expect(fieldValue({ delivery_mode: "redirect" }, field)).toBe("redirect");
    expect(fieldValue({ delivery_mode: "proxy" }, field)).toBe("proxy");
  });

  it("sends no key for inherit, and removes one that was set", () => {
    const r = reg({
      id: "a",
      ecosystem: "npm",
      settings: { delivery_mode: "redirect", keep: "me" },
    });
    const fields = settingFields("npm", "mirror", r.settings, redirectable);
    expect(
      mergeSettings(r, fields, { delivery_mode: "inherit" }),
    ).toEqual({ keep: "me" });
    expect(mergeSettings(r, fields, { delivery_mode: "redirect" })).toBeUndefined();
    const plain = reg({ id: "b", ecosystem: "npm", settings: { keep: "me" } });
    expect(mergeSettings(plain, fields, { delivery_mode: "inherit" })).toBeUndefined();
    expect(mergeSettings(plain, fields, { delivery_mode: "redirect" })).toEqual({
      keep: "me",
      delivery_mode: "redirect",
    });
    expect(mergeSettings(plain, fields, { delivery_mode: "proxy" })).toEqual({
      keep: "me",
      delivery_mode: "proxy",
    });
  });
});
