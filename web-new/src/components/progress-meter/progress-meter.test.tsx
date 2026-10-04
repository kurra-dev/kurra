import { createRef, type ReactElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  renderHook,
  screen,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { AnnounceContext, type Announce } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders, axe } from "@/test/render";

import {
  ProgressBar,
  QuotaMeter,
  useProgressMessages,
  type QuotaState,
} from "./index";

// The meters read their copy from the catalog, so every render needs the i18n provider.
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
  // V2 [CC-45]: no console.error during any case, including used above limit.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const track = () => screen.getByRole("progressbar");
const root = (c: HTMLElement) =>
  c.querySelector<HTMLElement>(
    '[data-slot="quota-meter"], [data-slot="progress-bar"]',
  )!;
const fillOf = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="progress-fill"]')!;
const quota = (used: number, limit: number | null = 1000) => (
  <QuotaMeter label="Requests" used={used} limit={limit} />
);

function withAnnounce(spy: Announce, ui: ReactNode) {
  return <AnnounceContext.Provider value={spy}>{ui}</AnnounceContext.Provider>;
}

describe("V1 CC-12 to CC-14, CC-20 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the root element", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <QuotaMeter ref={ref} label="Requests" used={1} limit={10} />,
    );
    expect(ref.current).toBe(root(container));
  });
  it("V1 CC-13 [className] className is merged last, style and data-* pass through", () => {
    const { container } = renderWithProviders(
      <QuotaMeter
        label="Requests"
        used={1}
        limit={10}
        className="w-64"
        style={{ color: "red" }}
        data-probe="x"
      />,
    );
    const el = root(container);
    expect(el.className.endsWith("w-64")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el.dataset.probe).toBe("x");
  });
  it("V1 CC-20 [data-state] quota root mirrors ok, warn and over; job root mirrors its state", () => {
    const { container, rerender } = renderWithProviders(quota(10));
    expect(root(container).dataset.state).toBe("ok");
    rerender(quota(850));
    expect(root(container).dataset.state).toBe("warn");
    rerender(quota(1000));
    expect(root(container).dataset.state).toBe("over");
  });
  it("V1 CC-19 [data-state] the Radix track keeps its own data-state", () => {
    const { container } = renderWithProviders(
      <ProgressBar label="Job" value={null} max={1} resultHint="Find it" />,
    );
    expect(root(container).dataset.state).toBe("running");
    expect(track().dataset.state).toBe("indeterminate");
  });
});

describe("V2 CC-36 messages", () => {
  it("V2 CC-36 [messages] overrides replace the default copy", () => {
    renderWithProviders(
      <QuotaMeter
        label="Requests"
        used={90}
        limit={100}
        messages={{ approaching: "Near the cap" }}
      />,
    );
    expect(screen.getByText("Near the cap")).toBeInTheDocument();
    expect(screen.queryByText("Approaching limit")).toBeNull();
  });
  it("V2 CC-45 [console] used above limit never reaches Radix as invalid", () => {
    renderWithProviders(quota(1120));
    expect(errors).not.toHaveBeenCalled();
    expect(track()).toHaveAttribute("aria-valuenow", "1000");
  });
});

describe("V3 PRG-01 value text and percent", () => {
  it("V3 PRG-01 [axe] value text beside the bar in mono, percent in its own span", async () => {
    const { container } = renderWithProviders(
      <QuotaMeter
        label="Bytes served"
        used={42.1}
        limit={50}
        formatValue={(n) => `${n} GB`}
      />,
    );
    const value = container.querySelector('[data-slot="progress-value"]')!;
    expect(value).toHaveTextContent("42.1 GB of 50 GB");
    expect(value.className).toContain("font-mono");
    expect(value.className).toContain("tabular-nums");
    const pct = container.querySelector('[data-slot="progress-percent"]')!;
    expect(pct).toHaveTextContent("84%");
    expect(pct).toHaveAttribute("aria-hidden", "true");
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V3 PRG-13 [visual] units carry a space and the object is named", () => {
    renderWithProviders(
      <ProgressBar
        label="Generating SBOM for nginx:1.27"
        value={40}
        max={120}
        unit="packages"
      />,
    );
    expect(screen.getByText("40 of 120 packages")).toBeInTheDocument();
    expect(screen.getByText("33%")).toBeInTheDocument();
    expect(screen.getByText("Generating SBOM for nginx:1.27")).toBeVisible();
  });
});

