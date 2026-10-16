import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import { baseEcosystem, ecosystemLabel } from "./ecosystem-map";
import { EcosystemGlyphTile } from "./ecosystems";

describe("a package published to a hosted registry", () => {
  it("belongs to the ecosystem its id adds -published to", () => {
    expect(baseEcosystem("npm-published")).toBe("npm");
    expect(baseEcosystem("rubygems-published")).toBe("rubygems");
    expect(baseEcosystem("npm")).toBe("npm");
  });

  it("keeps an id it doesn't know as sent", () => {
    expect(baseEcosystem("cobol-published")).toBe("cobol-published");
    expect(baseEcosystem("-published")).toBe("-published");
    expect(baseEcosystem("")).toBe("");
  });

  it("is named for its ecosystem", () => {
    expect(ecosystemLabel("pypi-published")).toBe("PyPI");
    expect(ecosystemLabel("maven-published")).toBe("Maven");
    expect(ecosystemLabel("apk-published")).toBe("Alpine apk");
    expect(ecosystemLabel("cobol-published")).toBe("cobol-published");
  });

  it("gets its ecosystem's glyph, not the generic one", () => {
    const glyph = (ecosystem: string) => {
      const { container, unmount } = renderWithProviders(
        <EcosystemGlyphTile ecosystem={ecosystem} />,
      );
      const html = container.innerHTML;
      unmount();
      return html;
    };
    expect(glyph("npm-published")).toBe(glyph("npm"));
    expect(glyph("pypi-published")).toBe(glyph("pypi"));
    expect(glyph("npm-published")).not.toBe(glyph("pypi"));
    expect(glyph("cobol-published")).not.toBe(glyph("npm"));
  });
});
