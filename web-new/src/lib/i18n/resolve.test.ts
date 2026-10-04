import { describe, expect, it } from "vitest";

import { discoverLocales, loadMessages } from "./catalogs";
import { directionOf } from "./locales";
import { fallbackChain, matchLocale, resolveLocale } from "./resolve";

const supported = ["en", "en-XA", "de", "fr", "pt-BR", "zh-Hans"];

describe("matchLocale", () => {
  it("matches exactly, ignoring case", () => {
    expect(matchLocale("pt-br", supported)).toBe("pt-BR");
  });
  it("falls back to the same language", () => {
    expect(matchLocale("fr-CA", supported)).toBe("fr");
    expect(matchLocale("de-AT", supported)).toBe("de");
  });
  it("maps a bare language onto a supported region", () => {
    expect(matchLocale("pt", supported)).toBe("pt-BR");
  });
  it("returns null for unsupported or malformed tags", () => {
    expect(matchLocale("ja", supported)).toBeNull();
    expect(matchLocale("not a tag", supported)).toBeNull();
  });
});

describe("resolveLocale", () => {
  it("prefers requested, then stored, then the browser's languages, then the source locale", () => {
    expect(
      resolveLocale({
        supported,
        requested: "de",
        stored: "fr",
        detected: ["pt"],
      }),
    ).toBe("de");
    expect(resolveLocale({ supported, stored: "fr", detected: ["pt"] })).toBe(
      "fr",
    );
    expect(resolveLocale({ supported, detected: ["ja", "pt-PT"] })).toBe(
      "pt-BR",
    );
    expect(resolveLocale({ supported, detected: ["ja"] })).toBe("en");
  });
  it("skips a stored value that is no longer supported", () => {
    expect(resolveLocale({ supported, stored: "ja", detected: ["de"] })).toBe(
      "de",
    );
  });
});

describe("fallbackChain", () => {
  it("lists parents first and drops the source locale", () => {
    expect(fallbackChain("fr-CA")).toEqual(["fr", "fr-CA"]);
    expect(fallbackChain("zh-Hans-CN")).toEqual([
      "zh",
      "zh-Hans",
      "zh-Hans-CN",
    ]);
    expect(fallbackChain("en")).toEqual([]);
    expect(fallbackChain("en-GB")).toEqual(["en-GB"]);
  });
});

describe("directionOf", () => {
  it("is rtl for right-to-left languages and scripts only", () => {
    expect(directionOf("ar")).toBe("rtl");
    expect(directionOf("he-IL")).toBe("rtl");
    expect(directionOf("az-Arab")).toBe("rtl");
    expect(directionOf("en")).toBe("ltr");
    expect(directionOf("sr-Latn")).toBe("ltr");
  });
});

describe("catalogs", () => {
  it("discovers locales from catalog paths and always includes the source and pseudo-locale", () => {
    expect(
      discoverLocales([
        "../../locales/de/app.po",
        "../../locales/de/components.po",
        "../../locales/fr-CA/app.po",
      ]).sort(),
    ).toEqual(["de", "en", "en-XA", "fr-CA"]);
  });
  it("merges a regional catalog over its language's", async () => {
    const loaders = {
      "../../locales/fr/app.po": async () => ({
        messages: { a: "fr a", b: "fr b" },
      }),
      "../../locales/fr-CA/app.po": async () => ({ messages: { b: "ca b" } }),
      "../../locales/de/app.po": async () => ({ messages: { a: "de a" } }),
    };
    expect(await loadMessages("fr-CA", loaders)).toEqual({
      a: "fr a",
      b: "ca b",
    });
  });
  it("loads nothing for the source locale or a locale with no catalog", async () => {
    expect(await loadMessages("en", {})).toEqual({});
    expect(await loadMessages("ja", {})).toEqual({});
  });
});
