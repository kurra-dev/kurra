import { describe, expect, it } from "vitest";

import { hasRansomware, kevScore, safeKevLinks } from "./kev";

const p = (probability: number) => ({ probability });

describe("kevScore", () => {
  it("ranks a ransomware-linked entry above a plain one whatever the probability", () => {
    // A bonus smaller than the probability range would let the plain row win.
    const plain = kevScore({ ransomware: false }, p(0.9));
    const ransomware = kevScore({ ransomware: true }, p(0.1));
    expect(ransomware).toBeGreaterThan(plain!);
    expect(kevScore({ ransomware: true }, p(0))).toBeGreaterThan(
      kevScore({ ransomware: false }, p(1))!,
    );
  });

  it("ranks every KEV row above every EPSS-only row", () => {
    expect(kevScore({ ransomware: false }, p(0))).toBeGreaterThan(
      kevScore(undefined, p(1))!,
    );
  });

  it("scores a KEV row with no EPSS reading exactly, never NaN", () => {
    expect(kevScore({ ransomware: false }, undefined)).toBe(2);
    expect(kevScore({ ransomware: true }, undefined)).toBe(4);
  });

  it("orders EPSS-only rows by probability and gives neither-signal rows null", () => {
    expect(kevScore(undefined, p(0.3))).toBe(0.3);
    expect(kevScore(undefined, p(0))).toBe(0);
    expect(kevScore(undefined, undefined)).toBeNull();
  });

  it("sorts a mixed list with the neither-signal rows kept last", () => {
    const rows = [
      { id: "none", s: kevScore(undefined, undefined) },
      { id: "epss-high", s: kevScore(undefined, p(0.95)) },
      {
        id: "kev-plain-no-epss",
        s: kevScore({ ransomware: false }, undefined),
      },
      { id: "kev-ransom-low", s: kevScore({ ransomware: true }, p(0.01)) },
      { id: "kev-plain-high", s: kevScore({ ransomware: false }, p(0.99)) },
    ];
    const order = rows
      .filter((r) => r.s !== null)
      .sort((a, b) => b.s! - a.s!)
      .map((r) => r.id);
    expect(order).toEqual([
      "kev-ransom-low",
      "kev-plain-high",
      "kev-plain-no-epss",
      "epss-high",
    ]);
  });
});

describe("hasRansomware", () => {
  it("is true when any entry is ransomware-linked", () => {
    expect(
      hasRansomware([
        { known_ransomware_use: false },
        { known_ransomware_use: true },
      ]),
    ).toBe(true);
    expect(hasRansomware([{ known_ransomware_use: false }])).toBe(false);
    expect(hasRansomware([])).toBe(false);
    expect(hasRansomware(undefined)).toBe(false);
  });
});

describe("safeKevLinks", () => {
  it("keeps https links and shows their host", () => {
    expect(
      safeKevLinks(["https://nvd.nist.gov/vuln/detail/CVE-2020-11023"]),
    ).toEqual([
      {
        href: "https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
        host: "nvd.nist.gov",
      },
    ]);
  });

  it("drops every other scheme, credentials and junk", () => {
    expect(
      safeKevLinks([
        "javascript:alert(1)",
        "data:text/html,<script>alert(1)</script>",
        "http://insecure.example/x",
        "https://user:pw@evil.example/x",
        "https://user@evil.example/x",
        "not a url",
        "",
        "//no-scheme.example/x",
      ]),
    ).toEqual([]);
  });

  it("shows the punycode host so a look-alike is visible", () => {
    const [link] = safeKevLinks(["https://аpple.example/x"]); // first letter is Cyrillic
    expect(link?.host).toBe("xn--pple-43d.example");
    expect(link?.host).not.toContain("apple.example");
  });

  it("takes the host from the parsed URL, not the text", () => {
    const [link] = safeKevLinks(["https://nvd.nist.gov.evil.example/x"]);
    expect(link?.host).toBe("nvd.nist.gov.evil.example");
  });
});
