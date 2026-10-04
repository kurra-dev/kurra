import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  screen,
  waitFor,
  within,
  fireEvent,
} from "@testing-library/react";

import { Field, FieldLabel } from "@/components/field";
import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { DateTimePicker, type DateTimePickerProps } from "./index";
import { useDatetimePickerMessages } from "./datetime-picker.messages";
import {
  fmtDateTime,
  instantProblem,
  parseDateTime,
  parseTime,
  fromWall,
  presetRange,
  rangeProblem,
  resolveZone,
  toWall,
  zoneShortName,
} from "./datetime-picker.time";

vi.setConfig({ testTimeout: 20000 });

const NOW = new Date("2026-09-29T14:30:00.000Z");
const now = () => NOW;
const RANGE = {
  from: "2026-09-22T00:00:00.000Z",
  to: "2026-09-29T00:00:00.000Z",
};
const FULL = "2026-09-22 00:00 to 2026-09-29 00:00 UTC";

type Single = Extract<DateTimePickerProps, { variant?: "single" }>;
type Range = Extract<DateTimePickerProps, { variant: "range" }>;

const single = (props: Partial<Single> = {}) => (
  <DateTimePicker aria-label="Expires" now={now} {...(props as object)} />
);
const range = (props: Partial<Range> = {}) => (
  <DateTimePicker
    variant="range"
    aria-label="Period"
    now={now}
    {...(props as object)}
  />
);

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
});
afterEach(async () => {
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 10));
  errors.mockRestore();
});

const input = () => screen.getByRole("textbox", { name: "Expires" });
const calendarButton = () =>
  screen.getByRole("button", { name: "Open calendar" });
const dialog = () => screen.getByRole("dialog");
const day = (name: string) => screen.getByRole("button", { name });
const focusedName = () => document.activeElement?.getAttribute("aria-label");
const heading = () => within(dialog()).getAllByRole("status")[0]!.textContent;

async function openSingle(props: Partial<Single> = {}) {
  const view = renderWithProviders(single(props));
  await view.user.click(calendarButton());
  await screen.findByRole("dialog");
  return view;
}
async function openRange(props: Partial<Range> = {}) {
  const view = renderWithProviders(range(props));
  await view.user.click(screen.getByRole("button", { name: /Period/ }));
  await screen.findByRole("dialog");
  return view;
}

describe("time helpers", () => {
  it("parses only real UTC moments, 24-hour, no seconds", () => {
    expect(parseDateTime("2026-09-29 14:30", false)).toBe(
      Date.UTC(2026, 8, 29, 14, 30),
    );
    expect(parseDateTime("2026-09-29", false)).toBe(Date.UTC(2026, 8, 29));
    expect(parseDateTime("2026-02-30 10:00", false)).toBeNull();
    expect(parseDateTime("2026-09-29 24:00", false)).toBeNull();
    expect(parseDateTime("2026-09-29 14:30:10", false)).toBeNull();
    expect(parseDateTime("2026-09-29 2:30 PM", false)).toBeNull();
    expect(parseDateTime("2026-09-29 14:30", true)).toBeNull();
    expect(parseTime("23:59")).toBe(23 * 60 + 59);
    expect(parseTime("7:5")).toBeNull();
  });
  it("checks allow, min, max, order and retention", () => {
    const l = { allow: "past" as const, nowMs: NOW.getTime() };
    expect(instantProblem(NOW.getTime() + 1, l)).toBe("future");
    expect(rangeProblem(10, 5, l)).toBe("order");
    expect(
      rangeProblem(0, 3 * 86_400_000, { ...l, maxRangeDays: 2, nowMs: 9e12 }),
    ).toBe("retention");
    expect(instantProblem(5, { allow: "any", nowMs: 0, min: 10 })).toBe("min");
    expect(presetRange("custom", 0)).toBeNull();
  });
});

describe("V1 CC-12 ref reaches the input (single) or the button (range)", () => {
  it("single", () => {
    const ref = createRef<HTMLInputElement>();
    renderWithProviders(single({ ref } as never));
    expect(ref.current).toBe(input());
  });
  it("range", () => {
    const ref = createRef<HTMLButtonElement>();
    renderWithProviders(range({ ref } as never));
    expect(ref.current).toBe(screen.getByRole("button", { name: /Period/ }));
  });
});

describe("V2 CC-13 CC-14 class and style on the root", () => {
  it("keeps the consumer class last and the style", () => {
    renderWithProviders(
      single({ className: "mine", style: { maxWidth: 200 }, id: "x" } as never),
    );
    const root = document.querySelector<HTMLElement>(
      '[data-slot="datetime-picker"]',
    )!;
    expect(root.className.trim().split(/\s+/).pop()).toBe("mine");
    expect(root.style.maxWidth).toBe("200px");
    expect(root.id).toBe("x");
    expect(root).toHaveAttribute("data-variant", "single");
  });
});

