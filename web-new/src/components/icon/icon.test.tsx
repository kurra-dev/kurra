import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";

import { axe, renderWithProviders } from "@/test/render";

import { CACHE_STATE_SHAPES } from "./cache-state";
import { ECOSYSTEM_IDS, ECOSYSTEMS } from "./ecosystems";
import {
  CacheStateIcon,
  EcosystemGlyph,
  ICON_SIZES,
  Icon,
  VerdictIcon,
  isEcosystemId,
} from "./index";
import { REGISTRY, VERDICT_REGISTRY, type IconName } from "./registry";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  // V14 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
});

const names = Object.keys(REGISTRY) as IconName[];
/** Compile-time assertions only (`@ts-expect-error` cases): the callback is never run. */
const typeOnly = (fn: () => unknown): void => void fn;
const svgOf = (container: HTMLElement) =>
  container.querySelector("svg") as SVGSVGElement;

describe("Icon", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20: ref reaches the svg, className last, style merged, data-size mirrors", () => {
    const ref = createRef<SVGSVGElement>();
    const { container } = render(
      <Icon
        ref={ref}
        name="copy"
        size={20}
        className="ms-2"
        style={{ marginInlineStart: 3 }}
      />,
    );
    const svg = svgOf(container);
    expect(ref.current).toBe(svg);
    expect(svg).toHaveAttribute("data-slot", "icon");
    expect(svg).toHaveAttribute("data-size", "20");
    expect(svg.getAttribute("class")?.split(" ").at(-1)).toBe("ms-2");
    expect(svg.style.marginInlineStart).toBe("3px");
  });

  it.each(ICON_SIZES)(
    "V2 ICN-01 [unit]: renders width and height %ipx",
    (size) => {
      const { container } = render(<Icon name="package" size={size} />);
      expect(svgOf(container)).toHaveAttribute("width", String(size));
      expect(svgOf(container)).toHaveAttribute("height", String(size));
    },
  );

  it("V2 ICN-01: defaults to 16 and the type rejects other sizes", () => {
    const { container } = render(<Icon name="package" />);
    expect(svgOf(container)).toHaveAttribute("width", "16");
    /* eslint-disable kurra/icon-size -- deliberate violations, asserted by @ts-expect-error */
    typeOnly(() => [
      // @ts-expect-error 14 is not in the G-35 size set
      <Icon key="a" name="package" size={14} />,
      // @ts-expect-error 24 is not in the G-35 size set
      <Icon key="b" name="package" size={24} />,
      // @ts-expect-error 32 is not in the G-35 size set
      <Icon key="c" name="package" size={32} />,
    ]);
    /* eslint-enable kurra/icon-size */
  });

  it.each(ICON_SIZES)(
    "V3 ICN-02 [unit]: stroke attribute is 1.5 * 24 / size at %ipx (1.5px rendered), round caps",
    (size) => {
      const { container } = render(<Icon name="search" size={size} />);
      const svg = svgOf(container);
      expect(Number(svg.getAttribute("stroke-width"))).toBeCloseTo(
        (1.5 * 24) / size,
        5,
      );
      expect(svg).toHaveAttribute("fill", "none");
      expect(svg).toHaveAttribute("stroke-linecap", "round");
      expect(svg).toHaveAttribute("stroke-linejoin", "round");
    },
  );

  it("V3 ICN-02: cache hit and stale are the only filled non-ecosystem glyphs", () => {
    const filled = (state: "hit" | "miss" | "stale") => {
      const { container } = render(<CacheStateIcon state={state} />);
      return [...container.querySelectorAll("circle, path")].some(
        (n) => n.getAttribute("fill") === "currentColor",
      );
    };
    expect(filled("hit")).toBe(true);
    expect(filled("stale")).toBe(true);
    expect(filled("miss")).toBe(false);
    // lucide draws point marks (the dot of key-round, r=.5) as tiny filled circles; those are
    // strokes-with-a-dot, not filled shapes, so only r <= 1 is tolerated. Recorded in the handoff notes.
    for (const name of names) {
      const { container } = render(<Icon name={name} />);
      const filled = [...container.querySelectorAll("*")].filter(
        (n) => n.getAttribute("fill") === "currentColor",
      );
      expect(
        filled.every(
          (n) => n.tagName === "circle" && Number(n.getAttribute("r")) <= 1,
        ),
      ).toBe(true);
    }
  });

  it("V4 ICN-03 [unit]: no stroke, fill, color or opacity other than none and currentColor, anywhere", () => {
    const check = (root: HTMLElement) => {
      for (const node of root.querySelectorAll("*")) {
        for (const attr of ["stroke", "fill", "color"]) {
          const v = node.getAttribute(attr);
          expect(v === null || v === "none" || v === "currentColor").toBe(true);
        }
        expect(node.getAttribute("opacity")).toBeNull();
        expect(node.getAttribute("stroke-opacity")).toBeNull();
        expect(node.getAttribute("fill-opacity")).toBeNull();
      }
    };
    for (const name of names) check(render(<Icon name={name} />).container);
    for (const v of Object.keys(VERDICT_REGISTRY) as (
      "allowed" | "quarantined" | "blocked" | "scanning"
    )[]) {
      check(render(<VerdictIcon verdict={v} />).container);
    }
    for (const s of ["hit", "miss", "stale"] as const)
      check(render(<CacheStateIcon state={s} />).container);
    for (const id of ECOSYSTEM_IDS)
      check(render(<EcosystemGlyph ecosystem={id} />).container);
  });

  it("V5 ICN-04 [axe]: decorative by default, hidden, not focusable, no title; no axe violations beside text", async () => {
    const { container } = renderWithProviders(
      <button type="button">
        <Icon name="plus" /> Add upstream
      </button>,
    );
    const svg = svgOf(container);
    expect(svg).toHaveAttribute("aria-hidden", "true");
    expect(svg).toHaveAttribute("focusable", "false");
    expect(svg.querySelector("title")).toBeNull();
    expect(svg).not.toHaveAttribute("role");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 ICN-05 [axe]: a name makes it a role=img and not hidden (aria-label and aria-labelledby)", async () => {
    const { container, getByRole } = renderWithProviders(
      <div>
        <Icon name="warning" aria-label="Warning" />
        <span id="lbl">Credential expires</span>
        <Icon name="key" aria-labelledby="lbl" />
      </div>,
    );
    expect(getByRole("img", { name: "Warning" })).toBeInTheDocument();
    expect(
      getByRole("img", { name: "Credential expires" }),
    ).toBeInTheDocument();
    for (const svg of container.querySelectorAll("svg"))
      expect(svg).not.toHaveAttribute("aria-hidden");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 ICN-09 [unit]: align=first-line aligns to the line start with a line-height margin; default does not", () => {
    const first = svgOf(
      render(<Icon name="warning" align="first-line" />).container,
    );
    expect(first.getAttribute("class")).toContain("self-start");
    expect(first.style.marginBlockStart).toMatch(/1lh/);
    const centered = svgOf(render(<Icon name="warning" />).container);
    expect(centered.getAttribute("class")).not.toContain("self-start");
    expect(centered.style.marginBlockStart).toBe("");
  });

  it("owns no color, fill, stroke or opacity utility (ICN-03)", () => {
    const cls =
      svgOf(render(<Icon name="copy" />).container).getAttribute("class") ?? "";
    expect(cls).not.toMatch(/(^|\s)(text|fill|stroke|opacity)-/);
  });
});

