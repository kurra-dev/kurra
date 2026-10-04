import { createRef, type ReactElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  renderHook,
  screen,
} from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";
import { Icon, VerdictIcon } from "@/components/icon";

import {
  VerdictPill,
  VerdictReason,
  useVerdictMessages,
  verdictPillVariants,
  type Decision,
  type VerdictPillProps,
} from "./index";

// The pill reads its copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });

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

const pill = (c: HTMLElement) =>
  c.querySelector('[data-slot="verdict-pill"]') as HTMLElement;
const VERDICTS: Decision[] = ["allowed", "quarantined", "blocked"];
const LABELS: Record<Decision, string> = {
  allowed: "Allowed",
  quarantined: "Quarantined",
  blocked: "Blocked",
};
const reasonFor = (v: Decision) =>
  v === "quarantined" || v === "blocked"
    ? "GHSA-35jh-r3h4-6jhm critical"
    : undefined;

// Compile-time only (VDP-04, VDP-07): never called.
function typeOnly() {
  // @ts-expect-error reason is required for blocked
  <VerdictPill verdict="blocked" />;
  // @ts-expect-error reason is required for quarantined
  <VerdictPill variant="header" verdict="quarantined" />;
  // @ts-expect-error glyph-only cannot take a reason
  <VerdictPill variant="glyph" verdict="allowed" reason="x" />;
  // @ts-expect-error not interactive
  <VerdictPill verdict="allowed" onClick={() => {}} />;
  // @ts-expect-error no role
  <VerdictPill verdict="allowed" role="button" />;
  // @ts-expect-error no tabIndex
  <VerdictPill verdict="allowed" tabIndex={0} />;
  // @ts-expect-error no asChild
  <VerdictPill verdict="allowed" asChild />;
  // @ts-expect-error attention needs label and glyph
  <VerdictPill variant="attention" verdict="quarantined" />;
  return verdictPillVariants;
}
void typeOnly;

