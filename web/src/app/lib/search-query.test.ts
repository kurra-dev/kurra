import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import {
  applyQualifierKey,
  applyQualifierValue,
  parsePackageQuery,
  segmentQueryForDisplay,
  selectedEcosystems,
  suggestQualifiers,
  toggleEcosystemQualifier,
} from "./search-query";

// The qualifier hints resolve against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

describe("parsePackageQuery", () => {
  it("treats bare words as one combined name substring", () => {
    expect(parsePackageQuery("left pad")).toEqual({ name: "left pad" });
  });

  it("parses a single qualifier", () => {
    expect(parsePackageQuery("ecosystem:npm")).toEqual({ ecosystem: "npm" });
  });

  it("accepts type: as an alias for ecosystem:", () => {
    expect(parsePackageQuery("type:terraform")).toEqual({
      ecosystem: "terraform",
    });
  });

  it("ORs a repeated qualifier into one comma-joined value", () => {
    expect(parsePackageQuery("ecosystem:npm ecosystem:pypi")).toEqual({
      ecosystem: "npm,pypi",
    });
  });

  it("excludes a negated qualifier into its not_ field", () => {
    expect(parsePackageQuery("ecosystem:npm -ecosystem:docker")).toEqual({
      ecosystem: "npm",
      not_ecosystem: "docker",
    });
  });

  it("unquotes a quoted value with spaces", () => {
    expect(parsePackageQuery('path:"com/example widget"')).toEqual({
      path: "com/example widget",
    });
  });

  it("combines qualifiers and free text", () => {
    expect(
      parsePackageQuery("left-pad ecosystem:npm platform:linux_amd64"),
    ).toEqual({
      name: "left-pad",
      ecosystem: "npm",
      platform: "linux_amd64",
    });
  });

  it("matches an exact digest with sha:", () => {
    expect(parsePackageQuery("sha:abcd1234")).toEqual({ sha: "abcd1234" });
  });

  it("matches exact digests whose key contains digits (sha256:/sha1:)", () => {
    expect(parsePackageQuery("sha256:abcd1234")).toEqual({
      sha256: "abcd1234",
    });
    expect(parsePackageQuery("sha1:abcd1234")).toEqual({ sha1: "abcd1234" });
  });

  it("treats a bare negated word with no colon as literal text, dash included", () => {
    expect(parsePackageQuery("-standalone")).toEqual({ name: "-standalone" });
  });

  it("falls back to literal free text for an unsupported negation (exact digests can't be excluded)", () => {
    expect(parsePackageQuery("-sha256:abcd1234")).toEqual({
      name: "-sha256:abcd1234",
    });
  });

  it("drops a standalone AND/OR as a no-op connective instead of folding it into name", () => {
    expect(parsePackageQuery("ecosystem:terraform AND size:<6mb")).toEqual({
      ecosystem: "terraform",
      max_size_bytes: 6 * 1024 * 1024,
    });
    expect(parsePackageQuery("left-pad or right-pad")).toEqual({
      name: "left-pad right-pad",
    });
  });

  it('treats a quoted "and"/"or" as a literal name word, not a connective', () => {
    expect(parsePackageQuery('"and"')).toEqual({ name: "and" });
    expect(parsePackageQuery('left "or" pad')).toEqual({ name: "left or pad" });
  });

  describe("size:", () => {
    it("parses a bare byte count as an exact (min=max) bound", () => {
      expect(parsePackageQuery("size:1024")).toEqual({
        min_size_bytes: 1024,
        max_size_bytes: 1024,
      });
    });

    it("parses unit suffixes", () => {
      expect(parsePackageQuery("size:>10mb")).toEqual({
        min_size_bytes: 10 * 1024 * 1024,
      });
      expect(parsePackageQuery("size:<1kb")).toEqual({ max_size_bytes: 1024 });
    });

    it("parses a range", () => {
      expect(parsePackageQuery("size:100..500")).toEqual({
        min_size_bytes: 100,
        max_size_bytes: 500,
      });
    });

    it("combines two separate size: tokens into one range", () => {
      expect(parsePackageQuery("size:>10mb size:<50mb")).toEqual({
        min_size_bytes: 10 * 1024 * 1024,
        max_size_bytes: 50 * 1024 * 1024,
      });
    });
  });

  describe("downloads:", () => {
    it("parses a bare count and a comparator", () => {
      expect(parsePackageQuery("downloads:0")).toEqual({
        min_download_count: 0,
        max_download_count: 0,
      });
      expect(parsePackageQuery("downloads:>1000")).toEqual({
        min_download_count: 1000,
      });
    });
  });

  describe("cached:/accessed:", () => {
    it("parses a comparator into the matching after/before field", () => {
      expect(parsePackageQuery("cached-before:2024-01-01")).toEqual({
        cached_before: new Date("2024-01-01").toISOString(),
      });
      expect(parsePackageQuery("accessed-after:2024-06-01")).toEqual({
        accessed_after: new Date("2024-06-01").toISOString(),
      });
    });

    it("supports cached:/accessed: with inline comparators", () => {
      expect(parsePackageQuery("cached:>2024-01-01")).toEqual({
        cached_after: new Date("2024-01-01").toISOString(),
      });
      expect(parsePackageQuery("accessed:<2024-01-01")).toEqual({
        accessed_before: new Date("2024-01-01").toISOString(),
      });
    });
  });

  describe("stale:", () => {
    it("maps a bare/> duration to accessed_before (not accessed since)", () => {
      const result = parsePackageQuery("stale:90d");
      expect(result.accessed_before).toBeDefined();
      const daysAgo =
        (Date.now() - new Date(result.accessed_before!).getTime()) / 86_400_000;
      expect(daysAgo).toBeCloseTo(90, 1);
    });

    it("maps a < duration to accessed_after", () => {
      const result = parsePackageQuery("stale:<7d");
      expect(result.accessed_after).toBeDefined();
      expect(result.accessed_before).toBeUndefined();
    });
  });

  it("falls back to literal free text for an unrecognized qualifier", () => {
    expect(parsePackageQuery("governance:block")).toEqual({
      name: "governance:block",
    });
  });

  it("returns an empty object for an empty query", () => {
    expect(parsePackageQuery("")).toEqual({});
    expect(parsePackageQuery("   ")).toEqual({});
  });

  describe("hosted: and mirror:", () => {
    it("narrows to hosted packages or to mirrors' with true or false, in any case", () => {
      expect(parsePackageQuery("hosted:true")).toEqual({ hosted: true });
      expect(parsePackageQuery("hosted:false")).toEqual({ hosted: false });
      expect(parsePackageQuery("mirror:true")).toEqual({ mirror: true });
      expect(parsePackageQuery("mirror:FALSE")).toEqual({ mirror: false });
    });

    it("goes with the ecosystem and other qualifiers", () => {
      expect(parsePackageQuery("ecosystem:npm hosted:true left pad")).toEqual({
        ecosystem: "npm",
        hosted: true,
        name: "left pad",
      });
    });

    it("never sends both: the later one replaces the earlier", () => {
      expect(parsePackageQuery("hosted:true mirror:true")).toEqual({
        mirror: true,
      });
      expect(parsePackageQuery("mirror:false hosted:true")).toEqual({
        hosted: true,
      });
      expect(parsePackageQuery("hosted:true hosted:false")).toEqual({
        hosted: false,
      });
    });

    it("drops a value that is not true or false rather than sending it", () => {
      expect(parsePackageQuery("hosted:maybe")).toEqual({});
      expect(parsePackageQuery("mirror:1")).toEqual({});
    });

    it("reads a negation as literal text, like every qualifier that can't be negated", () => {
      expect(parsePackageQuery("-hosted:true")).toEqual({
        name: "-hosted:true",
      });
    });
  });
});