describe("V4 PRG-02 progressbar semantics", () => {
  it("V4 PRG-02 [axe] role, min, max, now, valuetext, named by the label", () => {
    renderWithProviders(
      <QuotaMeter label="Tenants" used={5} limit={5} unit="tenants" />,
    );
    const t = track();
    expect(t).toHaveAttribute("aria-valuemin", "0");
    expect(t).toHaveAttribute("aria-valuemax", "5");
    expect(t).toHaveAttribute("aria-valuenow", "5");
    expect(t).toHaveAttribute("aria-valuetext", "5 of 5 tenants, 100 percent");
    expect(t).toHaveAccessibleName("Tenants");
    expect(t).not.toHaveAttribute("tabindex");
  });
  it("V4 PRG-02 [axe] aria-valuetext carries the visible value and percent", () => {
    const { container } = renderWithProviders(quota(840));
    const text = container.querySelector(
      '[data-slot="progress-value"]',
    )!.textContent;
    const pct = container.querySelector(
      '[data-slot="progress-percent"]',
    )!.textContent;
    expect(track().getAttribute("aria-valuetext")).toBe(
      `${text}, ${parseInt(pct ?? "", 10)} percent`,
    );
  });
  it("V4 PRG-02 [axe] indeterminate omits aria-valuenow", () => {
    renderWithProviders(
      <ProgressBar
        label="Syncing the npmjs index"
        value={null}
        max={100}
        resultHint="Find it in Activity when done."
      />,
    );
    expect(track()).not.toHaveAttribute("aria-valuenow");
    expect(track()).toHaveAttribute("aria-valuetext", "In progress");
    expect(screen.getByText("Find it in Activity when done.")).toBeVisible();
  });
  it("V4 PRG-02 [axe] a failed job names the failure in aria-valuetext", () => {
    renderWithProviders(
      <ProgressBar
        label="Syncing"
        value={40}
        max={120}
        unit="packages"
        state="failed"
        failure={{ message: "Failed. pypi.org did not answer." }}
      />,
    );
    expect(track()).toHaveAttribute(
      "aria-valuetext",
      "40 of 120 packages, failed",
    );
  });
});

describe("V5 PRG-03 floor thresholds", () => {
  const cases: [number, QuotaState, number][] = [
    [0, "ok", 0],
    [799, "ok", 79],
    [800, "warn", 80],
    [999, "warn", 99],
    [1000, "over", 100],
    [1120, "over", 112],
  ];
  it.each(cases)(
    "V5 PRG-03 [unit] %i of 1000 is %s and reads %i",
    (used, state, pct) => {
      const { container } = renderWithProviders(quota(used));
      expect(root(container).dataset.state).toBe(state);
      expect(
        container.querySelector('[data-slot="progress-percent"]'),
      ).toHaveTextContent(`${pct}%`);
    },
  );
  it("V5 PRG-03 [unit] 79.9 stays brand, 99.9 stays warn (fractional usage)", () => {
    const { container, rerender } = renderWithProviders(
      <QuotaMeter label="Requests" used={79.9} limit={100} />,
    );
    expect(root(container).dataset.state).toBe("ok");
    rerender(<QuotaMeter label="Requests" used={99.9} limit={100} />);
    expect(root(container).dataset.state).toBe("warn");
  });
  it("V5 PRG-03 [unit] integer-safe: 29 of 100 is 29, not 28", () => {
    const { container } = renderWithProviders(
      <QuotaMeter label="Requests" used={0.29} limit={1} />,
    );
    expect(
      container.querySelector('[data-slot="progress-percent"]'),
    ).toHaveTextContent("29%");
  });
  it("V5 PRG-03 [unit] the fill caps at 100% and the text shows 112%", () => {
    const { container } = renderWithProviders(quota(1120));
    expect(fillOf(container).style.getPropertyValue("--x-p")).toBe("1");
    expect(
      container.querySelector('[data-slot="progress-value"]'),
    ).toHaveTextContent("1,120 of 1,000");
    expect(fillOf(container).className).toContain("bg-verdict-block");
  });
  it("V5 PRG-03 [unit] fill colors: brand, quarantine, block", () => {
    const { container, rerender } = renderWithProviders(quota(100));
    expect(fillOf(container).className).toContain("bg-brand");
    rerender(quota(900));
    expect(fillOf(container).className).toContain("bg-verdict-quarantine");
    rerender(quota(1000));
    expect(fillOf(container).className).toContain("bg-verdict-block");
  });
});

