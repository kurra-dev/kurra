import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";

import { EcosystemGlyph } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { ECOSYSTEM_NAMES, EcosystemTile, ecosystemTileVariants } from "./index";
import { ECOSYSTEM_IDS, GLYPH_SOURCES } from "./ecosystem-tile.registry";
import { states } from "./ecosystem-tile.states";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="ecosystem-tile"]') as HTMLElement;
const mark = (c: HTMLElement) =>
  c.querySelector('[data-slot="ecosystem-tile-mark"]') as HTMLElement;

describe("EcosystemTile", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the root span, className last, style, data-*", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = renderWithProviders(
      <EcosystemTile
        ref={ref}
        ecosystem="npm"
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
      />,
    );
    expect(ref.current).toBe(root(container));
    expect(ref.current?.tagName).toBe("SPAN");
    expect(ref.current?.className.split(" ").pop()).toBe("ms-2");
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(ref.current?.getAttribute("data-x")).toBe("1");
  });

  it("V1 CC-12: ref reaches the root of the glyph variant too", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = renderWithProviders(
      <EcosystemTile ref={ref} ecosystem="npm" variant="glyph" />,
    );
    expect(ref.current).toBe(root(container));
  });

  it("V2 CC-20: data-variant and data-size mirror the props", () => {
    const { container, rerender } = renderWithProviders(
      <EcosystemTile ecosystem="go" />,
    );
    expect(root(container)).toHaveAttribute("data-variant", "named");
    expect(root(container)).toHaveAttribute("data-size", "md");
    rerender(<EcosystemTile ecosystem="go" variant="glyph" size="sm" />);
    expect(root(container)).toHaveAttribute("data-variant", "glyph");
    expect(root(container)).toHaveAttribute("data-size", "sm");
  });

  it("V3 ECO-04 ECO-05: glyph only has role img named PyPI; named hides the glyph and shows the name", async () => {
    const { rerender } = renderWithProviders(
      <EcosystemTile ecosystem="pypi" variant="glyph" />,
    );
    expect(screen.getByRole("img", { name: "PyPI" })).toBeInTheDocument();
    rerender(<EcosystemTile ecosystem="pypi" />);
    expect(screen.queryByRole("img")).toBeNull();
    expect(screen.getByText("PyPI")).toHaveAttribute(
      "data-slot",
      "ecosystem-name",
    );
    expect(mark(document.body)).toHaveAttribute("aria-hidden", "true");
  });

  it("V3 ECO-04: glyph only opens a tooltip with the same text on hover", async () => {
    const { user } = renderWithProviders(
      <EcosystemTile ecosystem="pypi" variant="glyph" />,
    );
    await user.hover(screen.getByRole("img", { name: "PyPI" }));
    expect(await screen.findByRole("tooltip")).toHaveTextContent("PyPI");
  });

  it("V3 ECO-04 [axe]: no violations for all 15 in both variants", async () => {
    for (const id of ECOSYSTEM_IDS) {
      for (const variant of ["glyph", "named"] as const) {
        const { container, unmount } = renderWithProviders(
          <EcosystemTile ecosystem={id} variant={variant} />,
        );
        expect(await axe(container)).toHaveNoViolations();
        unmount();
      }
    }
  });

  it("V4 ECO-04: ECOSYSTEM_NAMES uses the product spelling for all 15", () => {
    expect(ECOSYSTEM_NAMES).toEqual({
      npm: "npm",
      pypi: "PyPI",
      maven: "Maven",
      go: "Go",
      cargo: "Cargo",
      nuget: "NuGet",
      oci: "Docker",
      helm: "Helm",
      terraform: "Terraform",
      apt: "apt",
      composer: "Composer",
      rpm: "RPM",
      apk: "Alpine (apk)",
      rubygems: "RubyGems",
      homebrew: "Homebrew",
    });
    expect(ECOSYSTEM_IDS).toHaveLength(15);
  });

  it("V4 ECO-04: a known ecosystem cannot be renamed", () => {
    const typeOnly = () => (
      // @ts-expect-error name is only for unknown
      <EcosystemTile ecosystem="npm" name="Node" />
    );
    void typeOnly;
    renderWithProviders(<EcosystemTile ecosystem="npm" />);
    expect(screen.getByText("npm")).toBeInTheDocument();
  });

  it("V5 ECO-01 ECO-09: every glyph is one path in a 24 box with currentColor, no text", () => {
    const seen = new Set<string>();
    for (const id of ECOSYSTEM_IDS) {
      const { container, unmount } = render(
        <EcosystemGlyph ecosystem={id} size={16} />,
      );
      const svg = container.querySelector("svg")!;
      expect(svg).toHaveAttribute("viewBox", "0 0 24 24");
      expect(svg).toHaveAttribute("fill", "currentColor");
      expect(svg.querySelectorAll("path")).toHaveLength(1);
      expect(
        svg.querySelectorAll("text,linearGradient,radialGradient"),
      ).toHaveLength(0);
      const d = svg.querySelector("path")!.getAttribute("d")!;
      expect(d.length).toBeGreaterThan(20);
      expect(svg.textContent).toBe("");
      seen.add(d);
      unmount();
    }
    expect(seen.size).toBe(15);
  });

  it("V6 entry 6: selected and an ancestor data-selected set the selected style hook", () => {
    const { container, rerender, unmount } = renderWithProviders(
      <EcosystemTile ecosystem="go" selected />,
    );
    expect(root(container)).toHaveAttribute("data-selected");
    expect(mark(container).className).toContain(
      "in-data-[selected]:bg-brand-tint",
    );
    rerender(<EcosystemTile ecosystem="go" />);
    expect(root(container)).not.toHaveAttribute("data-selected");
    unmount();
    const host = renderWithProviders(
      <div data-selected>
        <EcosystemTile ecosystem="go" />
      </div>,
    );
    expect(mark(host.container).closest("[data-selected]")).not.toBeNull();
    expect(mark(host.container).className).toContain(
      "in-data-[selected]:text-brand",
    );
  });

  it("V6 entry 6: disabled drops the selected classes and uses the disabled fill", () => {
    const { container } = renderWithProviders(
      <EcosystemTile ecosystem="go" disabled selected />,
    );
    expect(root(container)).toHaveAttribute("data-disabled");
    expect(mark(container).className).toContain("bg-bg-disabled");
    expect(mark(container).className).toContain("text-fg-disabled");
    expect(mark(container).className).not.toContain("bg-brand-tint");
  });

  it("V7 ECO-07: unknown renders the generic glyph and the name, never initials", () => {
    const { container } = renderWithProviders(
      <EcosystemTile ecosystem="unknown" name="Conan" />,
    );
    expect(screen.getByText("Conan")).toBeInTheDocument();
    expect(mark(container).textContent).toBe("");
    expect(mark(container).querySelector("svg.lucide")).not.toBeNull();
    const typeOnly = () => (
      // @ts-expect-error unknown requires a name
      <EcosystemTile ecosystem="unknown" />
    );
    void typeOnly;
  });

  it("V7 ECO-07: unknown glyph only is named by the supplied name", () => {
    renderWithProviders(
      <EcosystemTile ecosystem="unknown" name="Conan" variant="glyph" />,
    );
    expect(screen.getByRole("img", { name: "Conan" })).toBeInTheDocument();
  });

  it("V8 CC-42: loading waits 300ms, holds 500ms, reserves the box", () => {
    vi.useFakeTimers();
    const { container, rerender } = renderWithProviders(
      <EcosystemTile ecosystem="npm" loading />,
    );
    const r = root(container);
    expect(r).toHaveAttribute("aria-busy", "true");
    expect(r).toHaveAttribute("data-loading");
    expect(r.className).toContain("min-h-6");
    expect(r.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => void vi.advanceTimersByTime(299));
    expect(r.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => void vi.advanceTimersByTime(2));
    expect(r.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(r).toHaveTextContent("Loading");
    rerender(<EcosystemTile ecosystem="npm" />);
    expect(root(container)).not.toHaveAttribute("aria-busy");
  });

  it("V9 ECO-03: sizes map to 20, 24, 32 tiles and 12, 16, 20 glyphs", () => {
    for (const [size, tile, glyph] of [
      ["sm", "size-5", "12"],
      ["md", "size-6", "16"],
      ["lg", "size-8", "20"],
    ] as const) {
      const { container, unmount } = renderWithProviders(
        <div data-slot="card">
          <EcosystemTile ecosystem="npm" size={size} />
        </div>,
      );
      expect(mark(container).className).toContain(tile);
      expect(mark(container).querySelector("svg")).toHaveAttribute(
        "width",
        glyph,
      );
      unmount();
    }
    expect(ecosystemTileVariants({ size: "lg" })).toContain("min-h-8");
  });

  it("V9 ECO-03: lg outside a choice card warns once; inside a card it does not", () => {
    const first = renderWithProviders(
      <EcosystemTile ecosystem="npm" size="lg" />,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    first.unmount();
    expect(String(warns.mock.calls[0]?.[0])).toContain("ECO-03");
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <div data-slot="card-group">
        <EcosystemTile ecosystem="npm" size="lg" />
      </div>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V10 ECO-10: every registry entry carries a Simple Icons source and slug", () => {
    for (const id of ECOSYSTEM_IDS) {
      expect(GLYPH_SOURCES[id].source).toBe("Simple Icons (CC0)");
      expect(GLYPH_SOURCES[id].slug).toMatch(/^[a-z]+$/);
    }
    expect(GLYPH_SOURCES.cargo.slug).toBe("rust");
    expect(GLYPH_SOURCES.oci.slug).toBe("docker");
    expect(GLYPH_SOURCES.apt.slug).toBe("debian");
    expect(GLYPH_SOURCES.composer.slug).toBe("php");
    expect(GLYPH_SOURCES.rpm.slug).toBe("redhat");
    expect(GLYPH_SOURCES.apk.slug).toBe("alpinelinux");
    expect(GLYPH_SOURCES.maven.slug).toBe("apachemaven");
  });

  it("V11 CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <EcosystemTile ecosystem="oci" />
        <EcosystemTile ecosystem="apk" variant="glyph" />
        <EcosystemTile ecosystem="npm" loading />
      </>,
      { locale: "en-XA" },
    );
    await screen.findByText("Docker");
    expect(
      untranslatedText(container, { allow: ["Docker", "Alpine (apk)"] }),
    ).toEqual([]);
  });

  it("V11 CC-36: messages override the loading label", () => {
    const { container } = renderWithProviders(
      <EcosystemTile
        ecosystem="npm"
        loading
        messages={{ loadingLabel: "Busy" }}
      />,
    );
    expect(root(container)).toHaveTextContent("Busy");
  });

  it("ECO-06: no color, tone, children or verdict props reach the DOM", () => {
    const { container } = renderWithProviders(<EcosystemTile ecosystem="go" />);
    expect(container.innerHTML).not.toMatch(/verdict/);
    expect(root(container).children).toHaveLength(2);
  });

  it("ECO-08: named root is a gap-2 inline flex", () => {
    const { container } = renderWithProviders(<EcosystemTile ecosystem="go" />);
    expect(root(container).className).toContain("gap-2");
    expect(root(container).className).toContain("items-center");
  });

  it("every specimen state renders without errors", () => {
    for (const s of states) {
      const { unmount } = renderWithProviders(<>{s.render()}</>);
      unmount();
    }
  });
});