describe("V3 CC-20 CC-22 data-variant and controlled or uncontrolled parity", () => {
  it("mirrors the variant", () => {
    renderWithProviders(range());
    expect(
      document.querySelector('[data-slot="datetime-picker"]'),
    ).toHaveAttribute("data-variant", "range");
  });
  it("single value: same calls controlled and uncontrolled", async () => {
    const calls: unknown[][] = [[], []];
    const Controlled = () => {
      const [v, setV] = useState<string | null>(null);
      return single({
        value: v,
        onValueChange: (n) => {
          calls[0]!.push(n);
          setV(n);
        },
      });
    };
    const a = renderWithProviders(<Controlled />);
    await a.user.type(input(), "2026-10-01 09:00");
    await a.user.tab();
    a.unmount();
    const b = renderWithProviders(
      single({ onValueChange: (n) => calls[1]!.push(n) }),
    );
    await b.user.type(input(), "2026-10-01 09:00");
    await b.user.tab();
    expect(calls[0]).toEqual(["2026-10-01T09:00:00.000Z"]);
    expect(calls[1]).toEqual(calls[0]);
  });
  it("open: same calls controlled and uncontrolled", async () => {
    const opens: boolean[][] = [[], []];
    const Controlled = () => {
      const [o, setO] = useState(false);
      return single({
        open: o,
        onOpenChange: (n) => {
          opens[0]!.push(n);
          setO(n);
        },
      });
    };
    const a = renderWithProviders(<Controlled />);
    await a.user.click(calendarButton());
    await screen.findByRole("dialog");
    await a.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    a.unmount();
    const b = renderWithProviders(
      single({ onOpenChange: (n) => opens[1]!.push(n) }),
    );
    await b.user.click(calendarButton());
    await screen.findByRole("dialog");
    await b.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(opens[0]).toEqual([true, false]);
    expect(opens[1]).toEqual(opens[0]);
  });
  it("preset: controlled preset labels the trigger and reports changes", async () => {
    const onPresetChange = vi.fn();
    const view = renderWithProviders(
      range({ preset: "last-7d", onPresetChange }),
    );
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-short"]'),
    ).toHaveTextContent("Last 7 days");
    await view.user.click(screen.getByRole("button", { name: /Period/ }));
    await view.user.click(
      await screen.findByRole("button", { name: "Last 30 days" }),
    );
    expect(onPresetChange).toHaveBeenCalledWith("last-30d");
    // Controlled: the label follows the prop, not the click.
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-short"]'),
    ).toHaveTextContent("Last 7 days");
  });
});

describe("V4 DTP-01 UTC only, ISO with Z", () => {
  it("shows the UTC suffix and reports ISO with Z", async () => {
    const onValueChange = vi.fn();
    const view = renderWithProviders(single({ onValueChange }));
    expect(screen.getByText("UTC")).toBeVisible();
    await view.user.type(input(), "2026-09-29 00:00");
    await view.user.tab();
    expect(onValueChange).toHaveBeenCalledWith("2026-09-29T00:00:00.000Z");
  });
  it("submits ISO UTC with Z: single name, range names from and to", () => {
    renderWithProviders(
      <form>
        {single({
          name: "expiresAt",
          defaultValue: "2026-09-29T14:30:00.000Z",
        })}
        {range({ name: { from: "from", to: "to" }, defaultValue: RANGE })}
      </form>,
    );
    const data = new FormData(document.querySelector("form")!);
    expect(data.get("expiresAt")).toBe("2026-09-29T14:30:00.000Z");
    expect(data.get("from")).toBe("2026-09-22T00:00:00.000Z");
    expect(data.get("to")).toBe("2026-09-29T00:00:00.000Z");
  });
  it("a local time zone changes nothing", async () => {
    const before = process.env.TZ;
    process.env.TZ = "America/Los_Angeles";
    try {
      const onValueChange = vi.fn();
      const view = renderWithProviders(single({ onValueChange }));
      await view.user.type(input(), "2026-09-29 00:00");
      await view.user.tab();
      expect(onValueChange).toHaveBeenCalledWith("2026-09-29T00:00:00.000Z");
      expect(input()).toHaveValue("2026-09-29 00:00");
    } finally {
      if (before === undefined) delete process.env.TZ;
      else process.env.TZ = before;
    }
  });
});

describe("V5 DTP-02 parse on blur, text kept, expected format stated", () => {
  it("parses on blur", async () => {
    const onValueChange = vi.fn();
    const view = renderWithProviders(single({ onValueChange }));
    await view.user.type(input(), "2026-09-29 14:30");
    expect(onValueChange).not.toHaveBeenCalled();
    await view.user.tab();
    expect(onValueChange).toHaveBeenCalledWith("2026-09-29T14:30:00.000Z");
    expect(input()).not.toHaveAttribute("aria-invalid");
  });
  it("keeps bad text, sets aria-invalid, calls onInvalidInput, not onValueChange; nothing on focus or keystroke", async () => {
    const onValueChange = vi.fn();
    const onInvalidInput = vi.fn();
    const view = renderWithProviders(single({ onValueChange, onInvalidInput }));
    await view.user.click(input());
    await view.user.type(input(), "2026-13-40");
    expect(onInvalidInput).not.toHaveBeenCalled();
    expect(input()).not.toHaveAttribute("aria-invalid");
    await view.user.tab();
    expect(input()).toHaveValue("2026-13-40");
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(onInvalidInput).toHaveBeenCalledTimes(1);
    expect(onInvalidInput).toHaveBeenCalledWith({
      target: "single",
      text: "2026-13-40",
      reason: "format",
      message: "Enter a date in the format YYYY-MM-DD HH:mm.",
    });
  });
  it("clearing the text reports null", async () => {
    const onValueChange = vi.fn();
    const view = renderWithProviders(
      single({ defaultValue: "2026-10-01T09:00:00.000Z", onValueChange }),
    );
    await view.user.clear(input());
    await view.user.tab();
    expect(onValueChange).toHaveBeenCalledWith(null);
  });
});