describe("segmentQueryForDisplay", () => {
  // reconstructs asserts every test case's invariant: concatenating every
  // segment's text must reproduce the original query exactly, since these
  // segments back a character-for-character overlay on top of a plain
  // <input>.
  function reconstructs(query: string) {
    expect(
      segmentQueryForDisplay(query)
        .map((s) => s.text)
        .join(""),
    ).toBe(query);
  }

  it("marks a recognized qualifier as a chip, distinct from surrounding text", () => {
    reconstructs("left ecosystem:npm pad");
    expect(segmentQueryForDisplay("left ecosystem:npm pad")).toEqual([
      { text: "left", type: "text" },
      { text: " ", type: "text" },
      { text: "ecosystem:npm", type: "qualifier" },
      { text: " ", type: "text" },
      { text: "pad", type: "text" },
    ]);
  });

  it("marks a negated CSV qualifier as excluded", () => {
    reconstructs("-ecosystem:docker");
    expect(segmentQueryForDisplay("-ecosystem:docker")).toEqual([
      { text: "-ecosystem:docker", type: "excluded-qualifier" },
    ]);
  });

  it("does not chip an unrecognized key:value", () => {
    reconstructs("governance:block");
    expect(segmentQueryForDisplay("governance:block")).toEqual([
      { text: "governance:block", type: "text" },
    ]);
  });

  it("does not chip a negation that parsePackageQuery can't apply (exact digest)", () => {
    reconstructs("-sha256:abcd");
    expect(segmentQueryForDisplay("-sha256:abcd")).toEqual([
      { text: "-sha256:abcd", type: "text" },
    ]);
  });

  it("chips a non-CSV recognized qualifier when not negated", () => {
    expect(segmentQueryForDisplay("size:>10mb")).toEqual([
      { text: "size:>10mb", type: "qualifier" },
    ]);
  });

  it("chips a standalone AND/OR as a connective, case-insensitively", () => {
    const query = "ecosystem:terraform AND size:<6mb or downloads:>10";
    reconstructs(query);
    expect(segmentQueryForDisplay(query)).toEqual([
      { text: "ecosystem:terraform", type: "qualifier" },
      { text: " ", type: "text" },
      { text: "AND", type: "connective" },
      { text: " ", type: "text" },
      { text: "size:<6mb", type: "qualifier" },
      { text: " ", type: "text" },
      { text: "or", type: "connective" },
      { text: " ", type: "text" },
      { text: "downloads:>10", type: "qualifier" },
    ]);
  });

  it('does not chip a quoted "and"/"or" - it\'s a literal word, not a connective', () => {
    reconstructs('"and" "or"');
    expect(segmentQueryForDisplay('"and" "or"')).toEqual([
      { text: '"and"', type: "text" },
      { text: " ", type: "text" },
      { text: '"or"', type: "text" },
    ]);
  });

  it("preserves exact whitespace, including runs of multiple spaces", () => {
    const query = "foo   ecosystem:npm  bar";
    reconstructs(query);
    expect(segmentQueryForDisplay(query).map((s) => s.text)).toEqual([
      "foo",
      "   ",
      "ecosystem:npm",
      "  ",
      "bar",
    ]);
  });

  it("reconstructs an empty query as no segments", () => {
    expect(segmentQueryForDisplay("")).toEqual([]);
  });
});

