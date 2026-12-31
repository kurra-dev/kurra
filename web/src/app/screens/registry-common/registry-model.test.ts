import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import {
  CHOICES,
  choiceById,
  choiceIdOf,
  offeredChoices,
  pickChoice,
  sortedChoices,
} from "./choices";
import settingKeys from "./setting-keys.gen.json";
import slugRules from "./slug-rules.json";
import {
  RESERVED_LABELS,
  addressingFor,
  clientUrl,
  credentialLabel,
  daysToRestore,
  isPurgeable,
  isRestorable,
  registryQuota,
  retentionEnd,
  validateDisplayName,
  validateRetention,
  validateSlug,
  validateUpstreamUrl,
} from "./registry-model";
import { REGISTRY_ECOSYSTEMS } from "../../lib/types-registries";
import { reg } from "./registries-stub";
import {
  DELIVERY_KEY,
  deliveryField,
  fieldValue,
  mergeSettings,
  settingFields,
  validateInt,
  validListEntry,
  widensPublishers,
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
    expect(CHOICES).toHaveLength(16);
    expect(choiceById("helm-oci")?.settings).toEqual({ oci: true });
    expect(choiceById("helm")?.settings).toBeUndefined();
    expect(choiceById("nope")).toBeUndefined();
    expect(choiceIdOf({ ecosystem: "helm", settings: { oci: true } })).toBe(
      "helm-oci",
    );
    expect(choiceIdOf({ ecosystem: "npm", settings: {} })).toBe("npm");
  });

  it("lists the ecosystems alphabetically by name, keeping every choice", () => {
    const labels = sortedChoices().map((c) => c.label);
    expect(labels).toEqual(
      [...labels].sort((a, b) =>
        a.localeCompare(b, undefined, { sensitivity: "base", numeric: true }),
      ),
    );
    expect(labels).toHaveLength(CHOICES.length);
    // Both Helm choices stay, one after the other.
    const helm = labels.filter((l) => l.startsWith("Helm"));
    expect(helm).toHaveLength(2);
    expect(labels.indexOf(helm[1]!) - labels.indexOf(helm[0]!)).toBe(1);
  });

  it("offers only the ecosystems the capability table lists for the kind", () => {
    const table = [
      { ecosystem: "npm", kind: "mirror" },
      { ecosystem: "npm", kind: "hosted" },
      { ecosystem: "helm", kind: "hosted" },
      { ecosystem: "cargo", kind: "mirror" },
    ];
    const ids = (kind: string) =>
      offeredChoices(kind, table)
        .map((c) => c.id)
        .sort();
    expect(ids("mirror")).toEqual(["cargo", "npm"]);
    // Both Helm choices share the ecosystem's rows.
    expect(ids("hosted")).toEqual(["helm", "helm-oci", "npm"]);
    // Without the table, each ecosystem is offered for the kinds it can be:
    // homebrew under mirrors only.
    const fallback = (kind: string) =>
      offeredChoices(kind, undefined).map((c) => c.id);
    expect(fallback("mirror")).toHaveLength(CHOICES.length);
    expect(fallback("mirror")).toContain("homebrew");
    expect(fallback("hosted")).toHaveLength(CHOICES.length - 1);
    expect(fallback("hosted")).not.toContain("homebrew");
  });

  it("selects only an offered choice", () => {
    const first = CHOICES[0]!;
    const cargo = choiceById("cargo")!;
    const helmOci = choiceById("helm-oci")!;
    expect(pickChoice("helm-oci", [first, helmOci]).id).toBe("helm-oci");
    // A requested choice that isn't offered falls back to the default...
    expect(pickChoice("helm-oci", [cargo, first]).id).toBe(first.id);
    // ...or, when the default isn't offered either, to the first offered one.
    expect(pickChoice(first.id, [cargo, helmOci]).id).toBe("cargo");
    expect(pickChoice(undefined, []).id).toBe(first.id);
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

  // slug-rules.json is the table the server's validator is held to as well (internal/registries/slug_rules_test.go).
  it("agrees with the server's slug rules, case by case", () => {
    for (const c of slugRules.cases) {
      const slug = c.slug.repeat("repeat" in c ? (c.repeat ?? 1) : 1);
      expect(validateSlug(slug, "path") === null, `path ${slug}`).toBe(c.path);
      expect(validateSlug(slug, "hostname") === null, `hostname ${slug}`).toBe(
        c.hostname,
      );
    }
  });

  it("reserves the same hostname labels as the server", () => {
    expect([...RESERVED_LABELS].sort()).toEqual([...slugRules.reserved].sort());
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
  it("offers Cache first as the only fetch mode", () => {
    const [mode] = settingFields("docker", "mirror", {});
    if (mode?.type !== "select") throw new Error("expected a select");
    expect(mode.label).toBe("Fetch mode");
    expect(mode.options.map((o) => [o.value, o.label])).toEqual([
      ["cache_first", "Cache first"],
    ]);
    expect(mode.help).toMatch(/checked against policy before it is served/);
    expect(mode.help).not.toMatch(/Direct/);
    expect(mode.help).not.toMatch(/end of the stream/);
  });

  it("offers the advisory release on apt and rpm mirrors", () => {
    const keys = (eco: string, kind: "mirror" | "hosted") =>
      settingFields(eco, kind, {}).map((f) => f.key);
    expect(keys("apt", "mirror")).toEqual(["osv_release"]);
    expect(keys("rpm", "mirror")).toEqual(["osv_release"]);
    // Alpine's release comes from the path of each package, so it has no advisory release setting.
    expect(keys("apk", "mirror")).not.toContain("osv_release");

    const [apt] = settingFields("apt", "mirror", {});
    if (apt?.type !== "select") throw new Error("expected a select");
    expect(apt.options.map((o) => o.value)).toEqual([
      "none",
      "Debian:11",
      "Debian:12",
      "Debian:13",
      "Ubuntu:20.04:LTS",
      "Ubuntu:22.04:LTS",
      "Ubuntu:24.04:LTS",
      "Ubuntu:Pro:18.04:LTS",
      "Ubuntu:Pro:20.04:LTS",
      "Ubuntu:Pro:22.04:LTS",
      "Ubuntu:Pro:24.04:LTS",
    ]);
    expect(apt.unset).toBe("none");
    expect(apt.default).toBe("none");
    expect(apt.options.find((o) => o.value === "Debian:12")?.label).toBe(
      "Debian 12",
    );
    expect(
      apt.options.find((o) => o.value === "Ubuntu:Pro:18.04:LTS")?.label,
    ).toBe("Ubuntu Pro 18.04 LTS");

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
      "openSUSE:Leap 15.6",
      "openSUSE:Leap 16.0",
      "openSUSE:Tumbleweed",
      "SUSE:Linux Enterprise Module for Basesystem 15 SP6",
      "SUSE:Linux Enterprise Module for Basesystem 15 SP7",
    ]);
    expect(
      rpm.options.find((o) => o.value === "openSUSE:Leap 15.6")?.label,
    ).toBe("openSUSE Leap 15.6");
  });

  it("keeps a release the server holds that the list does not offer", () => {
    const held = { osv_release: "Debian:14" };
    const [field] = settingFields("apt", "mirror", held);
    if (field?.type !== "select") throw new Error("expected a select");
    expect(field.options.map((o) => o.value)).toContain("Debian:14");
    expect(fieldValue(held, field)).toBe("Debian:14");
  });

  it("sets and clears the advisory release", () => {
    const r = reg({
      id: "m",
      ecosystem: "apt",
      kind: "mirror",
      settings: {},
    });
    const fields = settingFields("apt", "mirror", r.settings);
    expect(mergeSettings(r, fields, { osv_release: "none" })).toBeUndefined();
    expect(mergeSettings(r, fields, { osv_release: "Debian:12" })).toEqual({
      osv_release: "Debian:12",
    });
    const set = { ...r, settings: { ...r.settings, osv_release: "Debian:12" } };
    expect(mergeSettings(set, fields, { osv_release: "none" })).toEqual({});
  });

  it("offers per-ecosystem fields by kind", () => {
    const keys = (eco: string, kind: "mirror" | "hosted", s = {}) =>
      settingFields(eco, kind, s).map((f) => f.key);
    expect(keys("docker", "mirror")).toEqual(["blob_fetch_mode", "build_info"]);
    expect(keys("docker", "hosted")).toEqual([
      "gc_grace_hours",
      "untagged_retention_days",
    ]);
    expect(keys("terraform", "mirror")).toEqual(["module_passthrough"]);
    expect(keys("terraform", "hosted")).toEqual([]);
    expect(keys("helm", "mirror")).toEqual([
      "merge_pruned_versions",
      "chart_hosts",
    ]);
    expect(keys("helm", "mirror", { oci: true })).toEqual([]);
    expect(keys("helm", "hosted")).toEqual([
      "signature_policy",
      "gc_grace_hours",
      "untagged_retention_days",
    ]);
    expect(keys("maven", "hosted")).toEqual([
      "version_policy",
      "signature_policy",
      "attestations",
      "attestation_publishers",
    ]);
    expect(keys("pypi", "hosted")).toEqual([
      "attestations",
      "attestation_publishers",
    ]);
    expect(keys("apt", "hosted")).toEqual([
      "signing",
      "architectures",
      "valid_until_days",
    ]);
    expect(keys("rpm", "hosted")).toEqual(["signing"]);
    expect(keys("apk", "hosted")).toEqual([
      "signing",
      "repositories",
      "architectures",
    ]);
    expect(keys("apk", "mirror")).toEqual([
      "branches",
      "repositories",
      "architectures",
    ]);
    expect(keys("npm", "hosted")).toEqual([
      "attestations",
      "attestation_publishers",
    ]);
    expect(keys("cargo", "hosted")).toEqual([]);
  });

  describe("allowed publishers", () => {
    const publishers = (eco: string, kind: "mirror" | "hosted") =>
      settingFields(eco, kind, {}).find(
        (f) => f.key === "attestation_publishers",
      );
    const registry = (settings: Record<string, unknown>) =>
      reg({ id: "n", ecosystem: "npm", kind: "hosted", settings });
    const widens = (
      settings: Record<string, unknown>,
      next: readonly string[],
    ) => {
      const r = registry(settings);
      return widensPublishers(r, settingFields("npm", "hosted", settings), {
        attestation_publishers: next,
      });
    };

    it("is a list on hosted PyPI, npm and Maven registries only, after the policy", () => {
      for (const eco of ["pypi", "npm", "maven"]) {
        const f = publishers(eco, "hosted");
        expect(f?.type).toBe("list");
        const keys = settingFields(eco, "hosted", {}).map((x) => x.key);
        expect(keys.indexOf("attestation_publishers")).toBe(
          keys.indexOf("attestations") + 1,
        );
        expect(publishers(eco, "mirror")).toBeUndefined();
      }
      for (const eco of ["cargo", "composer", "go", "nuget", "rpm"]) {
        expect(publishers(eco, "hosted")).toBeUndefined();
      }
    });

    it("accepts what the server accepts and refuses what it refuses", () => {
      const f = publishers("npm", "hosted")!;
      expect(validListEntry(f, "https://github.com/acme/*")).toBe(true);
      expect(validListEntry(f, "  someone@example.com ")).toBe(true);
      expect(validListEntry(f, "a".repeat(256))).toBe(true);
      expect(validListEntry(f, "a".repeat(257))).toBe(false);
      expect(validListEntry(f, "   ")).toBe(false);
      expect(validListEntry(f, "")).toBe(false);
    });

    it("says what a bundle from anyone else meets", () => {
      for (const eco of ["pypi", "npm", "maven"]) {
        expect(publishers(eco, "hosted")?.help).toContain("recorded as failed");
        expect(publishers(eco, "hosted")?.help).toContain("Require valid");
      }
    });

    it("sends only a changed list, trimmed, and removes the key when it is emptied", () => {
      const r = registry({
        attestation_publishers: ["https://github.com/acme/*"],
        attestations: "require-valid",
      });
      const fields = settingFields("npm", "hosted", r.settings);
      expect(
        mergeSettings(r, fields, {
          attestation_publishers: ["https://github.com/acme/*"],
        }),
      ).toBeUndefined();
      expect(
        mergeSettings(r, fields, {
          attestation_publishers: [
            "https://github.com/acme/*",
            " https://github.com/other/* ",
            "",
          ],
        }),
      ).toEqual({
        attestations: "require-valid",
        attestation_publishers: [
          "https://github.com/acme/*",
          "https://github.com/other/*",
        ],
      });
      expect(mergeSettings(r, fields, { attestation_publishers: [] })).toEqual({
        attestations: "require-valid",
      });
    });

    it("widens when a pattern is added to a list that has some, or the list is cleared", () => {
      const acme = ["https://github.com/acme/*"];
      expect(widens({ attestation_publishers: acme }, [...acme, "x/*"])).toBe(
        true,
      );
      expect(widens({ attestation_publishers: acme }, ["x/*"])).toBe(true);
      expect(widens({ attestation_publishers: acme }, [])).toBe(true);
    });

    it("does not widen when the list narrows, stays the same, or gets its first entry", () => {
      const two = ["https://github.com/acme/*", "https://github.com/other/*"];
      expect(widens({ attestation_publishers: two }, [two[0]!])).toBe(false);
      expect(widens({ attestation_publishers: two }, [...two].reverse())).toBe(
        false,
      );
      expect(widens({ attestation_publishers: two }, two)).toBe(false);
      // An empty list accepts every signer, so the first entry narrows it.
      expect(widens({}, ["https://github.com/acme/*"])).toBe(false);
      expect(widens({}, [])).toBe(false);
    });

    it("ignores whitespace and blanks when it judges a change", () => {
      const acme = ["https://github.com/acme/*"];
      expect(
        widens({ attestation_publishers: acme }, [
          " https://github.com/acme/* ",
          " ",
        ]),
      ).toBe(false);
    });

    it("does not judge a form that does not offer the list", () => {
      const r = reg({ id: "c", ecosystem: "cargo", kind: "hosted" });
      expect(
        widensPublishers(r, settingFields("cargo", "hosted", {}), {
          attestation_publishers: [],
        }),
      ).toBe(false);
    });
  });

  describe("attestations policy", () => {
    const attestations = (eco: string, kind: "mirror" | "hosted") =>
      settingFields(eco, kind, {}).find((f) => f.key === "attestations");

    it("is offered on hosted PyPI, npm and Maven registries with the same options", () => {
      for (const eco of ["pypi", "npm", "maven"]) {
        const f = attestations(eco, "hosted");
        expect(f?.type).toBe("select");
        if (f?.type !== "select") continue;
        expect(f.default).toBe("accept");
        expect(f.options.map((o) => o.value)).toEqual([
          "accept",
          "ignore",
          "require-valid",
        ]);
      }
    });

    it("is absent for mirrors and for ecosystems without it", () => {
      for (const eco of ["pypi", "npm", "maven", "cargo", "docker"]) {
        expect(attestations(eco, "mirror")).toBeUndefined();
      }
      for (const eco of ["cargo", "composer", "go", "nuget", "terraform"]) {
        expect(attestations(eco, "hosted")).toBeUndefined();
      }
    });

    it("words each ecosystem's own bundle", () => {
      expect(attestations("pypi", "hosted")?.label).toContain("PEP 740");
      expect(attestations("npm", "hosted")?.help).toContain("--provenance");
      expect(attestations("maven", "hosted")?.help).toContain(".sigstore.json");
      for (const eco of ["pypi", "npm", "maven"]) {
        expect(attestations(eco, "hosted")?.help).toContain(
          "doesn't check who signed the bundle",
        );
      }
    });

    it("sends only a changed policy", () => {
      for (const ecosystem of ["npm", "maven"]) {
        const r = reg({
          id: ecosystem,
          ecosystem,
          kind: "hosted",
          settings: {},
        });
        const fields = settingFields(ecosystem, "hosted", r.settings);
        // The default is what an unset policy reads as: no change.
        expect(
          mergeSettings(r, fields, { attestations: "accept" }),
        ).toBeUndefined();
        expect(
          mergeSettings(r, fields, { attestations: "require-valid" }),
        ).toMatchObject({ attestations: "require-valid" });
      }
    });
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

  describe("Helm provenance policy", () => {
    const policy = (eco: string, kind: "mirror" | "hosted", s = {}) =>
      settingFields(eco, kind, s).find((f) => f.key === "signature_policy");

    it("is a verify or require select on a hosted Helm registry only", () => {
      const f = policy("helm", "hosted");
      if (f?.type !== "select") throw new Error("expected a select");
      expect(f.options.map((o) => o.value)).toEqual(["verify", "require"]);
      expect(f.default).toBe("verify");
      expect(policy("helm", "mirror")).toBeUndefined();
      expect(policy("helm", "mirror", { oci: true })).toBeUndefined();
      expect(policy("docker", "hosted")).toBeUndefined();
      expect(policy("npm", "hosted")).toBeUndefined();
    });

    it("sends the policy only once it changes and keeps the other settings", () => {
      const r = reg({
        id: "h",
        ecosystem: "helm",
        kind: "hosted",
        settings: { oci: true, gc_grace_hours: 48 },
      });
      const fields = settingFields("helm", "hosted", r.settings);
      expect(
        mergeSettings(r, fields, { signature_policy: "verify" }),
      ).toBeUndefined();
      expect(mergeSettings(r, fields, { signature_policy: "require" })).toEqual(
        { oci: true, gc_grace_hours: 48, signature_policy: "require" },
      );
    });
  });

  it("validates a whole number inside the field's bounds", () => {
    const days = settingFields("apt", "hosted", {}).find(
      (f) => f.key === "valid_until_days",
    )!;
    expect(validateInt("", days)).toBeNull();
    expect(validateInt("0", days)).toBe("range");
    expect(validateInt("366", days)).toBe("range");
    expect(validateInt("x", days)).toBe("invalid");
    expect(validateInt("365", days)).toBeNull();
  });

  describe("list settings", () => {
    const field = (eco: string, kind: "mirror" | "hosted", key: string) =>
      settingFields(eco, kind, {}).find((f) => f.key === key)!;

    it("reads the held entries and treats a missing key as empty", () => {
      const f = field("apk", "mirror", "branches");
      expect(fieldValue({}, f)).toEqual([]);
      expect(fieldValue({ branches: ["v3.20", "edge"] }, f)).toEqual([
        "v3.20",
        "edge",
      ]);
    });

    it("accepts what the server accepts and refuses what it refuses", () => {
      const hosts = field("helm", "mirror", "chart_hosts");
      expect(validListEntry(hosts, "charts.example.com:8443")).toBe(true);
      expect(validListEntry(hosts, " Charts.Example.com ")).toBe(true);
      expect(validListEntry(hosts, "https://charts.example.com")).toBe(false);
      expect(validListEntry(hosts, "charts.example.com/path")).toBe(false);

      const branches = field("apk", "mirror", "branches");
      expect(validListEntry(branches, "v3.20")).toBe(true);
      expect(validListEntry(branches, "V3.20")).toBe(false);
    });

    it("offers a fixed set for repositories and architectures, and free-form for what changes", () => {
      const type = (eco: string, kind: "mirror" | "hosted", key: string) =>
        field(eco, kind, key).type;
      expect(type("apk", "mirror", "branches")).toBe("list");
      expect(type("helm", "mirror", "chart_hosts")).toBe("list");
      for (const [eco, kind, key] of [
        ["apk", "mirror", "repositories"],
        ["apk", "hosted", "repositories"],
        ["apk", "mirror", "architectures"],
        ["apk", "hosted", "architectures"],
        ["apt", "hosted", "architectures"],
      ] as const)
        expect(type(eco, kind, key)).toBe("choices");

      const values = (eco: string, kind: "mirror" | "hosted", key: string) => {
        const f = field(eco, kind, key);
        if (f.type !== "choices") throw new Error("expected choices");
        return f.options.map((o) => o.value);
      };
      expect(values("apk", "mirror", "repositories")).toEqual([
        "main",
        "community",
        "testing",
      ]);
      expect(values("apk", "hosted", "architectures")).toContain("aarch64");
      expect(values("apt", "hosted", "architectures")).toContain("arm64");
      // The multi-select takes 7 to 50 options and the checkbox group 2 to 6.
      expect(values("apk", "mirror", "architectures").length).toBeGreaterThan(
        6,
      );
      expect(values("apt", "hosted", "architectures").length).toBeGreaterThan(
        6,
      );
    });

    it("keeps a value the server holds that the set doesn't offer", () => {
      const held = { architectures: ["amd64", "loong64"] };
      const f = settingFields("apt", "hosted", held).find(
        (x) => x.key === "architectures",
      )!;
      if (f.type !== "choices") throw new Error("expected choices");
      expect(f.options.map((o) => o.value)).toContain("loong64");
      expect(fieldValue(held, f)).toEqual(["amd64", "loong64"]);
    });

    it("treats the same choices in another order as no change, and an emptied choice as unset", () => {
      const r = reg({
        id: "a",
        ecosystem: "apk",
        kind: "hosted",
        settings: { architectures: ["x86_64", "aarch64"], signing: "none" },
      });
      const fields = settingFields("apk", "hosted", r.settings);
      expect(
        mergeSettings(r, fields, { architectures: ["aarch64", "x86_64"] }),
      ).toBeUndefined();
      expect(
        mergeSettings(r, fields, { architectures: ["aarch64", "riscv64"] }),
      ).toEqual({ architectures: ["aarch64", "riscv64"], signing: "none" });
      expect(mergeSettings(r, fields, { architectures: [] })).toEqual({
        signing: "none",
      });
    });

    it("sends the list when it changed, drops the key when it is emptied, and keeps other keys", () => {
      const r = reg({
        id: "a",
        ecosystem: "apk",
        kind: "mirror",
        settings: { branches: ["edge"], architectures: ["x86_64"] },
      });
      const fields = settingFields("apk", "mirror", r.settings);
      expect(mergeSettings(r, fields, { branches: ["edge"] })).toBeUndefined();
      expect(
        mergeSettings(r, fields, { branches: ["edge", " v3.20 ", ""] }),
      ).toEqual({ branches: ["edge", "v3.20"], architectures: ["x86_64"] });
      expect(mergeSettings(r, fields, { branches: [] })).toEqual({
        architectures: ["x86_64"],
      });
      // An empty list for a key that was never set changes nothing.
      expect(mergeSettings(r, fields, { repositories: [] })).toBeUndefined();
    });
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
        for (const settings of ecosystem === "helm"
          ? [{}, { oci: true }]
          : [{}]) {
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
      "Proxy through Kurra",
      "Redirect to storage",
    ]);
    expect(field.default).toBe("inherit");
    expect(delivery({ inherited: "proxy" }).options[0]!.label).toBe(
      "Inherit from tenant (currently: Proxy through Kurra) (default)",
    );
    expect(delivery({ inherited: undefined }).options[0]!.label).toBe(
      "Inherit from tenant (default)",
    );
  });

  it("says what redirect needs", () => {
    const { help } = delivery();
    expect(help).toMatch(/via the public endpoint/);
    expect(help).toMatch(/egress rules/);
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
      "This registry always streams through Kurra. apk clients can't follow a redirect.",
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
      /bucket has no public endpoint/,
    );
    expect(delivery({ storage: "none" }).help).toMatch(/no object storage yet/);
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
      kind: "hosted",
      settings: { delivery_mode: "redirect", attestations: "ignore" },
    });
    const fields = settingFields("npm", "hosted", r.settings, redirectable);
    expect(mergeSettings(r, fields, { delivery_mode: "inherit" })).toEqual({
      attestations: "ignore",
    });
    expect(
      mergeSettings(r, fields, { delivery_mode: "redirect" }),
    ).toBeUndefined();
    const plain = reg({
      id: "b",
      ecosystem: "npm",
      kind: "hosted",
      settings: { attestations: "ignore" },
    });
    expect(
      mergeSettings(plain, fields, { delivery_mode: "inherit" }),
    ).toBeUndefined();
    expect(mergeSettings(plain, fields, { delivery_mode: "redirect" })).toEqual(
      {
        attestations: "ignore",
        delivery_mode: "redirect",
      },
    );
    expect(mergeSettings(plain, fields, { delivery_mode: "proxy" })).toEqual({
      attestations: "ignore",
      delivery_mode: "proxy",
    });
  });
});

