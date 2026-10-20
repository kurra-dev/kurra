import { describe, expect, it } from "vitest";

import type { AllowlistEntry } from "../../../lib/types-network-allowlist";
import {
  atLimit,
  checkPrefix,
  descriptionLength,
  isDuplicate,
} from "./network-allowlist-model";

const ok = (input: string) => {
  const r = checkPrefix(input);
  return r.ok ? r.prefix : `problem:${r.problem}`;
};

// The cases mirror enterprise/netallowlist's ParsePrefix tests, so the client says what the server will.
describe("checkPrefix: ranges", () => {
  it.each([
    ["10.20.0.0/16", "10.20.0.0/16"],
    ["10.20.5.1", "10.20.5.1/32"],
    ["  10.20.5.1  ", "10.20.5.1/32"],
    // The network address, as the server stores it.
    ["10.20.5.9/16", "10.20.0.0/16"],
    ["192.168.1.0/24", "192.168.1.0/24"],
    ["172.16.0.0/12", "172.16.0.0/12"],
    ["100.64.0.0/11", "100.64.0.0/11"],
    ["fd20:ce::1", "fd20:ce::1/128"], // only fd20:ce::254 is bound
    ["fd00:abcd::/32", "fd00:abcd::/32"],
    ["FD00:ABCD:0:0:0:0:0:1", "fd00:abcd::1/128"],
    ["fe80::/10", "fe80::/10"],
    ["fc00::/8", "fc00::/8"],
  ])("accepts %j as %j", (input, stored) => {
    expect(ok(input)).toBe(stored);
  });

  it.each([
    "0.0.0.0/0",
    "::/0",
    "8.8.8.8",
    "8.8.8.0/24",
    "10.0.0.0/7",
    "172.0.0.0/8",
    "11.0.0.0/8",
    "2001:db8::/32",
    "fc00::/6",
  ])("refuses %j as reaching beyond the blocked ranges", (input) => {
    expect(ok(input)).toBe("problem:too-broad");
  });

  it.each([
    "169.254.169.254",
    "169.254.169.254/32",
    "169.254.169.0/24",
    "169.254.0.0/16",
    "169.254.1.0/24",
    "169.254.170.2",
    "169.254.170.0/24",
    "100.100.100.200",
    "168.63.129.16",
    "192.0.0.192",
    "fd20:ce::254",
    // These blocked ranges contain a metadata address, so they can never be allowed whole.
    "100.64.0.0/10",
    "fc00::/7",
    "fd20::/16",
    "fd00:ec2::254",
    "fd00:ec2::253",
    "fd00:ec2::/32",
  ])("refuses %j as covering a cloud metadata address", (input) => {
    expect(ok(input)).toBe("problem:metadata");
  });

  it("leaves IPv6 with an embedded IPv4 tail to the server", () => {
    expect(checkPrefix("::ffff:10.0.0.1")).toEqual({
      ok: true,
      prefix: "::ffff:10.0.0.1",
      kind: "cidr",
    });
  });
});

describe("checkPrefix: hostnames", () => {
  it.each([
    ["artifactory.internal.corp", "artifactory.internal.corp"],
    ["*.internal.corp", "*.internal.corp"],
    ["ARTIFACTORY.Internal.CORP", "artifactory.internal.corp"],
    ["registry.corp.", "registry.corp"],
    ["my_registry", "my_registry"],
    // Not an address, so the server reads it as a hostname.
    ["999.1.1.1", "999.1.1.1"],
    ["10.01.0.1", "10.01.0.1"],
  ])("accepts %j as %j", (input, stored) => {
    expect(ok(input)).toBe(stored);
  });

  it.each([
    ["", "required"],
    ["   ", "required"],
    ["*.", "invalid"],
    ["*", "invalid"],
    ["has space.example.com", "invalid"],
    ["a..b", "invalid"],
    ["-lead.example.com", "invalid"],
    ["trail-.example.com", "invalid"],
    ["bad_char!.example.com", "invalid"],
    ["a*.example.com", "invalid"],
    ["10.0.0.0/33", "invalid"],
    ["10.0.0.0/8/9", "invalid"],
    [`${"a".repeat(64)}.example.com`, "invalid"],
    // The local host, as the server refuses it.
    ["127.0.0.1", "reserved"],
    ["127.0.0.0/8", "reserved"],
    ["127.1.2.0/24", "reserved"],
    ["::1", "reserved"],
    ["0.0.0.0", "reserved"],
    ["::", "reserved"],
    ["localhost", "reserved"],
    ["LOCALHOST.", "reserved"],
    ["*.localhost", "reserved"],
    ["host.docker.internal", "reserved"],
    ["gateway.docker.internal", "reserved"],
    ["app.localhost", "reserved"],
    // Cloud metadata names, with or without a wildcard.
    ["metadata.google.internal", "reserved"],
    ["*.metadata.google.internal", "reserved"],
    ["instance-data.ec2.internal", "reserved"],
    ["instance-data.eu-west-1.compute.internal", "reserved"],
    ["metadata.goog", "reserved"],
  ])("refuses %j as %s", (input, problem) => {
    expect(ok(input)).toBe(`problem:${problem}`);
  });
});

describe("helpers", () => {
  const entry = (prefix: string): AllowlistEntry => ({
    id: prefix,
    organization_id: "o1",
    prefix,
    description: "",
    created_by: "",
    created_by_name: "",
    created_at: "2026-03-14T10:00:00Z",
  });

  it("finds a duplicate by the canonical prefix", () => {
    const entries = [entry("10.20.0.0/16")];
    expect(isDuplicate("10.20.0.0/16", entries)).toBe(true);
    expect(isDuplicate("10.20.0.0/24", entries)).toBe(false);
  });

  it("counts description characters after trimming, not UTF-16 units", () => {
    expect(descriptionLength("  abc  ")).toBe(3);
    expect(descriptionLength("😀".repeat(200))).toBe(200);
  });

  it("is at the limit at the server's number, or 100 when it sends none", () => {
    expect(atLimit(2, 2)).toBe(true);
    expect(atLimit(1, 2)).toBe(false);
    expect(atLimit(99, undefined)).toBe(false);
    expect(atLimit(100, undefined)).toBe(true);
  });
});