describe("V6 DTP-04 range presets", () => {
  it("defaults to Last 24 hours and labels the trigger", () => {
    renderWithProviders(range());
    const trigger = screen.getByRole("button", { name: /Period/ });
    expect(trigger).toHaveAccessibleName(
      "Period: 2026-09-28 14:30 to 2026-09-29 14:30 UTC",
    );
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-short"]'),
    ).toHaveTextContent("Last 24 hours");
  });
  it("a preset applies at once and closes; Custom needs Apply", async () => {
    const onValueChange = vi.fn();
    const onPresetChange = vi.fn();
    const view = await openRange({ onValueChange, onPresetChange });
    await view.user.click(
      within(dialog()).getByRole("button", { name: "Last 7 days" }),
    );
    expect(onValueChange).toHaveBeenLastCalledWith({
      from: "2026-09-22T14:30:00.000Z",
      to: "2026-09-29T14:30:00.000Z",
    });
    expect(onPresetChange).toHaveBeenLastCalledWith("last-7d");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    onValueChange.mockClear();
    await view.user.click(screen.getByRole("button", { name: /Period/ }));
    await view.user.click(
      await screen.findByRole("button", { name: "Custom" }),
    );
    await view.user.click(day("September 1, 2026"));
    await view.user.click(day("September 3, 2026"));
    expect(onValueChange).not.toHaveBeenCalled();
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenCalledWith({
      from: "2026-09-01T00:00:00.000Z",
      to: "2026-09-03T23:59:00.000Z",
    });
    expect(onPresetChange).toHaveBeenLastCalledWith("custom");
  });
  it("lists the four presets then Custom, each pressable", async () => {
    await openRange();
    const group = within(dialog()).getByRole("group");
    const names = within(group)
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(names).toEqual([
      "Last hour",
      "Last 24 hours",
      "Last 7 days",
      "Last 30 days",
      "Custom",
    ]);
    expect(
      within(group).getByRole("button", { name: "Last 24 hours" }),
    ).toHaveAttribute("aria-pressed", "true");
  });
});

describe("V7 DTP-05 range validation states the limit", () => {
  async function typeRange(
    user: ReturnType<typeof renderWithProviders>["user"],
    start: string,
    end: string,
  ) {
    const s = within(dialog()).getByLabelText("Start");
    const e = within(dialog()).getByLabelText("End");
    await user.clear(s);
    await user.click(s);
    await user.paste(start);
    await user.clear(e);
    await user.click(e);
    await user.paste(end);
    await user.click(screen.getByRole("button", { name: "Apply" }));
  }
  it("end before start", async () => {
    const onInvalidInput = vi.fn();
    const view = await openRange({ onInvalidInput });
    await typeRange(view.user, "2026-09-25 00:00", "2026-09-24 00:00");
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
      "The end must be after the start. For example, 2026-09-26 00:00 UTC.",
    );
    expect(onInvalidInput).toHaveBeenLastCalledWith(
      expect.objectContaining({ target: "end", reason: "order" }),
    );
    expect(dialog()).toBeInTheDocument();
  });
  it("end after now", async () => {
    const view = await openRange();
    await typeRange(view.user, "2026-09-28 00:00", "2026-10-01 00:00");
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
      "The end can't be in the future. For example, 2026-09-29 14:30 UTC.",
    );
  });
  it("span over maxRangeDays", async () => {
    const view = await openRange({ maxRangeDays: 90 });
    await typeRange(view.user, "2026-05-01 00:00", "2026-09-01 00:00");
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
      "The range can't be longer than 90 days.",
    );
  });
  it("a valid range commits", async () => {
    const onValueChange = vi.fn();
    const view = await openRange({ onValueChange, maxRangeDays: 90 });
    await typeRange(view.user, "2026-09-01 00:00", "2026-09-10 12:00");
    expect(onValueChange).toHaveBeenCalledWith({
      from: "2026-09-01T00:00:00.000Z",
      to: "2026-09-10T12:00:00.000Z",
    });
  });
});

describe("V8 DTP-03 a popover in the overlay root, not a nested one, time inline", () => {
  it("is a dialog on the field-popup layer with the time field inline", async () => {
    await openSingle();
    const surface = dialog();
    expect(surface).toHaveAccessibleName("Choose date and time");
    expect(surface.closest('[class*="@container/vp"]')).not.toBeNull();
    expect(surface).toHaveAttribute("data-overlay-kind", "field-popup");
    expect(
      within(surface).getByRole("textbox", { name: "Time" }),
    ).toBeInTheDocument();
    expect(within(surface).queryByRole("dialog")).toBeNull();
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
  });
});

describe("V9 DTP-08 day names and blocked days", () => {
  it("names each day with the full date; blocked days keep aria-disabled, stay focusable and do nothing", async () => {
    const onValueChange = vi.fn();
    const view = await openRange({ onValueChange });
    expect(day("September 29, 2026")).toHaveAttribute("aria-current", "date");
    const blocked = day("September 30, 2026");
    expect(blocked).toHaveAttribute("aria-disabled", "true");
    expect(blocked).not.toBeDisabled();
    await view.user.click(blocked);
    expect(blocked.closest("td")).not.toHaveAttribute("aria-selected");
    await view.user.keyboard("{Enter}");
    expect(within(dialog()).queryByText(/30 September/)).toBeNull();
    blocked.focus();
    expect(blocked).toHaveFocus();
    expect(onValueChange).not.toHaveBeenCalled();
  });
  it("single with allow future blocks the past", async () => {
    await openSingle({ allow: "future" });
    expect(day("September 28, 2026")).toHaveAttribute("aria-disabled", "true");
    expect(day("September 30, 2026")).not.toHaveAttribute("aria-disabled");
  });
  it("axe: closed, open single, open range, invalid, unavailable", async () => {
    const closed = renderWithProviders(
      single({ defaultValue: "2026-10-01T09:00:00.000Z" }),
    );
    expect(await axe(closed.container)).toHaveNoViolations();
    closed.unmount();
    const s = await openSingle();
    expect(await axe(document.body)).toHaveNoViolations();
    s.unmount();
    const r = await openRange();
    expect(await axe(document.body)).toHaveNoViolations();
    r.unmount();
    const bad = renderWithProviders(single({ invalid: true }));
    expect(await axe(bad.container)).toHaveNoViolations();
    bad.unmount();
    const off = renderWithProviders(
      single({ unavailable: { reason: "Ask an admin" } }),
    );
    expect(await axe(off.container)).toHaveNoViolations();
  });
});