describe("V6 PRG-04 glyph and status text", () => {
  it("V6 PRG-04 [unit] below 80 has no glyph and no status text", () => {
    const { container } = renderWithProviders(quota(100));
    const status = container.querySelector('[data-slot="progress-status"]')!;
    expect(status).toBeEmptyDOMElement();
  });
  it("V6 PRG-04 [unit] 80 to 99 shows the warning triangle and Approaching limit", () => {
    const { container } = renderWithProviders(quota(840));
    const status = container.querySelector('[data-slot="progress-status"]')!;
    expect(status).toHaveTextContent("Approaching limit");
    const glyph = status.querySelector("svg")!;
    expect(glyph).toHaveAttribute("aria-hidden", "true");
    expect(glyph.getAttribute("class")).toContain("lucide-triangle-alert");
  });
  it("V6 PRG-04 [unit] 100 and over show the octagon and Limit reached, never a verdict glyph", () => {
    const { container } = renderWithProviders(quota(1120));
    const status = container.querySelector('[data-slot="progress-status"]')!;
    expect(status).toHaveTextContent("Limit reached");
    const glyph = status.querySelector("svg")!;
    expect(glyph.getAttribute("class")).toContain("lucide-octagon-alert");
    expect(glyph).toHaveAttribute("aria-hidden", "true");
    expect(container.innerHTML).not.toMatch(
      /lucide-circle-check|lucide-square-pause|lucide-circle-slash|lucide-circle-dashed/,
    );
  });
});

