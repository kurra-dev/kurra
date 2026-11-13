import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render as rtlRender, screen } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { formatUtcTimestamp } from "@/hooks";
import { I18nProvider } from "@/lib/i18n";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { StatStrip, StatTile } from "./index";
import { SparkStandIn } from "./stat-tile.spark";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

// For a second render in a test that already mounted the shared providers: the locale only.
const render = (ui: React.ReactElement) =>
  rtlRender(ui, { wrapper: I18nProvider });
const P = "vs previous 7 days";
const tile = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="stat-tile"]')!;
const slot = (c: HTMLElement, name: string) =>
  c.querySelector<HTMLElement>(`[data-slot="${name}"]`);

describe("V1 CC-12 to CC-14, CC-20 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the tile root", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <StatTile ref={ref} label="Requests" value={1} />,
    );
    expect(ref.current).toBe(tile(container));
  });
  it("V1 CC-13 [className] className is merged last; style and data-* pass through; data-variant mirrors", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Requests"
        value={1}
        variant="plain"
        className="w-64"
        style={{ color: "red" }}
        data-probe="x"
      />,
    );
    const el = tile(container);
    expect(el.className.endsWith("w-64")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el.dataset.probe).toBe("x");
    expect(el.dataset.variant).toBe("plain");
  });
  it("V1 CC-20 [role] the tile is a group named by its label", () => {
    renderWithProviders(<StatTile label="Cache hit rate" value={94.1} />);
    expect(
      screen.getByRole("group", { name: "Cache hit rate" }),
    ).toBeInTheDocument();
  });
  it("V1 the strip forwards ref and native props and declares the named container", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <StatStrip ref={ref} aria-label="Last 7 days" className="mt-2">
        <StatTile label="Requests" value={1} />
      </StatStrip>,
    );
    expect(ref.current).toBe(slot(container, "stat-strip"));
    expect(ref.current?.className).toContain("@container/x-stat-strip");
    expect(ref.current?.className.endsWith("mt-2")).toBe(true);
  });
});

describe("V2 CC-15 asChild", () => {
  it("V2 STT-08 [axe] a linked tile keeps one a, named by its content (label, value, delta)", async () => {
    const { container } = renderWithProviders(
      <StatTile label="Blocked" value={37} verdict="blocked" asChild>
        <a href="/compliance/governance" />
      </StatTile>,
    );
    const link = screen.getByRole("link", { name: "Blocked 37" });
    expect(container.querySelectorAll("a")).toHaveLength(1);
    expect(link).toHaveAttribute("href", "/compliance/governance");
    expect(link).toHaveAttribute("data-slot", "stat-tile");
    expect(screen.queryByRole("group")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V2 CC-12 asChild forwards the ref to the link", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <StatTile ref={ref} label="Blocked" value={37} asChild>
        <a href="#x" />
      </StatTile>,
    );
    expect(ref.current?.tagName).toBe("A");
  });
});

describe("V3 CC-36, CC-45 messages", () => {
  it("V3 CC-36 messages override every default string; no console.error", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Requests"
        value={5}
        delta={{ value: 2, unit: "percent", period: P }}
        updatedAt={new Date(Date.now() - 120_000).toISOString()}
        messages={{
          deltaLabel: ({ direction, value }) => `${direction}: ${value}`,
          updated: (rel) => `Aktualisiert ${rel}`,
          ago: (n, unit) => `vor ${n}${unit}`,
        }}
      />,
    );
    expect(container.querySelector(".sr-only")).toHaveTextContent("up: 2.0");
    expect(container).toHaveTextContent("Aktualisiert vor 2m");
  });
  it("V3 CC-36 the error copy and Retry label come from messages", () => {
    renderWithProviders(
      <StatTile
        label="Requests"
        value={null}
        status="error"
        error={{ onRetry: () => undefined }}
        messages={{ errorMessage: "Nicht geladen", retryLabel: "Erneut" }}
      />,
    );
    expect(screen.getByText("Nicht geladen")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Erneut" })).toBeInTheDocument();
  });
});

