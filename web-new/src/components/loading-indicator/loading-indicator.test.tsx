import { createRef, type ReactElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  renderHook,
  screen,
} from "@testing-library/react";

import { AnnounceContext, useDelayedFlag, type Announce } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  LOADING_ANNOUNCE_INTERVAL_MS,
  LoadingProgress,
  RefreshIndicator,
  Spinner,
  useLoadingIndicatorMessages,
  useBusyState,
} from "./index";

// The components read their copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });
import source from "./loading-indicator.tsx?raw";
import variantsSource from "./loading-indicator.variants.ts?raw";

// The keyframes live in the shared stylesheet; the spinner rule stays in the component css.
const sharedCss = readFileSync("src/styles.css", "utf8");
const css = readFileSync(
  "src/components/loading-indicator/loading-indicator.css",
  "utf8",
);

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V13 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

// Axe runs on real time; settle the 300 ms delay first so no timer fires outside act.
const settleDelay = () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  return () => act(() => void vi.advanceTimersByTime(300));
};

const advance = (ms: number) => act(() => void vi.advanceTimersByTime(ms));

const withAnnounce = (say: Announce, ui: ReactElement) => (
  <AnnounceContext.Provider value={say}>{ui}</AnnounceContext.Provider>
);

const job = (over: Partial<Parameters<typeof LoadingProgress>[0]> = {}) =>
  (
    <LoadingProgress
      label="Exporting SBOM for platform-team"
      value={40}
      max={120}
      valueText="40 of 120 packages"
      {...(over as object)}
    />
  ) as ReactElement;

// Type-only cases: never called (V4, V6, V7).
export function typeOnly() {
  // @ts-expect-error size other than 12, 16, 20
  <Spinner size={24} />;
  // @ts-expect-error color props are forbidden
  <Spinner color="red" />;
  // @ts-expect-error determinate needs valueText
  <LoadingProgress label="x" value={1} max={2} />;
  // @ts-expect-error indeterminate needs resultHint
  <LoadingProgress variant="indeterminate" label="x" />;
  // @ts-expect-error children are omitted
  <Spinner>x</Spinner>;
}

describe("V1 LDG-01 useDelayedFlag", () => {
  beforeEach(() => vi.useFakeTimers());

  it("V1 LDG-01 [unit] hidden at 299 ms, shown at 300", () => {
    const { result } = renderHook(() => useDelayedFlag(true));
    advance(299);
    expect(result.current).toBe(false);
    advance(1);
    expect(result.current).toBe(true);
  });

  it("V1 LDG-01 [unit] active false at 200 ms never shows", () => {
    const { result, rerender } = renderHook(
      ({ a }: { a: boolean }) => useDelayedFlag(a),
      { initialProps: { a: true } },
    );
    advance(200);
    rerender({ a: false });
    advance(2000);
    expect(result.current).toBe(false);
  });

  it("V2 LDG-01 [unit] shown at 300, active false at 400: stays until 800, hidden at 800", () => {
    const { result, rerender } = renderHook(
      ({ a }: { a: boolean }) => useDelayedFlag(a),
      { initialProps: { a: true } },
    );
    advance(300);
    expect(result.current).toBe(true);
    advance(100);
    rerender({ a: false });
    advance(399);
    expect(result.current).toBe(true);
    advance(1);
    expect(result.current).toBe(false);
  });

  it("V2 LDG-01 [unit] re-activation while lingering keeps it shown", () => {
    const { result, rerender } = renderHook(
      ({ a }: { a: boolean }) => useDelayedFlag(a),
      { initialProps: { a: true } },
    );
    advance(300);
    rerender({ a: false });
    advance(200);
    rerender({ a: true });
    advance(1000);
    expect(result.current).toBe(true);
  });

  it("V1 LDG-01 [unit] Spinner and LoadingProgress follow the delay and reserve their box", () => {
    const { container } = render(
      <>
        <Spinner />
        {job()}
      </>,
    );
    const spinner = container.querySelector<HTMLElement>(
      '[data-slot="spinner"]',
    )!;
    const progress = container.querySelector<HTMLElement>(
      '[data-slot="loading-progress"]',
    )!;
    expect(spinner).toHaveClass("invisible");
    expect(progress).toHaveClass("invisible");
    advance(300);
    expect(spinner).not.toHaveClass("invisible");
    expect(progress).not.toHaveClass("invisible");
  });
});

