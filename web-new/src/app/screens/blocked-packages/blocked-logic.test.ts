import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import { BLOCK_GATES } from "../../lib/types-blocked";
import { packageIdentity, referenceHref } from "./blocked-logic";
import {
  decisionLabel,
  gateExplanation,
  gateLabel,
  statusLabel,
} from "./blocked-packages.messages";

beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

describe("gateLabel", () => {
  it("names every gate in words", () => {
    expect(BLOCK_GATES.map(gateLabel)).toEqual([
      "Manual decision",
      "Vulnerability advisory",
      "Advisory check unavailable",
      "License policy",
      "Name reputation",
      "Release age",
    ]);
  });

  it("explains every gate in one line", () => {
    for (const g of BLOCK_GATES) {
      expect(gateExplanation(g)).not.toBe(g);
      expect(gateExplanation(g)).not.toContain("\n");
    }
  });

  it("shows an unknown gate as it is", () => {
    expect(gateLabel("future_gate")).toBe("future_gate");
    expect(gateExplanation("future_gate")).toBe("future_gate");
  });
});

describe("decision and status labels", () => {
  it("uses the words people see", () => {
    expect(decisionLabel("quarantine")).toBe("Quarantined");
    expect(decisionLabel("block")).toBe("Blocked");
    expect(statusLabel("active")).toBe("Active");
    expect(statusLabel("resolved")).toBe("Resolved");
    expect(statusLabel("excepted")).toBe("Excepted");
  });
});

describe("referenceHref", () => {
  it("links GitHub advisory ids", () => {
    expect(referenceHref("GHSA-abcd-1234-wxyz")).toBe(
      "https://github.com/advisories/GHSA-abcd-1234-wxyz",
    );
  });

  it("leaves other ids as plain text", () => {
    expect(referenceHref("1096448")).toBeNull();
    expect(referenceHref("CVE-2024-1234")).toBeNull();
    expect(referenceHref("GHSA-")).toBeNull();
    expect(referenceHref("GHSA-x/../y")).toBeNull();
  });
});

describe("packageIdentity", () => {
  it("is name@version when there is a version", () => {
    expect(packageIdentity({ name: "left-pad", version: "1.3.0" })).toBe(
      "left-pad@1.3.0",
    );
  });

  it("falls back to the file, then the name", () => {
    expect(
      packageIdentity({ name: "requests", path: "requests-2.0.tar.gz" }),
    ).toBe("requests (requests-2.0.tar.gz)");
    expect(packageIdentity({ name: "alpine" })).toBe("alpine");
  });
});