describe("V4 STT-01 [unit] compact, percent and bytes", () => {
  it("V4 STT-01 compact 1204311 shows 1.2M and the tooltip shows the exact value", async () => {
    const { user } = renderWithProviders(
      <StatTile label="Requests" value={1204311} compact />,
    );
    const value = screen.getByText("1.2M");
    await user.hover(value);
    expect(
      await screen.findByRole("tooltip", {}, { timeout: 2000 }),
    ).toHaveTextContent("1,204,311");
  });
  it("V4 STT-01 counts show separators; percent one decimal; bytes binary units with a space", () => {
    const { rerender } = renderWithProviders(
      <StatTile label="Requests" value={1204311} />,
    );
    expect(screen.getByText("1,204,311")).toBeInTheDocument();
    rerender(<StatTile label="Cache hit rate" value={94.1} format="percent" />);
    expect(screen.getByText("94.1%")).toBeInTheDocument();
    rerender(<StatTile label="Bytes served" value={94} format="percent" />);
    expect(screen.getByText("94.0%")).toBeInTheDocument();
    rerender(
      <StatTile label="Bytes served" value={45200000000} format="bytes" />,
    );
    expect(screen.getByText("42.1 GB")).toBeInTheDocument();
    rerender(<StatTile label="Bytes served" value={512} format="bytes" />);
    expect(screen.getByText("512 B")).toBeInTheDocument();
  });
  it("V4 a unit renders after the count", () => {
    renderWithProviders(
      <StatTile label="Requests" value={12} unit="requests" />,
    );
    expect(screen.getByText("requests")).toBeInTheDocument();
  });
});

describe("V5 STT-05 [unit] no data and zero", () => {
  it("V5 STT-05 null shows the en dash, never N/A", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Requests"
        value={null}
        delta={{ value: 4, unit: "percent", period: P }}
        note="No requests in this period"
      />,
    );
    expect(slot(container, "stat-tile-value")).toHaveTextContent("–");
    expect(container).not.toHaveTextContent(/N\/A/i);
    expect(container).toHaveTextContent("No requests in this period");
    expect(container).not.toHaveTextContent(P);
  });
  it("V5 STT-05 0 shows 0 and hides the delta, keeping the row", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Blocked"
        value={0}
        delta={{ value: 3, unit: "count", period: P }}
      />,
    );
    expect(slot(container, "stat-tile-value")).toHaveTextContent(/^0$/);
    expect(container).not.toHaveTextContent(P);
    expect(slot(container, "stat-tile-delta")).not.toBeNull();
  });
});

describe("V6 STT-02 [axe] delta", () => {
  it("V6 STT-02 shows glyph, sign, number and period; the hidden phrase carries the meaning", async () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Requests"
        value={1204311}
        delta={{ value: 4.2, unit: "percent", period: P }}
      />,
    );
    const delta = slot(container, "stat-tile-delta")!;
    expect(delta.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(delta).toHaveTextContent("+4.2%");
    expect(delta).toHaveTextContent(P);
    expect(delta.querySelector(".sr-only")).toHaveTextContent(
      "Up 4.2 percent versus previous 7 days",
    );
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V6 STT-02 down, points and count deltas; a zero delta shows the number and no arrow", () => {
    const { container, rerender } = renderWithProviders(
      <StatTile
        label="Blocked"
        value={37}
        delta={{ value: -3, unit: "count", period: P }}
      />,
    );
    const delta = () => slot(container, "stat-tile-delta")!;
    expect(delta()).toHaveTextContent("-3");
    expect(delta().querySelector(".sr-only")).toHaveTextContent(
      "Down 3 versus previous 7 days",
    );
    rerender(
      <StatTile
        label="Cache hit rate"
        value={94.1}
        format="percent"
        delta={{ value: 0.6, unit: "points", period: P }}
      />,
    );
    expect(delta()).toHaveTextContent("+0.6 points");
    rerender(
      <StatTile
        label="Requests"
        value={5}
        delta={{ value: 0, unit: "percent", period: P }}
      />,
    );
    expect(delta().querySelector("svg")).toBeNull();
    expect(delta()).toHaveTextContent("0.0%");
    expect(delta()).toHaveTextContent(P);
  });
});

describe("V7 STT-03 [lint] no verdict or brand color on value or delta", () => {
  it("V7 STT-03 value and delta carry no verdict or brand class; only the glyph does", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Blocked"
        value={37}
        verdict="blocked"
        delta={{ value: -3, unit: "count", period: P }}
      />,
    );
    const banned = /(verdict|brand)/;
    for (const name of ["stat-tile-value", "stat-tile-delta"]) {
      const el = slot(container, name)!;
      for (const node of [el, ...el.querySelectorAll<HTMLElement>("*")]) {
        expect(node.getAttribute("class") ?? "").not.toMatch(banned);
      }
    }
    expect(
      slot(container, "stat-tile-label")!.querySelector("span")!.className,
    ).toContain("text-verdict-block");
  });
});