describe("V3 LDG-02 useBusyState", () => {
  it("V3 LDG-02 [unit][keyboard] props apply at once, guard ignores repeat activation and stays focusable", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onClick = vi.fn();
    const seen: { prevented: number } = { prevented: 0 };
    function Btn({ loading }: { loading: boolean }) {
      const busy = useBusyState(loading);
      return (
        <button
          type="button"
          {...busy.props}
          onClick={busy.guard(onClick)}
          onClickCapture={(e) => {
            if (loading) seen.prevented += e.defaultPrevented ? 1 : 0;
          }}
        >
          {busy.shown ? <Spinner variant="inherit" /> : null}
          Rotate credential
        </button>
      );
    }
    const { rerender, container } = render(<Btn loading={false} />);
    const button = screen.getByRole("button", { name: "Rotate credential" });
    expect(button).not.toHaveAttribute("aria-busy");
    button.focus();
    button.click();
    expect(onClick).toHaveBeenCalledTimes(1);

    rerender(<Btn loading />);
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-loading", "");
    expect(container.querySelector('[data-slot="spinner"]')).toBeNull();
    button.click();
    button.click();
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(button).toHaveFocus();
    act(() => void vi.advanceTimersByTime(300));
    expect(container.querySelector('[data-slot="spinner"]')).not.toBeNull();
  });

  it("V3 LDG-02 [unit] guard calls preventDefault while loading", () => {
    const { result } = renderHook(() => useBusyState(true));
    const preventDefault = vi.fn();
    const handler = vi.fn();
    result.current.guard(handler)({ preventDefault });
    expect(preventDefault).toHaveBeenCalledTimes(1);
    expect(handler).not.toHaveBeenCalled();
  });
});

describe("V4 LDG-06 Spinner", () => {
  it("V4 LDG-06 [unit] sizes 12, 16, 20 map to size boxes and data-size", () => {
    const { container } = render(
      <>
        <Spinner size={12} />
        <Spinner />
        <Spinner size={20} />
      </>,
    );
    const spinners = [
      ...container.querySelectorAll<HTMLElement>('[data-slot="spinner"]'),
    ];
    expect(spinners.map((s) => s.dataset["size"])).toEqual(["12", "16", "20"]);
    expect(spinners[0]).toHaveClass("size-3");
    expect(spinners[1]).toHaveClass("size-4");
    expect(spinners[2]).toHaveClass("size-5");
  });

  it("V4 LDG-06 [unit] brand uses the brand color, inherit uses current color", () => {
    const { container } = render(
      <>
        <Spinner />
        <Spinner variant="inherit" />
      </>,
    );
    const [brand, inherit] = container.querySelectorAll(
      '[data-slot="spinner"]',
    );
    expect(brand).toHaveClass("text-brand");
    expect(inherit).toHaveClass("text-current");
    expect(inherit).not.toHaveClass("text-brand");
  });

  it("V4 LDG-06 [unit] is aria-hidden, or names itself with visually hidden text once shown", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(<Spinner />);
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");
    rerender(<Spinner label="Loading upstreams" />);
    expect(container.firstElementChild).not.toHaveAttribute("aria-hidden");
    expect(screen.queryByText("Loading upstreams")).toBeNull();
    advance(300);
    expect(screen.getByText("Loading upstreams")).toHaveClass("sr-only");
  });
});

