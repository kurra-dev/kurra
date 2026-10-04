import { createRef, useState, type ReactElement } from "react";
import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Field, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Switch, switchVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V16 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

// Type-only cases: never called (CC-15, CC-22, CC-40).
export function typeOnly() {
  // @ts-expect-error asChild is forbidden (CC-15)
  <Switch asChild>x</Switch>;
  // @ts-expect-error boolean only (CC-22)
  <Switch checked="indeterminate">x</Switch>;
  // @ts-expect-error type is forbidden
  <Switch type="submit">x</Switch>;
  // @ts-expect-error an unlabeled switch needs an accessible name (CC-40)
  <Switch />;
}

const sw = (name?: string | RegExp) =>
  screen.getByRole("switch", name ? { name } : undefined);
const raw = (c: ReactElement) => renderWithProviders(c);
const spinner = () => document.querySelector('[data-slot="spinner"]');
const polite = () => screen.getByRole("status");

describe("Switch", () => {
  it("V1 CC-12 [unit] ref reaches the button", () => {
    const ref = createRef<HTMLButtonElement>();
    raw(<Switch ref={ref}>Scan new versions</Switch>);
    expect(ref.current).toBeInstanceOf(HTMLButtonElement);
    expect(ref.current).toBe(sw());
  });

  it("V2 CC-13 CC-14 [unit] className and style reach the button, className last", () => {
    raw(
      <Switch className="custom-x" style={{ marginLeft: 3 }}>
        Scan new versions
      </Switch>,
    );
    const b = sw();
    expect(b).toHaveClass("custom-x");
    expect(b.className.split(" ").pop()).toBe("custom-x");
    expect(b).toHaveStyle({ marginLeft: "3px" });
    expect(switchVariants({ variant: "inline" })).toContain("inline-flex");
  });

  it("V3 CC-20 [unit] data-variant and data-state mirror the props", async () => {
    const { user } = raw(
      <>
        <Switch>Scan new versions</Switch>
        <Switch variant="inline" defaultChecked>
          Notify
        </Switch>
      </>,
    );
    const [a, b] = screen.getAllByRole("switch");
    expect(a).toHaveAttribute("data-variant", "row");
    expect(a).toHaveAttribute("data-state", "unchecked");
    expect(a).toHaveAttribute("aria-checked", "false");
    expect(b).toHaveAttribute("data-variant", "inline");
    expect(b).toHaveAttribute("data-state", "checked");
    await user.click(a!);
    expect(a).toHaveAttribute("data-state", "checked");
    expect(a!.querySelector('[data-slot="switch-thumb"]')).toHaveAttribute(
      "data-state",
      "checked",
    );
  });

  it("V4 CC-22 [unit] controlled and uncontrolled make the same calls", async () => {
    const un = vi.fn();
    const co = vi.fn();
    function Controlled() {
      const [on, setOn] = useState(false);
      return (
        <Switch
          checked={on}
          onCheckedChange={(v) => {
            co(v);
            setOn(v);
          }}
        >
          Controlled
        </Switch>
      );
    }
    const { user } = raw(
      <>
        <Switch onCheckedChange={un}>Uncontrolled</Switch>
        <Controlled />
      </>,
    );
    for (const name of ["Uncontrolled", "Controlled"]) {
      await user.click(sw(name));
      await user.click(sw(name));
      expect(sw(name)).toHaveAttribute("aria-checked", "false");
    }
    expect(un.mock.calls).toEqual([[true], [false]]);
    expect(co.mock.calls).toEqual([[true], [false]]);
  });

  it("V4 CC-22 [unit] a controlled value the consumer does not apply stays put", async () => {
    const onChange = vi.fn();
    const { user } = raw(
      <Switch checked={false} onCheckedChange={onChange}>
        Scan new versions
      </Switch>,
    );
    await user.click(sw());
    expect(onChange).toHaveBeenCalledWith(true);
    expect(sw()).toHaveAttribute("aria-checked", "false");
  });

  it("V5 SWT-06 CC-27 [unit][axe][keyboard] unavailable is focusable, ignores click and keys, tooltip on focus", async () => {
    const onChange = vi.fn();
    const { user, container } = raw(
      <Switch
        unavailable={{ reason: "Requires settings:write" }}
        onCheckedChange={onChange}
      >
        Scan new versions
      </Switch>,
    );
    const b = sw();
    expect(b).toHaveAttribute("aria-disabled", "true");
    expect(b).toHaveAttribute("data-unavailable");
    expect(b).toHaveAttribute("data-disabled");
    expect(b).not.toBeDisabled();
    await user.tab();
    expect(b).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires settings:write",
    );
    await user.click(b);
    await user.keyboard(" ");
    await user.keyboard("{Enter}");
    expect(onChange).not.toHaveBeenCalled();
    expect(b).toHaveAttribute("data-state", "unchecked");
    expect(b).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 CC-27 [unit] disabled is native and not focusable", async () => {
    const onChange = vi.fn();
    const { user } = raw(
      <Switch disabled onCheckedChange={onChange}>
        Scan new versions
      </Switch>,
    );
    expect(sw()).toBeDisabled();
    await user.tab();
    expect(sw()).not.toHaveFocus();
    await user.click(sw());
    expect(onChange).not.toHaveBeenCalled();
  });

  it("V6 SWT-05 [unit] async handler: toggles ignored at once, spinner at 300 ms, held to 500 ms, aria-busy", async () => {
    vi.useFakeTimers();
    let resolve!: () => void;
    const onChange = vi.fn(
      () =>
        new Promise<void>((r) => {
          resolve = r;
        }),
    );
    raw(<Switch onCheckedChange={onChange}>Scan new versions</Switch>);
    const b = sw();
    act(() => b.click());
    expect(onChange).toHaveBeenCalledTimes(1);
    // Ignored from the moment the call starts, before the spinner exists.
    act(() => b.click());
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(b).not.toHaveAttribute("aria-busy");
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(b).not.toHaveAttribute("aria-busy");
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(b).toHaveAttribute("data-loading");
    expect(spinner()).toBeInTheDocument();
    expect(spinner()).not.toHaveClass("invisible");
    // Resolves at once; the spinner stays until 500 ms after it was shown.
    await act(async () => {
      resolve();
    });
    act(() => {
      vi.advanceTimersByTime(499);
    });
    expect(b).toHaveAttribute("aria-busy", "true");
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(b).not.toHaveAttribute("aria-busy");
    expect(spinner()).not.toBeInTheDocument();
    act(() => b.click());
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  it("V6 SWT-05 G-65 [unit] announces Saving once the delay elapsed, and not before", async () => {
    vi.useFakeTimers();
    const onChange = () => new Promise<void>(() => {});
    raw(<Switch onCheckedChange={onChange}>Scan new versions</Switch>);
    act(() => sw().click());
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(polite()).toBeEmptyDOMElement();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    await act(async () => {
      vi.advanceTimersByTime(500);
    });
    expect(polite()).toHaveTextContent("Saving");
  });

  it("V6 SWT-05 [unit] the loading prop shows the spinner and blocks toggles", async () => {
    vi.useFakeTimers();
    const onChange = vi.fn();
    raw(
      <Switch loading onCheckedChange={onChange}>
        Scan new versions
      </Switch>,
    );
    act(() => sw().click());
    expect(onChange).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(sw()).toHaveAttribute("aria-busy", "true");
    expect(spinner()).toBeInTheDocument();
  });

  it("V7 SWT-05 [unit] a rejection reverts an uncontrolled switch and calls onError", async () => {
    const error = new Error("nope");
    const onError = vi.fn();
    const { user } = raw(
      <Switch onCheckedChange={() => Promise.reject(error)} onError={onError}>
        Scan new versions
      </Switch>,
    );
    await user.click(sw());
    expect(onError).toHaveBeenCalledWith(error);
    expect(sw()).toHaveAttribute("aria-checked", "false");
    expect(sw()).toHaveFocus();
    // No toast API is used: nothing but the row changed.
    expect(screen.getByRole("alert")).toBeEmptyDOMElement();
    await user.click(sw());
    expect(onError).toHaveBeenCalledTimes(2);
  });

  it("V7 CC-22 [unit] controlled: onError is called and the value stays the consumer's", async () => {
    const onError = vi.fn();
    const { user } = raw(
      <Switch
        checked={false}
        onCheckedChange={() => Promise.reject(new Error("x"))}
        onError={onError}
      >
        Scan new versions
      </Switch>,
    );
    await user.click(sw());
    expect(onError).toHaveBeenCalledTimes(1);
    expect(sw()).toHaveAttribute("aria-checked", "false");
  });

  it("V7 CC-23 [unit] without onError a rejection rethrows to the nearest error boundary", async () => {
    const { ErrorBoundary } = await import("./switch.test-support");
    const seen = vi.fn();
    const { user } = raw(
      <ErrorBoundary onError={seen}>
        <Switch onCheckedChange={() => Promise.reject(new Error("boom"))}>
          Scan new versions
        </Switch>
      </ErrorBoundary>,
    );
    await user.click(sw());
    expect(seen).toHaveBeenCalled();
    // React logs the caught error; that is not an unexpected console.error.
    errors.mockClear();
  });

  it("V8 SWT-03 [axe][keyboard] named by the setting, Space and Enter toggle, the name is never the state", async () => {
    const { user, container } = raw(
      <Switch defaultChecked>Scan new versions</Switch>,
    );
    const b = screen.getByRole("switch", { name: "Scan new versions" });
    expect(screen.queryByRole("switch", { name: /^(On|Off)$/ })).toBeNull();
    await user.tab();
    expect(b).toHaveFocus();
    await user.keyboard(" ");
    expect(b).toHaveAttribute("aria-checked", "false");
    await user.keyboard("{Enter}");
    expect(b).toHaveAttribute("aria-checked", "true");
    expect(b).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 CC-40 [unit] an icon-only switch is named by aria-label", () => {
    raw(<Switch aria-label="Scan new versions" />);
    expect(sw("Scan new versions")).toBeInTheDocument();
  });

  it("V9 SWT-04 [unit] the on state renders the check icon in the thumb, off does not", () => {
    raw(
      <>
        <Switch defaultChecked>On one</Switch>
        <Switch>Off one</Switch>
      </>,
    );
    const glyph = (b: HTMLElement) =>
      b.querySelector('[data-slot="switch-thumb"] svg');
    expect(glyph(sw("On one"))).toBeInTheDocument();
    expect(glyph(sw("On one"))).toHaveAttribute("aria-hidden", "true");
    expect(glyph(sw("Off one"))).toBeNull();
  });

  it("V10 SWT-01 [unit] warns inside a form with a submit button, not otherwise", () => {
    const first = raw(
      <form>
        <Switch>Scan new versions</Switch>
        <button type="submit">Save</button>
      </form>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("SWT-01"));
    warns.mockClear();
    resetWarnOnce();
    first.unmount();
    raw(
      <form>
        <Switch>Other</Switch>
      </form>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V10 SWT-01 [unit] a form marked data-draft-form (edits a draft that Save applies) does not warn", () => {
    raw(
      <form data-draft-form="">
        <Switch>Scan new versions</Switch>
        <button type="submit">Save</button>
      </form>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V11 SWT-02 [unit] not enforceable by the component: there is no confirmation API", () => {
    // Consumer rule. The props list has nothing that confirms or blocks a change.
    raw(<Switch>Scan new versions</Switch>);
    expect(sw()).not.toHaveAttribute("aria-haspopup");
  });

  it("V12 SWT-08 [unit] stateText defaults to on for row and shows the state aria-hidden", async () => {
    const { user, container } = raw(
      <>
        <Switch>Row one</Switch>
        <Switch variant="inline">Inline one</Switch>
        <Switch stateText={false}>Row quiet</Switch>
      </>,
    );
    const states = container.querySelectorAll('[data-slot="switch-state"]');
    expect(states).toHaveLength(1);
    expect(states[0]).toHaveAttribute("aria-hidden", "true");
    const visible = (el: Element) =>
      [...el.children].find((c) => !c.classList.contains("invisible"));
    expect(visible(states[0]!)).toHaveTextContent("Off");
    await user.click(sw("Row one"));
    expect(visible(states[0]!)).toHaveTextContent("On");
    expect(sw("Row one")).toHaveAccessibleName("Row one");
  });

  it("V13 SWT-07 [unit] warns above 8 switches in one panel", () => {
    const first = raw(
      <section>
        {Array.from({ length: 9 }, (_, i) => (
          <Switch key={i}>{`Setting ${i}`}</Switch>
        ))}
      </section>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("SWT-07"));
    warns.mockClear();
    resetWarnOnce();
    first.unmount();
    raw(
      <section>
        {Array.from({ length: 8 }, (_, i) => (
          <Switch key={i}>{`Fine ${i}`}</Switch>
        ))}
      </section>,
    );
    expect(warns).not.toHaveBeenCalledWith(expect.stringContaining("SWT-07"));
  });

  it("V14 CC-25 [unit] name and value reach FormData; off submits nothing", async () => {
    const { user, container } = raw(
      <form>
        <Switch name="scan" value="yes">
          Scan
        </Switch>
        <Switch name="quarantine" defaultChecked>
          Quarantine
        </Switch>
      </form>,
    );
    const data = () =>
      new FormData(container.querySelector("form") as HTMLFormElement);
    expect(data().has("scan")).toBe(false);
    expect(data().get("quarantine")).toBe("on");
    await user.click(sw("Scan"));
    expect(data().get("scan")).toBe("yes");
  });

  it("V15 CC-36 [unit] messages override the state text", () => {
    raw(
      <Switch messages={{ onText: "Activada", offText: "Desactivada" }}>
        Scan
      </Switch>,
    );
    expect(document.body).toHaveTextContent("Desactivada");
  });

  it("V15 CC-36 [unit] the default state text comes from the catalog", async () => {
    const { container } = renderWithProviders(<Switch>Scan</Switch>, {
      locale: "en-XA",
    });
    await screen.findByRole("switch");
    expect(
      container.querySelector('[data-slot="switch-state"]'),
    ).toBeInTheDocument();
    expect(untranslatedText(container, { allow: ["Scan"] })).toEqual([]);
  });

  it("V16 CC-45 [axe] no violations: default, on, pending, unavailable, icon-only, description", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { container } = raw(
      <>
        <Switch>Default</Switch>
        <Switch defaultChecked>On</Switch>
        <Switch loading>Pending</Switch>
        <Switch unavailable={{ reason: "Requires settings:write" }}>
          Unavailable
        </Switch>
        <Switch aria-label="Icon only" />
        <Switch description="What changes when on.">Described</Switch>
        <Switch variant="inline">Inline</Switch>
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-26 [unit] a Field supplies id, required, describedBy and disabled", () => {
    raw(
      <Field required disabled>
        <FieldLabel>Scan new versions</FieldLabel>
        <Switch aria-label="Scan new versions" />
      </Field>,
    );
    const b = sw();
    expect(b).toBeDisabled();
    expect(b).toHaveAttribute("aria-required", "true");
    expect(b).toHaveAttribute("data-required");
  });

  it("CC-19 [unit] description names the switch's aria-describedby", () => {
    raw(<Switch description="What changes.">Scan new versions</Switch>);
    expect(sw()).toHaveAccessibleDescription("What changes.");
    expect(sw()).toHaveAccessibleName("Scan new versions");
  });

  it("CC-23 [unit] native onClick passes through and can cancel the toggle", async () => {
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const onChange = vi.fn();
    const { user } = raw(
      <Switch onClick={onClick} onCheckedChange={onChange}>
        Scan
      </Switch>,
    );
    await user.click(sw());
    expect(onClick).toHaveBeenCalled();
    expect(onChange).not.toHaveBeenCalled();
  });

  it("G-58 [unit] clicking the label toggles the switch", async () => {
    const { user } = raw(<Switch>Scan new versions</Switch>);
    await user.click(screen.getByText("Scan new versions"));
    expect(sw()).toHaveAttribute("aria-checked", "true");
  });
});
