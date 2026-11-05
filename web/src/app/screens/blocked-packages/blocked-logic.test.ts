import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import { BLOCK_GATES, type BlockStatus } from "../../lib/types-blocked";
import {
  packageHref,
  packageIdentity,
  referenceViews,
  rowActions,
} from "./blocked-logic";
import {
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
      "Upstream verification",
      "Build attestation",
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

describe("status labels", () => {
  it("uses the words people see", () => {
    expect(statusLabel("active")).toBe("Active");
    expect(statusLabel("resolved")).toBe("Resolved");
    expect(statusLabel("excepted")).toBe("Excepted");
  });
});

describe("referenceViews", () => {
  it("joins each id with its described reference", () => {
    expect(
      referenceViews({
        reference_ids: ["GHSA-aaaa", "1096448", "OSV-1"],
        references: [
          {
            id: "GHSA-aaaa",
            title: "Prototype pollution",
            severity: "high",
            url: "https://github.com/advisories/GHSA-aaaa",
          },
          { id: "1096448", title: "No link" },
        ],
      }),
    ).toEqual([
      {
        id: "GHSA-aaaa",
        title: "Prototype pollution",
        severity: "high",
        href: "https://github.com/advisories/GHSA-aaaa",
      },
      { id: "1096448", title: "No link" },
      { id: "OSV-1" },
    ]);
  });

  it("shows bare ids while the detail has not loaded", () => {
    expect(referenceViews({ reference_ids: ["a", "b"] })).toEqual([
      { id: "a" },
      { id: "b" },
    ]);
  });

  it("drops a link that is not a web address", () => {
    expect(
      referenceViews({
        reference_ids: ["x"],
        references: [{ id: "x", url: "javascript:alert(1)" }],
      }),
    ).toEqual([{ id: "x" }]);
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

describe("packageHref", () => {
  it("opens the package browser for the package and version", () => {
    const href = packageHref({
      ecosystem: "npm",
      name: "@scope/pkg",
      version: "1.2.3",
    });
    expect(href).toMatch(/\/packages\?/);
    const q = new URLSearchParams(href.split("?")[1]);
    expect(q.get("ecosystem")).toBe("npm");
    expect(q.get("name")).toBe("@scope/pkg");
    expect(q.get("version")).toBe("1.2.3");
  });

  it("leaves the version out when the entry has none", () => {
    const href = packageHref({ ecosystem: "pypi", name: "requests" });
    expect(new URLSearchParams(href.split("?")[1]).has("version")).toBe(false);
  });

  it("opens the hosted package for a hosted entry, by ecosystem and hosted", () => {
    const q = new URLSearchParams(
      packageHref({
        ecosystem: "npm",
        hosted: true,
        name: "@acme/widget",
        version: "2.0.0",
      }).split("?")[1],
    );
    expect(q.get("ecosystem")).toBe("npm");
    expect(q.get("hosted")).toBe("true");
    expect(q.get("name")).toBe("@acme/widget");
    const mirror = new URLSearchParams(
      packageHref({ ecosystem: "npm", hosted: false, name: "x" }).split("?")[1],
    );
    expect(mirror.has("hosted")).toBe(false);
  });
});

describe("rowActions", () => {
  // `gate` is any string so a case can use one the generated type no longer admits, as a newer server could send.
  const e = (over: { gate?: string; status?: BlockStatus } = {}) =>
    ({
      gate: "advisory",
      status: "active",
      ...over,
    }) as Parameters<typeof rowActions>[0];

  it("offers only View details without write access", () => {
    expect(rowActions(e(), false)).toEqual({
      view: true,
      recheck: false,
      addException: false,
      removeException: false,
    });
  });

  it("offers re-check and an exception for an active block", () => {
    expect(rowActions(e(), true)).toEqual({
      view: true,
      recheck: true,
      addException: true,
      removeException: false,
    });
  });

  it("offers Remove exception and re-check, not Add, for an excepted entry", () => {
    expect(rowActions(e({ status: "excepted" }), true)).toMatchObject({
      recheck: true,
      addException: false,
      removeException: true,
    });
  });

  it("offers nothing to change on a resolved entry", () => {
    expect(rowActions(e({ status: "resolved" }), true)).toEqual({
      view: true,
      recheck: false,
      addException: false,
      removeException: false,
    });
  });

  it("follows the gate: no re-check for release age, no exception for an unknown gate", () => {
    expect(rowActions(e({ gate: "min_age" }), true)).toMatchObject({
      recheck: false,
      addException: true,
    });
    expect(rowActions(e({ gate: "mystery" }), true)).toMatchObject({
      recheck: false,
      addException: false,
    });
  });
});