describe("suggestQualifiers", () => {
  it("suggests every qualifier on an empty box, as a hint", () => {
    const result = suggestQualifiers("");
    expect(result.kind).toBe("keys");
    if (result.kind !== "keys") throw new Error("unreachable");
    expect(result.matches.map((q) => q.key)).toContain("ecosystem");
    expect(result.matches.length).toBeGreaterThan(1);
  });

  it("suggests matching qualifier keys for a bare prefix", () => {
    expect(suggestQualifiers("eco")).toEqual({
      kind: "keys",
      matches: [
        {
          key: "ecosystem",
          example: "ecosystem:npm",
          description: "Ecosystem, for example npm or pypi",
        },
      ],
    });
  });

  it("describes the platform and upstream filters by what they match", () => {
    const result = suggestQualifiers("");
    if (result.kind !== "keys") throw new Error("unreachable");
    const byKey = Object.fromEntries(
      result.matches.map((q) => [q.key, q.description]),
    );
    expect(byKey.platform).toBe("Terraform provider platform, an exact match");
    expect(byKey.upstream).toBe("Docker or Helm mirror name contains the text");
    expect(byKey.size).toBe("Size of the largest cached file");
  });

  it("suggests nothing for a bare word that matches no qualifier key", () => {
    expect(suggestQualifiers("left-pad")).toEqual({ kind: "none" });
  });

  it("suggests nothing right after a completed word (trailing space)", () => {
    expect(suggestQualifiers("name:react ")).toEqual({ kind: "none" });
  });

  it("suggests the hosted and mirror qualifiers and true or false for them", () => {
    const keys = suggestQualifiers("");
    if (keys.kind !== "keys") throw new Error("unreachable");
    expect(keys.matches.map((q) => q.key)).toEqual(
      expect.arrayContaining(["hosted", "mirror"]),
    );
    expect(suggestQualifiers("hos")).toEqual({
      kind: "keys",
      matches: [
        {
          key: "hosted",
          example: "hosted:true",
          description: "Only packages published to a hosted registry",
        },
      ],
    });
    expect(suggestQualifiers("hosted:t")).toEqual({
      kind: "values",
      key: "hosted",
      matches: ["true"],
    });
    expect(suggestQualifiers("mirror:")).toEqual({
      kind: "values",
      key: "mirror",
      matches: ["true", "false"],
    });
    expect(suggestQualifiers("mirror:x")).toEqual({ kind: "none" });
  });

  it("suggests ecosystem values for a partial ecosystem: qualifier", () => {
    const result = suggestQualifiers("ecosystem:np");
    expect(result).toEqual({
      kind: "values",
      key: "ecosystem",
      matches: ["npm"],
    });
  });

  it("suggests ecosystem values through the type: alias too", () => {
    expect(suggestQualifiers("type:car")).toEqual({
      kind: "values",
      key: "ecosystem",
      matches: ["cargo"],
    });
  });

  it("suggests nothing for a qualifier with no value-suggestion list (e.g. upstream:)", () => {
    expect(suggestQualifiers("upstream:npm")).toEqual({ kind: "none" });
  });

  it("only suggests within the token currently being typed, not the whole query", () => {
    expect(suggestQualifiers("name:react eco")).toEqual({
      kind: "keys",
      matches: [
        {
          key: "ecosystem",
          example: "ecosystem:npm",
          description: "Ecosystem, for example npm or pypi",
        },
      ],
    });
  });
});

