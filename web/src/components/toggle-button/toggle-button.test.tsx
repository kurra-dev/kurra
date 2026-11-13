import { createRef, useState } from "react";
import { act, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Icon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { ToggleButton, toggleButtonVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V15 [CC-45]: no console.error during any case.
  expect(errors.mock.calls).toEqual([]);
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

// Type-only cases: never called (CC-15, CC-40, TGB-03).
export function typeOnly() {
  // @ts-expect-error asChild is forbidden (CC-15)
  <ToggleButton asChild>x</ToggleButton>;
  // @ts-expect-error type is forbidden (TGB-07)
  <ToggleButton type="submit">x</ToggleButton>;
  // @ts-expect-error name is forbidden (TGB-03)
  <ToggleButton name="x">x</ToggleButton>;
  // @ts-expect-error value is forbidden (TGB-03)
  <ToggleButton value="x">x</ToggleButton>;
  // @ts-expect-error an icon-only toggle needs an accessible name (CC-40)
  <ToggleButton iconOnly>x</ToggleButton>;
}

const btn = (name?: string | RegExp) =>
  screen.getByRole("button", name ? { name } : undefined);
const filter = <Icon name="filter" />;
// The spinner replaces the glyph in the same slot: the glyph is invisible while it is shown.
const glyphHidden = (b: HTMLElement) =>
  b
    .querySelector('[data-slot="toggle-button-glyph"]')!
    .parentElement!.classList.contains("invisible");

describe("ToggleButton", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the button; className last; style", () => {
    const ref = createRef<HTMLButtonElement>();
    renderWithProviders(
      <ToggleButton
        ref={ref}
        className="custom-x"
        style={{ marginLeft: 3 }}
        data-x="1"
      >
        Blocked only
      </ToggleButton>,
    );
    const b = btn();
    expect(ref.current).toBe(b);
    expect(b).toHaveAttribute("data-slot", "toggle-button");
    expect(b).toHaveAttribute("data-x", "1");
    expect(b.className.split(" ").pop()).toBe("custom-x");
    expect(b.style.marginLeft).toBe("3px");
  });

  it("V2 TGB-07 [keyboard] real button, type=button, no form submit", async () => {
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <ToggleButton>Blocked only</ToggleButton>
      </form>,
    );
    const b = btn();
    expect(b.tagName).toBe("BUTTON");
    expect(b).toHaveAttribute("type", "button");
    await user.click(b);
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("V3 TGB-01 [axe][unit] aria-pressed is true or false, data-state follows, the label never changes", async () => {
    const { container, user } = renderWithProviders(
      <ToggleButton leading={filter}>Blocked only</ToggleButton>,
    );
    const b = btn("Blocked only");
    expect(b).toHaveAttribute("aria-pressed", "false");
    expect(b).toHaveAttribute("data-state", "off");
    expect(await axe(container)).toHaveNoViolations();
    await user.click(b);
    expect(b).toHaveAttribute("aria-pressed", "true");
    expect(b).toHaveAttribute("data-state", "on");
    expect(b).toHaveAccessibleName("Blocked only");
    expect(
      b.querySelector('[data-slot="toggle-button-label"]'),
    ).toHaveTextContent("Blocked only");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 TGB-07 [keyboard] Tab focuses; Enter and Space toggle with the new value", async () => {
    const onPressedChange = vi.fn();
    const { user } = renderWithProviders(
      <ToggleButton onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    await user.tab();
    expect(btn()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onPressedChange).toHaveBeenLastCalledWith(true);
    await user.keyboard(" ");
    expect(onPressedChange).toHaveBeenLastCalledWith(false);
    expect(onPressedChange).toHaveBeenCalledTimes(2);
    expect(btn()).toHaveFocus();
  });

  it("V5 CC-27 [unit][axe] unavailable: focusable, aria-disabled, blocked, tooltip on focus; disabled skipped", async () => {
    const onPressedChange = vi.fn();
    const { container, user } = renderWithProviders(
      <div>
        <ToggleButton
          onPressedChange={onPressedChange}
          unavailable={{ reason: "Requires policies:read" }}
        >
          Blocked only
        </ToggleButton>
        <ToggleButton disabled>Show inherited</ToggleButton>
        <ToggleButton>After</ToggleButton>
      </div>,
    );
    const b = btn("Blocked only");
    expect(b).toHaveAttribute("aria-disabled", "true");
    expect(b).toHaveAttribute("data-unavailable");
    expect(b).not.toBeDisabled();
    await user.tab();
    expect(b).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires policies:read",
    );
    await user.click(b);
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onPressedChange).not.toHaveBeenCalled();
    expect(b).toHaveAttribute("aria-pressed", "false");
    expect(btn("Show inherited")).toBeDisabled();
    await user.tab();
    expect(btn("After")).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-42 [unit] loading: aria-busy, spinner at 300 ms, pressed applied, extra activation blocked", async () => {
    vi.useFakeTimers();
    const onPressedChange = vi.fn(
      () => new Promise<void>((resolve) => setTimeout(resolve, 1000)),
    );
    renderWithProviders(
      <ToggleButton leading={filter} onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    const b = btn();
    fireEvent.click(b);
    expect(glyphHidden(b)).toBe(false);
    expect(b).toHaveAttribute("aria-pressed", "true");
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(b).toHaveAttribute("data-loading");
    fireEvent.click(b);
    expect(onPressedChange).toHaveBeenCalledTimes(1);
    expect(b).toHaveAttribute("aria-pressed", "true");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(299);
    });
    expect(glyphHidden(b)).toBe(false);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(glyphHidden(b)).toBe(true);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(b).not.toHaveAttribute("aria-busy");
    expect(glyphHidden(b)).toBe(false);
    expect(b).toHaveAttribute("aria-pressed", "true");
  });

  it("V6 CC-42 [unit] loading prop sets aria-busy and blocks toggling", () => {
    const onPressedChange = vi.fn();
    renderWithProviders(
      <ToggleButton loading onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    const b = btn();
    expect(b).toHaveAttribute("aria-busy", "true");
    fireEvent.click(b);
    expect(onPressedChange).not.toHaveBeenCalled();
    expect(b).toHaveAttribute("aria-pressed", "false");
  });

  it("V6 CC-23 [unit] a rejected promise calls onError; pressed stays optimistic", async () => {
    const onError = vi.fn();
    const boom = new Error("nope");
    renderWithProviders(
      <ToggleButton
        onError={onError}
        onPressedChange={() => Promise.reject(boom)}
      >
        Blocked only
      </ToggleButton>,
    );
    await act(async () => {
      fireEvent.click(btn());
    });
    expect(onError).toHaveBeenCalledWith(boom);
    expect(btn()).toHaveAttribute("aria-pressed", "true");
  });

  it("V7 CC-22 [unit] controlled and uncontrolled give the same callback sequence and DOM", async () => {
    const calls = { a: [] as boolean[], b: [] as boolean[] };
    function Controlled() {
      const [p, setP] = useState(false);
      return (
        <ToggleButton
          pressed={p}
          onPressedChange={(n) => {
            calls.a.push(n);
            setP(n);
          }}
        >
          Controlled
        </ToggleButton>
      );
    }
    const { user } = renderWithProviders(
      <div>
        <Controlled />
        <ToggleButton onPressedChange={(n) => void calls.b.push(n)}>
          Uncontrolled
        </ToggleButton>
      </div>,
    );
    for (const name of ["Controlled", "Uncontrolled"]) {
      await user.click(btn(name));
      await user.click(btn(name));
      await user.click(btn(name));
    }
    expect(calls.a).toEqual([true, false, true]);
    expect(calls.b).toEqual(calls.a);
    expect(btn("Controlled").outerHTML.replace("Controlled", "X")).toBe(
      btn("Uncontrolled")
        .outerHTML.replace("Uncontrolled", "X")
        .replace(/id="[^"]*"/g, (m) => m),
    );
  });

  it("V7 CC-22 [unit] a controlled toggle stays put until the consumer updates it; defaultPressed starts on", async () => {
    const onPressedChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <ToggleButton pressed={false} onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    await user.click(btn());
    expect(onPressedChange).toHaveBeenCalledWith(true);
    expect(btn()).toHaveAttribute("aria-pressed", "false");
    rerender(
      <ToggleButton pressed onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    expect(btn()).toHaveAttribute("aria-pressed", "true");
    expect(onPressedChange).toHaveBeenCalledTimes(1);
  });

  it("V7 CC-22 [unit] defaultPressed starts pressed and prop changes do not call back", () => {
    const onPressedChange = vi.fn();
    const { rerender } = renderWithProviders(
      <ToggleButton defaultPressed onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    expect(btn()).toHaveAttribute("aria-pressed", "true");
    rerender(
      <ToggleButton pressed={false} onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    expect(onPressedChange).not.toHaveBeenCalled();
  });

  it("V8 TGB-02 [unit] pressed shows the check glyph and pressed classes; unpressed the leading glyph; slot reserved", () => {
    const { rerender } = renderWithProviders(
      <ToggleButton leading={<Icon name="filter" />}>
        Blocked only
      </ToggleButton>,
    );
    const slot = () =>
      btn().querySelector<HTMLElement>('[data-slot="toggle-button-glyph"]')!;
    const meaning = () =>
      slot().querySelector("svg")?.getAttribute("class") ?? "";
    expect(slot()).toHaveAttribute("aria-hidden", "true");
    expect(slot()).toHaveClass("size-4");
    const unpressed = meaning();
    expect(unpressed).toContain("lucide");
    rerender(
      <ToggleButton leading={<Icon name="filter" />} pressed>
        Blocked only
      </ToggleButton>,
    );
    expect(slot().querySelector("svg")).not.toBeNull();
    expect(meaning()).not.toBe(unpressed);
    const cls = toggleButtonVariants();
    expect(cls).toContain("data-[state=on]:bg-brand-row");
    expect(cls).toContain("data-[state=on]:border-brand");
    expect(cls).toContain("data-[state=on]:text-fg-default");
  });

  it("V8 TGB-02 G-83 [unit] with no leading the 16px glyph slot is still there, empty while unpressed", () => {
    const { rerender } = renderWithProviders(
      <ToggleButton>Show inherited</ToggleButton>,
    );
    const slot = () =>
      btn().querySelector('[data-slot="toggle-button-glyph"]')!;
    expect(slot()).toBeInTheDocument();
    expect(slot().childElementCount).toBe(0);
    rerender(<ToggleButton pressed>Show inherited</ToggleButton>);
    expect(slot().querySelector("svg")).not.toBeNull();
  });

  it("V9 TGB-04 [lint] no verdict token in the classes and no data-verdict", () => {
    renderWithProviders(
      <ToggleButton defaultPressed>Blocked only</ToggleButton>,
    );
    expect(toggleButtonVariants()).not.toMatch(/verdict/);
    expect(btn().className).not.toMatch(/verdict/);
    expect(btn().outerHTML).not.toMatch(/data-verdict/);
  });

  it("V10 TGB-03 [unit] a toggle inside a form adds nothing to FormData", async () => {
    const { container, user } = renderWithProviders(
      <form>
        <input name="q" defaultValue="lodash" />
        <ToggleButton>Blocked only</ToggleButton>
      </form>,
    );
    await user.click(btn());
    const data = new FormData(container.querySelector("form")!);
    expect([...data.keys()]).toEqual(["q"]);
  });

  it("V11 TGB-05 [unit] onPressedChange is called synchronously on activation, no confirm step", () => {
    const onPressedChange = vi.fn();
    renderWithProviders(
      <ToggleButton onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    fireEvent.click(btn());
    expect(onPressedChange).toHaveBeenCalledTimes(1);
    expect(onPressedChange).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("V12 TGB-06 [unit] four toggles in a group do not warn", () => {
    renderWithProviders(
      <div>
        {["A", "B", "C", "D"].map((l) => (
          <ToggleButton key={l}>{l}</ToggleButton>
        ))}
      </div>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V12 TGB-06 [unit] a fifth toggle in a group warns", () => {
    renderWithProviders(
      <div>
        {["A", "B", "C", "D", "E"].map((l) => (
          <ToggleButton key={l}>{l}</ToggleButton>
        ))}
      </div>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("TGB-06"));
  });

  it("V13 CC-40 [unit] icon-only: name from aria-label, tooltip text equals the name", async () => {
    const { user } = renderWithProviders(
      <ToggleButton iconOnly aria-label="Wrap lines" defaultPressed>
        <Icon name="menu" />
      </ToggleButton>,
    );
    const b = btn("Wrap lines");
    expect(b).toHaveAttribute("aria-pressed", "true");
    await user.tab();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Wrap lines");
    // The tooltip trigger's own data-state must not replace the pressed state.
    expect(b).toHaveAttribute("data-state", "on");
  });

  it("V13 CC-40 [unit] icon-only with aria-labelledby resolves the tooltip text", async () => {
    const { user } = renderWithProviders(
      <div>
        <span id="wrap-name">Wrap lines</span>
        <ToggleButton iconOnly aria-labelledby="wrap-name">
          <Icon name="menu" />
        </ToggleButton>
      </div>,
    );
    await user.tab();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Wrap lines");
  });

  it("V14 CC-45 [axe] unpressed, pressed, unavailable, busy, icon-only have no violations", async () => {
    const { container } = renderWithProviders(
      <div>
        <ToggleButton leading={filter}>Unpressed</ToggleButton>
        <ToggleButton leading={filter} pressed>
          Pressed
        </ToggleButton>
        <ToggleButton unavailable={{ reason: "Requires policies:read" }}>
          Unavailable
        </ToggleButton>
        <ToggleButton loading>Busy</ToggleButton>
        <ToggleButton iconOnly aria-label="Wrap lines" pressed>
          <Icon name="menu" />
        </ToggleButton>
      </div>,
    );
    // The busy toggle's 300 ms loading flag can fire while axe is still running; keep that update inside act.
    let results!: Awaited<ReturnType<typeof axe>>;
    await act(async () => {
      results = await axe(container);
    });
    expect(results).toHaveNoViolations();
  });

  it("V16 TGB-05 R-38 [unit] a consumer onClick that calls preventDefault leaves pressed unchanged and drops the change", () => {
    const onPressedChange = vi.fn();
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    renderWithProviders(
      <ToggleButton onClick={onClick} onPressedChange={onPressedChange}>
        Blocked only
      </ToggleButton>,
    );
    fireEvent.click(btn());
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(onPressedChange).not.toHaveBeenCalled();
    expect(btn()).toHaveAttribute("aria-pressed", "false");
  });

  it("V3 TGB-01 [unit] a passed aria-pressed cannot override the owned state (JSX hyphenated props are not type checked)", () => {
    const props = { "aria-pressed": true } as object;
    renderWithProviders(<ToggleButton {...props}>Blocked only</ToggleButton>);
    expect(btn()).toHaveAttribute("aria-pressed", "false");
  });

  it("V16 TGB-05 R-38 [unit] a later click that is not prevented toggles again", () => {
    const onPressedChange = vi.fn();
    let prevent = true;
    renderWithProviders(
      <ToggleButton
        onClick={(e) => prevent && e.preventDefault()}
        onPressedChange={onPressedChange}
      >
        Blocked only
      </ToggleButton>,
    );
    fireEvent.click(btn());
    prevent = false;
    fireEvent.click(btn());
    expect(onPressedChange).toHaveBeenCalledTimes(1);
    expect(onPressedChange).toHaveBeenCalledWith(true);
  });
});