describe("V7 PRG-06 announcements", () => {
  it("V7 PRG-06 [unit] 79 to 83 announces once with the percent; 83 to 90 nothing", () => {
    const say = vi.fn();
    const { rerender } = render(withAnnounce(say, quota(790)));
    expect(say).not.toHaveBeenCalled();
    rerender(withAnnounce(say, quota(830)));
    expect(say).toHaveBeenCalledTimes(1);
    expect(say).toHaveBeenCalledWith("Requests at 83 percent of the limit", {
      politeness: "polite",
    });
    rerender(withAnnounce(say, quota(900)));
    expect(say).toHaveBeenCalledTimes(1);
  });
  it("V7 PRG-06 [unit] 100 announces once; at most one per 10s (the second waits)", () => {
    vi.useFakeTimers();
    const say = vi.fn();
    const { rerender } = render(withAnnounce(say, quota(790)));
    rerender(withAnnounce(say, quota(830)));
    expect(say).toHaveBeenCalledTimes(1);
    rerender(withAnnounce(say, quota(1000)));
    expect(say).toHaveBeenCalledTimes(1);
    act(() => void vi.advanceTimersByTime(9_999));
    expect(say).toHaveBeenCalledTimes(1);
    act(() => void vi.advanceTimersByTime(1));
    expect(say).toHaveBeenCalledTimes(2);
    expect(say).toHaveBeenLastCalledWith("Limit reached for Requests", {
      politeness: "polite",
    });
    rerender(withAnnounce(say, quota(1200)));
    act(() => void vi.advanceTimersByTime(20_000));
    expect(say).toHaveBeenCalledTimes(2);
  });
  it("V7 PRG-06 [unit] a crossing re-arms after usage drops below it (owner decision)", () => {
    vi.useFakeTimers();
    const say = vi.fn();
    const { rerender } = render(withAnnounce(say, quota(790)));
    rerender(withAnnounce(say, quota(830)));
    expect(say).toHaveBeenCalledTimes(1);
    rerender(withAnnounce(say, quota(700)));
    act(() => void vi.advanceTimersByTime(10_000));
    rerender(withAnnounce(say, quota(850)));
    expect(say).toHaveBeenCalledTimes(2);
    expect(say).toHaveBeenLastCalledWith(
      "Requests at 85 percent of the limit",
      {
        politeness: "polite",
      },
    );
  });
  it("V7 PRG-06 [unit] mounting above a threshold announces nothing", () => {
    const say = vi.fn();
    render(withAnnounce(say, quota(950)));
    expect(say).not.toHaveBeenCalled();
  });
  it("V7 PRG-06 [unit] a job announces start, done and failed only", () => {
    const say = vi.fn();
    const job = (state: "running" | "done" | "failed", value: number) =>
      state === "done" ? (
        <ProgressBar
          label="Generating SBOM"
          value={value}
          max={120}
          state="done"
          doneMessage="Done. Find it in Activity."
        />
      ) : state === "failed" ? (
        <ProgressBar
          label="Generating SBOM"
          value={value}
          max={120}
          state="failed"
          failure={{ message: "Failed." }}
        />
      ) : (
        <ProgressBar label="Generating SBOM" value={value} max={120} />
      );
    const { rerender } = render(withAnnounce(say, job("running", 0)));
    expect(say).toHaveBeenCalledTimes(1);
    expect(say).toHaveBeenLastCalledWith("Generating SBOM started", {
      politeness: "polite",
    });
    rerender(withAnnounce(say, job("running", 60)));
    rerender(withAnnounce(say, job("running", 61)));
    expect(say).toHaveBeenCalledTimes(1);
    rerender(withAnnounce(say, job("done", 120)));
    expect(say).toHaveBeenLastCalledWith("Generating SBOM complete", {
      politeness: "polite",
    });
    rerender(withAnnounce(say, job("failed", 60)));
    expect(say).toHaveBeenLastCalledWith("Generating SBOM failed", {
      politeness: "polite",
    });
    expect(say).toHaveBeenCalledTimes(3);
  });
});