describe("VerdictIcon and CacheStateIcon", () => {
  it("V7 ICN-06 [axe]: decorative, so the host must show text", async () => {
    const { container } = renderWithProviders(
      <p>
        <VerdictIcon verdict="quarantined" size={12} /> Quarantined{" "}
        <CacheStateIcon state="stale" /> Stale
      </p>,
    );
    for (const svg of container.querySelectorAll("svg")) {
      expect(svg).toHaveAttribute("aria-hidden", "true");
      expect(svg).toHaveAttribute("focusable", "false");
    }
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 ICN-07 [unit]: verdict glyphs are apart from IconName; four verdicts, four components; three cache shapes", () => {
    const comps = Object.values(VERDICT_REGISTRY).map((e) => e.component);
    expect(new Set(comps).size).toBe(4);
    expect(
      names.filter((n) =>
        /allowed|quarantined|blocked|scanning|hit|stale/.test(n),
      ),
    ).toEqual([]);
    const sig = (s: keyof typeof CACHE_STATE_SHAPES) =>
      JSON.stringify(CACHE_STATE_SHAPES[s].shapes);
    expect(new Set([sig("hit"), sig("miss"), sig("stale")]).size).toBe(3);
    // @ts-expect-error a verdict glyph is not an IconName
    typeOnly(() => <Icon name="allowed" />);
  });
});

