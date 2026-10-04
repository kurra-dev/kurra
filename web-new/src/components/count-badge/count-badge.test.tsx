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
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { CountBadge, useCountBadgeMessages } from "./index";
import { states } from "./count-badge.states";

// The badge reads its copy from the catalog, so every render needs the i18n provider.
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
  // V11 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const badge = (c: HTMLElement) =>
  c.querySelector('[data-slot="count-badge"]') as HTMLElement;

describe("CountBadge", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the span, className last, style, data-*", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = render(
      <CountBadge
        ref={ref}
        count={3}
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
      />,
    );
    expect(ref.current).toBe(badge(container));
    expect(ref.current?.tagName).toBe("SPAN");
    expect(ref.current?.className.split(" ").pop()).toBe("ms-2");
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(ref.current?.getAttribute("data-x")).toBe("1");
  });

  it("V2 CC-20: data-variant mirrors the variant", () => {
    const { container, rerender } = render(<CountBadge count={1} />);
    expect(badge(container)).toHaveAttribute("data-variant", "neutral");
    rerender(<CountBadge count={1} variant="attention" />);
    expect(badge(container)).toHaveAttribute("data-variant", "attention");
  });

  it("V3 CNT-01: 999 shows 999, 1000 shows 1k+, exact value in sr text and tooltip", async () => {
    const { container, rerender, user } = renderWithProviders(
      <CountBadge count={999} />,
    );
    expect(badge(container)).toHaveTextContent("999");
    expect(badge(container).querySelector(".sr-only")).toBeNull();
    rerender(<CountBadge count={1000} />);
    const b = badge(container);
    expect(b).toHaveTextContent("1k+");
    expect(b.querySelector(".sr-only")).toHaveTextContent("1,000");
    const visible = b.querySelector('[aria-hidden="true"]') as HTMLElement;
    expect(visible).toHaveTextContent("1k+");
    expect(visible).not.toHaveAttribute("title");
    await user.hover(visible);
    expect(await screen.findByRole("tooltip")).toHaveTextContent("1,000");
    rerender(<CountBadge count={1204} />);
    expect(badge(container).querySelector(".sr-only")).toHaveTextContent(
      "1,204",
    );
  });

  it("V4 entry 6: zero shows 0, hideZero renders nothing", () => {
    const { container, rerender } = render(<CountBadge count={0} />);
    expect(badge(container)).toHaveTextContent("0");
    rerender(<CountBadge count={0} hideZero />);
    expect(container).toBeEmptyDOMElement();
    rerender(<CountBadge count={2} hideZero />);
    expect(badge(container)).toHaveTextContent("2");
  });

  it("V5 CNT-05: inside a link the name has the count; no aria-live; axe clean", async () => {
    const { container } = renderWithProviders(
      <nav aria-label="Compliance">
        <a href="/compliance/governance">
          Governance <CountBadge variant="attention" count={5} />
        </a>
        <a href="/registry/versions">
          Versions <CountBadge count={84} />
        </a>
        <a href="/activity">
          Activity <CountBadge count={1204} />
        </a>
      </nav>,
    );
    expect(
      screen.getByRole("link", { name: "Governance 5 need attention" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Versions 84" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Activity 1,204" })).toBeVisible();
    expect(
      screen.getByRole("navigation").querySelector("[aria-live]"),
    ).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CNT-06: no role, not focusable, no handler props in the type", () => {
    const { container } = render(<CountBadge count={5} />);
    const b = badge(container);
    expect(b).not.toHaveAttribute("role");
    expect(b).not.toHaveAttribute("tabindex");
    expect(b).not.toHaveAttribute("aria-live");
    // Never called: the compiler is the assertion.
    function typeOnly() {
      // @ts-expect-error handlers are forbidden
      <CountBadge count={1} onClick={() => {}} />;
      // @ts-expect-error role is forbidden
      <CountBadge count={1} role="button" />;
      // @ts-expect-error children are forbidden
      <CountBadge count={1}>x</CountBadge>;
      // @ts-expect-error dot is attention only
      <CountBadge count={1} dot />;
      // @ts-expect-error tabIndex is forbidden
      <CountBadge count={1} tabIndex={0} />;
    }
    expect(typeOnly).toBeTypeOf("function");
  });

  it("V7 CNT-03 CNT-04: attention has glyph, number and need attention; neutral never uses verdict tokens", () => {
    const { container, rerender } = render(
      <CountBadge variant="attention" count={5} />,
    );
    const b = badge(container);
    expect(b.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(b).toHaveTextContent("5 need attention");
    expect(b.className).toContain("text-verdict-quarantine");
    rerender(<CountBadge count={5} />);
    const n = badge(container);
    expect(n.querySelector("svg")).toBeNull();
    expect(n.className).not.toMatch(/verdict/);
  });

  it("V7 E-05: the dot has no numeral or glyph, keeps the sr text, is 7px", () => {
    const { container } = render(
      <CountBadge variant="attention" dot count={5} />,
    );
    const b = badge(container);
    expect(b.querySelector("svg")).toBeNull();
    expect(b).toHaveTextContent("5 need attention");
    expect(b.querySelector(".sr-only")).not.toBeNull();
    expect(b.className).toContain("size-[7px]");
    expect(b.textContent).toBe("5 need attention");
  });

  it("V8 CC-42: loading waits 300ms, holds 500ms, reserves the box", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(<CountBadge count={0} loading />);
    const b = badge(container);
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(b).toHaveAttribute("data-loading");
    expect(b.className).toContain("h-count");
    expect(b.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => void vi.advanceTimersByTime(299));
    expect(b.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => void vi.advanceTimersByTime(2));
    expect(b.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(b).toHaveTextContent("Loading count");
    rerender(<CountBadge count={7} />);
    expect(badge(container)).toHaveTextContent("7");
    expect(badge(container)).not.toHaveAttribute("aria-busy");
  });

  it("V9 entry 6: a count change flashes once; reduced motion removes it; nothing is announced", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(<CountBadge count={12} />);
    expect(badge(container)).not.toHaveAttribute("data-flash");
    rerender(<CountBadge count={13} />);
    expect(badge(container)).toHaveAttribute("data-flash");
    expect(badge(container).className).toContain("bg-[var(--flash-bg)]");
    expect(container.querySelector("[aria-live]")).toBeNull();
    act(() => void vi.advanceTimersByTime(60));
    expect(badge(container)).not.toHaveAttribute("data-flash");
    rerender(<CountBadge count={12} />);
    act(() => void vi.advanceTimersByTime(60));
    expect(badge(container)).not.toHaveAttribute("data-flash");

    const mm = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const r = render(<CountBadge count={1} />);
    r.rerender(<CountBadge count={2} />);
    expect(badge(r.container)).not.toHaveAttribute("data-flash");
    mm.restore();
  });

  it("V10 CNT-07: two badges under one parent warn once in dev", () => {
    render(
      <a href="/x">
        Versions <CountBadge count={1} /> <CountBadge count={2} />
      </a>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("CNT-07");
  });

  it("V10 CNT-07: one badge per parent does not warn", () => {
    render(
      <a href="/x">
        Versions <CountBadge count={1} />
      </a>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V11 CC-36: messages override the defaults", () => {
    const { container } = renderWithProviders(
      <CountBadge
        variant="attention"
        count={1500}
        messages={{
          needsReviewLabel: "to review",
          exactCount: (n) => `n=${n}`,
        }}
      />,
    );
    expect(badge(container)).toHaveTextContent("n=1500 to review");
    const r = render(
      <CountBadge count={1} loading messages={{ loadingLabel: "Busy" }} />,
    );
    expect(badge(r.container)).toHaveTextContent("Busy");
  });

  it("CC-36: the default copy reads in English", () => {
    const { result } = renderHook(() => useCountBadgeMessages(), {
      wrapper: i18n,
    });
    expect(result.current.exactCount(1204)).toBe("1,204");
    expect(result.current.needsReviewLabel).toBe("need attention");
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <CountBadge variant="attention" count={5} />
        <CountBadge count={0} loading />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByText("5");
    expect(untranslatedText(container)).toEqual([]);
  });

  it("V11 CC-45: a non-integer or negative count is a dev error", () => {
    expect(() => render(<CountBadge count={1.5} />)).toThrow(/integer/);
    expect(() => render(<CountBadge count={-1} />)).toThrow(/integer/);
    errors.mockClear();
  });

  it("CNT-01 tabular figures and the pill are on the class list; states axe clean", async () => {
    const { container } = render(<CountBadge count={84} />);
    expect(badge(container).className).toContain("text-count");
    expect(badge(container).className).toContain("rounded-pill");
    expect(badge(container).className).toContain("h-count");
    expect(badge(container).className).toContain("min-w-count");
  });

  it("every registered state renders and passes axe", async () => {
    for (const s of states) {
      const { container, unmount } = renderWithProviders(<>{s.render()}</>);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });
});
