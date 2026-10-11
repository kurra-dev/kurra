import { describe, expect, it } from "vitest";

import { languageName } from "./language";

describe("languageName", () => {
  it("names a language in itself, capitalized", () => {
    expect(languageName("en")).toBe("English");
    expect(languageName("de")).toBe("Deutsch");
    expect(languageName("fr")).toBe("Français");
  });

  it("keeps the region", () => {
    expect(languageName("pt-BR")).toMatch(/^Português/);
    expect(languageName("pt-BR")).toMatch(/Brasil/);
  });

  it("falls back to the code for something the browser cannot name", () => {
    expect(languageName("not a locale")).toBe("not a locale");
  });
});
