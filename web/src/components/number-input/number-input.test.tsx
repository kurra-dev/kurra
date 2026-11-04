import { createRef, useState } from "react";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { NumberInput } from "./index";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // CC-45: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const input = () => screen.getByRole("textbox");
const HELP = "1 to 365 days.";

// Type-only cases: never called (V1).
export function typeOnly() {
  // @ts-expect-error type is forbidden
  <NumberInput type="number" aria-label="a" />;
  // @ts-expect-error stepper needs both bounds
  <NumberInput stepper stepperName="a" aria-label="a" />;
  // @ts-expect-error stepper needs stepperName
  <NumberInput stepper min={1} max={5} aria-label="a" />;
  // @ts-expect-error asChild is forbidden
  <NumberInput asChild aria-label="a" />;
  <NumberInput stepper min={1} max={5} stepperName="a" aria-label="a" />;
}

describe("NumberInput", () => {
  it("V1 NUM-01 [unit][lint] text input with inputmode, pattern and right-aligned tabular class; decimals gives decimal; no min or max attributes", () => {
    const { unmount } = renderWithProviders(
      <NumberInput
        aria-label="Rate"
        min={1}
        max={9}
        defaultValue={5}
        aria-describedby="h"
      />,
    );
    const el = input();
    expect(el).toHaveAttribute("type", "text");
    expect(el).toHaveAttribute("inputmode", "numeric");
    expect(el).toHaveAttribute("pattern");
    expect(el).not.toHaveAttribute("min");
    expect(el).not.toHaveAttribute("max");
    expect(el).toHaveClass("text-end");
    expect(el.className).toContain("text-body-tabular");
    unmount();
    renderWithProviders(<NumberInput aria-label="Ratio" decimals={2} />);
    expect(input()).toHaveAttribute("inputmode", "decimal");
  });

  it("V2 NUM-02 [unit] wheel does not change the value; 400 with max 365 is not clamped", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <NumberInput
        aria-label="Days"
        defaultValue={90}
        min={1}
        max={365}
        aria-describedby="h"
        onValueChange={onValueChange}
      />,
    );
    fireEvent.wheel(input(), { deltaY: -100 });
    expect(input()).toHaveValue("90");
    expect(onValueChange).not.toHaveBeenCalled();
    await user.clear(input());
    await user.type(input(), "400");
    await user.tab();
    expect(input()).toHaveValue("400");
    expect(onValueChange).toHaveBeenLastCalledWith(400);
  });

  it("V3 NUM-02 NUM-05 [unit] out of range and non-numeric outcomes after blur, text kept; 10000 blurs to 10,000; 10,000 parses; FormData is canonical", async () => {
    const outcomes: unknown[] = [];
    const { user, container } = renderWithProviders(
      <form>
        <NumberInput
          aria-label="Days"
          name="days"
          min={1}
          max={365}
          aria-describedby="h"
          onValidityChange={(o) => outcomes.push(o)}
        />
        <NumberInput
          aria-label="Rate"
          name="rate"
          aria-describedby="h"
          defaultValue={null}
        />
      </form>,
    );
    const [days, rate] = screen.getAllByRole("textbox");
    await user.type(days!, "400");
    await user.tab();
    expect(days).toHaveValue("400");
    expect(days).toHaveAttribute("aria-invalid", "true");
    expect(outcomes.at(-1)).toEqual({
      tone: "error",
      message: "Enter a number from 1 to 365.",
    });
    await user.clear(days!);
    await user.type(days!, "9x");
    await user.tab();
    expect(days).toHaveValue("9x");
    expect(outcomes.at(-1)).toEqual({
      tone: "error",
      message: "Enter a number using digits only.",
    });

    await user.type(rate!, "10000");
    await user.tab();
    expect(rate).toHaveValue("10,000");
    await user.clear(rate!);
    await user.type(rate!, "10,000");
    await user.tab();
    expect(rate).toHaveValue("10,000");
    const form = container.querySelector("form")!;
    expect(new FormData(form).get("rate")).toBe("10000");
  });

  it("V4 NUM-03 [keyboard] arrows step 1, Shift steps 10, empty starts at min, Home and End need both bounds, PageUp does nothing", async () => {
    const seen: (number | null)[] = [];
    const { user, unmount } = renderWithProviders(
      <NumberInput
        aria-label="Days"
        min={1}
        max={365}
        aria-describedby="h"
        onValueChange={(v) => seen.push(v)}
      />,
    );
    input().focus();
    await user.keyboard("{ArrowUp}");
    expect(input()).toHaveValue("1");
    await user.keyboard("{ArrowUp}");
    expect(input()).toHaveValue("2");
    await user.keyboard("{Shift>}{ArrowUp}{/Shift}");
    expect(input()).toHaveValue("12");
    await user.keyboard("{ArrowDown}");
    expect(input()).toHaveValue("11");
    await user.keyboard("{PageUp}");
    expect(input()).toHaveValue("11");
    await user.keyboard("{End}");
    expect(input()).toHaveValue("365");
    await user.keyboard("{ArrowUp}");
    expect(input()).toHaveValue("365");
    await user.keyboard("{Home}");
    expect(input()).toHaveValue("1");
    await user.keyboard("{Shift>}{ArrowDown}{/Shift}");
    expect(input()).toHaveValue("1");
    expect(seen.at(-1)).toBe(1);
    unmount();

    const half = renderWithProviders(
      <NumberInput
        aria-label="Days"
        min={1}
        defaultValue={5}
        aria-describedby="h"
      />,
    );
    input().focus();
    const before = (input() as HTMLInputElement).value;
    fireEvent.keyDown(input(), { key: "End" });
    expect(input()).toHaveValue(before);
    half.unmount();

    renderWithProviders(
      <NumberInput aria-label="Empty" aria-describedby="h" />,
    );
    input().focus();
    await half.user.keyboard("{ArrowDown}");
    expect(input()).toHaveValue("0");
  });

  it("V5 NUM-04 [unit] warns once when a range has no help; the unit id is in describedby", () => {
    renderWithProviders(
      <>
        <NumberInput aria-label="Days" min={1} max={9} unit="days" />
        <NumberInput aria-label="Days2" min={1} max={9} unit="days" />
      </>,
    );
    const helpWarns = warns.mock.calls.filter((c) =>
      String(c[0]).includes("no help text"),
    );
    expect(helpWarns).toHaveLength(1);
    const unit = document.querySelector('[data-slot="number-input-unit"]')!;
    const id = unit.parentElement!.id;
    expect(id).toBeTruthy();
    expect(
      screen.getAllByRole("textbox")[0]!.getAttribute("aria-describedby"),
    ).toContain(id);
  });

  it("V5 NUM-04 [unit] no warning when help describes the field", () => {
    renderWithProviders(
      <>
        <NumberInput aria-label="Days" min={1} max={9} aria-describedby="h" />
        <p id="h">{HELP}</p>
      </>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V6 NUM-06 [axe] stepper buttons are named and step; at min the minus is aria-disabled; hold repeats", async () => {
    const { user, container } = renderWithProviders(
      <NumberInput
        aria-label="Token lifetime"
        min={1}
        max={365}
        defaultValue={2}
        aria-describedby="h"
        stepper
        stepperName="Token lifetime"
      />,
    );
    const minus = screen.getByRole("button", {
      name: "Decrease Token lifetime",
    });
    const plus = screen.getByRole("button", {
      name: "Increase Token lifetime",
    });
    expect(minus).toHaveAttribute("tabindex", "-1");
    expect(minus).not.toHaveAttribute("aria-disabled");
    await user.click(minus);
    expect(input()).toHaveValue("1");
    expect(minus).toHaveAttribute("aria-disabled", "true");
    expect(minus).toHaveAttribute("data-disabled");
    await user.click(plus);
    expect(input()).toHaveValue("2");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 NUM-06 [unit] holding a button repeats after the delay", () => {
    vi.useFakeTimers();
    try {
      renderWithProviders(
        <NumberInput
          aria-label="Days"
          min={1}
          max={365}
          defaultValue={10}
          aria-describedby="h"
          stepper
          stepperName="Days"
        />,
      );
      const plus = screen.getByRole("button", { name: "Increase Days" });
      fireEvent.pointerDown(plus, { button: 0 });
      expect(input()).toHaveValue("11");
      act(() => {
        vi.advanceTimersByTime(400 + 300);
      });
      expect(Number((input() as HTMLInputElement).value)).toBeGreaterThan(12);
      act(() => {
        fireEvent.pointerUp(window);
      });
      const held = (input() as HTMLInputElement).value;
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(input()).toHaveValue(held);
    } finally {
      vi.useRealTimers();
    }
  });

  it("V7 NUM-07 [unit] a stepper over a range of 999 warns and renders no buttons", () => {
    renderWithProviders(
      <NumberInput
        aria-label="Rate"
        min={1}
        max={100000}
        aria-describedby="h"
        stepper
        stepperName="Rate"
      />,
    );
    expect(screen.queryByRole("button")).toBeNull();
    expect(
      warns.mock.calls.filter((c) => String(c[0]).includes("NUM-07")),
    ).toHaveLength(1);
  });

  it("V8 NUM-08 [axe] no spinbutton role on the input; axe clean in the plain, error and disabled states", async () => {
    const { container } = renderWithProviders(
      <div>
        <NumberInput
          aria-label="A"
          defaultValue={600}
          unit="req/min"
          min={1}
          max={9}
          aria-describedby="h"
        />
        <NumberInput aria-label="B" defaultValue={400} invalid />
        <NumberInput aria-label="C" defaultValue={600} disabled />
      </div>,
    );
    expect(screen.queryByRole("spinbutton")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 CC-12 R-09 [unit] ref reaches the input; className and style on the root; inputClassName on the input", () => {
    const ref = createRef<HTMLInputElement>();
    const { container } = renderWithProviders(
      <NumberInput
        ref={ref}
        aria-label="A"
        className="root-x"
        style={{ marginTop: 3 }}
        inputClassName="in-x"
      />,
    );
    const root = container.querySelector(
      '[data-slot="number-input"]',
    ) as HTMLElement;
    expect(ref.current).toBe(input());
    expect(root).toHaveClass("root-x");
    expect(root.className.split(" ").pop()).toBe("root-x");
    expect(root.style.marginTop).toBe("3px");
    expect(input()).toHaveClass("in-x");
    expect(input()).not.toHaveClass("root-x");
  });

  it("V9 CC-22 [unit] controlled and uncontrolled parity; typed text that is not a number emits null and keeps the text", async () => {
    const seenU: (number | null)[] = [];
    const seenC: (number | null)[] = [];
    const u = renderWithProviders(
      <NumberInput
        aria-label="u"
        aria-describedby="h"
        onValueChange={(v) => seenU.push(v)}
      />,
    );
    await u.user.type(input(), "12a");
    u.unmount();
    function Controlled() {
      const [v, setV] = useState<number | null>(null);
      return (
        <NumberInput
          aria-label="c"
          aria-describedby="h"
          value={v}
          onValueChange={(n) => {
            seenC.push(n);
            setV(n);
          }}
        />
      );
    }
    const c = renderWithProviders(<Controlled />);
    await c.user.type(input(), "12a");
    expect(seenU).toEqual([1, 12, null]);
    expect(seenC).toEqual(seenU);
    expect(input()).toHaveValue("12a");
  });

  it("V9 CC-22 [unit] an outside value change replaces the text", () => {
    const { rerender } = renderWithProviders(
      <NumberInput aria-label="c" aria-describedby="h" value={5} />,
    );
    rerender(<NumberInput aria-label="c" aria-describedby="h" value={12345} />);
    expect(input()).toHaveValue("12,345");
  });

  it("V9 CC-25 [unit] a hidden input carries name and the canonical value; the visible input has no name", () => {
    const { container } = renderWithProviders(
      <form>
        <NumberInput
          aria-label="A"
          name="ttl"
          defaultValue={1500.5}
          decimals={2}
          aria-describedby="h"
        />
      </form>,
    );
    const hidden = container.querySelector(
      'input[type="hidden"]',
    ) as HTMLInputElement;
    expect(hidden.name).toBe("ttl");
    expect(hidden.value).toBe("1500.5");
    expect(input()).toHaveValue("1,500.5");
    expect(input()).not.toHaveAttribute("name");
  });

  it("[unit] a form reading FormData in its change handler sees the value just typed", async () => {
    const seen: (string | null)[] = [];
    const { user } = renderWithProviders(
      <form
        onChange={(e) =>
          seen.push(new FormData(e.currentTarget).get("rate") as string | null)
        }
      >
        <NumberInput
          aria-label="A"
          name="rate"
          decimals={2}
          aria-describedby="h"
        />
      </form>,
    );
    await user.type(input(), "2.5");
    expect(seen).toEqual(["2", "", "2.5"]);
  });

  it("V9 CC-27 FCC-07 [unit] unavailable is readonly and aria-disabled; steppers and keys do nothing", async () => {
    const { user } = renderWithProviders(
      <NumberInput
        aria-label="A"
        defaultValue={5}
        min={1}
        max={9}
        aria-describedby="h"
        unavailable={{ reason: "Requires upstreams:write" }}
        stepper
        stepperName="A"
      />,
    );
    expect(input()).toHaveAttribute("aria-disabled", "true");
    expect(input()).toHaveAttribute("readonly");
    input().focus();
    await user.keyboard("{ArrowUp}");
    expect(input()).toHaveValue("5");
    await user.click(screen.getByRole("button", { name: "Increase A" }));
    expect(input()).toHaveValue("5");
  });

  it("V9 CC-36 [unit] messages override the copy", async () => {
    const outcomes: unknown[] = [];
    const { user } = renderWithProviders(
      <NumberInput
        aria-label="A"
        min={1}
        max={9}
        aria-describedby="h"
        messages={{ notANumber: "Solo cifras" }}
        onValidityChange={(o) => outcomes.push(o)}
      />,
    );
    await user.type(input(), "q");
    await user.tab();
    await waitFor(() =>
      expect(outcomes.at(-1)).toEqual({
        tone: "error",
        message: "Solo cifras",
      }),
    );
  });

  it("V9 CC-26 [unit] a user validate runs after the built-in checks with the number", async () => {
    const validate = vi.fn(() => ({
      tone: "error" as const,
      message: "Even only",
    }));
    const { user } = renderWithProviders(
      <NumberInput aria-label="A" aria-describedby="h" validate={validate} />,
    );
    await user.type(input(), "3");
    await user.tab();
    expect(validate).toHaveBeenCalledWith(3, expect.anything());
    expect(input()).toHaveAttribute("aria-invalid", "true");
  });

  it("V3 NUM-02 [unit] range messages for one bound", async () => {
    const outcomes: { message?: unknown }[] = [];
    const { user } = renderWithProviders(
      <NumberInput
        aria-label="A"
        min={5}
        aria-describedby="h"
        onValidityChange={(o) => outcomes.push(o ?? {})}
      />,
    );
    await user.type(input(), "2");
    await user.tab();
    expect(outcomes.at(-1)?.message).toBe("Enter a number that is 5 or more.");
  });

  it("CC-36 every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <NumberInput
        aria-label="Days"
        min={1}
        max={5}
        stepper
        stepperName="Days"
        defaultValue={9}
        aria-describedby="h"
      />,
      { locale: "en-XA" },
    );
    await waitFor(() =>
      expect(
        container.querySelector("[data-slot=number-input-increase]"),
      ).toHaveAttribute("aria-label", expect.not.stringContaining("Increase")),
    );
    expect(untranslatedText(container, { allow: ["Days"] })).toEqual([]);
  });
});