describe("VerdictPill", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the pill span, className last, style merged", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = render(
      <VerdictPill
        ref={ref}
        verdict="allowed"
        className="ms-2"
        style={{ marginInlineStart: 3 }}
      />,
    );
    expect(ref.current).toBe(pill(container));
    expect(ref.current?.tagName).toBe("SPAN");
    expect(pill(container).getAttribute("class")?.split(" ").at(-1)).toBe(
      "ms-2",
    );
    expect(pill(container).style.marginInlineStart).toBe("3px");
  });

  it("V2 CC-20: data-verdict and data-variant per verdict and variant", () => {
    for (const verdict of VERDICTS) {
      for (const variant of ["standard", "header", "glyph"] as const) {
        const props = (
          variant === "glyph"
            ? { variant, verdict }
            : { variant, verdict, reason: reasonFor(verdict) }
        ) as VerdictPillProps;
        const { container, unmount } = render(<VerdictPill {...props} />);
        expect(pill(container)).toHaveAttribute("data-verdict", verdict);
        expect(pill(container)).toHaveAttribute("data-variant", variant);
        unmount();
      }
    }
    const { container } = render(
      <VerdictPill
        variant="attention"
        verdict="quarantined"
        label="Expires in 3 days"
        glyph={<Icon name="clock" size={12} />}
      />,
    );
    expect(pill(container)).toHaveAttribute("data-variant", "attention");
    expect(pill(container)).toHaveAttribute("data-verdict", "quarantined");
    expect(pill(container)).toHaveTextContent("Expires in 3 days");
  });

  it("V3 VDP-07 [axe][keyboard]: not focusable, no role, no tooltip; axe clean in every verdict and variant", async () => {
    for (const verdict of VERDICTS) {
      for (const variant of ["standard", "header", "glyph"] as const) {
        const props = (
          variant === "glyph"
            ? { variant, verdict }
            : { variant, verdict, reason: reasonFor(verdict) }
        ) as VerdictPillProps;
        const { container, unmount } = renderWithProviders(
          <VerdictPill {...props} />,
        );
        const el = pill(container);
        expect(el).not.toHaveAttribute("tabindex");
        if (variant !== "glyph") expect(el).not.toHaveAttribute("role");
        expect(el).not.toHaveAttribute("title");
        expect(await axe(container)).toHaveNoViolations();
        unmount();
      }
    }
    const { container, user } = renderWithProviders(
      <VerdictPill verdict="blocked" reason="GHSA-x critical" />,
    );
    await user.tab();
    expect(document.body).toHaveFocus();
    expect(container.querySelector("[tabindex]")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 VDP-01 [axe]: standard and header show glyph and text; glyph-only has an accessible name", () => {
    for (const variant of ["standard", "header"] as const) {
      const { container, unmount } = render(
        <VerdictPill variant={variant} verdict="allowed" />,
      );
      expect(pill(container)).toHaveTextContent("Allowed");
      const svg = pill(container).querySelector("svg");
      expect(svg).toHaveAttribute("aria-hidden", "true");
      expect(svg).toHaveAttribute(
        "data-size",
        variant === "header" ? "16" : "12",
      );
      unmount();
    }
    for (const verdict of VERDICTS) {
      const { unmount } = render(
        <VerdictPill variant="glyph" verdict={verdict} />,
      );
      const img = screen.getByRole("img", { name: LABELS[verdict] });
      expect(img.querySelector("svg")).toHaveAttribute("data-size", "16");
      unmount();
    }
  });

  it("V5 VDP-02 [unit][lint]: each verdict maps to exactly one glyph; attention warns on a verdict glyph", () => {
    const classes = new Set<string>();
    for (const verdict of VERDICTS) {
      const { container, unmount } = render(
        <VerdictPill
          {...({ verdict, reason: reasonFor(verdict) } as VerdictPillProps)}
        />,
      );
      const svgs = pill(container).querySelectorAll("svg");
      expect(svgs).toHaveLength(1);
      classes.add(
        [...(svgs[0]?.classList ?? [])].find((c) => c.startsWith("lucide-")) ??
          "",
      );
      unmount();
    }
    expect(classes.size).toBe(3);
    expect(classes.has("")).toBe(false);

    const ok = render(
      <VerdictPill
        variant="attention"
        verdict="quarantined"
        label="Expires in 3 days"
        glyph={<Icon name="clock" size={12} />}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
    ok.unmount();
    render(
      <VerdictPill
        variant="attention"
        verdict="quarantined"
        label="Nope"
        glyph={<VerdictIcon verdict="allowed" size={12} />}
      />,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("VDP-02");
  });

  it("V6 VDP-04 [unit]: an empty reason on quarantined or blocked warns once; allowed does not", () => {
    render(<VerdictPill verdict="allowed" />);
    expect(warns).not.toHaveBeenCalled();
    render(<VerdictPill verdict="blocked" reason="" />);
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("VDP-04");
    render(<VerdictPill verdict="quarantined" reason={null} />);
    expect(warns).toHaveBeenCalledTimes(2);
  });

  it("V7 CC-42 [unit]: loading shows a skeleton after 300 ms, holds 500 ms, never a verdict", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(
      <VerdictPill verdict="blocked" reason="x" loading />,
    );
    const el = () => pill(container);
    expect(el()).toHaveAttribute("aria-busy", "true");
    expect(el()).toHaveAttribute("data-loading");
    expect(el().querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(container.textContent).not.toContain("Blocked");
    act(() => void vi.advanceTimersByTime(299));
    expect(el().querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => void vi.advanceTimersByTime(1));
    expect(el().querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(container.textContent).toContain("Loading decision");
    expect(container.textContent).not.toContain("Blocked");
    rerender(<VerdictPill verdict="blocked" reason="x" loading={false} />);
    act(() => void vi.advanceTimersByTime(499));
    expect(el().querySelector('[data-slot="skeleton"]')).not.toBeNull();
    act(() => void vi.advanceTimersByTime(1));
    expect(el()).not.toHaveAttribute("aria-busy");
    expect(container.textContent).toContain("Blocked");
  });

  it("V8 G-44 [unit]: empty renders the en dash and sr-only No decision", () => {
    const { container } = render(<VerdictPill verdict="allowed" empty />);
    expect(pill(container).textContent).toBe("–No decision");
    expect(container.querySelector(".sr-only")).toHaveTextContent(
      "No decision",
    );
  });

  it("V8 G-44 [unit]: a scanning decision does not exist, so it draws the no-decision dash", () => {
    const { container } = render(<VerdictPill verdict="scanning" />);
    expect(pill(container).textContent).toBe("–No decision");
    expect(pill(container)).toHaveAttribute("data-empty");
    expect(container.textContent).not.toMatch(/scanning/i);
    expect(warns).not.toHaveBeenCalled();
  });

  it("V9 VDP-03 [unit]: two pills in one row warn; one per row does not", () => {
    render(
      <ul>
        <li>
          <VerdictPill verdict="allowed" />
        </li>
        <li>
          <VerdictPill verdict="allowed" />
        </li>
      </ul>,
    );
    expect(warns).not.toHaveBeenCalled();
    render(
      <div role="row">
        <VerdictPill verdict="allowed" />
        <VerdictPill verdict="quarantined" reason="rule" />
      </div>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("VDP-03");
  });

  it("V9 TRE-08 [unit]: pills inside a tree carry no reason and an expanded parent's pills do not warn", () => {
    render(
      <ul role="tree">
        <li role="treeitem" aria-expanded="true">
          <VerdictPill verdict="blocked" reason={null} />
          <ul role="group">
            <li role="treeitem">
              <VerdictPill verdict="quarantined" reason={null} />
            </li>
          </ul>
        </li>
      </ul>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V10 entry 12 [unit]: accessible text reads Blocked: GHSA-35jh-r3h4-6jhm critical", () => {
    const { container } = render(
      <VerdictPill verdict="blocked" reason="GHSA-35jh-r3h4-6jhm critical" />,
    );
    expect(container.textContent).toBe("Blocked: GHSA-35jh-r3h4-6jhm critical");
    expect(
      container.querySelector('[data-slot="verdict-reason"]'),
    ).toBeInTheDocument();
    expect(pill(container)).not.toContainElement(
      container.querySelector('[data-slot="verdict-reason"]'),
    );
  });

  it("V11 VDP-05 [unit]: Allowed without a reason renders no reason node", () => {
    const { container } = render(<VerdictPill verdict="allowed" />);
    expect(container.querySelector('[data-slot="verdict-reason"]')).toBeNull();
    expect(
      container.querySelector('[data-slot="verdict-pill-group"]'),
    ).toBeNull();
    const withReason = render(
      <VerdictPill verdict="allowed" reason="Approved by Ada Okafor" />,
    );
    expect(withReason.container.textContent).toBe(
      "Allowed: Approved by Ada Okafor",
    );
  });

  it("V12 CC-36 CC-45: messages override labels, separator, empty and loading text; no console.error", () => {
    const { container } = render(
      <VerdictPill
        verdict="blocked"
        reason="r"
        messages={{ labels: { blocked: "Bloqueado" }, reasonSeparator: " - " }}
      />,
    );
    expect(container.textContent).toBe("Bloqueado - r");
    render(
      <VerdictPill
        variant="glyph"
        verdict="allowed"
        messages={{ labels: { allowed: "Permitido" } }}
      />,
    );
    expect(screen.getByRole("img", { name: "Permitido" })).toBeInTheDocument();
    const empty = render(
      <VerdictPill
        verdict="allowed"
        empty
        messages={{ emptyLabel: "Sin veredicto" }}
      />,
    );
    expect(empty.container.textContent).toContain("Sin veredicto");
  });

  it("CC-36: the default labels are the three decisions and nothing else", () => {
    const { result } = renderHook(() => useVerdictMessages(), {
      wrapper: i18n,
    });
    expect(Object.values(result.current.labels)).toEqual([
      "Allowed",
      "Quarantined",
      "Blocked",
    ]);
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <VerdictPill
          verdict="blocked"
          reason={<code>GHSA-xxxx-xxxx-xxxx</code>}
        />
        <VerdictPill variant="glyph" verdict="allowed" />
        <VerdictPill verdict="allowed" empty />
        <VerdictPill verdict="allowed" loading />
      </>,
      { locale: "en-XA" },
    );
    await screen.findByRole("img");
    expect(
      untranslatedText(container, { allow: [/^GHSA-xxxx-xxxx-xxxx$/] }),
    ).toEqual([]);
  });

  it("CC-45: data-* and aria pass through to the pill; VerdictReason takes its own props", () => {
    const { container } = render(
      <VerdictPill
        verdict="allowed"
        data-x="1"
        id="p"
        reason={<VerdictReason className="x-r">r</VerdictReason>}
      />,
    );
    expect(pill(container)).toHaveAttribute("data-x", "1");
    expect(pill(container)).toHaveAttribute("id", "p");
    expect(container.querySelector(".x-r")).toBeInTheDocument();
  });
});