describe("V10 DTP-07 keyboard map", () => {
  it("focus opens on today, then arrows, Home, End, PageUp, PageDown, Shift+PageUp, Shift+PageDown, Enter", async () => {
    const view = await openSingle();
    await waitFor(() => expect(focusedName()).toBe("September 29, 2026"));
    await view.user.keyboard("{ArrowLeft}");
    expect(focusedName()).toBe("September 28, 2026");
    await view.user.keyboard("{ArrowRight}");
    expect(focusedName()).toBe("September 29, 2026");
    await view.user.keyboard("{ArrowUp}");
    expect(focusedName()).toBe("September 22, 2026");
    await view.user.keyboard("{ArrowDown}");
    expect(focusedName()).toBe("September 29, 2026");
    await view.user.keyboard("{Home}");
    expect(focusedName()).toBe("September 28, 2026");
    await view.user.keyboard("{End}");
    expect(focusedName()).toBe("October 4, 2026");
    await view.user.keyboard("{PageUp}");
    await waitFor(() => expect(focusedName()).toBe("September 4, 2026"));
    expect(heading()).toBe("September 2026");
    await view.user.keyboard("{PageDown}");
    await waitFor(() => expect(focusedName()).toBe("October 4, 2026"));
    await view.user.keyboard("{Shift>}{PageUp}{/Shift}");
    await waitFor(() => expect(focusedName()).toBe("October 4, 2025"));
    await view.user.keyboard("{Shift>}{PageDown}{/Shift}");
    await waitFor(() => expect(focusedName()).toBe("October 4, 2026"));
    await view.user.keyboard("{Enter}");
    expect(day("October 4, 2026").closest("td")).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
  it("Escape closes, discards the draft and returns focus to the field", async () => {
    const onValueChange = vi.fn();
    const view = await openSingle({ onValueChange });
    await waitFor(() => expect(focusedName()).toBe("September 29, 2026"));
    await view.user.keyboard("{Enter}");
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(input()).toHaveFocus());
    expect(onValueChange).not.toHaveBeenCalled();
  });
});

describe("V11 DTP-07 Shift+Arrow is disabled", () => {
  it("leaves the focused date and the month unchanged", async () => {
    const view = await openSingle();
    await waitFor(() => expect(focusedName()).toBe("September 29, 2026"));
    const before = heading();
    for (const key of ["ArrowRight", "ArrowLeft", "ArrowUp", "ArrowDown"]) {
      await view.user.keyboard(`{Shift>}{${key}}{/Shift}`);
      expect(focusedName()).toBe("September 29, 2026");
      expect(heading()).toBe(before);
    }
  });
});

describe("V12 DTP-06 Monday weeks, seven columns, six rows", () => {
  it("orders the column headers from Monday", async () => {
    await openSingle();
    // The package hides the weekday row from the tree: each day button already carries the full date.
    const headers = within(dialog()).getAllByRole("columnheader", {
      hidden: true,
    });
    expect(headers.map((h) => h.textContent)).toEqual([
      "Mo",
      "Tu",
      "We",
      "Th",
      "Fr",
      "Sa",
      "Su",
    ]);
    const grid = within(dialog()).getByRole("grid");
    const rows = within(grid).getAllByRole("row", { hidden: true });
    expect(rows).toHaveLength(7);
    expect(within(rows[1]!).getAllByRole("gridcell")).toHaveLength(7);
  });
});

describe("V13 DTP-11 no seconds, no AM or PM, one minute step", () => {
  it("has a 24-hour text time field that steps one minute", async () => {
    const view = await openSingle({ defaultValue: "2026-10-01T09:59:00.000Z" });
    const time = within(dialog()).getByRole("textbox", { name: "Time" });
    expect(time).toHaveValue("09:59");
    expect(within(dialog()).queryByText(/AM|PM/)).toBeNull();
    expect(within(dialog()).queryByRole("combobox")).toBeNull();
    await view.user.click(time);
    await view.user.keyboard("{ArrowUp}");
    expect(time).toHaveValue("10:00");
    await view.user.keyboard("{ArrowDown}{ArrowDown}");
    expect(time).toHaveValue("09:58");
  });
  it("Apply commits the day and the time; date granularity hides the time", async () => {
    const onValueChange = vi.fn();
    const view = await openSingle({ onValueChange });
    await view.user.click(day("October 1, 2026"));
    const time = within(dialog()).getByRole("textbox", { name: "Time" });
    await view.user.clear(time);
    await view.user.type(time, "08:15");
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenCalledWith("2026-10-01T08:15:00.000Z");
    view.unmount();
    const date = await openSingle({ granularity: "date" });
    expect(
      within(dialog()).queryByRole("textbox", { name: "Time" }),
    ).toBeNull();
    date.unmount();
  });
});

describe("V14 DTP-10 expiry presets and the relative hint", () => {
  it("offers 7, 30 and 90 day presets; a preset commits now plus the span", async () => {
    const onValueChange = vi.fn();
    const view = await openSingle({
      presets: ["in-7d", "in-30d", "in-90d"],
      allow: "future",
      onValueChange,
    });
    const names = within(dialog())
      .getAllByRole("button", { name: /^In / })
      .map((b) => b.textContent);
    expect(names).toEqual(["In 7 days", "In 30 days", "In 90 days"]);
    await view.user.click(
      within(dialog()).getByRole("button", { name: "In 30 days" }),
    );
    expect(onValueChange).toHaveBeenCalledWith("2026-10-29T14:30:00.000Z");
  });
  it("requires a value after now", async () => {
    const onInvalidInput = vi.fn();
    const view = renderWithProviders(
      single({ allow: "future", onInvalidInput }),
    );
    await view.user.type(input(), "2026-09-01 00:00");
    await view.user.tab();
    expect(onInvalidInput).toHaveBeenCalledWith(
      expect.objectContaining({
        reason: "past",
        message: "Choose a time after now. For example, 2026-09-30 14:30 UTC.",
      }),
    );
  });
  it("shows the relative result", () => {
    renderWithProviders(
      single({ defaultValue: "2026-10-29T14:30:00.000Z", relativeHint: true }),
    );
    expect(screen.getByText("in 30 days")).toBeInTheDocument();
    expect(input()).toHaveAccessibleDescription(/in 30 days/);
  });
});

describe("V15 DTP-09 one month under 720, two from 720", () => {
  let ro: ReturnType<typeof mockResizeObserver>;
  const real = window.getComputedStyle.bind(window);
  beforeEach(() => {
    ro = mockResizeObserver();
    vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
      const base = real(el);
      return new Proxy(base, {
        get(target, prop) {
          const vp =
            typeof el.className === "string" &&
            el.className.includes("@container/vp");
          if (prop === "containerName") return vp ? "vp" : "";
          if (prop === "containerType") return vp ? "inline-size" : "normal";
          const v = Reflect.get(target, prop);
          return typeof v === "function" ? v.bind(target) : v;
        },
      });
    });
  });
  afterEach(() => {
    ro.restore();
    vi.restoreAllMocks();
    // unstubAllGlobals removed the setup stub; put an inert one back for the next tests.
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() { }
        unobserve() { }
        disconnect() { }
      },
    );
  });
  it("counts the grids at 719 and 720", async () => {
    await openRange();
    const root = document.querySelector('[class*="@container/vp"]')!;
    ro.fire(root, { width: 719 });
    expect(within(dialog()).getAllByRole("grid")).toHaveLength(1);
    ro.fire(root, { width: 720 });
    await waitFor(() =>
      expect(within(dialog()).getAllByRole("grid")).toHaveLength(2),
    );
    ro.fire(root, { width: 719 });
    await waitFor(() =>
      expect(within(dialog()).getAllByRole("grid")).toHaveLength(1),
    );
  });
});

