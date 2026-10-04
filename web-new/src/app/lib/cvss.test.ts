import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import {
  cvssRating,
  parseCvss,
  roundUp30,
  roundUp31,
  type CvssV3,
} from "./cvss";

// The metric names resolve against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

const v3 = (vector: string) => {
  const p = parseCvss(vector);
  expect(p?.kind).toBe("v3");
  return p as CvssV3;
};

describe("base score (FIRST.org CVSS v3.1 examples)", () => {
  // Vectors and scores from the specification's examples and the public CVSS v3.1 calculator.
  it.each([
    ["CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", 9.8],
    ["CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N", 6.1],
    ["CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H", 10],
    ["CVSS:3.1/AV:L/AC:L/PR:N/UI:R/S:U/C:H/I:H/A:H", 7.8],
    ["CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:U/C:H/I:N/A:N", 6.5],
    ["CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:H/I:H/A:H", 9.9],
    ["CVSS:3.1/AV:A/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", 8.8],
    ["CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:L/I:L/A:L", 7.3],
    ["CVSS:3.1/AV:P/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N", 1.6],
    ["CVSS:3.1/AV:N/AC:H/PR:N/UI:N/S:U/C:N/I:N/A:N", 0],
  ])("%s scores %s", (vector, score) => {
    expect(v3(vector).score).toBe(score);
  });

  it("scores the GHSA-wc9g-mqfw-jrwm vector as 6.1, Medium", () => {
    const p = v3("CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N");
    expect(p.score).toBe(6.1);
    expect(p.rating).toBe("medium");
    expect(p.scopeChanged).toBe(true);
  });

  it("uses the changed-scope privileges weights", () => {
    // PR:L is 0.62 unchanged and 0.68 changed: the same vector differs only by scope.
    const unchanged = v3("CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:U/C:L/I:L/A:L");
    const changed = v3("CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:L/I:L/A:L");
    expect(unchanged.score).toBe(6.3);
    expect(changed.score).toBe(7.4);
  });

  it("v3.0 uses the plain ceiling, v3.1 the float-safe Roundup", () => {
    expect(roundUp31(4.02)).toBe(4.1);
    expect(roundUp31(4)).toBe(4);
    // 4.000000000000001 is a float artefact of a sum meant to be 4.0.
    expect(roundUp31(4.000000000000001)).toBe(4);
    expect(roundUp30(4.000000000000001)).toBe(4.1);
    expect(roundUp31(0.1 + 0.2)).toBe(0.3);
  });
});

describe("rating bands", () => {
  it.each([
    [0, "none"],
    [0.1, "low"],
    [3.9, "low"],
    [4, "medium"],
    [6.9, "medium"],
    [7, "high"],
    [8.9, "high"],
    [9, "critical"],
    [10, "critical"],
  ] as const)("%s is %s", (score, rating) => {
    expect(cvssRating(score)).toBe(rating);
  });
});

describe("metrics in words", () => {
  it("lists the eight base metrics in order with their labels and values", () => {
    const p = v3("CVSS:3.1/AV:A/AC:H/PR:L/UI:R/S:C/C:N/I:L/A:H");
    expect(p.metrics.map((m) => [m.label, m.value])).toEqual([
      ["Attack vector", "Adjacent"],
      ["Attack complexity", "High"],
      ["Privileges required", "Low"],
      ["User interaction", "Required"],
      ["Scope", "Changed"],
      ["Confidentiality", "None"],
      ["Integrity", "Low"],
      ["Availability", "High"],
    ]);
    expect(
      v3("CVSS:3.0/AV:P/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H").metrics[0]!.value,
    ).toBe("Physical");
    expect(v3("CVSS:3.0/AV:P/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H").version).toBe(
      "3.0",
    );
  });

  it("ignores temporal metrics", () => {
    expect(
      v3("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H/E:P/RL:O/RC:C").score,
    ).toBe(9.8);
  });
});

describe("other and invalid vectors", () => {
  it("recognises v2 and v4 without a breakdown", () => {
    expect(parseCvss("AV:N/AC:L/Au:N/C:P/I:P/A:P")).toEqual({
      kind: "other",
      version: "2.0",
    });
    expect(
      parseCvss(
        "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N",
      ),
    ).toEqual({ kind: "other", version: "4.0" });
  });

  it("returns null for anything else", () => {
    for (const bad of [
      "",
      undefined,
      null,
      "garbage",
      "CVSS:3.1/AV:N/AC:L",
      "CVSS:3.1/AV:X/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
      "CVSS:3.1/AV:N/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
      "CVSS:9.9/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
    ])
      expect(parseCvss(bad)).toBeNull();
  });
});