describe("EcosystemGlyph", () => {
  it("V9 ICN-08 [unit]: one path, 24-unit box, currentColor, no text or gradient, always hidden", () => {
    for (const id of ECOSYSTEM_IDS) {
      const svg = svgOf(
        render(<EcosystemGlyph ecosystem={id} size={20} />).container,
      );
      expect(svg).toHaveAttribute("viewBox", "0 0 24 24");
      expect(svg).toHaveAttribute("fill", "currentColor");
      expect(svg).toHaveAttribute("aria-hidden", "true");
      expect(svg.querySelectorAll("path")).toHaveLength(1);
      expect(
        svg.querySelector("text, linearGradient, radialGradient"),
      ).toBeNull();
    }
  });

  it("V12 ICN-08 ECO-10 [unit]: all 13 simple-icons exports resolve to a path; isEcosystemId accepts exactly the 13", () => {
    expect(ECOSYSTEM_IDS).toHaveLength(13);
    for (const id of ECOSYSTEM_IDS)
      expect(ECOSYSTEMS[id].path.length).toBeGreaterThan(20);
    for (const id of ECOSYSTEM_IDS) expect(isEcosystemId(id)).toBe(true);
    for (const bad of [
      "",
      "docker",
      "NPM",
      "constructor",
      "toString",
      "__proto__",
    ])
      expect(isEcosystemId(bad)).toBe(false);
  });

  it("falls back to the package glyph for an unknown ecosystem, never letters (ECO-07, G-86)", () => {
    const { container } = render(
      <EcosystemGlyph ecosystem={"conan" as never} />,
    );
    expect(container.querySelector("svg.lucide-package")).not.toBeNull();
    expect(container.textContent).toBe("");
  });
});

describe("registry", () => {
  it("V11 ICN-11 [unit]: every entry has a meaning; only the declared alias shares a component", () => {
    const seen = new Map<unknown, IconName>();
    for (const name of names) {
      const entry = REGISTRY[name];
      expect(entry.meaning.trim().length).toBeGreaterThan(0);
      const other = seen.get(entry.component);
      if (other)
        expect(
          entry.aliasOf === other || REGISTRY[other].aliasOf === name,
        ).toBe(true);
      seen.set(entry.component, name);
    }
    expect(names.filter((n) => REGISTRY[n].aliasOf)).toEqual([
      "octagon-stop",
      "section-search",
    ]);
    for (const e of Object.values(VERDICT_REGISTRY))
      expect(e.meaning.length).toBeGreaterThan(0);
  });

  it("V13 ICN-12 [unit]: owned custom glyphs stay inside the 24-unit box and state a meaning", () => {
    for (const shape of Object.values(CACHE_STATE_SHAPES)) {
      expect(shape.meaning.length).toBeGreaterThan(0);
      for (const n of shape.shapes) {
        if (n.kind === "circle") expect(12 - n.r).toBeGreaterThanOrEqual(2);
        else
          for (const num of n.d.match(/-?\d+(\.\d+)?/g) ?? [])
            expect(Math.abs(Number(num))).toBeLessThanOrEqual(24);
      }
    }
  });

  it("names are exhaustive against IconName (compile-time via Record<IconName, ...>) and cover the 46 UI and 5 section icons", () => {
    expect(names).toHaveLength(46 + 5);
  });
});