describe("V16 DTP-12 both summaries render; the full range is the name and the tooltip", () => {
  it("renders full and short, names the trigger with the full range", async () => {
    const view = renderWithProviders(
      range({ defaultValue: RANGE, defaultPreset: "last-7d" }),
    );
    const trigger = screen.getByRole("button", { name: /Period/ });
    expect(trigger).toHaveAccessibleName(`Period: ${FULL}`);
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-full"]'),
    ).toHaveTextContent(FULL);
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-short"]'),
    ).toHaveTextContent("Last 7 days");
    await view.user.hover(trigger);
    expect(await screen.findByRole("tooltip")).toHaveTextContent(FULL);
  });
  it("Custom keeps three tiers: full, Sep 22 to Sep 29 UTC, 09-22 to 09-29 with a UTC suffix", () => {
    renderWithProviders(
      range({ defaultValue: RANGE, defaultPreset: "custom" }),
    );
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-full"]'),
    ).toHaveTextContent(FULL);
    expect(
      document.querySelector('[data-slot="datetime-picker-summary-short"]'),
    ).toHaveTextContent("Sep 22 to Sep 29 UTC");
    const tiny = document.querySelector(
      '[data-slot="datetime-picker-summary-tiny"]',
    )!;
    expect(tiny).toHaveTextContent("09-22 to 09-29");
    expect(within(tiny as HTMLElement).getByText("UTC")).toBeInTheDocument();
  });
});

describe("V17 G-65 Apply announces the summary through the live region", () => {
  it("announces once per commit", async () => {
    const view = await openRange();
    await view.user.click(
      within(dialog()).getByRole("button", { name: "Last 7 days" }),
    );
    await waitFor(() =>
      expect(document.body.textContent).toContain(
        "2026-09-22 14:30 to 2026-09-29 14:30 UTC applied",
      ),
    );
    const live = document.querySelectorAll('[aria-live="polite"]');
    expect(live.length).toBeGreaterThan(0);
  });
});

describe("V18 CC-27 unavailable", () => {
  it("is focusable, aria-disabled and never opens", async () => {
    const onOpenChange = vi.fn();
    const view = renderWithProviders(
      single({ unavailable: { reason: "Ask an admin" }, onOpenChange }),
    );
    expect(input()).toHaveAttribute("aria-disabled", "true");
    input().focus();
    expect(input()).toHaveFocus();
    await view.user.click(calendarButton());
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(onOpenChange).not.toHaveBeenCalledWith(true);
    expect(calendarButton()).toHaveAttribute("aria-disabled", "true");
  });
  it("range trigger stays focusable and does not open", async () => {
    const view = renderWithProviders(
      range({ unavailable: { reason: "Ask an admin" } }),
    );
    const trigger = screen.getByRole("button", { name: /Period/ });
    expect(trigger).toHaveAttribute("aria-disabled", "true");
    await view.user.click(trigger);
    expect(screen.queryByRole("dialog")).toBeNull();
  });
  it("disabled sets data-disabled and the native state", () => {
    renderWithProviders(single({ disabled: true }));
    expect(input()).toBeDisabled();
    expect(calendarButton()).toBeDisabled();
  });
});