describe("applyQualifierKey", () => {
  it("replaces the token being typed with 'key:'", () => {
    expect(applyQualifierKey("eco", "ecosystem")).toBe("ecosystem:");
  });

  it("only replaces the last token, leaving earlier ones untouched", () => {
    expect(applyQualifierKey("name:react eco", "ecosystem")).toBe(
      "name:react ecosystem:",
    );
  });

  it("appends to an empty box", () => {
    expect(applyQualifierKey("", "ecosystem")).toBe("ecosystem:");
  });
});

describe("applyQualifierValue", () => {
  it("completes a partial qualifier with a trailing space, ready to keep typing", () => {
    expect(applyQualifierValue("ecosystem:np", "npm")).toBe("ecosystem:npm ");
  });

  it("preserves the exact key spelling already typed (the type: alias)", () => {
    expect(applyQualifierValue("type:car", "cargo")).toBe("type:cargo ");
  });

  it("only replaces the last token, leaving earlier ones untouched", () => {
    expect(applyQualifierValue("name:react ecosystem:np", "npm")).toBe(
      "name:react ecosystem:npm ",
    );
  });
});

describe("selectedEcosystems", () => {
  it("reads positive ecosystem and type qualifiers, comma lists included", () => {
    expect(selectedEcosystems("left pad ecosystem:npm type:PyPI")).toEqual([
      "npm",
      "pypi",
    ]);
    expect(selectedEcosystems("ecosystem:npm,go")).toEqual(["npm", "go"]);
  });
  it("ignores exclusions and other qualifiers", () => {
    expect(selectedEcosystems("-ecosystem:docker name:npm")).toEqual([]);
  });
});

describe("toggleEcosystemQualifier", () => {
  it("adds a qualifier to empty text", () => {
    expect(toggleEcosystemQualifier("", "npm")).toBe("ecosystem:npm");
    expect(toggleEcosystemQualifier("   ", "npm")).toBe("ecosystem:npm");
  });
  it("appends after free text and other qualifiers, preserving them exactly", () => {
    expect(toggleEcosystemQualifier("left  pad size:<6mb", "go")).toBe(
      "left  pad size:<6mb ecosystem:go",
    );
    expect(toggleEcosystemQualifier('path:"a b" ', "go")).toBe(
      'path:"a b" ecosystem:go',
    );
  });
  it("ORs a second ecosystem by appending, as the parser does for repeats", () => {
    const q = toggleEcosystemQualifier("ecosystem:npm", "pypi");
    expect(q).toBe("ecosystem:npm ecosystem:pypi");
    expect(parsePackageQuery(q).ecosystem).toBe("npm,pypi");
  });
  it("removes an active ecosystem and keeps everything else", () => {
    expect(toggleEcosystemQualifier("ecosystem:npm", "npm")).toBe("");
    expect(
      toggleEcosystemQualifier("react ecosystem:npm size:>1kb", "npm"),
    ).toBe("react size:>1kb");
    expect(toggleEcosystemQualifier("react ecosystem:npm", "npm")).toBe(
      "react",
    );
    expect(
      toggleEcosystemQualifier("ecosystem:npm ecosystem:pypi", "npm"),
    ).toBe("ecosystem:pypi");
  });
  it("removes the type: alias and trims comma lists", () => {
    expect(toggleEcosystemQualifier("type:npm x", "npm")).toBe("x");
    expect(toggleEcosystemQualifier("ecosystem:npm,go,pypi", "go")).toBe(
      "ecosystem:npm,pypi",
    );
  });
  it("does not treat -ecosystem: as selected, and leaves it alone", () => {
    expect(toggleEcosystemQualifier("-ecosystem:npm", "npm")).toBe(
      "-ecosystem:npm ecosystem:npm",
    );
    expect(
      toggleEcosystemQualifier("-ecosystem:docker ecosystem:npm", "npm"),
    ).toBe("-ecosystem:docker");
  });
  it("toggling twice restores the original", () => {
    const q = "react size:>1kb";
    expect(
      toggleEcosystemQualifier(toggleEcosystemQualifier(q, "npm"), "npm"),
    ).toBe(q);
  });
});