describe("V8 part 6 [unit] stale", () => {
  it("V8 updatedAt shows Updated 4 minutes ago (fake time) and the absolute time in a tooltip", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-09-29T10:14:07Z"));
    const at = "2026-09-29T10:10:02Z";
    const { user, container } = renderWithProviders(
      <StatTile label="Blocked" value={0} updatedAt={at} />,
    );
    const updated = slot(container, "stat-tile-updated")!;
    expect(updated).toHaveTextContent("Updated 4 minutes ago");
    await user.hover(updated);
    expect(
      await screen.findByRole("tooltip", {}, { timeout: 2000 }),
    ).toHaveTextContent(formatUtcTimestamp(at));
  });
  it("V8 hours, days and just now", () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-09-29T10:00:00Z"));
    const { container, rerender } = renderWithProviders(
      <StatTile label="B" value={0} updatedAt="2026-09-29T09:59:40Z" />,
    );
    expect(container).toHaveTextContent("Updated just now");
    rerender(<StatTile label="B" value={0} updatedAt="2026-09-29T07:00:00Z" />);
    expect(container).toHaveTextContent("Updated 3 hours ago");
    rerender(<StatTile label="B" value={0} updatedAt="2026-09-27T10:00:00Z" />);
    expect(container).toHaveTextContent("Updated 2 days ago");
  });
});

describe("G-22 G-43 no hover-only information", () => {
  it("the exact value is in the text (visually hidden) and the tile name; updated is a time element", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="Requests"
        value={1204311}
        compact
        updatedAt="2026-09-29T10:10:02Z"
      />,
    );
    expect(
      slot(container, "stat-tile-value")!.querySelector(".sr-only"),
    ).toHaveTextContent("1,204,311");
    expect(container.querySelector("time")).toHaveAttribute(
      "datetime",
      "2026-09-29T10:10:02Z",
    );
  });
  it("updatedAt re-ticks every minute with fake timers and announces nothing", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-09-29T10:14:07Z"));
    const { container } = renderWithProviders(
      <StatTile label="B" value={0} updatedAt="2026-09-29T10:10:02Z" />,
    );
    expect(container).toHaveTextContent("Updated 4 minutes ago");
    act(() => void vi.advanceTimersByTime(60_000));
    expect(container).toHaveTextContent("Updated 5 minutes ago");
    act(() => void vi.advanceTimersByTime(60 * 60_000));
    expect(container).toHaveTextContent("Updated 1 hour ago");
    expect(
      document.querySelector("[data-slot=live-region-polite]"),
    ).toBeEmptyDOMElement();
  });
});