describe("V5 LDG-10 no drift", () => {
  it("V5 LDG-10 [unit] no translate or inline transform centers the spinner; keyframes define from and to", () => {
    const { container } = render(<Spinner size={20} />);
    const el = container.querySelector<HTMLElement>('[data-slot="spinner"]')!;
    expect(el.getAttribute("style")).toBeNull();
    expect(el.className).not.toMatch(/translate|transform|-translate/);
    expect(el.className).toMatch(/place-items-center/);
    expect(el.querySelector("svg")!.getAttribute("style")).toBeNull();
    const spin = /@keyframes loading-indicator-spin\s*{([\s\S]*?)}\s*}/.exec(
      sharedCss,
    )![1]!;
    expect(spin).toMatch(/\bfrom\b/);
    expect(spin).toMatch(/\bto\b/);
    const slide = /@keyframes loading-indicator-slide\s*{([\s\S]*?)}\s*}/.exec(
      sharedCss,
    )![1]!;
    expect(slide).toMatch(/\bfrom\b/);
    expect(slide).toMatch(/\bto\b/);
    const spinnerVariants = /spinnerVariants[\s\S]*?\);/.exec(
      variantsSource,
    )![0];
    expect(spinnerVariants).not.toMatch(/translate|transform/);
    expect(source).not.toMatch(/translate\(/);
  });

  it("V5 LDG-10 [unit] reduced motion slows the spinner to the reduced token, not to none", () => {
    expect(css).toMatch(
      /prefers-reduced-motion: reduce\)[\s\S]*animation-duration: var\(--dur-spin-reduced\)/,
    );
  });
});

describe("V6 LDG-04 determinate", () => {
  it("V6 LDG-04 [axe][unit] progressbar with value, min, max, valuetext and visible text", async () => {
    const settle = settleDelay();
    const { container } = renderWithProviders(job());
    const bar = screen.getByRole("progressbar", {
      name: "Exporting SBOM for platform-team",
    });
    expect(bar).toHaveAttribute("aria-valuenow", "40");
    expect(bar).toHaveAttribute("aria-valuemin", "0");
    expect(bar).toHaveAttribute("aria-valuemax", "120");
    expect(bar).toHaveAttribute("aria-valuetext", "40 of 120 packages");
    expect(screen.getByText("40 of 120 packages")).toBeVisible();
    settle();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 LDG-04 [unit] value clamps into 0..max", () => {
    renderWithProviders(job({ value: 500 } as object));
    expect(screen.getByRole("progressbar")).toHaveAttribute(
      "aria-valuenow",
      "120",
    );
  });
});