describe("V8 PRG-07, PRG-08 indeterminate and unlimited", () => {
  it("V8 PRG-07 [unit] value null requires resultHint (type)", () => {
    // Never called: the directive is checked by tsc.
    const typeOnly = () => (
      // @ts-expect-error resultHint is required when value is null
      <ProgressBar label="Sync" value={null} max={1} />
    );
    expect(typeOnly).toBeTypeOf("function");
  });
  it("V8 PRG-08 [unit] limit null shows No limit and no track", () => {
    renderWithProviders(quota(1_040_000, null));
    expect(screen.getByText("No limit")).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });
  it("V8 PRG-08 [unit] a Tenants meter reads 5 of 5 tenants", () => {
    renderWithProviders(
      <QuotaMeter label="Tenants" used={5} limit={5} unit="tenants" />,
    );
    expect(screen.getByText("5 of 5 tenants")).toBeInTheDocument();
  });
  it("V8 PRG-08 [unit] a running or done job never takes a verdict color; failed does", () => {
    const { container, rerender } = renderWithProviders(
      <ProgressBar label="Job" value={40} max={120} />,
    );
    expect(fillOf(container).className).toContain("bg-(--progress-fill)");
    expect(fillOf(container).className).not.toContain("verdict");
    rerender(
      <ProgressBar
        label="Job"
        value={120}
        max={120}
        state="done"
        doneMessage="Done. Find it in Activity."
      />,
    );
    expect(fillOf(container).className).not.toContain("verdict");
    rerender(
      <ProgressBar
        label="Job"
        value={40}
        max={120}
        state="failed"
        failure={{ message: "Failed. npmjs did not answer." }}
      />,
    );
    expect(fillOf(container).className).toContain("bg-verdict-block");
  });
  it("V8 PRG-07 [unit] done shows a check glyph and doneMessage; failed shows Retry that calls onRetry", async () => {
    const onRetry = vi.fn();
    const user = userEvent.setup();
    const { container, rerender } = renderWithProviders(
      <ProgressBar
        label="Job"
        value={120}
        max={120}
        state="done"
        doneMessage="Done. Find it in Activity."
      />,
    );
    const status = container.querySelector('[data-slot="progress-status"]')!;
    expect(status).toHaveTextContent("Done. Find it in Activity.");
    expect(status.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    rerender(
      <ProgressBar
        label="Job"
        value={40}
        max={120}
        state="failed"
        failure={{ message: "Failed. npmjs did not answer.", onRetry }}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe("V9 PRG-09 onThresholdChange", () => {
  it("V9 PRG-09 [unit] fires on change only, never on mount", () => {
    const spy = vi.fn();
    const ui = (used: number) => (
      <QuotaMeter
        label="Requests"
        used={used}
        limit={1000}
        onThresholdChange={spy}
      />
    );
    const { rerender } = renderWithProviders(ui(1000));
    expect(spy).not.toHaveBeenCalled();
    rerender(ui(1100));
    expect(spy).not.toHaveBeenCalled();
    rerender(ui(500));
    expect(spy).toHaveBeenCalledWith("ok");
    rerender(ui(850));
    expect(spy).toHaveBeenLastCalledWith("warn");
    rerender(ui(1000));
    expect(spy).toHaveBeenLastCalledWith("over");
    expect(spy).toHaveBeenCalledTimes(3);
  });
});

describe("V10 PRG-11, PRG-12 motion", () => {
  it("V10 PRG-11 [unit] the first render has no transition; a later change animates transform only", () => {
    const { container, rerender } = renderWithProviders(quota(100));
    // Effects have run, so the class is on after mount; the first paint had none (state starts false).
    rerender(quota(400));
    const cls = fillOf(container).className;
    expect(cls).toContain("transition-transform");
    expect(cls).toContain("duration-slow");
    expect(cls).not.toMatch(/transition-(all|\[)|transition-width/);
    expect(fillOf(container).style.getPropertyValue("--x-p")).toBe("0.4");
  });
  it("V10 PRG-11 [unit] the initial markup (before effects) carries no transition class", () => {
    const html = (() => {
      // renderToString runs no effects, so it is the first-paint markup.
      return import("react-dom/server");
    })();
    return html.then(({ renderToString }) => {
      const out = renderToString(
        <I18nProvider syncDocument={false}>
          <AnnounceContext.Provider value={() => {}}>
            {quota(400)}
          </AnnounceContext.Provider>
        </I18nProvider>,
      );
      expect(out).not.toContain("transition-transform");
    });
  });
  it("V10 PRG-12 [unit] the indeterminate fill has the moving segment and the reduced-motion stripes", () => {
    const { container } = renderWithProviders(
      <ProgressBar label="Sync" value={null} max={1} resultHint="Activity" />,
    );
    const cls = fillOf(container).className;
    expect(cls).toContain("animate-[progress-meter-slide");
    expect(cls).toContain("motion-reduce:animate-none");
    expect(cls).toContain("motion-reduce:w-full");
    expect(cls).toContain("repeating-linear-gradient");
    expect(cls).not.toMatch(/(^| )(w|h)-\[?[0-9]+px/);
  });
});

describe("V11 PRG-10 misuse warnings", () => {
  it("V11 PRG-10 [unit] inside a stat tile or a toast warns", () => {
    renderWithProviders(<div data-slot="stat-tile">{quota(10)}</div>);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("Stat tile"));
  });
  it("V11 PRG-10 [unit] a seventh meter in a panel warns; six do not", () => {
    const meters = (n: number) => (
      <div data-slot="panel">
        {Array.from({ length: n }, (_, i) => (
          <QuotaMeter key={i} label={`Meter ${i}`} used={1} limit={10} />
        ))}
      </div>
    );
    const { unmount } = renderWithProviders(meters(6));
    expect(warns).not.toHaveBeenCalled();
    unmount();
    renderWithProviders(meters(7));
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("at most 6"));
  });
});

describe("V12 PRG-14 loading", () => {
  it("V12 PRG-14 [unit] loading shows the slot or a bare bar, never a 0% fill or a progressbar", () => {
    const { container, rerender } = renderWithProviders(
      <QuotaMeter label="Requests" used={0} limit={100} status="loading" />,
    );
    const el = root(container);
    expect(el).toHaveAttribute("data-loading");
    expect(el).toHaveAttribute("aria-busy", "true");
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(container.querySelector('[data-slot="progress-fill"]')).toBeNull();
    expect(
      container.querySelector('[data-slot="progress-status"]'),
    ).not.toBeNull();
    rerender(
      <QuotaMeter
        label="Requests"
        used={0}
        limit={100}
        status="loading"
        loading={<i data-testid="slot" />}
      />,
    );
    expect(screen.getByTestId("slot")).toBeInTheDocument();
  });
});

describe("CC-45 further cases", () => {
  it("default messages are the contract copy", () => {
    const { result } = renderHook(() => useProgressMessages(), {
      wrapper: i18n,
    });
    const m = result.current;
    expect(m.valueText("42.1 GB", "50 GB")).toBe("42.1 GB of 50 GB");
    expect(m.valueText("5", "5", "tenants")).toBe("5 of 5 tenants");
    expect(m.quotaAnnouncement("Requests", 83)).toBe(
      "Requests at 83 percent of the limit",
    );
    expect(m.quotaReachedAnnouncement("Requests")).toBe(
      "Limit reached for Requests",
    );
    expect(m.percentLabel(84)).toBe("84%");
    expect(m.spokenFailed()).toBe("Failed");
  });
  it("CC-36 every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        {quota(850)}
        {quota(1120)}
        {quota(1, null)}
        <ProgressBar label="Fixture job" value={5} max={10} unit="files" />
        <ProgressBar
          label="Fixture failure"
          value={5}
          max={10}
          state="failed"
          failure={{ message: "Fixture reason.", onRetry: () => {} }}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("progressbar");
    expect(
      untranslatedText(container, {
        allow: [
          "Requests",
          "Fixture job",
          "Fixture failure",
          "Fixture reason.",
          "files",
        ],
      }),
    ).toEqual([]);
  });
  it("axe is clean in every state", async () => {
    const ui = (
      <>
        {quota(10)}
        {quota(850)}
        {quota(1120)}
        {quota(1, null)}
        <ProgressBar label="Sync" value={null} max={1} resultHint="Activity" />
        <ProgressBar
          label="Job"
          value={5}
          max={10}
          state="failed"
          failure={{ message: "Failed.", onRetry: () => {} }}
        />
        <QuotaMeter label="Loading" used={0} limit={1} status="loading" />
      </>
    );
    const { container } = renderWithProviders(ui);
    expect(await axe(container)).toHaveNoViolations();
  });
  it("a negative usage or a zero limit does not throw", () => {
    renderWithProviders(
      <>
        <QuotaMeter label="A" used={-5} limit={10} />
        <QuotaMeter label="B" used={0} limit={0} />
      </>,
    );
    expect(screen.getAllByRole("progressbar")).toHaveLength(2);
  });
});
