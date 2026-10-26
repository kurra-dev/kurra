import { describe, expect, it } from "vitest";

import { reg } from "./registries-stub";
import {
  canRelease,
  cnameRecord,
  customHostCount,
  dnsLine,
  hasRoomForHost,
  hostStatus,
  hostsOf,
  isUnderBaseDomain,
  needsDnsRecord,
  normalizeHostname,
  platformHostname,
  serverSentence,
  slugFromHostname,
  validateHostname,
  type RegistryHostname,
} from "./hostnames-model";

const BASE = "registry.example.com";

const host = (
  over: Partial<RegistryHostname> & { hostname: string },
): RegistryHostname => ({
  kind: "custom",
  primary: false,
  created_at: "2026-10-26T00:00:00Z",
  ...over,
});

describe("normalizeHostname", () => {
  it("lowercases and drops space and one trailing dot", () => {
    expect(normalizeHostname("  Docker.Acme.COM. ")).toBe("docker.acme.com");
    expect(normalizeHostname("a.b..")).toBe("a.b.");
  });
});

describe("serverSentence", () => {
  it("turns a field's mid-sentence refusal into a sentence", () => {
    expect(
      serverSentence(
        "is not verified: the name has no CNAME record: add a DNS record a.acme.com CNAME hub.registry.example.com, then retry",
      ),
    ).toBe(
      "Not verified: the name has no CNAME record: add a DNS record a.acme.com CNAME hub.registry.example.com, then retry",
    );
    expect(serverSentence("already in use")).toBe("Already in use");
  });
  it("leaves a whole sentence alone", () => {
    expect(serverSentence("Is the registry base domain itself.")).toBe(
      "Is the registry base domain itself.",
    );
    expect(serverSentence("")).toBe("");
  });
});

describe("validateHostname", () => {
  it.each([
    ["docker.acme.com", null],
    ["Docker.Acme.com.", null],
    ["a.b.c.acme.co.uk", null],
    ["acme.registry.example.com", null],
    ["", "required"],
    ["   ", "required"],
    ["docker", "one-label"],
    [`${"a".repeat(64)}.acme.com`, "invalid"],
    [`${"a.".repeat(130)}com`, "too-long"],
    ["docker_1.acme.com", "invalid"],
    ["-docker.acme.com", "invalid"],
    ["docker-.acme.com", "invalid"],
    ["docker..acme.com", "invalid"],
    ["xn--docker-9xa.acme.com", "invalid"],
    ["do--cker.acme.com", "invalid"],
    ["dócker.acme.com", "invalid"],
    ["docker.acme.com:5000", "invalid"],
    ["https://docker.acme.com", "invalid"],
    ["docker.acme.123", "numeric-tld"],
    ["registry.example.com", "base-domain"],
    ["a.b.registry.example.com", "nested"],
    ["www.registry.example.com", "reserved"],
  ] as const)("%s -> %s", (input, problem) => {
    expect(validateHostname(input, BASE)).toBe(problem);
  });

  it("applies the base-domain rules only when a base domain is known", () => {
    expect(validateHostname("a.b.registry.example.com", "")).toBeNull();
  });
});

describe("slugFromHostname", () => {
  it("turns dots to hyphens, like the server", () => {
    expect(slugFromHostname("Docker.Acme.com")).toBe("docker-acme-com");
  });
  it("cuts to a slug's length and trims hyphens left at the edges", () => {
    const long = `${"a".repeat(62)}.acme.com`;
    const slug = slugFromHostname(long);
    expect(slug).toHaveLength(62);
    expect(slug.endsWith("-")).toBe(false);
  });
});

describe("addresses and records", () => {
  it("builds the platform hostname, and nothing until both parts are known", () => {
    expect(platformHostname("hub", BASE)).toBe("hub.registry.example.com");
    expect(platformHostname("", BASE)).toBe("");
    expect(platformHostname("hub", "")).toBe("");
  });

  it("names the CNAME that proves a customer-owned hostname", () => {
    expect(cnameRecord("Docker.Acme.com", "hub.registry.example.com")).toEqual({
      name: "docker.acme.com",
      type: "CNAME",
      value: "hub.registry.example.com",
    });
  });

  it("shows a record as one line to copy", () => {
    expect(
      dnsLine(cnameRecord("docker.acme.com", "hub.registry.example.com")),
    ).toBe("docker.acme.com  CNAME  hub.registry.example.com");
  });

  it("asks for DNS only outside the base domain, and only when the deployment verifies", () => {
    expect(needsDnsRecord("docker.acme.com", BASE, "cname")).toBe(true);
    expect(needsDnsRecord("docker.acme.com", BASE, "off")).toBe(false);
    expect(needsDnsRecord("acme.registry.example.com", BASE, "cname")).toBe(
      false,
    );
    expect(needsDnsRecord("", BASE, "cname")).toBe(false);
    expect(isUnderBaseDomain("registry.example.com", BASE)).toBe(false);
  });
});

describe("the hosts of a registry", () => {
  const custom = host({ hostname: "docker.acme.com", primary: true });
  const platform = host({
    hostname: "hub.registry.example.com",
    kind: "platform",
  });
  const old = host({ hostname: "old.acme.com" });

  it("falls back to the primary when the API listed none", () => {
    const r = reg({ id: "hub", ecosystem: "docker" });
    expect(hostsOf(r).map((h) => h.hostname)).toEqual(["hub.registry.test"]);
    expect(hostsOf(r)[0]).toMatchObject({ kind: "platform", primary: true });
    expect(hostsOf(reg({ id: "n", ecosystem: "npm" }))).toEqual([]);
  });

  it("keeps the API's order", () => {
    const r = reg({
      id: "hub",
      ecosystem: "docker",
      hostnames: [custom, platform, old],
    });
    expect(hostsOf(r).map((h) => h.hostname)).toEqual([
      "docker.acme.com",
      "hub.registry.example.com",
      "old.acme.com",
    ]);
  });

  it("counts custom hosts, which are what the limit applies to", () => {
    expect(customHostCount([custom, platform, old])).toBe(2);
  });

  it("releases only a custom host that is not the primary", () => {
    expect(canRelease(old)).toBe(true);
    expect(canRelease(custom)).toBe(false);
    expect(canRelease(platform)).toBe(false);
  });

  it("tells a failing host from a verified one and one nothing proves", () => {
    expect(
      hostStatus(
        host({ hostname: "a.acme.com", verified_at: "2026-10-26T00:00:00Z" }),
      ),
    ).toBe("verified");
    expect(
      hostStatus(
        host({
          hostname: "a.acme.com",
          verified_at: "2026-10-26T00:00:00Z",
          verify_failing_since: "2026-10-27T00:00:00Z",
        }),
      ),
    ).toBe("failing");
    expect(hostStatus(platform)).toBe("unchecked");
  });

  it("treats a limit of 0 as no limit", () => {
    expect(hasRoomForHost(99, 0)).toBe(true);
    expect(hasRoomForHost(99, undefined)).toBe(true);
    expect(hasRoomForHost(2, 3)).toBe(true);
    expect(hasRoomForHost(3, 3)).toBe(false);
  });
});
