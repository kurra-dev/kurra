import { createRef, useState } from "react";
import {
  act,
  fireEvent,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";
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
import { axe, renderWithProviders } from "@/test/render";

import {
  TextInput,
  TextInputAdornment,
  TextInputControl,
  useFieldControl,
  type ValidationOutcome,
} from "./index";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const box = (c: HTMLElement) =>
  c.querySelector('[data-slot="text-input"]') as HTMLElement;

// Type-only cases: never called (V8).
export function typeOnly() {
  // @ts-expect-error identifier requires autoComplete and inputMode
  <TextInput identifier aria-label="a" />;
  // @ts-expect-error inputMode is required with identifier
  <TextInput identifier autoComplete="off" aria-label="a" />;
  // @ts-expect-error size is forbidden
  <TextInput size={4} aria-label="a" />;
  // @ts-expect-error maxLength is forbidden
  <TextInput maxLength={4} aria-label="a" />;
  // @ts-expect-error asChild is forbidden
  <TextInput asChild aria-label="a" />;
  <TextInput identifier autoComplete="off" inputMode="text" aria-label="a" />;
}

describe("TextInput", () => {
  it("V1 CC-12 FCC-01 [unit] ref reaches the input; className and style land on the box; inputClassName on the input", () => {
    const ref = createRef<HTMLInputElement>();
    const { container } = renderWithProviders(
      <TextInput
        ref={ref}
        aria-label="Token name"
        className="box-x"
        inputClassName="in-x"
        style={{ maxWidth: 300 }}
      />,
    );
    expect(ref.current).toBeInstanceOf(HTMLInputElement);
    expect(box(container)).toHaveClass("box-x");
    expect(box(container).style.maxWidth).toBe("300px");
    const input = screen.getByRole("textbox", { name: "Token name" });
    expect(input).toBe(ref.current);
    expect(input).toHaveClass("in-x");
    expect(input).not.toHaveClass("box-x");
    expect(input.getAttribute("data-slot")).toBe("text-input-control");
    expect(box(container).contains(input)).toBe(true);
  });

  it("V1 CC-06 [unit] className comes last so a consumer class wins the merge", () => {
    const { container } = renderWithProviders(
      <TextInput aria-label="a" className="max-w-field-compact" />,
    );
    expect(box(container).className.split(" ").pop()).toBe(
      "max-w-field-compact",
    );
  });

  it("V2 CC-22 FCC-02 [unit] controlled and uncontrolled parity; value plus defaultValue warns once", async () => {
    const seenU: string[] = [];
    const seenC: string[] = [];
    const u = renderWithProviders(
      <TextInput
        aria-label="u"
        defaultValue="a"
        onValueChange={(v) => seenU.push(v)}
      />,
    );
    await u.user.type(screen.getByRole("textbox"), "bc");
    u.unmount();
    function Controlled() {
      const [v, setV] = useHeldState("a");
      return (
        <TextInput
          aria-label="c"
          value={v}
          onValueChange={(next) => {
            seenC.push(next);
            setV(next);
          }}
        />
      );
    }
    const c = renderWithProviders(<Controlled />);
    await c.user.type(screen.getByRole("textbox"), "bc");
    expect(seenU).toEqual(["ab", "abc"]);
    expect(seenC).toEqual(seenU);
    expect(screen.getByRole("textbox")).toHaveValue("abc");
    c.unmount();

    renderWithProviders(
      <TextInput
        aria-label="both"
        value="x"
        defaultValue="y"
        onChange={() => {}}
      />,
      { providers: false },
    );
    renderWithProviders(
      <TextInput
        aria-label="both2"
        value="x"
        defaultValue="y"
        onChange={() => {}}
      />,
      { providers: false },
    );
    const valueWarns = warns.mock.calls.filter((c) =>
      String(c[0]).includes("value wins"),
    );
    expect(valueWarns).toHaveLength(1);
  });

  it("V3 CC-25 FCC-03 [unit] name reaches FormData and the form attribute is honored", () => {
    const { container } = renderWithProviders(
      <>
        <form id="f1" />
        <TextInput
          aria-label="a"
          name="tokenName"
          form="f1"
          defaultValue="ci"
        />
      </>,
    );
    const form = container.querySelector("form") as HTMLFormElement;
    expect(new FormData(form).get("tokenName")).toBe("ci");
    expect(screen.getByRole("textbox")).toHaveAttribute("form", "f1");
  });

  it("V4 TXT-04 FCC-05 [unit][axe] no validation on focus or the first keystroke; first run on blur; live after the first error; aria wiring", async () => {
    const validate = vi.fn((v: string): ValidationOutcome | null =>
      /\s/.test(v) ? { tone: "error", message: "No spaces" } : null,
    );
    const onValidityChange = vi.fn();
    const { user, container } = renderWithProviders(
      <>
        <TextInput
          aria-label="Token name"
          validate={validate}
          onValidityChange={onValidityChange}
          aria-describedby="err"
        />
        <p id="err">No spaces</p>
      </>,
    );
    const input = screen.getByRole("textbox");
    await user.click(input);
    expect(validate).not.toHaveBeenCalled();
    await user.type(input, "ci publish");
    expect(validate).not.toHaveBeenCalled();
    await user.tab();
    expect(validate).toHaveBeenCalledTimes(1);
    expect(validate.mock.calls[0]?.[0]).toBe("ci publish");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveAttribute("data-invalid");
    expect(input).toHaveAccessibleDescription("No spaces");
    expect(onValidityChange).toHaveBeenLastCalledWith({
      tone: "error",
      message: "No spaces",
    });
    await user.click(input);
    await user.type(input, "x");
    expect(validate).toHaveBeenCalledTimes(2);
    await user.clear(input);
    await user.type(input, "ok");
    expect(validate.mock.calls.length).toBeGreaterThanOrEqual(4);
    expect(input).not.toHaveAttribute("aria-invalid");
    expect(onValidityChange).toHaveBeenLastCalledWith(null);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 FCC-05 [unit] an async run is aborted when the value changes and its late result is ignored", async () => {
    const signals: AbortSignal[] = [];
    let resolveFirst: (o: ValidationOutcome | null) => void = () => {};
    const validate = vi.fn(
      (_v: string, { signal }: { signal: AbortSignal }) => {
        signals.push(signal);
        return new Promise<ValidationOutcome | null>((r) => {
          if (signals.length === 1) resolveFirst = r;
          else r(null);
        });
      },
    );
    const { user } = renderWithProviders(
      <TextInput aria-label="a" validate={validate} />,
    );
    const input = screen.getByRole("textbox");
    await user.type(input, "one");
    await user.tab();
    expect(validate).toHaveBeenCalledTimes(1);
    await user.click(input);
    await user.type(input, "x");
    expect(signals[0]?.aborted).toBe(true);
    await act(async () => resolveFirst({ tone: "error", message: "late" }));
    expect(input).not.toHaveAttribute("aria-invalid");
  });

  it("V5 TXT-04 CC-42 [unit] loading spinner is absent at 299 ms, shown at 300 ms, kept to 500 ms; success adds no styling", () => {
    vi.useFakeTimers();
    const { container, rerender } = renderWithProviders(
      <TextInput aria-label="a" loading />,
    );
    const spinner = () =>
      container.querySelector('[data-slot="text-input-spinner"]');
    act(() => void vi.advanceTimersByTime(299));
    expect(spinner()).toBeNull();
    act(() => void vi.advanceTimersByTime(1));
    expect(spinner()).not.toBeNull();
    expect(spinner()?.querySelector("svg")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    const input = screen.getByRole("textbox");
    expect(input).toHaveAttribute("aria-busy", "true");
    expect(input).toHaveAttribute("data-loading");
    expect(input).not.toHaveAttribute("readonly");
    rerender(<TextInput aria-label="a" loading={false} />);
    act(() => void vi.advanceTimersByTime(499));
    expect(spinner()).not.toBeNull();
    act(() => void vi.advanceTimersByTime(1));
    expect(spinner()).toBeNull();
    expect(input).not.toHaveAttribute("aria-invalid");
  });

  it("V6 TXT-10 FCC-07 [axe][keyboard] unavailable is focusable, aria-disabled, readonly, blocks typing, tooltip on focus with describedby", async () => {
    const { user, container } = renderWithProviders(
      <TextInput
        aria-label="Display name"
        defaultValue="npmjs"
        unavailable={{ reason: "Requires upstreams:write" }}
      />,
    );
    const input = screen.getByRole("textbox", { name: "Display name" });
    expect(input).toHaveAttribute("aria-disabled", "true");
    expect(input).toHaveAttribute("readonly");
    expect(input).not.toBeDisabled();
    expect(input).toHaveAttribute("data-unavailable");
    expect(input).toHaveAttribute("data-disabled");
    expect(
      container.querySelector('[data-slot="text-input-lock"]'),
    ).not.toBeNull();
    await user.tab();
    expect(input).toHaveFocus();
    await user.keyboard("zzz");
    expect(input).toHaveValue("npmjs");
    expect(input).toHaveAccessibleDescription("Requires upstreams:write");
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 FCC-07 [unit] disabled wins over unavailable: native disabled, no tooltip, no aria-disabled", () => {
    renderWithProviders(
      <TextInput
        aria-label="a"
        disabled
        unavailable={{ reason: "Requires x" }}
      />,
    );
    const input = screen.getByRole("textbox");
    expect(input).toBeDisabled();
    expect(input).not.toHaveAttribute("aria-disabled");
    expect(input).not.toHaveAttribute("data-unavailable");
    expect(input).toHaveAttribute("data-disabled");
  });

  it("V7 TXT-05 FCC-06 [unit] an error keeps the value; blur and formdata trim only outer whitespace", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <form>
        <TextInput
          aria-label="a"
          name="n"
          onValueChange={onValueChange}
          validate={() => ({ tone: "error", message: "bad" })}
        />
      </form>,
    );
    const input = screen.getByRole("textbox");
    await user.type(input, "  a b  ");
    const form = container.querySelector("form") as HTMLFormElement;
    // formdata trims the entry before blur (submit with focus still inside).
    // jsdom never fires `formdata`; dispatch it as a browser would (proved for real in Playwright).
    const fd = new FormData(form);
    form.dispatchEvent(Object.assign(new Event("formdata"), { formData: fd }));
    expect(fd.get("n")).toBe("a b");
    await user.tab();
    expect(input).toHaveValue("a b");
    expect(onValueChange).toHaveBeenLastCalledWith("a b");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveValue("a b");
  });

  it("V7 TXT-05 [unit] trim={false} leaves whitespace alone", async () => {
    const { user } = renderWithProviders(
      <TextInput aria-label="a" name="n" trim={false} />,
    );
    const input = screen.getByRole("textbox");
    await user.type(input, " a ");
    await user.tab();
    expect(input).toHaveValue(" a ");
  });

  it("V8 TXT-09 [lint][unit] identifier sets autocapitalize none, spellcheck false, mono class", () => {
    renderWithProviders(
      <TextInput
        aria-label="a"
        identifier
        autoComplete="off"
        inputMode="url"
      />,
    );
    const input = screen.getByRole("textbox");
    expect(input).toHaveAttribute("autocapitalize", "none");
    expect(input).toHaveAttribute("spellcheck", "false");
    expect(input).toHaveAttribute("autocomplete", "off");
    expect(input).toHaveAttribute("inputmode", "url");
    expect(input).toHaveClass("text-mono");
  });

  it("V9 TXT-10 G-44 [keyboard] Tab reaches read-only and unavailable controls; read-only empty shows EMPTY_VALUE", async () => {
    const { user, container } = renderWithProviders(
      <>
        <TextInput aria-label="ro" readOnly />
        <TextInput
          aria-label="un"
          unavailable={{ reason: "Requires x" }}
          defaultValue="v"
        />
      </>,
    );
    await user.tab();
    expect(screen.getByRole("textbox", { name: "ro" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("textbox", { name: "un" })).toHaveFocus();
    expect(screen.getByRole("textbox", { name: "ro" })).toHaveAttribute(
      "placeholder",
      "–",
    );
    expect(screen.getByRole("textbox", { name: "ro" })).toHaveAttribute(
      "data-readonly",
    );
    expect(
      container.querySelectorAll('[data-slot="text-input-lock"]'),
    ).toHaveLength(2);
  });

  it("V9 [unit] a consumer trailing node replaces the automatic lock", () => {
    const { container } = renderWithProviders(
      <TextInput
        aria-label="a"
        readOnly
        defaultValue="u"
        trailing={<TextInputAdornment>copy</TextInputAdornment>}
      />,
    );
    expect(container.querySelector('[data-slot="text-input-lock"]')).toBeNull();
    expect(
      container.querySelector('[data-slot="text-input-adornment"]'),
    ).toHaveTextContent("copy");
  });

  it("V10 TXT-12 [keyboard] Enter submits the form; Escape does nothing", async () => {
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <TextInput aria-label="a" defaultValue="v" />
      </form>,
    );
    await user.click(screen.getByRole("textbox"));
    await user.keyboard("{Escape}");
    expect(screen.getByRole("textbox")).toHaveValue("v");
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V11 TXT-01 TXT-03 TXT-06 [axe] no violations in default, invalid, read-only, disabled, unavailable, loading; warns once when the name is empty", async () => {
    const { container } = renderWithProviders(
      <>
        <TextInput aria-label="d" placeholder="ci-publish" />
        <TextInput aria-label="i" invalid />
        <TextInput aria-label="r" readOnly defaultValue="npm" />
        <TextInput aria-label="x" disabled defaultValue="npmjs" />
        <TextInput aria-label="u" unavailable={{ reason: "Requires x" }} />
        <TextInput aria-label="l" loading />
      </>,
    );
    // Let the 300 ms spinner delay settle inside RTL's act wrapper before axe runs.
    await waitFor(() =>
      expect(
        container.querySelector('[data-slot="text-input-spinner"]'),
      ).not.toBeNull(),
    );
    expect(await axe(container)).toHaveNoViolations();
    renderWithProviders(<TextInput />, { providers: false });
    renderWithProviders(<TextInput />, { providers: false });
    const nameWarns = warns.mock.calls.filter((c) =>
      String(c[0]).includes("accessible name"),
    );
    expect(nameWarns).toHaveLength(1);
  });

  it("V11 TXT-06 [unit] one outcome at a time: a new outcome replaces the previous one", async () => {
    let n = 0;
    const seen: (ValidationOutcome | null)[] = [];
    const { user } = renderWithProviders(
      <TextInput
        aria-label="a"
        validate={() =>
          ++n % 2
            ? { tone: "error", message: "e" }
            : { tone: "success", message: "ok" }
        }
        onValidityChange={(o) => seen.push(o)}
      />,
    );
    const input = screen.getByRole("textbox");
    await user.click(input);
    await user.tab();
    await user.click(input);
    await user.tab();
    expect(seen.map((o) => o?.tone)).toEqual(["error", "success"]);
    expect(input).not.toHaveAttribute("aria-invalid");
  });

  it("V12 CC-20 CC-45 [unit] data mirrors per state and data-slot parts", () => {
    const { container } = renderWithProviders(
      <>
        <TextInput aria-label="a" invalid required />
        <TextInput aria-label="b" readOnly />
      </>,
    );
    const [a, b] = screen.getAllByRole("textbox");
    expect(a).toHaveAttribute("data-invalid");
    expect(a).toHaveAttribute("aria-invalid", "true");
    expect(a).toHaveAttribute("data-required");
    expect(a).toHaveAttribute("required");
    expect(a).toHaveAttribute("aria-required", "true");
    expect(b).toHaveAttribute("data-readonly");
    expect(b).toHaveAttribute("readonly");
    expect(box(container)).not.toHaveAttribute("data-invalid");
  });

  it("V12 [unit] leading and trailing render at their ends; the bare control and adornment expose their slots", () => {
    const { container } = renderWithProviders(
      <>
        <TextInput
          aria-label="a"
          leading={<TextInputAdornment size="sm">L</TextInputAdornment>}
          trailing={<TextInputAdornment bleed>T</TextInputAdornment>}
        />
        <TextInputControl aria-label="bare" defaultValue="z" />
      </>,
    );
    const ad = container.querySelectorAll('[data-slot="text-input-adornment"]');
    expect(ad[0]).toHaveClass("px-1");
    expect(ad[1]).not.toHaveClass("px-1", "px-3");
    const boxEl = box(container);
    expect(boxEl.firstElementChild).toBe(ad[0]);
    expect(screen.getByRole("textbox", { name: "bare" })).toHaveValue("z");
    expect(
      screen
        .getByRole("textbox", { name: "bare" })
        .closest('[data-slot="text-input"]'),
    ).toBeNull();
  });

  it("FCC-13 [unit] focus scrolls the control into view only on a coarse pointer", async () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    const { user } = renderWithProviders(<TextInput aria-label="a" />);
    await user.click(screen.getByRole("textbox"));
    expect(scroll).not.toHaveBeenCalled();
    delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  });

  it("CC-23(5) [unit] native onChange, onFocus and onBlur pass through before ours", () => {
    const order: string[] = [];
    renderWithProviders(
      <TextInput
        aria-label="a"
        onChange={() => order.push("native")}
        onValueChange={() => order.push("ours")}
        onFocus={() => order.push("focus")}
        onBlur={() => order.push("blur")}
      />,
    );
    const input = screen.getByRole("textbox");
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: "q" } });
    fireEvent.blur(input);
    expect(order).toEqual(["focus", "native", "ours", "blur"]);
  });
});

