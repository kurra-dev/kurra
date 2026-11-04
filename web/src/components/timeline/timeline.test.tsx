import { createRef, useState } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";
import { act, screen, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Timeline, type TimelineEvent } from "./index";
import { NOW, specimenEvents } from "./timeline.states";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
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

const NAME = "Decision changes for lodash-es";
const root = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="timeline"]')!;
const events = (c: HTMLElement) => [
  ...c.querySelectorAll<HTMLElement>('[data-slot="timeline-event"]'),
];

function Basic(props: Partial<React.ComponentProps<typeof Timeline>>) {
  return (
    <Timeline
      aria-label={NAME}
      events={specimenEvents}
      now={NOW}
      {...(props as object)}
    />
  );
}

const neutral = (id: string, time: string): TimelineEvent => ({
  id,
  time,
  actor: { kind: "person", name: "Ana Ruiz" },
  verb: "created",
  object: "tenant platform-team",
});

describe("V1 CC-12 to CC-14 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the root", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(<Basic ref={ref} />);
    expect(ref.current).toBe(root(container));
  });
  it("V1 CC-13 [className] className last, style and data-* pass through, aria-label names the list", () => {
    const { container } = renderWithProviders(
      <Basic className="w-64" style={{ color: "red" }} data-probe="x" />,
    );
    const el = root(container);
    expect(el.className.endsWith("w-64")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el.dataset.probe).toBe("x");
    expect(screen.getByRole("list", { name: NAME })).toBeInTheDocument();
    expect(el).not.toHaveAttribute("aria-label");
  });
  it("V1 CC-14 [aria-labelledby] a reference names the list", () => {
    renderWithProviders(
      <>
        <span id="h">Activity</span>
        <Timeline aria-labelledby="h" events={specimenEvents} now={NOW} />
      </>,
    );
    expect(screen.getByRole("list", { name: "Activity" })).toBeInTheDocument();
  });
});

describe("V2 CC-22, CC-36, CC-45 state, messages, console", () => {
  it("V2 CC-22 [controlled] expanded is controlled, and onExpandedChange fires with ids", async () => {
    const onChange = vi.fn();
    function Host() {
      const [ids, setIds] = useState<readonly string[]>(["2"]);
      return (
        <Basic
          expanded={ids}
          onExpandedChange={(next) => {
            onChange(next);
            setIds(next);
          }}
        />
      );
    }
    const { user } = renderWithProviders(<Host />);
    const buttons = screen.getAllByRole("button", { name: "Details" });
    expect(buttons[0]).toHaveAttribute("aria-expanded", "true");
    await user.click(buttons[1]!);
    expect(onChange).toHaveBeenCalledWith(["2", "3"]);
    expect(buttons[1]).toHaveAttribute("aria-expanded", "true");
    await user.click(buttons[0]!);
    expect(onChange).toHaveBeenLastCalledWith(["3"]);
    expect(buttons[0]).toHaveAttribute("aria-expanded", "false");
  });
  it("V2 CC-22 [controlled] a parent that ignores the change keeps the panel as given", async () => {
    const { user } = renderWithProviders(<Basic expanded={["2"]} />);
    const buttons = screen.getAllByRole("button", { name: "Details" });
    await user.click(buttons[1]!);
    expect(buttons[1]).toHaveAttribute("aria-expanded", "false");
  });
  it("V2 CC-22 [uncontrolled] defaultExpanded opens, toggling works and data-state mirrors", async () => {
    const onChange = vi.fn();
    const { container, user } = renderWithProviders(
      <Basic defaultExpanded={["2"]} onExpandedChange={onChange} />,
    );
    const [first, second] = screen.getAllByRole("button", { name: "Details" });
    expect(first).toHaveAttribute("aria-expanded", "true");
    expect(events(container)[1]).toHaveAttribute("data-state", "expanded");
    await user.click(second!);
    expect(second).toHaveAttribute("aria-expanded", "true");
    expect(events(container)[2]).toHaveAttribute("data-state", "expanded");
    expect(onChange).toHaveBeenCalledTimes(1);
  });
  it("V2 CC-36 [messages] every message can be replaced", () => {
    renderWithProviders(
      <Timeline
        aria-label={NAME}
        now={NOW}
        events={[
          ...specimenEvents.slice(0, 3),
          {
            id: "z",
            time: "2026-09-28T10:00:00Z",
            actor: { kind: "person", name: "Ana Ruiz" },
            verb: "revoked",
            object: "ci-deploy",
          },
        ]}
        hasMore
        defaultExpanded={["2"]}
        messages={{
          today: "Hoy",
          yesterday: "Ayer",
          workloadIdentityLabel: "Identidad",
          detailsLabel: "Detalles",
          loadMoreLabel: "Cargar mas",
          ago: (n, u) => `hace ${n}${u}`,
          eventLabel: ({ actor }) => `Evento de ${actor}`,
        }}
      />,
    );
    expect(screen.getByText("Hoy")).toBeInTheDocument();
    expect(screen.getByText("Ayer")).toBeInTheDocument();
    expect(screen.getByText(/^Identidad/)).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Detalles" })).toHaveLength(2);
    expect(
      screen.getByRole("button", { name: "Cargar mas" }),
    ).toBeInTheDocument();
    expect(screen.getByText("hace 12m")).toBeInTheDocument();
    expect(
      screen.getByRole("group", { name: "Evento de Kurra" }),
    ).toBeInTheDocument();
  });
  it("V2 CC-45 [console] the full specimen renders without console.error or warnings other than the pill reason", () => {
    renderWithProviders(<Basic hasMore onLoadMore={() => {}} />);
    expect(errors).not.toHaveBeenCalled();
    for (const call of warns.mock.calls)
      expect(String(call[0])).toMatch(/verdict pill needs a reason/);
  });
});