describe("keys the server accepts", () => {
  const kinds = ["mirror", "hosted"] as const;
  const table = settingKeys as Record<string, Record<string, string[]>>;
  const ctx: DeliveryContext = {
    capability: { redirect: true },
    inherited: "proxy",
    storage: "ready",
  };

  it("lists every ecosystem and each kind it can be, sorted", () => {
    const mirrorOnly = new Set(["homebrew"]);
    expect(Object.keys(table).sort()).toEqual([...REGISTRY_ECOSYSTEMS].sort());
    for (const eco of REGISTRY_ECOSYSTEMS)
      for (const kind of kinds) {
        if (kind === "hosted" && mirrorOnly.has(eco)) {
          expect(table[eco]?.[kind], `${eco} ${kind}`).toBeUndefined();
          continue;
        }
        expect(table[eco]?.[kind], `${eco} ${kind}`).toEqual(
          [...(table[eco]?.[kind] ?? [])].sort(),
        );
      }
  });

  it("covers every control the page offers", () => {
    for (const eco of REGISTRY_ECOSYSTEMS)
      for (const kind of kinds)
        for (const settings of [{}, { oci: true }])
          for (const f of settingFields(eco, kind, settings, ctx))
            expect(
              f.key === DELIVERY_KEY || table[eco]?.[kind]?.includes(f.key),
              `${eco} ${kind}: ${f.key}`,
            ).toBe(true);
  });

  // The five ecosystems with no settings of their own, and the mirrors of npm, PyPI and Maven.
  const noneOfTheirOwn = [
    ...(["cargo", "nuget", "go", "composer", "rubygems"] as const).flatMap(
      (eco) => kinds.map((kind) => [eco, kind] as const),
    ),
    ...(["npm", "pypi", "maven"] as const).map(
      (eco) => [eco, "mirror"] as const,
    ),
  ];

  it.each(noneOfTheirOwn)(
    "%s %s: drops a stored key the server refuses when the delivery mode changes",
    (ecosystem, kind) => {
      const r = reg({
        id: "d",
        ecosystem,
        kind,
        settings: { legacy_flag: true },
      });
      const fields = settingFields(ecosystem, kind, r.settings, ctx);
      expect(
        mergeSettings(r, fields, { delivery_mode: "inherit" }),
      ).toBeUndefined();
      expect(mergeSettings(r, fields, { delivery_mode: "redirect" })).toEqual({
        delivery_mode: "redirect",
      });
    },
  );

  it("still carries a key the page has no control for but the server accepts", () => {
    const apt = reg({
      id: "a",
      ecosystem: "apt",
      kind: "hosted",
      settings: { origin: "acme", legacy_flag: true },
    });
    expect(
      mergeSettings(apt, settingFields("apt", "hosted", apt.settings, ctx), {
        delivery_mode: "redirect",
      }),
    ).toEqual({ origin: "acme", delivery_mode: "redirect" });
    const helm = reg({
      id: "h",
      ecosystem: "helm",
      kind: "hosted",
      settings: { oci: true },
    });
    expect(
      mergeSettings(helm, settingFields("helm", "hosted", helm.settings, ctx), {
        delivery_mode: "redirect",
      }),
    ).toEqual({ oci: true, delivery_mode: "redirect" });
  });

  it("drops a key that belongs to the other kind of registry", () => {
    const r = reg({
      id: "m",
      ecosystem: "docker",
      kind: "mirror",
      settings: { blob_fetch_mode: "cache_first", gc_grace_hours: 48 },
    });
    expect(
      mergeSettings(r, settingFields("docker", "mirror", r.settings, ctx), {
        delivery_mode: "redirect",
      }),
    ).toEqual({ blob_fetch_mode: "cache_first", delivery_mode: "redirect" });
  });
});

describe("registryQuota", () => {
  it("reports the use against the limit and whether it is reached", () => {
    expect(registryQuota(2, 3)).toEqual({ used: 2, max: 3, full: false });
    expect(registryQuota(3, 3)).toEqual({ used: 3, max: 3, full: true });
    expect(registryQuota(4, 3)).toEqual({ used: 4, max: 3, full: true });
    expect(registryQuota(0, 1)).toEqual({ used: 0, max: 1, full: false });
  });

  it("is null when the count is unknown or the limit is zero or missing", () => {
    expect(registryQuota(undefined, 3)).toBeNull();
    expect(registryQuota(2, undefined)).toBeNull();
    expect(registryQuota(2, 0)).toBeNull();
    expect(registryQuota(2, -1)).toBeNull();
  });
});