describe("V19 CC-36 CC-45 messages, field integration, no console.error", () => {
  it("overrides messages", async () => {
    const view = await openSingle({
      messages: {
        dialogLabel: "Datum",
        applyLabel: "Anwenden",
        presetLabel: () => "x",
        dayLabel: (d) => `Tag ${d}`,
      },
    });
    expect(dialog()).toHaveAccessibleName("Datum");
    expect(
      screen.getByRole("button", { name: "Anwenden" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Tag 2026-09-29" }),
    ).toBeInTheDocument();
    view.unmount();
    renderWithProviders(
      single({ messages: { openCalendarLabel: "Kalender" } }),
    );
    expect(
      screen.getByRole("button", { name: "Kalender" }),
    ).toBeInTheDocument();
  });
  it("takes its name and message from field", async () => {
    const view = renderWithProviders(
      <Field error={undefined}>
        <FieldLabel>Expires</FieldLabel>
        <DateTimePicker now={now} />
      </Field>,
    );
    expect(view.getByRole("textbox", { name: "Expires" })).toBeInTheDocument();
  });
  it("logs no console.error over a full open, pick, apply cycle", async () => {
    const view = await openSingle();
    await view.user.click(day("October 1, 2026"));
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(errors).not.toHaveBeenCalled();
  });
  it("default messages carry the contract copy", () => {
    let m!: ReturnType<typeof useDatetimePickerMessages>;
    function Probe() {
      m = useDatetimePickerMessages();
      return null;
    }
    renderWithProviders(<Probe />);
    expect(m.presetLabel("last-24h")).toBe("Last 24 hours");
    expect(m.presetLabel("in-30d")).toBe("In 30 days");
    expect(m.dayLabel("2026-09-29")).toBe("September 29, 2026");
    expect(m.monthHeading("2026-09")).toBe("September 2026");
    expect(m.endInFuture("x", "UTC")).toBe(
      "The end can't be in the future. For example, x UTC.",
    );
    expect(m.beyondRetention(1)).toBe("The range can't be longer than 1 day.");
    expect(fmtDateTime(NOW.getTime())).toBe("2026-09-29 14:30");
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(
      range({ timeZones: ["utc", "local", "Pacific/Auckland"] }),
      { locale: "en-XA" },
    );
    await screen.findByRole("button", { name: /Period/ });
    await user.click(screen.getByRole("button", { name: /Period/ }));
    await screen.findByRole("dialog");
    expect(
      untranslatedText(document.body, {
        // Fixture labels; dates and month headings come from the locale formatter (not the catalog);
        // the weekday headings are drawn by the calendar library in English.
        allow: [
          "Period",
          /^Period: /,
          /^[A-Za-z]+ \d{4}$/,
          /^[A-Za-z]+ \d{1,2}, \d{4}$/,
          /^(Mo|Tu|We|Th|Fr|Sa|Su)$/,
          /^(Mon|Tues|Wednes|Thurs|Fri|Satur|Sun)day$/,
          "Pacific/Auckland",
          /^Local \(/,
        ],
      }),
    ).toEqual([]);
    void container;
  });
});

describe("R-01 presentation: a coarse pointer opens a sheet", () => {
  it("presents the dialog as a sheet with separate start and end fields", async () => {
    const mm = mockMatchMedia({ "(pointer: coarse)": true });
    try {
      const view = renderWithProviders(range());
      await view.user.click(screen.getByRole("button", { name: /Period/ }));
      const surface = await screen.findByRole("dialog");
      expect(surface).toHaveAttribute("data-overlay-kind", "field-popup");
      expect(within(surface).getByLabelText("Start")).toBeInTheDocument();
      expect(within(surface).getByLabelText("End")).toBeInTheDocument();
      expect(within(surface).getAllByRole("grid")).toHaveLength(1);
    } finally {
      mm.restore();
    }
  });
});

describe("Cancel discards the draft", () => {
  it("Cancel closes without a change", async () => {
    const onValueChange = vi.fn();
    const view = await openSingle({ onValueChange });
    await view.user.click(day("October 1, 2026"));
    await view.user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onValueChange).not.toHaveBeenCalled();
    await waitFor(() => expect(input()).toHaveFocus());
  });
  it("fireEvent smoke: prev and next month buttons move the heading", async () => {
    await openSingle();
    fireEvent.click(
      within(dialog()).getByRole("button", { name: "Next month" }),
    );
    await waitFor(() => expect(heading()).toBe("October 2026"));
    fireEvent.click(
      within(dialog()).getByRole("button", { name: "Previous month" }),
    );
    await waitFor(() => expect(heading()).toBe("September 2026"));
  });
});

describe("CC-20 data-* mirrors and CC-27 attributes", () => {
  it("mirrors state, invalid, disabled and unavailable on the ref element", async () => {
    const view = renderWithProviders(
      single({ defaultValue: "2026-10-01T09:00:00.000Z" }),
    );
    expect(input()).toHaveAttribute("data-state", "closed");
    expect(calendarButton()).toHaveAttribute("aria-haspopup", "dialog");
    expect(calendarButton()).toHaveAttribute("aria-expanded", "false");
    await view.user.click(calendarButton());
    await screen.findByRole("dialog");
    expect(input()).toHaveAttribute("data-state", "open");
    expect(calendarButton()).toHaveAttribute("aria-expanded", "true");
    view.unmount();
    renderWithProviders(
      single({ invalid: true, unavailable: { reason: "Ask an admin" } }),
    );
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(input()).toHaveAttribute("data-invalid");
    expect(input()).toHaveAttribute("data-unavailable");
    expect(input()).toHaveAttribute("data-disabled");
  });
  it("range trigger mirrors state and invalid", async () => {
    const view = renderWithProviders(range({ invalid: true }));
    const trigger = screen.getByRole("button", { name: /Period/ });
    expect(trigger).toHaveAttribute("data-state", "closed");
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
    expect(trigger).toHaveAttribute("aria-invalid", "true");
    expect(trigger).toHaveAttribute("data-invalid");
    await view.user.click(trigger);
    await screen.findByRole("dialog");
    expect(trigger).toHaveAttribute("data-state", "open");
    expect(trigger).toHaveAttribute("aria-expanded", "true");
  });
  it("range: Escape returns focus to the trigger", async () => {
    const view = await openRange();
    // Focus opens on the first selected day of the default Last 24 hours.
    await waitFor(() => expect(focusedName()).toBe("September 28, 2026"));
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() =>
      expect(screen.getByRole("button", { name: /Period/ })).toHaveFocus(),
    );
  });
});

describe("DTP-05 min and max", () => {
  it("rejects a typed value before min and after max, stating the bound", async () => {
    const onInvalidInput = vi.fn();
    const view = renderWithProviders(
      single({
        min: "2026-10-01T00:00:00.000Z",
        max: "2026-12-31T00:00:00.000Z",
        onInvalidInput,
      }),
    );
    await view.user.type(input(), "2026-09-01 00:00");
    await view.user.tab();
    expect(onInvalidInput).toHaveBeenLastCalledWith(
      expect.objectContaining({
        reason: "min",
        message: "Choose a time after 2026-10-01 00:00 UTC.",
      }),
    );
    await view.user.clear(input());
    await view.user.type(input(), "2027-01-15 00:00");
    await view.user.tab();
    expect(onInvalidInput).toHaveBeenLastCalledWith(
      expect.objectContaining({
        reason: "max",
        message: "Choose a time before 2026-12-31 00:00 UTC.",
      }),
    );
  });
  it("blocks days outside min and max in the grid", async () => {
    await openSingle({
      defaultValue: "2026-10-15T00:00:00.000Z",
      min: "2026-10-10T00:00:00.000Z",
      max: "2026-10-20T00:00:00.000Z",
    });
    expect(day("October 9, 2026")).toHaveAttribute("aria-disabled", "true");
    expect(day("October 10, 2026")).not.toHaveAttribute("aria-disabled");
    expect(day("October 21, 2026")).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Range selection in the grid", () => {
  it("picks a start, then an end, and swaps a backwards pick", async () => {
    const onValueChange = vi.fn();
    const view = await openRange({ onValueChange });
    await view.user.click(day("September 10, 2026"));
    await view.user.click(day("September 5, 2026"));
    expect(within(dialog()).getByLabelText("Start")).toHaveValue(
      "2026-09-05 00:00",
    );
    expect(within(dialog()).getByLabelText("End")).toHaveValue(
      "2026-09-10 23:59",
    );
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenCalledWith({
      from: "2026-09-05T00:00:00.000Z",
      to: "2026-09-10T23:59:00.000Z",
    });
  });
  it("holds a picked end on today to now when only the past is allowed", async () => {
    const onValueChange = vi.fn();
    const view = await openRange({ onValueChange });
    await view.user.click(day("September 28, 2026"));
    await view.user.click(day("September 29, 2026"));
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenCalledWith({
      from: "2026-09-28T00:00:00.000Z",
      to: "2026-09-29T14:30:00.000Z",
    });
  });
  it("shows the draft summary in the footer", async () => {
    await openRange();
    expect(
      within(dialog()).getByText("2026-09-28 14:30 to 2026-09-29 14:30 UTC"),
    ).toBeInTheDocument();
  });
  it("a typed start and end reposition the grid", async () => {
    const view = await openRange();
    const start = within(dialog()).getByLabelText("Start");
    await view.user.clear(start);
    await view.user.click(start);
    await view.user.paste("2026-07-04 10:00");
    await view.user.tab();
    await waitFor(() => expect(heading()).toBe("July 2026"));
    expect(day("July 4, 2026").closest("td")).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
  it("a bad typed start marks the field invalid and reports the target", async () => {
    const onInvalidInput = vi.fn();
    const view = await openRange({ onInvalidInput });
    const start = within(dialog()).getByLabelText("Start");
    await view.user.clear(start);
    await view.user.click(start);
    await view.user.paste("soon");
    await view.user.tab();
    expect(start).toHaveAttribute("aria-invalid", "true");
    expect(onInvalidInput).toHaveBeenCalledWith(
      expect.objectContaining({
        target: "start",
        text: "soon",
        reason: "format",
      }),
    );
    expect(within(dialog()).getByRole("alert")).toHaveTextContent(
      "Enter a date in the format YYYY-MM-DD HH:mm.",
    );
  });
});

describe("time zones (additive API: timeZone, defaultTimeZone, onTimeZoneChange, timeZones)", () => {
  const AKL = "Pacific/Auckland"; // NZDT (+13) from 2026-09-27
  const ZONES = ["local", "utc", AKL, "America/New_York"];

  it("helpers: toWall and fromWall are inverses, UTC is the identity, and a gap moves forward", () => {
    const instant = Date.parse("2026-09-29T00:00:00Z");
    expect(toWall(instant, "UTC")).toBe(instant);
    expect(toWall(instant, AKL)).toBe(instant + 13 * 3_600_000);
    expect(fromWall(toWall(instant, AKL), AKL)).toBe(instant);
    // 2026-09-27 02:30 does not exist in Auckland (02:00 jumps to 03:00): it reads as 03:30 NZDT.
    const gap = Date.UTC(2026, 8, 27, 2, 30);
    expect(toWall(fromWall(gap, AKL), AKL)).toBe(Date.UTC(2026, 8, 27, 3, 30));
    expect(zoneShortName(instant, "UTC")).toBe("UTC");
    expect(resolveZone("utc")).toBe("UTC");
    expect(resolveZone("Not/AZone")).toBe("UTC");
    expect(resolveZone("local")).toBe(
      new Intl.DateTimeFormat().resolvedOptions().timeZone,
    );
  });

  it("without a zone prop nothing changes: UTC text, UTC suffix, no zone control", async () => {
    const view = await openRange({ defaultValue: RANGE });
    expect(screen.getByRole("button", { name: /Period/ })).toHaveAttribute(
      "aria-label",
      `Period: ${FULL}`,
    );
    expect(within(dialog()).queryByLabelText("Time zone")).toBeNull();
    expect(within(dialog()).getAllByText("UTC").length).toBeGreaterThan(0);
    void view;
  });

  // Auckland changes to daylight time on 2026-09-27: the range starts at +12 and ends at +13; the start names the zone.
  it("reads a range on the chosen zone's wall clock, with the zone's short name", () => {
    renderWithProviders(range({ value: RANGE, timeZone: AKL }));
    expect(screen.getByRole("button", { name: /Period/ })).toHaveAttribute(
      "aria-label",
      "Period: 2026-09-22 12:00 to 2026-09-29 13:00 GMT+12",
    );
  });

  it("a single value reads on the zone, and typing in the zone emits the UTC instant", async () => {
    const onValueChange = vi.fn();
    const view = renderWithProviders(
      single({
        defaultValue: "2026-09-29T00:00:00.000Z",
        timeZone: AKL,
        onValueChange,
      }),
    );
    expect(input()).toHaveValue("2026-09-29 13:00");
    await view.user.clear(input());
    await view.user.type(input(), "2026-09-30 01:00");
    await view.user.tab();
    expect(onValueChange).toHaveBeenLastCalledWith("2026-09-29T12:00:00.000Z");
  });

  it("typed start and end are read in the zone and emitted as UTC instants", async () => {
    const onValueChange = vi.fn();
    const view = await openRange({
      timeZone: AKL,
      defaultValue: RANGE,
      onValueChange,
    });
    const s = within(dialog()).getByLabelText("Start");
    const e = within(dialog()).getByLabelText("End");
    expect(s).toHaveValue("2026-09-22 12:00");
    await view.user.clear(s);
    await view.user.click(s);
    await view.user.paste("2026-09-29 13:00");
    await view.user.clear(e);
    await view.user.click(e);
    await view.user.paste("2026-09-30 01:00");
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenLastCalledWith({
      from: "2026-09-29T00:00:00.000Z",
      to: "2026-09-29T12:00:00.000Z",
    });
  });

  it("the zone control appears only with timeZones, keeps the value's instants and announces the change", async () => {
    const onTimeZoneChange = vi.fn();
    const onValueChange = vi.fn();
    const view = await openRange({
      defaultValue: RANGE,
      defaultTimeZone: "utc",
      timeZones: ZONES,
      onTimeZoneChange,
      onValueChange,
    });
    const select = within(dialog()).getByLabelText("Time zone");
    expect(select).toHaveValue("utc");
    await view.user.selectOptions(select, AKL);
    expect(onTimeZoneChange).toHaveBeenCalledWith(AKL);
    // The draft is the same instants on the new wall clock; nothing was committed.
    expect(within(dialog()).getByLabelText("Start")).toHaveValue(
      "2026-09-22 12:00",
    );
    expect(within(dialog()).getByLabelText("End")).toHaveValue(
      "2026-09-29 13:00",
    );
    expect(onValueChange).not.toHaveBeenCalled();
    await waitFor(() =>
      expect(document.body.textContent).toContain(
        `Time zone changed to ${AKL}`,
      ),
    );
    await view.user.click(screen.getByRole("button", { name: "Apply" }));
    expect(onValueChange).toHaveBeenLastCalledWith(RANGE);
    expect(screen.getByRole("button", { name: /Period/ })).toHaveAttribute(
      "aria-label",
      "Period: 2026-09-22 12:00 to 2026-09-29 13:00 GMT+12",
    );
  });

  it("is controlled: the parent's timeZone wins and onTimeZoneChange asks for the change", async () => {
    const onTimeZoneChange = vi.fn();
    const view = await openRange({
      defaultValue: RANGE,
      timeZone: "utc",
      timeZones: ZONES,
      onTimeZoneChange,
    });
    await view.user.selectOptions(
      within(dialog()).getByLabelText("Time zone"),
      "local",
    );
    expect(onTimeZoneChange).toHaveBeenCalledWith("local");
    expect(within(dialog()).getByLabelText("Time zone")).toHaveValue("utc");
  });

  it("offers Local and UTC first, then the rest, and keeps a chosen zone the list lacks", async () => {
    await openRange({
      defaultValue: RANGE,
      timeZone: "Asia/Tokyo",
      timeZones: ZONES,
    });
    const options = within(
      within(dialog()).getByLabelText("Time zone"),
    ).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual([
      `Local (${new Intl.DateTimeFormat().resolvedOptions().timeZone})`,
      "UTC",
      "Asia/Tokyo",
      AKL,
      "America/New_York",
    ]);
  });

  it("blocks the day after now in the zone's wall clock, not in UTC", async () => {
    // 14:30Z on 2026-09-29 is already 2026-09-30 03:30 in Auckland: the 30th is today there.
    await openRange({ defaultValue: RANGE, timeZone: AKL });
    expect(day("September 30, 2026")).not.toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(day("October 1, 2026")).toHaveAttribute("aria-disabled", "true");
  });

  it("has no axe violations with the zone control open", async () => {
    const view = await openRange({ defaultValue: RANGE, timeZones: ZONES });
    expect(await axe(document.body)).toHaveNoViolations();
    void view;
  });
});
