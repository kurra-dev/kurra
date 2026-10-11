import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";

import { Field, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  NumericStepper,
  numericStepperVariants,
  useNumericStepper,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  errors.mockRestore();
  warns.mockRestore();
});

// CC-45: no console.error outside the cases that expect one.
const noErrors = () => expect(errors).not.toHaveBeenCalled();
const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));
const errored = (fragment: string) =>
  errors.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const LABEL = "Versions to keep";
type Props = Partial<React.ComponentProps<typeof NumericStepper>>;
function Basic(props: Props) {
  return (
    <NumericStepper
      label={LABEL}
      min={1}
      max={90}
      defaultValue={30}
      unit="versions"
      {...props}
    />
  );
}
const input = () => screen.getByRole("spinbutton");
const dec = () => screen.getByRole("button", { name: `Decrease ${LABEL}` });
const inc = () => screen.getByRole("button", { name: `Increase ${LABEL}` });
const text = () => (input() as HTMLInputElement).value;
const hintEl = () =>
  document.querySelector<HTMLElement>('[data-slot="numeric-stepper-hint"]');

describe("numeric-stepper", () => {
  it("V1 CC-12 [unit] ref reaches the root, inputRef the input", () => {
    const ref = createRef<HTMLDivElement>();
    const inputRef = createRef<HTMLInputElement>();
    renderWithProviders(<Basic ref={ref} inputRef={inputRef} />);
    expect(ref.current).toBe(
      document.querySelector('[data-slot="numeric-stepper"]'),
    );
    expect(ref.current).toHaveAttribute("role", "group");
    expect(ref.current).toHaveAccessibleName(LABEL);
    expect(inputRef.current).toBe(input());
    noErrors();
  });

  it("V2 CC-13 CC-14 [unit] className is last, style merges, slots present", () => {
    renderWithProviders(
      <Basic className="custom-class" style={{ color: "red" }} />,
    );
    const root = document.querySelector<HTMLElement>(
      '[data-slot="numeric-stepper"]',
    )!;
    const classes = root.className.split(" ");
    expect(classes[classes.length - 1]).toBe("custom-class");
    expect(root.style.color).toBe("red");
    expect(numericStepperVariants()).toContain("gap-2");
    expect(dec()).toHaveAttribute("data-slot", "numeric-stepper-decrease");
    expect(inc()).toHaveAttribute("data-slot", "numeric-stepper-increase");
    expect(
      document.querySelector('[data-slot="numeric-stepper-input"]'),
    ).toContainElement(input());
    noErrors();
  });

  it("V2 CC-20 [unit] data-* on the root mirror invalid, disabled, unavailable, required", () => {
    const { rerender } = renderWithProviders(<Basic invalid required />);
    const root = document.querySelector('[data-slot="numeric-stepper"]')!;
    expect(root).toHaveAttribute("data-invalid");
    expect(root).toHaveAttribute("aria-invalid", "true");
    expect(root).toHaveAttribute("data-required");
    rerender(<Basic disabled />);
    expect(root).toHaveAttribute("data-disabled");
    rerender(<Basic unavailable={{ reason: "No access" }} />);
    expect(root).toHaveAttribute("data-unavailable");
  });

  it("V3 CC-22 [unit] controlled and uncontrolled make the same calls", async () => {
    const un = vi.fn();
    const co = vi.fn();
    function Controlled() {
      const [v, setV] = useState<number | null>(30);
      return (
        <Basic
          defaultValue={undefined}
          value={v}
          onValueChange={(n) => {
            co(n);
            setV(n);
          }}
        />
      );
    }
    const a = renderWithProviders(<Basic onValueChange={un} />);
    await a.user.click(inc());
    await a.user.click(inc());
    await a.user.click(dec());
    a.unmount();
    const b = renderWithProviders(<Controlled />);
    await b.user.click(inc());
    await b.user.click(inc());
    await b.user.click(dec());
    expect(co.mock.calls).toEqual(un.mock.calls);
    expect(un.mock.calls).toEqual([[31], [32], [31]]);
    expect(text()).toBe("31");
    noErrors();
  });

  it("V3 CC-22 [unit] a controlled value replaces typed text; null is a real value", () => {
    const { rerender } = renderWithProviders(<Basic value={5} />);
    expect(text()).toBe("5");
    rerender(<Basic value={null} />);
    expect(text()).toBe("");
    expect(input()).not.toHaveAttribute("aria-valuenow");
    rerender(<Basic value={12} />);
    expect(text()).toBe("12");
    expect(input()).toHaveAttribute("aria-valuenow", "12");
  });

  it("V4 STP-04 [keyboard][unit] arrows by 1, Page keys by 10, Home and End, stopping at the bounds", async () => {
    const spy = vi.fn();
    const { user } = renderWithProviders(
      <Basic defaultValue={50} onValueChange={spy} />,
    );
    input().focus();
    await user.keyboard("{ArrowUp}");
    expect(text()).toBe("51");
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(text()).toBe("49");
    await user.keyboard("{PageUp}");
    expect(text()).toBe("59");
    await user.keyboard("{PageDown}{PageDown}");
    expect(text()).toBe("39");
    await user.keyboard("{Home}");
    expect(text()).toBe("1");
    await user.keyboard("{PageDown}{ArrowDown}");
    expect(text()).toBe("1");
    await user.keyboard("{End}");
    expect(text()).toBe("90");
    await user.keyboard("{PageUp}{ArrowUp}");
    expect(text()).toBe("90");
    expect(spy).toHaveBeenLastCalledWith(90);
    expect(spy).toHaveBeenCalledTimes(8);
    noErrors();
  });

  it("V4 STP-04 [keyboard] Tab order is minus, input, plus; Enter and Space activate a button", async () => {
    const { user } = renderWithProviders(<Basic />);
    await user.tab();
    expect(dec()).toHaveFocus();
    await user.tab();
    expect(input()).toHaveFocus();
    await user.tab();
    expect(inc()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(text()).toBe("31");
    await user.keyboard(" ");
    expect(text()).toBe("32");
    await user.tab({ shift: true });
    await user.tab({ shift: true });
    await user.keyboard("{Enter}");
    expect(text()).toBe("31");
  });

  it("V5 STP-02 [axe][unit] spinbutton attributes; at the minimum Decrease is aria-disabled, keeps focus, ignores click, hint linked", async () => {
    const spy = vi.fn();
    const { user, container } = renderWithProviders(
      <Basic defaultValue={2} onValueChange={spy} />,
    );
    expect(input()).toHaveAttribute("aria-valuemin", "1");
    expect(input()).toHaveAttribute("aria-valuemax", "90");
    expect(input()).toHaveAttribute("aria-valuenow", "2");
    expect(input()).toHaveAttribute("inputmode", "numeric");
    expect(dec()).not.toHaveAttribute("aria-disabled");
    await user.click(dec());
    expect(dec()).toHaveAttribute("aria-disabled", "true");
    expect(dec()).toHaveAttribute("data-disabled");
    expect(dec()).not.toBeDisabled();
    expect(dec()).toHaveFocus();
    spy.mockClear();
    await user.click(dec());
    await user.keyboard("{Enter}");
    expect(spy).not.toHaveBeenCalled();
    expect(text()).toBe("1");
    expect(dec()).toHaveFocus();
    const hint = hintEl()!;
    expect(hint).toHaveTextContent("The minimum is 1.");
    expect(input().getAttribute("aria-describedby")).toContain(hint.id);
    expect(inc()).not.toHaveAttribute("aria-disabled");
    expect(await axe(container)).toHaveNoViolations();
    noErrors();
  });

  it("V5 STP-02 [unit] at the maximum Increase is aria-disabled with the maximum hint", () => {
    renderWithProviders(<Basic defaultValue={90} />);
    expect(inc()).toHaveAttribute("aria-disabled", "true");
    expect(dec()).not.toHaveAttribute("aria-disabled");
    expect(hintEl()).toHaveTextContent("The maximum is 90.");
  });

  it("V6 STP-04 [unit] holding Increase repeats first at 400 ms, then 10 a second, never above max", () => {
    vi.useFakeTimers();
    const spy = vi.fn();
    renderWithProviders(
      <Basic defaultValue={10} max={15} onValueChange={spy} />,
    );
    const button = inc();
    fireEvent.pointerDown(button, { button: 0 });
    expect(spy.mock.calls).toEqual([[11]]);
    act(() => void vi.advanceTimersByTime(399));
    expect(spy).toHaveBeenCalledTimes(1);
    // The 400 ms delay arms the interval; the first repeat lands 100 ms after it.
    act(() => void vi.advanceTimersByTime(1 + 100));
    expect(spy).toHaveBeenCalledTimes(2);
    act(() => void vi.advanceTimersByTime(99));
    expect(spy).toHaveBeenCalledTimes(2);
    act(() => void vi.advanceTimersByTime(1));
    expect(spy).toHaveBeenCalledTimes(3);
    act(() => void vi.advanceTimersByTime(5000));
    expect(spy.mock.calls.map((c) => c[0])).toEqual([11, 12, 13, 14, 15]);
    expect(text()).toBe("15");
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).not.toBeDisabled();
    fireEvent.pointerUp(window);
    noErrors();
  });

  it("V6 STP-04 [unit] release stops the repeat; a held Enter key repeats too and keyup stops it", () => {
    vi.useFakeTimers();
    const spy = vi.fn();
    renderWithProviders(<Basic defaultValue={10} onValueChange={spy} />);
    fireEvent.pointerDown(inc(), { button: 0 });
    act(() => void vi.advanceTimersByTime(700));
    fireEvent.pointerUp(window);
    const n = spy.mock.calls.length;
    act(() => void vi.advanceTimersByTime(1000));
    expect(spy.mock.calls.length).toBe(n);
    expect(n).toBe(4);
    spy.mockClear();
    fireEvent.keyDown(dec(), { key: "Enter" });
    fireEvent.keyDown(dec(), { key: "Enter", repeat: true });
    act(() => void vi.advanceTimersByTime(600));
    fireEvent.keyUp(dec(), { key: "Enter" });
    const k = spy.mock.calls.length;
    expect(k).toBe(3);
    act(() => void vi.advanceTimersByTime(1000));
    expect(spy.mock.calls.length).toBe(k);
  });

  it("V7 STP-03 [unit] typing 500 does not clamp; blur keeps it, sets aria-invalid, reports, no validation on focus or keystroke", async () => {
    const onInvalidInput = vi.fn();
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        max={90}
        onInvalidInput={onInvalidInput}
        onValueChange={onValueChange}
      />,
    );
    await user.click(input());
    expect(input()).not.toHaveAttribute("aria-invalid");
    await user.clear(input());
    await user.type(input(), "500");
    expect(text()).toBe("500");
    expect(input()).not.toHaveAttribute("aria-invalid");
    expect(onInvalidInput).not.toHaveBeenCalled();
    await user.tab();
    expect(text()).toBe("500");
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(onInvalidInput).toHaveBeenCalledTimes(1);
    expect(onInvalidInput).toHaveBeenCalledWith({
      text: "500",
      message: "Enter a whole number from 1 to 90.",
    });
    expect(onValueChange).not.toHaveBeenCalled();
    // Fixing the text clears the error at once and commits on blur.
    await user.click(input());
    await user.clear(input());
    await user.type(input(), "45");
    expect(input()).not.toHaveAttribute("aria-invalid");
    await user.tab();
    expect(onValueChange).toHaveBeenLastCalledWith(45);
    noErrors();
  });

  it("V7 STP-03 [unit] Enter validates like blur and blocks the form submit only when invalid", async () => {
    const submit = vi.fn((e: React.FormEvent) => e.preventDefault());
    const onInvalidInput = vi.fn();
    const { user } = renderWithProviders(
      <form onSubmit={submit}>
        <Basic onInvalidInput={onInvalidInput} name="keep" />
        <button type="submit">Save</button>
      </form>,
    );
    await user.clear(input());
    await user.type(input(), "999{Enter}");
    expect(onInvalidInput).toHaveBeenCalledTimes(1);
    expect(submit).not.toHaveBeenCalled();
    await user.clear(input());
    await user.type(input(), "7{Enter}");
    expect(submit).toHaveBeenCalledTimes(1);
  });

  it("V8 STP-01 [unit] dev error for a span of 100, fractional bounds, and max not above min; typed 1.5 is invalid", async () => {
    const { rerender, user } = renderWithProviders(<Basic min={0} max={100} />);
    expect(errored("STP-01")).toBe(true);
    errors.mockClear();
    rerender(<Basic min={0} max={99} />);
    expect(errors).not.toHaveBeenCalled();
    rerender(<Basic min={0.5} max={10} />);
    expect(errored("STP-01")).toBe(true);
    errors.mockClear();
    rerender(<Basic min={5} max={5} />);
    expect(errored("STP-02")).toBe(true);
    errors.mockClear();
    const onInvalidInput = vi.fn();
    rerender(
      <Basic
        min={1}
        max={10}
        defaultValue={3}
        onInvalidInput={onInvalidInput}
      />,
    );
    await user.clear(input());
    await user.type(input(), "1.5");
    await user.tab();
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(onInvalidInput).toHaveBeenCalledWith({
      text: "1.5",
      message: "Enter a whole number from 1 to 10.",
    });
    expect(errors).not.toHaveBeenCalled();
  });

  it("V9 CC-27 [unit][axe] disabled disables all three parts", async () => {
    const spy = vi.fn();
    const { user, container } = renderWithProviders(
      <Basic disabled onValueChange={spy} />,
    );
    expect(dec()).toBeDisabled();
    expect(inc()).toBeDisabled();
    expect(input()).toBeDisabled();
    await user.click(inc());
    expect(spy).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 CC-27 [unit][axe] unavailable keeps the parts focusable, blocks change and shows the reason", async () => {
    const spy = vi.fn();
    const { user, container } = renderWithProviders(
      <Basic
        unavailable={{ reason: "Requires upstreams:write" }}
        onValueChange={spy}
      />,
    );
    expect(inc()).not.toBeDisabled();
    expect(inc()).toHaveAttribute("aria-disabled", "true");
    expect(input()).toHaveAttribute("aria-disabled", "true");
    await user.click(inc());
    fireEvent.pointerDown(inc(), { button: 0 });
    fireEvent.pointerUp(window);
    input().focus();
    await user.keyboard("{ArrowUp}");
    expect(spy).not.toHaveBeenCalled();
    expect(text()).toBe("30");
    await user.tab();
    expect(inc()).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 STP-05 [axe] buttons carry the names Decrease and Increase plus the label", () => {
    renderWithProviders(<Basic label="Versions to keep" />);
    expect(
      screen.getByRole("button", { name: "Decrease Versions to keep" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Increase Versions to keep" }),
    ).toBeInTheDocument();
  });

  it("V11 STP-06 [unit] the unit is text outside the input and the control", () => {
    renderWithProviders(<Basic unit="versions" />);
    const unit = document.querySelector('[data-slot="numeric-stepper-unit"]')!;
    expect(unit).toHaveTextContent("versions");
    expect(input().contains(unit)).toBe(false);
    expect(unit.closest('[data-slot="numeric-stepper-input"]')).toBeNull();
    expect(text()).toBe("30");
  });

  it("V12 STP-07 [unit] warns inside a table and a toolbar", () => {
    const table = renderWithProviders(
      <table>
        <tbody>
          <tr>
            <td>
              <Basic />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warned("STP-07")).toBe(true);
    table.unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <div role="toolbar" aria-label="Actions">
        <Basic />
      </div>,
    );
    expect(warned("STP-07")).toBe(true);
  });

  it("V12 STP-07 [unit] no warning in a plain form", () => {
    renderWithProviders(<Basic />);
    expect(warned("STP-07")).toBe(false);
  });

  it("V13 CC-25 [unit] the hidden value is a dot-decimal string, empty when null", async () => {
    const { user } = renderWithProviders(
      <form aria-label="rule">
        <Basic name="keep" />
      </form>,
    );
    const form = screen.getByRole("form") as HTMLFormElement;
    expect(new FormData(form).get("keep")).toBe("30");
    await user.click(inc());
    expect(new FormData(form).get("keep")).toBe("31");
    await user.clear(input());
    await user.tab();
    expect(new FormData(form).get("keep")).toBe("");
    // The visible input never posts.
    expect([...new FormData(form).keys()]).toEqual(["keep"]);
  });

  it("V14 CC-36 [unit] messages override every copy", async () => {
    const onInvalidInput = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        defaultValue={1}
        onInvalidInput={onInvalidInput}
        messages={{
          decreaseLabel: (l) => `Less ${l}`,
          increaseLabel: (l) => `More ${l}`,
          atMinimum: (n) => `Floor ${n}`,
          invalidNumber: (lo, hi) => `Between ${lo} and ${hi}`,
        }}
      />,
    );
    expect(screen.getByRole("button", { name: `Less ${LABEL}` })).toBeTruthy();
    expect(screen.getByRole("button", { name: `More ${LABEL}` })).toBeTruthy();
    expect(hintEl()).toHaveTextContent("Floor 1");
    await user.clear(input());
    await user.type(input(), "0");
    await user.tab();
    expect(onInvalidInput).toHaveBeenCalledWith({
      text: "0",
      message: "Between 1 and 90",
    });
  });

  it("V14 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(<Basic defaultValue={1} />, {
      locale: "en-XA",
    });
    await waitFor(() => expect(hintEl()?.textContent).not.toContain("minimum"));
    expect(untranslatedText(container, { allow: [LABEL] })).toEqual([]);
  });

  it("V14 CC-45 [axe] no violations by default, invalid and with a described-by", async () => {
    const a = renderWithProviders(<Basic />);
    expect(await axe(a.container)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(<Basic invalid aria-describedby="extra" />);
    expect(await axe(b.container)).toHaveNoViolations();
    noErrors();
  });

  it("CC-26 [unit] Field wires the label, described-by and invalid", async () => {
    function InField() {
      const [error, setError] = useState<string | undefined>();
      return (
        <Field error={error}>
          <FieldLabel>Days until expiry</FieldLabel>
          <Basic
            label="Days until expiry"
            onInvalidInput={(i) => setError(i.message)}
          />
        </Field>
      );
    }
    const { user } = renderWithProviders(<InField />);
    const spin = screen.getByRole("spinbutton", { name: "Days until expiry" });
    await user.clear(spin);
    await user.type(spin, "500");
    // Leave the whole field: Field arms its message on a blur that exits it.
    await user.tab();
    await user.tab();
    const msg = document.querySelector('[data-slot="field-error"]')!;
    expect(msg).toHaveTextContent("Enter a whole number from 1 to 90.");
    expect(spin).toHaveAttribute("aria-invalid", "true");
    expect(spin.getAttribute("aria-describedby")).toContain(msg.id);
  });

  it("CC-26 [unit] a disabled Field disables the whole stepper", () => {
    renderWithProviders(
      <Field disabled>
        <Basic />
      </Field>,
    );
    expect(input()).toBeDisabled();
    expect(inc()).toBeDisabled();
  });

  it("useNumericStepper [unit] exposes the state and step for number-input", () => {
    let api!: ReturnType<typeof useNumericStepper>;
    function Probe() {
      api = useNumericStepper({ min: 0, max: 5, defaultValue: 2 });
      return null;
    }
    renderWithProviders(<Probe />);
    expect(api.value).toBe(2);
    act(() => void api.stepBy(10));
    expect(api.value).toBe(5);
    expect(api.atMax).toBe(true);
  });
});