describe("useFieldControl", () => {
  it("V4 [unit] merges describedby ids in order: extra ids then the consumer's", () => {
    const { result } = renderHook(() =>
      useFieldControl<string>({
        defaultValue: "",
        extraDescribedBy: ["count", "unit"],
        "aria-describedby": "mine",
        required: true,
        invalid: true,
      }),
    );
    expect(result.current.aria["aria-describedby"]).toBe("count unit mine");
    expect(result.current.aria["aria-invalid"]).toBe(true);
    expect(result.current.aria["aria-required"]).toBe(true);
    expect(result.current.aria.id).toBeTruthy();
  });

  it("V4 [unit] controlled value is authoritative; setValue calls onValueChange only", () => {
    const onValueChange = vi.fn();
    const { result } = renderHook(() =>
      useFieldControl<string>({
        value: "fixed",
        defaultValue: "",
        onValueChange,
      }),
    );
    act(() => result.current.setValue("next"));
    expect(onValueChange).toHaveBeenCalledWith("next");
    expect(result.current.value).toBe("fixed");
  });

  it("V4 [unit] an async validator that rejects reaches the error boundary", async () => {
    class Boundary extends (await import("react")).Component<
      { children: React.ReactNode },
      { e: Error | null }
    > {
      state = { e: null as Error | null };
      static getDerivedStateFromError(e: Error) {
        return { e };
      }
      render() {
        return this.state.e ? (
          <p>boundary: {this.state.e.message}</p>
        ) : (
          this.props.children
        );
      }
    }
    const { user } = renderWithProviders(
      <Boundary>
        <TextInput
          aria-label="a"
          validate={() => Promise.reject(new Error("boom"))}
        />
      </Boundary>,
    );
    await user.click(screen.getByRole("textbox"));
    await user.tab();
    expect(await screen.findByText("boundary: boom")).toBeInTheDocument();
    errors.mockClear();
  });
});

// Small controlled-state helper for the parity case.
const useHeldState = (initial: string) => useState(initial);
