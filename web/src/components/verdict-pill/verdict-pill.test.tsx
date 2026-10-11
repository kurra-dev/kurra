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
  useVerdictMessages,
  verdictPillVariants,
  type Decision,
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
// Compile-time only (VDP-07): never called.
function typeOnly() {
  // @ts-expect-error the pill takes no reason, whatever the verdict
  <VerdictPill verdict="blocked" reason="x" />;
  // @ts-expect-error the pill takes no reason, whatever the variant
  <VerdictPill variant="header" verdict="quarantined" reason="x" />;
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
        const { container, unmount } = render(
          <VerdictPill variant={variant} verdict={verdict} />,
        );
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
        const { container, unmount } = renderWithProviders(
          <VerdictPill variant={variant} verdict={verdict} />,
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
      <VerdictPill verdict="blocked" />,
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
      const { container, unmount } = render(<VerdictPill verdict={verdict} />);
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

  it("V6 [unit]: a pill stands alone: no verdict, in any variant, asks for text beside it", () => {
    for (const verdict of VERDICTS) {
      render(<VerdictPill verdict={verdict} />);
      render(<VerdictPill variant="header" verdict={verdict} />);
    }
    expect(warns).not.toHaveBeenCalled();
  });

  it("V7 CC-42 [unit]: loading shows a skeleton after 300 ms, holds 500 ms, never a verdict", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(
      <VerdictPill verdict="blocked" loading />,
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
    rerender(<VerdictPill verdict="blocked" loading={false} />);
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
        <VerdictPill verdict="quarantined" />
      </div>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("VDP-03");
  });

  it("V9 TRE-08 [unit]: an expanded tree parent's pills do not warn", () => {
    render(
      <ul role="tree">
        <li role="treeitem" aria-expanded="true">
          <VerdictPill verdict="blocked" />
          <ul role="group">
            <li role="treeitem">
              <VerdictPill verdict="quarantined" />
            </li>
          </ul>
        </li>
      </ul>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V10 entry 12 [unit]: the pill's text is the decision and nothing else", () => {
    for (const verdict of VERDICTS) {
      const { container, unmount } = render(<VerdictPill verdict={verdict} />);
      expect(container.textContent).toBe(LABELS[verdict]);
      unmount();
    }
  });

  it("V11 VDP-05 [unit]: a pill renders only itself: no reason node and no group around it", () => {
    const { container } = render(<VerdictPill verdict="blocked" />);
    expect(container.firstElementChild).toBe(pill(container));
    expect(container.querySelector('[data-slot="verdict-reason"]')).toBeNull();
    expect(
      container.querySelector('[data-slot="verdict-pill-group"]'),
    ).toBeNull();
  });

  it("V12 CC-36 CC-45: messages override labels, empty and loading text; no console.error", () => {
    const { container } = render(
      <VerdictPill
        verdict="blocked"
        messages={{ labels: { blocked: "Bloqueado" } }}
      />,
    );
    expect(container.textContent).toBe("Bloqueado");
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
        <VerdictPill verdict="blocked" />
        <VerdictPill variant="glyph" verdict="allowed" />
        <VerdictPill verdict="allowed" empty />
        <VerdictPill verdict="allowed" loading />
      </>,
      { locale: "en-XA" },
    );
    await screen.findByRole("img");
    expect(untranslatedText(container)).toEqual([]);
  });

  it("CC-45: data-* and aria pass through to the pill", () => {
    const { container } = render(
      <VerdictPill verdict="allowed" data-x="1" id="p" />,
    );
    expect(pill(container)).toHaveAttribute("data-x", "1");
    expect(pill(container)).toHaveAttribute("id", "p");
  });
});