describe("V7 LDG-05 indeterminate", () => {
  it("V7 LDG-05 [unit][axe] renders label and hint, omits aria-valuenow", async () => {
    const settle = settleDelay();
    const { container } = renderWithProviders(
      <LoadingProgress
        variant="indeterminate"
        label="Re-scanning cached packages"
        resultHint="Find the result in Activity."
      />,
    );
    const bar = screen.getByRole("progressbar", {
      name: "Re-scanning cached packages",
    });
    expect(bar).not.toHaveAttribute("aria-valuenow");
    expect(
      screen.getByText("Find the result in Activity."),
    ).toBeInTheDocument();
    expect(container.firstElementChild).toHaveAttribute(
      "data-state",
      "indeterminate",
    );
    settle();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V8 LDG-07 completion announcement", () => {
  it("V8 LDG-07 [unit] announces once, not on rerender", () => {
    const say = vi.fn();
    const { rerender } = render(withAnnounce(say, job()));
    expect(say).not.toHaveBeenCalled();
    const done = job({
      status: "complete",
      completeLabel: "SBOM export ready.",
    } as object);
    rerender(withAnnounce(say, done));
    expect(say).toHaveBeenCalledTimes(1);
    expect(say).toHaveBeenCalledWith("SBOM export ready.", {
      politeness: "polite",
      key: "loading-progress:done",
    });
    rerender(withAnnounce(say, done));
    rerender(
      withAnnounce(say, job({ status: "complete", value: 41 } as object)),
    );
    expect(say).toHaveBeenCalledTimes(1);
  });

  it("V8 LDG-07 [unit] falls back to the Done message; announceCompletion false is silent", () => {
    const say = vi.fn();
    render(withAnnounce(say, job({ status: "complete" } as object)));
    expect(say.mock.calls[0]![0]).toBe("Complete");
    const quiet = vi.fn();
    render(
      withAnnounce(
        quiet,
        job({ status: "complete", announceCompletion: false } as object),
      ),
    );
    expect(quiet).not.toHaveBeenCalled();
  });

  it("V8 LDG-07 [axe] complete shows the check, the label and passes axe", async () => {
    const settle = settleDelay();
    const { container } = renderWithProviders(
      job({
        status: "complete",
        completeLabel: "SBOM export ready.",
        resultHint: "Find it in Activity.",
      } as object),
    );
    expect(screen.getByText("SBOM export ready.")).toBeVisible();
    expect(screen.getByText("Find it in Activity.")).toBeVisible();
    expect(container.firstElementChild).toHaveAttribute(
      "data-state",
      "complete",
    );
    settle();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V9 LDG-07 progress announcements", () => {
  it("V9 LDG-07 [unit] updates at 0, 4, 9 and 10 s announce only at 0 and 10 s", () => {
    vi.useFakeTimers();
    vi.setSystemTime(0);
    const say = vi.fn();
    const at = (n: number) =>
      withAnnounce(
        say,
        job({
          value: n,
          valueText: `${n} of 120 packages`,
          announceProgress: true,
        } as object),
      );
    const { rerender } = render(at(1));
    expect(say).toHaveBeenCalledTimes(1);
    vi.setSystemTime(4000);
    rerender(at(5));
    vi.setSystemTime(9000);
    rerender(at(9));
    expect(say).toHaveBeenCalledTimes(1);
    vi.setSystemTime(LOADING_ANNOUNCE_INTERVAL_MS);
    rerender(at(12));
    expect(say).toHaveBeenCalledTimes(2);
    expect(say.mock.calls[1]![0]).toBe("12 of 120 packages");
  });

  it("V9 LDG-07 [unit] progress is silent by default", () => {
    const say = vi.fn();
    render(withAnnounce(say, job()));
    expect(say).not.toHaveBeenCalled();
  });

  it("V9 LDG-07 [unit] a missing provider throws in development naming it, only when announcing", () => {
    expect(() => render(job())).not.toThrow();
    expect(() => render(job({ announceProgress: true } as object))).toThrow(
      /LiveRegionProvider/,
    );
  });
});

describe("V10 LDG-09 RefreshIndicator", () => {
  const props = {
    updatedAt: "2026-09-29T11:58:00Z",
    now: Date.parse("2026-09-29T12:00:00Z"),
  };
  it("V10 LDG-09 [unit] relative text, time datetime ISO, spinner slot before and after refreshing", () => {
    const { container, rerender } = render(
      <RefreshIndicator refreshing={false} {...props} />,
    );
    expect(screen.getByText("Updated 2 minutes ago")).toBeInTheDocument();
    const time = container.querySelector("time")!;
    expect(time).toHaveAttribute("datetime", "2026-09-29T11:58:00Z");
    expect(time).toHaveAttribute("title", "2026-09-29T11:58:00Z");
    const root = container.firstElementChild!;
    expect(root.querySelector('[data-slot="spinner"]')).not.toBeNull();
    expect(root).not.toHaveAttribute("aria-busy");
    rerender(<RefreshIndicator refreshing {...props} />);
    expect(root.querySelector('[data-slot="spinner"]')).not.toBeNull();
    expect(root).toHaveAttribute("aria-busy", "true");
    expect(root).toHaveAttribute("data-loading", "");
  });

  it("V10 LDG-09 [unit] relative units", () => {
    const text = (updatedAt: string) => {
      const { container, unmount } = render(
        <RefreshIndicator
          refreshing={false}
          {...props}
          updatedAt={updatedAt}
        />,
      );
      const t = container.textContent;
      unmount();
      return t;
    };
    expect(text("2026-09-29T12:00:00Z")).toBe("Updated now");
    expect(text("2026-09-29T11:59:30Z")).toBe("Updated 30 seconds ago");
    expect(text("2026-09-29T09:00:00Z")).toBe("Updated 3 hours ago");
    expect(text("2026-09-27T12:00:00Z")).toBe("Updated 2 days ago");
  });
});

describe("V11 LDG-03 page-level spinner", () => {
  it("V11 LDG-03 [unit] warns for a 20px Spinner directly in main", () => {
    render(
      <main>
        <Spinner size={20} />
      </main>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]![0])).toMatch(/Skeleton/);
  });
  it("V11 LDG-03 [unit] no warning inside a button or at 16px", () => {
    render(
      <main>
        <button type="button">
          <Spinner size={20} />
        </button>
        <Spinner />
      </main>,
    );
    expect(warns).not.toHaveBeenCalled();
  });
});

describe("V12 CC-12 CC-13 CC-14 CC-20", () => {
  it("V12 CC-12 [unit] refs reach the spinner span, the progress div and the refresh span", () => {
    const a = createRef<HTMLSpanElement>();
    const b = createRef<HTMLDivElement>();
    const c = createRef<HTMLSpanElement>();
    renderWithProviders(
      <>
        <Spinner ref={a} />
        {job({ ref: b, announceCompletion: false } as object)}
        <RefreshIndicator
          ref={c}
          refreshing={false}
          updatedAt="2026-09-29T11:58:00Z"
          now={0}
        />
      </>,
    );
    expect(a.current).toBe(document.querySelector('[data-slot="spinner"]'));
    expect(b.current).toBe(
      document.querySelector('[data-slot="loading-progress"]'),
    );
    expect(c.current).toBe(
      document.querySelector('[data-slot="refresh-indicator"]'),
    );
  });

  it("V12 CC-13 CC-14 [unit] className last, style and data-* pass through", () => {
    const { container } = renderWithProviders(
      <>
        <Spinner className="ml-2" style={{ margin: 3 }} data-x="1" />
        {job({ className: "mt-2", "data-x": "2" } as object)}
      </>,
    );
    const [spinner, progress] = [...container.children] as HTMLElement[];
    expect(spinner!.className.endsWith("ml-2")).toBe(true);
    expect(spinner!.style.margin).toBe("3px");
    expect(spinner).toHaveAttribute("data-x", "1");
    expect(progress!.className.endsWith("mt-2")).toBe(true);
    expect(progress).toHaveAttribute("data-x", "2");
    expect(progress).toHaveAttribute("data-variant", "determinate");
    expect(progress).toHaveAttribute("data-state", "loading");
  });
});

describe("V13 CC-36 CC-45", () => {
  it("V13 CC-36 [unit] messages override Done and Updated", () => {
    const say = vi.fn();
    render(
      withAnnounce(
        say,
        <>
          {job({
            status: "complete",
            messages: { doneLabel: "Finished" },
          } as object)}
          <RefreshIndicator
            refreshing={false}
            updatedAt="2026-09-29T11:58:00Z"
            now={Date.parse("2026-09-29T12:00:00Z")}
            messages={{ updatedLabel: (r) => `Refreshed ${r}` }}
          />
        </>,
      ),
    );
    expect(screen.getByText("Finished")).toBeInTheDocument();
    expect(say.mock.calls[0]![0]).toBe("Finished");
    expect(screen.getByText("Refreshed 2 minutes ago")).toBeInTheDocument();
  });

  it("V13 CC-36 [unit] the default copy reads in English", () => {
    const { result } = renderHook(() => useLoadingIndicatorMessages(), {
      wrapper: i18n,
    });
    expect(result.current.doneLabel).toBe("Complete");
    expect(result.current.updatedLabel("now")).toBe("Updated now");
  });

  it("V13 CC-36 [unit] every word comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        {job({
          label: "Fixture job",
          status: "complete",
          announceCompletion: false,
        } as object)}
        <RefreshIndicator
          refreshing={false}
          updatedAt="2026-09-29T11:58:00Z"
          now={Date.parse("2026-09-29T12:00:00Z")}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findByRole("progressbar", { hidden: true });
    expect(
      untranslatedText(container, {
        allow: ["Fixture job", /^2026-09-29T11:58:00Z$/],
      }),
    ).toEqual([]);
  });

  it("V13 CC-45 [axe] spinner with a label and the refresh indicator pass axe", async () => {
    const settle = settleDelay();
    const { container } = renderWithProviders(
      <>
        <Spinner label="Loading upstreams" />
        <RefreshIndicator
          refreshing
          updatedAt="2026-09-29T11:58:00Z"
          now={Date.parse("2026-09-29T12:00:00Z")}
        />
      </>,
    );
    settle();
    expect(await axe(container)).toHaveNoViolations();
  });
});
