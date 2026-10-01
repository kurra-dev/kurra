import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { readFileSync } from "node:fs";
import { axe } from "@/test/render";

import { SeverityPill, severityLevel } from "./index";

const LEVELS = ["info", "low", "moderate", "high", "critical"] as const;
const tokensCss = readFileSync(
  `${process.cwd()}/src/styles/tokens.css`,
  "utf8",
);

/** The values the stylesheet declares: occurrence 0 is the light block, 2 the explicit dark block (1 is the OS dark query). */
const declared = (name: string, occurrence: number) => {
  const all = [
    ...tokensCss.matchAll(new RegExp(`--${name}:(#[0-9A-Fa-f]{6})`, "g")),
  ];
  return all[occurrence]?.[1] ?? "";
};
type Pair = readonly [fg: string, bg: string, bd: string];
interface Theme {
  surface: string;
  levels: Record<(typeof LEVELS)[number], Pair>;
}
const theme = (n: number): Theme => ({
  surface: declared("bg-surface", n),
  levels: Object.fromEntries(
    LEVELS.map((l) => [
      l,
      [
        declared(`severity-${l}`, n),
        declared(`severity-${l}-bg`, n),
        declared(`severity-${l}-bd`, n),
      ] as Pair,
    ]),
  ) as Theme["levels"],
});
const TOKENS: Record<"light" | "dark", Theme> = {
  light: theme(0),
  dark: theme(2),
};

const luminance = (hex: string) => {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

describe("severityLevel", () => {
  it.each([
    ["low", "low"],
    ["Low", "low"],
    ["MODERATE", "moderate"],
    ["medium", "moderate"],
    ["Medium", "moderate"],
    ["high", "high"],
    ["critical", "critical"],
    ["info", "info"],
    ["informational", "info"],
    ["none", "info"],
    ["  High ", "high"],
    ["", "unknown"],
    ["whatever", "unknown"],
    [undefined, "unknown"],
    [null, "unknown"],
  ] as const)("%s is %s", (input, level) => {
    expect(severityLevel(input)).toBe(level);
  });
});

describe("SeverityPill", () => {
  it("shows the word, so the accessible name includes it", () => {
    render(<SeverityPill severity="critical" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveTextContent("Critical");
    expect(pill).toHaveAttribute("data-severity", "critical");
    // The glyph is decoration: the name is the word alone.
    expect(pill.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it("aliases medium to moderate for the colour, and a label overrides the word", () => {
    render(<SeverityPill severity="medium" label="Medium" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveAttribute("data-severity", "moderate");
    expect(pill).toHaveTextContent("Medium");
  });

  it("draws an unknown severity neutral with the source's own word", () => {
    render(<SeverityPill severity="catastrophic" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveAttribute("data-severity", "unknown");
    expect(pill).toHaveTextContent("catastrophic");
  });

  it("a different glyph per level: the filled bars grow with the severity", () => {
    const filled = (s: string) => {
      const { container, unmount } = render(<SeverityPill severity={s} />);
      const n = [...container.querySelectorAll("rect")].filter(
        (r) => r.getAttribute("fill") === "currentColor",
      ).length;
      unmount();
      return n;
    };
    expect(["info", "low", "moderate", "high", "critical"].map(filled)).toEqual(
      [0, 1, 2, 3, 4],
    );
  });

  it("has no axe violations for every level", async () => {
    const { container } = render(
      <div>
        {["info", "low", "moderate", "high", "critical", "nope"].map((s) => (
          <SeverityPill key={s} severity={s} />
        ))}
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("token contrast (values of src/styles/tokens.css)", () => {
  for (const [theme, set] of Object.entries(TOKENS)) {
    for (const level of [
      "info",
      "low",
      "moderate",
      "high",
      "critical",
    ] as const) {
      const [fg, bg, bd] = set.levels[level];
      it(`${theme} ${level}: text 4.5:1 on its tint, border 3:1 on the surface`, () => {
        expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
        expect(contrast(bd, set.surface)).toBeGreaterThanOrEqual(3);
      });
    }
  }
});

describe("token values come from tokens.css", () => {
  it("the dark theme is declared twice (OS query and explicit) with the same values", () => {
    for (const l of LEVELS) {
      expect(declared(`severity-${l}`, 1)).toBe(declared(`severity-${l}`, 2));
      expect(declared(`severity-${l}-bg`, 1)).toBe(
        declared(`severity-${l}-bg`, 2),
      );
    }
  });
});