describe("V9 STT-07 [unit] loading and error", () => {
  it("V9 STT-07 loading shows the skeleton after 300ms and holds it 500ms; the box is reserved throughout", () => {
    vi.useFakeTimers();
    const { container, rerender } = renderWithProviders(
      <StatTile label="Requests" value={null} status="loading" />,
    );
    const bars = () => container.querySelectorAll('[data-slot="skeleton"]');
    expect(tile(container)).toHaveAttribute("aria-busy", "true");
    expect(tile(container)).toHaveAttribute("data-loading");
    expect(
      container.querySelector('[class*="min-h-(--x-stat-rows)"]'),
    ).not.toBeNull();
    expect(bars()).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(299));
    expect(bars()).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(1));
    expect(bars()).toHaveLength(3);
    expect(container).not.toHaveTextContent("–");
    rerender(<StatTile label="Requests" value={5} status="ready" />);
    act(() => void vi.advanceTimersByTime(499));
    expect(bars()).toHaveLength(3);
    act(() => void vi.advanceTimersByTime(1));
    expect(bars()).toHaveLength(0);
    expect(tile(container)).not.toHaveAttribute("aria-busy");
    expect(container).toHaveTextContent("5");
  });
  it("V9 the sparkline variant adds a fourth bar, the plain variant drops the delta bar", () => {
    vi.useFakeTimers();
    const { container, rerender } = renderWithProviders(
      <StatTile label="R" value={null} status="loading" variant="sparkline" />,
    );
    act(() => void vi.advanceTimersByTime(300));
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      4,
    );
    rerender(
      <StatTile label="R" value={null} status="loading" variant="plain" />,
    );
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      2,
    );
  });
  it("V9 error shows the en dash, the message and a Retry that calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <StatTile
        label="Requests"
        value={null}
        status="error"
        error={{ onRetry }}
      />,
    );
    expect(screen.getByText("Couldn't load this value")).toBeInTheDocument();
    expect(screen.getByText("–")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
  it("V9 CC-36 every word and accessible name comes from the catalog", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-09-29T10:14:07Z"));
    const { container } = renderWithProviders(
      <>
        <StatTile
          label="Requests"
          value={1204311}
          compact
          delta={{ value: 0.6, unit: "points", period: P }}
          updatedAt="2026-09-29T10:10:02Z"
        />
        <StatTile
          label="Errors"
          value={null}
          status="error"
          error={{ onRetry: () => undefined }}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("group");
    expect(
      untranslatedText(container, { allow: ["Requests", "Errors", P] }),
    ).toEqual([]);
  });
  it("V9 an error can carry its own message", () => {
    renderWithProviders(
      <StatTile
        label="Requests"
        value={null}
        status="error"
        error={{ message: "Metrics are offline" }}
      />,
    );
    expect(screen.getByText("Metrics are offline")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
  it("V9 STT-07 the delta row is reserved for delta and sparkline variants and absent for plain", () => {
    const { container, rerender } = renderWithProviders(
      <StatTile label="R" value={1} />,
    );
    expect(slot(container, "stat-tile-delta")).not.toBeNull();
    rerender(<StatTile label="R" value={1} variant="plain" />);
    expect(slot(container, "stat-tile-delta")).toBeNull();
  });
});

describe("V10 STT-06 [axe] sparkline slot", () => {
  it("V10 a sparkline slot without role img warns; with role img it does not", async () => {
    const { container, rerender } = renderWithProviders(
      <StatTile label="R" value={1} variant="sparkline" sparkline={<svg />} />,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("STT-06");
    warns.mockClear();
    resetWarnOnce();
    rerender(
      <StatTile
        label="R"
        value={1}
        variant="sparkline"
        sparkline={<SparkStandIn kind="requests" />}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
    expect(screen.getByRole("img")).toHaveAccessibleName(/7 day trend/);
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V10 the sparkline row is hidden at compact density (E-02)", () => {
    const { container } = renderWithProviders(
      <StatTile
        label="R"
        value={1}
        variant="sparkline"
        sparkline={<SparkStandIn kind="requests" />}
      />,
    );
    expect(slot(container, "stat-tile-sparkline")!.className).toContain(
      "compact:hidden",
    );
  });
});

describe("V11 STT-08 [axe][keyboard] focus", () => {
  it("V11 STT-08 a linked tile is a Tab stop; a plain tile is not", async () => {
    const { user } = renderWithProviders(
      <StatStrip>
        <StatTile label="Requests" value={1} />
        <StatTile label="Blocked" value={37} asChild>
          <a href="/compliance/governance" />
        </StatTile>
        <StatTile label="Quarantined" value={5} />
      </StatStrip>,
    );
    await user.tab();
    expect(screen.getByRole("link", { name: "Blocked 37" })).toHaveFocus();
    await user.tab();
    expect(document.body).toHaveFocus();
    for (const g of screen.getAllByRole("group")) {
      expect(g).not.toHaveAttribute("tabindex");
    }
  });
});

describe("V12 STT-04 [unit] strip", () => {
  it("V12 STT-04 more than 4 tiles in a strip warns once", () => {
    renderWithProviders(
      <StatStrip>
        {[1, 2, 3, 4, 5].map((n) => (
          <StatTile key={n} label={`T${n}`} value={n} />
        ))}
      </StatStrip>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("STT-04");
  });
  it("V12 four tiles do not warn; a tile inside a table warns", () => {
    renderWithProviders(
      <StatStrip>
        {[1, 2, 3, 4].map((n) => (
          <StatTile key={n} label={`T${n}`} value={n} />
        ))}
      </StatStrip>,
    );
    expect(warns).not.toHaveBeenCalled();
    render(
      <table>
        <tbody>
          <tr>
            <td>
              <StatTile label="In table" value={1} />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
  });
});

describe("Live flash (G-11 amendment, G-32)", () => {
  it("a live value change flashes; a first render, a static tile and reduced motion do not", () => {
    const { container, rerender } = renderWithProviders(
      <StatTile label="R" value={1} live />,
    );
    expect(tile(container)).not.toHaveAttribute("data-flash");
    rerender(<StatTile label="R" value={2} live />);
    expect(tile(container)).toHaveAttribute("data-flash", "a");
    rerender(<StatTile label="R" value={3} live />);
    expect(tile(container)).toHaveAttribute("data-flash", "b");
    rerender(<StatTile label="R" value={3} live />);
    expect(tile(container)).toHaveAttribute("data-flash", "b");

    const s = render(<StatTile label="S" value={1} />);
    s.rerender(<StatTile label="S" value={2} />);
    expect(tile(s.container)).not.toHaveAttribute("data-flash");

    const mm = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const r = render(<StatTile label="M" value={1} live />);
    r.rerender(<StatTile label="M" value={2} live />);
    expect(tile(r.container)).not.toHaveAttribute("data-flash");
    mm.restore();
  });
});

describe("axe", () => {
  it("every state has no axe violations", async () => {
    const { container } = renderWithProviders(
      <StatStrip aria-label="Last 7 days">
        <StatTile
          label="Requests"
          value={1204311}
          compact
          variant="sparkline"
          delta={{ value: 4.2, unit: "percent", period: P }}
          sparkline={<SparkStandIn kind="requests" />}
          updatedAt={new Date(Date.now() - 240_000).toISOString()}
        />
        <StatTile label="Requests" value={null} note="No requests" />
        <StatTile
          label="Requests"
          value={null}
          status="error"
          error={{ onRetry: () => undefined }}
        />
        <StatTile label="Blocked" value={37} verdict="blocked" asChild>
          <a href="/x" />
        </StatTile>
      </StatStrip>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