describe("V3 TML-01 verdict color only on verdict events", () => {
  it("V3 TML-01 [unit] only verdict events render a pill and a colored glyph", () => {
    const { container } = renderWithProviders(<Basic />);
    const rows = events(container);
    expect(rows).toHaveLength(4);
    const pills = (r: HTMLElement) =>
      r.querySelectorAll('[data-slot="verdict-pill"]');
    const glyph = (r: HTMLElement) =>
      r.querySelector<HTMLElement>('[data-slot="timeline-glyph"]')!;
    expect(pills(rows[0]!)).toHaveLength(1);
    expect(pills(rows[1]!)).toHaveLength(1);
    expect(pills(rows[2]!)).toHaveLength(0);
    expect(pills(rows[3]!)).toHaveLength(1);
    expect(glyph(rows[0]!).className).toContain("text-verdict-allow");
    expect(glyph(rows[1]!).className).toContain("text-verdict-quarantine");
    expect(glyph(rows[3]!).className).toContain("text-verdict-block");
    expect(glyph(rows[2]!).className).toContain("text-fg-muted");
    expect(glyph(rows[2]!).className).not.toMatch(/verdict/);
    expect(glyph(rows[0]!)).toHaveAttribute("aria-hidden", "true");
  });
  it("V3 TML-01 [unit] the verdict word is text next to the glyph", () => {
    renderWithProviders(<Basic />);
    expect(screen.getByText("Allowed")).toBeInTheDocument();
    expect(screen.getByText("Quarantined")).toBeInTheDocument();
    expect(screen.getByText("Blocked")).toBeInTheDocument();
  });
  it("V3 TML-01 [axe] no violations", async () => {
    const { container } = renderWithProviders(
      <Basic hasMore defaultExpanded={["2"]} />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V4 TML-02 ordered list, time element, tooltip", () => {
  it("V4 TML-02 [unit] one ol, one li per event in the given order, plus day headings", () => {
    const { container } = renderWithProviders(<Basic />);
    expect(container.querySelectorAll("ol")).toHaveLength(1);
    const items = within(screen.getByRole("list", { name: NAME })).getAllByRole(
      "listitem",
    );
    // 4 events and 2 day headings, one list (open question 4).
    expect(items).toHaveLength(6);
    const text = events(container).map((e) => e.textContent ?? "");
    expect(text[0]).toContain("Ana Ruiz allowed");
    expect(text[1]).toContain("Kurra quarantined");
    expect(text[2]).toContain("Workload identity");
    expect(text[3]).toContain("event-stream");
  });
  it("V4 TML-02 [unit] each time is a focusable time element with datetime", () => {
    const { container } = renderWithProviders(<Basic />);
    const times = [...container.querySelectorAll("time")];
    expect(times).toHaveLength(4);
    expect(times[0]).toHaveAttribute("datetime", "2026-09-29T11:02:00Z");
    for (const t of times) expect(t).toHaveAttribute("tabindex", "0");
    expect(times.map((t) => t.textContent)).toEqual([
      "12 minutes ago",
      "1 hour ago",
      "3 hours ago",
      "21 hours ago",
    ]);
  });
  it("V4 TML-02 [keyboard] the tooltip shows the absolute UTC time on focus", async () => {
    const { user } = renderWithProviders(
      <Timeline
        aria-label={NAME}
        now={NOW}
        events={[
          {
            id: "a",
            time: "2026-09-29T10:14:07Z",
            actor: { kind: "person", name: "Ana Ruiz" },
            verb: "created",
            object: "tenant platform-team",
          },
        ]}
      />,
    );
    await user.tab();
    expect(document.querySelector("time")).toHaveFocus();
    const tip = await screen.findByRole("tooltip");
    expect(tip).toHaveTextContent("2026-09-29 10:14:07Z");
  });
  it("V4 TML-02 [axe] no violations for a neutral list", async () => {
    const { container } = renderWithProviders(
      <Basic events={[neutral("1", "2026-09-29T10:00:00Z")]} />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V5 TML-03 actor, verb, object, relative time", () => {
  it("V5 TML-03 [unit] each event states actor, verb, object and relative time", () => {
    const { container } = renderWithProviders(<Basic />);
    const first = events(container)[0]!;
    expect(first).toHaveTextContent("Ana Ruiz allowed lodash-es 4.17.22");
    expect(within(first).getByText("12 minutes ago")).toBeInTheDocument();
    expect(
      first.querySelector('[data-slot="timeline-object"]')!.className,
    ).toContain("font-mono");
  });
  it("V5 TML-03 [unit] a workload identity shows its label, a system actor shows its name", () => {
    const { container } = renderWithProviders(<Basic />);
    expect(events(container)[2]).toHaveTextContent(
      "Workload identity ci-deploy pulled lodash-es 4.17.21",
    );
    expect(events(container)[1]).toHaveTextContent("Kurra quarantined");
  });
  it("V5 TML-03 [unit] relative time follows the clock: just now, minutes, hours, days", () => {
    const view = renderWithProviders(
      <Timeline aria-label={NAME} now={NOW} events={[]} />,
    );
    const at = (iso: string) => {
      view.rerender(
        <Timeline aria-label={NAME} now={NOW} events={[neutral(iso, iso)]} />,
      );
      return view.container.querySelector("time")!.textContent;
    };
    expect(at("2026-09-29T11:13:40Z")).toBe("Just now");
    expect(at("2026-09-29T11:04:00Z")).toBe("10 minutes ago");
    expect(at("2026-09-29T05:14:00Z")).toBe("6 hours ago");
    expect(at("2026-09-26T11:14:00Z")).toBe("3 days ago");
  });
  it("V5 TML-03 [unit] without a `now` the clock refreshes each minute", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-09-29T11:14:00Z"));
    const { container } = renderWithProviders(
      <Timeline
        aria-label={NAME}
        events={[neutral("1", "2026-09-29T11:10:00Z")]}
      />,
    );
    expect(container.querySelector("time")).toHaveTextContent("4 minutes ago");
    act(() => {
      vi.advanceTimersByTime(120_000);
    });
    expect(container.querySelector("time")).toHaveTextContent("6 minutes ago");
  });
});

describe("V6 TML-04 Load more", () => {
  it("V6 TML-04 [unit] Load more appears only with hasMore and never uses an IntersectionObserver", async () => {
    const io = vi.fn();
    vi.stubGlobal("IntersectionObserver", io);
    const onLoadMore = vi.fn();
    const { rerender, user } = renderWithProviders(
      <Basic onLoadMore={onLoadMore} />,
    );
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
    rerender(<Basic hasMore onLoadMore={onLoadMore} />);
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    expect(io).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });
  it("V6 TML-04 [unit] a pending promise shows a busy state and blocks a second press", async () => {
    let resolve!: () => void;
    const onLoadMore = vi.fn(
      () =>
        new Promise<void>((r) => {
          resolve = r;
        }),
    );
    const { user } = renderWithProviders(
      <Basic hasMore onLoadMore={onLoadMore} />,
    );
    const btn = screen.getByRole("button", { name: "Load more" });
    await user.click(btn);
    expect(btn).toHaveAttribute("data-loading");
    expect(btn).toHaveAttribute("aria-busy", "true");
    await user.click(btn);
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    await act(async () => {
      resolve();
    });
    expect(btn).not.toHaveAttribute("data-loading");
    expect(btn).toHaveFocus();
  });
  it("V6 TML-04 [unit] appended events do not move focus off the button", async () => {
    function Host() {
      const [list, setList] = useState(specimenEvents.slice(0, 2));
      return (
        <Timeline
          aria-label={NAME}
          now={NOW}
          events={list}
          hasMore
          onLoadMore={() => setList(specimenEvents)}
        />
      );
    }
    const { user } = renderWithProviders(<Host />);
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(screen.getByRole("button", { name: "Load more" })).toHaveFocus();
    expect(document.querySelectorAll("time")).toHaveLength(4);
  });
});

describe("V5 CC-36 catalog", () => {
  it("V5 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(<Basic hasMore />, {
      locale: "en-XA",
    });
    await screen.findAllByRole("button", { name: /./ });
    expect(
      untranslatedText(container, {
        allow: [
          NAME,
          "Ana Ruiz",
          "Kurra",
          "lodash-es 4.17.22",
          "lodash-es 4.17.21",
          "event-stream",
          /^(Ana Ruiz|Kurra|ci-deploy)/,
          // Relative times come from Intl, which has no pseudo-locale.
          /\bago$/,
          // Fixture details.
          /^(Reason: |Pulled through)/,
          // Owned by the verdict pill component.
          /^(Allowed|Quarantined|Blocked)/,
        ],
      }),
    ).toEqual([]);
  });
});
describe("V7 TML-05 day headings and nesting", () => {
  it("V7 TML-05 [unit] events group by UTC day under headings at dayHeadingLevel", () => {
    renderWithProviders(<Basic />);
    const headings = screen.getAllByRole("heading");
    expect(headings.map((h) => [h.tagName, h.textContent])).toEqual([
      ["H4", "Today"],
      ["H4", "Yesterday"],
    ]);
  });
  it("V7 TML-05 [unit] dayHeadingLevel changes the tag and older days use a short date", () => {
    renderWithProviders(
      <Basic
        dayHeadingLevel={3}
        events={[neutral("1", "2026-09-23T10:00:00Z")]}
      />,
    );
    expect(screen.getByRole("heading", { level: 3 })).toHaveTextContent(
      "Sep 23",
    );
  });
  it("V7 TML-05 [unit] the UTC day decides the group, not the local day", () => {
    renderWithProviders(
      <Basic
        events={[
          neutral("1", "2026-09-29T00:30:00Z"),
          neutral("2", "2026-09-28T23:30:00Z"),
        ]}
      />,
    );
    expect(screen.getAllByRole("heading").map((h) => h.textContent)).toEqual([
      "Today",
      "Yesterday",
    ]);
  });
  it("V7 TML-05 [unit] a timeline inside a timeline warns", () => {
    renderWithProviders(
      <Basic
        events={[
          {
            ...neutral("1", "2026-09-29T10:00:00Z"),
            details: <Basic events={[]} aria-label="Inner" />,
          },
        ]}
        defaultExpanded={["1"]}
      />,
    );
    expect(
      warns.mock.calls.some((c) =>
        /inside another timeline/.test(String(c[0])),
      ),
    ).toBe(true);
  });
});

describe("V8 TML-06 disclosure", () => {
  it("V8 TML-06 [keyboard] the disclosure is a button with aria-expanded, aria-controls and a description", async () => {
    const { user } = renderWithProviders(<Basic />);
    const [btn] = screen.getAllByRole("button", { name: "Details" });
    expect(btn).toHaveAttribute("aria-expanded", "false");
    const panel = document.getElementById(btn!.getAttribute("aria-controls")!)!;
    expect(panel).toHaveAttribute("hidden");
    expect(btn).toHaveAccessibleDescription(
      /Kurra quarantined lodash-es 4\.17\.22/,
    );
    btn!.focus();
    await user.keyboard("{Enter}");
    expect(btn).toHaveAttribute("aria-expanded", "true");
    expect(panel).not.toHaveAttribute("hidden");
    expect(panel).toHaveTextContent("typosquat heuristic");
    await user.keyboard(" ");
    expect(btn).toHaveAttribute("aria-expanded", "false");
    expect(btn).toHaveFocus();
  });
  it("V8 TML-06 [unit] events without details have no disclosure", () => {
    renderWithProviders(<Basic />);
    expect(screen.getAllByRole("button", { name: "Details" })).toHaveLength(2);
  });
  it("V8 TML-06 [keyboard] Tab visits time elements and disclosures in DOM order", async () => {
    const { user } = renderWithProviders(<Basic hasMore />);
    const order: string[] = [];
    for (let i = 0; i < 7; i++) {
      await user.tab();
      const el = document.activeElement!;
      order.push(el.tagName === "TIME" ? "time" : (el.textContent ?? ""));
    }
    expect(order).toEqual([
      "time",
      "time",
      "Details",
      "time",
      "Details",
      "time",
      "Load more",
    ]);
  });
  it("V8 TML-06 [axe] expanded and collapsed have no violations", async () => {
    const { container, user } = renderWithProviders(<Basic hasMore />);
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getAllByRole("button", { name: "Details" })[0]!);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V9 part 6 live flash", () => {
  it("V9 part 6 [unit] only ids added after mount flash, and only when live", () => {
    const first = specimenEvents.slice(1);
    const { container, rerender } = renderWithProviders(
      <Basic live events={first} />,
    );
    expect(container.querySelectorAll("[data-flash]")).toHaveLength(0);
    rerender(<Basic live events={specimenEvents} />);
    const flashed = container.querySelectorAll("[data-flash]");
    expect(flashed).toHaveLength(1);
    expect(flashed[0]).toHaveTextContent("Ana Ruiz allowed");
  });
  it("V9 part 6 [unit] a timeline that is not live never flashes", () => {
    const first = specimenEvents.slice(1);
    const { container, rerender } = renderWithProviders(
      <Basic events={first} />,
    );
    rerender(<Basic events={specimenEvents} />);
    expect(container.querySelectorAll("[data-flash]")).toHaveLength(0);
  });
  it("V9 part 6 [unit] reduced motion sets no flash", () => {
    const mm = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const first = specimenEvents.slice(1);
    const { container, rerender } = renderWithProviders(
      <Basic live events={first} />,
    );
    rerender(<Basic live events={specimenEvents} />);
    expect(container.querySelectorAll("[data-flash]")).toHaveLength(0);
    mm.restore();
  });
});

describe("V10 CC-43 loading, empty, error", () => {
  it("V10 CC-43 [unit] loading shows three discs and bars after 300 ms and is busy", () => {
    vi.useFakeTimers();
    const { container } = renderWithProviders(
      <Timeline aria-label={NAME} events={[]} status="loading" now={NOW} />,
    );
    expect(root(container)).toHaveAttribute("aria-busy", "true");
    expect(root(container)).toHaveAttribute("data-loading");
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      0,
    );
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(container.querySelectorAll("li")).toHaveLength(3);
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      9,
    );
  });
  it("V10 CC-43 [unit] empty shows the message, or the consumer's node", () => {
    const { rerender } = renderWithProviders(<Basic events={[]} />);
    expect(screen.getByText("No activity yet")).toBeInTheDocument();
    rerender(<Basic events={[]} empty={<p>Nothing on this token</p>} />);
    expect(screen.getByText("Nothing on this token")).toBeInTheDocument();
    expect(screen.queryByText("No activity yet")).toBeNull();
  });
  it("V10 CC-43 [unit] error shows the message and Retry", async () => {
    const onRetry = vi.fn();
    const { user, container } = renderWithProviders(
      <Basic
        events={[]}
        status="error"
        error={{ message: "Couldn't load activity", onRetry }}
      />,
    );
    expect(screen.getByText("Couldn't load activity")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(await axe(container)).toHaveNoViolations();
  });
});
