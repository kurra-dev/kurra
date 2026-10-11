import type { ReactElement, ReactNode } from "react";
import { render as renderPlain, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { readFileSync } from "node:fs";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { SeverityPill, severityLevel, useSeverityMessages } from "./index";

// The pill reads its copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });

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
    // No glyph: the name is the word alone.
    expect(pill.querySelector("svg")).toBeNull();
  });

  it("aliases medium to moderate for the colour, and a label overrides the word", () => {
    render(<SeverityPill severity="medium" label="Fixture word" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveAttribute("data-severity", "moderate");
    expect(pill).toHaveTextContent("Fixture word");
  });

  it("says Moderate, never Medium, for a medium severity", () => {
    render(<SeverityPill severity="medium" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveTextContent("Moderate");
  });

  it("the default words are the five levels and Unknown", () => {
    const { result } = renderHook(() => useSeverityMessages(), {
      wrapper: i18n,
    });
    expect(Object.values(result.current.labels)).toEqual([
      "Info",
      "Low",
      "Moderate",
      "High",
      "Critical",
      "Unknown",
    ]);
  });

  it("every word comes from the catalog", async () => {
    const { container, findAllByText } = renderWithProviders(
      <div>
        {["info", "low", "moderate", "high", "critical", undefined].map((s) => (
          <SeverityPill key={s ?? "none"} severity={s} />
        ))}
      </div>,
      { locale: "en-XA" },
    );
    await findAllByText(/./);
    expect(untranslatedText(container)).toEqual([]);
  });

  it("draws an unknown severity neutral with the source's own word", () => {
    render(<SeverityPill severity="catastrophic" />);
    const pill = document.querySelector("[data-slot=severity-pill]")!;
    expect(pill).toHaveAttribute("data-severity", "unknown");
    expect(pill).toHaveTextContent("catastrophic");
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
