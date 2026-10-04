import { createRef, useState, type ReactElement } from "react";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Checkbox,
  CheckboxBox,
  CheckboxGroup,
  CheckboxGroupLabel,
  getGroupCheckedState,
  checkboxVariants,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V22 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

// Type-only cases: never called (V11, CC-15).
export function typeOnly() {
  // @ts-expect-error a selection box needs a target (CHK-10)
  <Checkbox variant="selection" />;
  // @ts-expect-error asChild is forbidden (CC-15)
  <Checkbox asChild>x</Checkbox>;
  // @ts-expect-error a form box has no target
  <Checkbox target="page">x</Checkbox>;
  // @ts-expect-error indeterminate is controlled only (CHK-07)
  <Checkbox defaultChecked="indeterminate">x</Checkbox>;
  // @ts-expect-error a selection box has no visible label
  <Checkbox variant="selection" target="page">
    x
  </Checkbox>;
}

const box = (name?: string | RegExp) =>
  screen.getByRole("checkbox", name ? { name } : undefined);
const tip = () => document.querySelector('[data-slot="tooltip-content"]');
const raw = (c: ReactElement) => renderWithProviders(c);
// The shared LiveRegionProvider is single-instance and adds a live region of its own.
const bare = (c: ReactElement) =>
  renderWithProviders(<I18nProvider>{c}</I18nProvider>, { providers: false });

describe("Checkbox", () => {
  it("V1 CC-12 [unit] ref reaches the button", () => {
    const ref = createRef<HTMLButtonElement>();
    raw(<Checkbox ref={ref}>Notify</Checkbox>);
    expect(ref.current).toBeInstanceOf(HTMLButtonElement);
    expect(ref.current).toBe(box());
  });

  it("V2 CC-13 CC-14 [unit] className goes last, style is merged", () => {
    raw(
      <Checkbox className="ring-2 size-6" style={{ marginLeft: "3px" }}>
        Notify
      </Checkbox>,
    );
    const b = box();
    expect(b.className.trim().endsWith("ring-2 size-6")).toBe(true);
    expect(b.style.marginLeft).toBe("3px");
  });

  it("V3 CC-20 CHK-01 [unit] data-variant, data-state, and different icons for check and dash", () => {
    const { rerender } = raw(<Checkbox checked={false}>A</Checkbox>);
    const b = box();
    expect(b).toHaveAttribute("data-variant", "form");
    expect(b).toHaveAttribute("data-state", "unchecked");
    expect(b).toHaveAttribute("aria-checked", "false");
    const glyph = () =>
      b.querySelector("svg")?.getAttribute("data-icon") ??
      b.querySelector("svg")?.innerHTML;
    const off = glyph();
    rerender(<Checkbox checked>A</Checkbox>);
    expect(b).toHaveAttribute("data-state", "checked");
    const check = glyph();
    rerender(<Checkbox checked="indeterminate">A</Checkbox>);
    expect(b).toHaveAttribute("data-state", "indeterminate");
    expect(b).toHaveAttribute("aria-checked", "mixed");
    const dash = glyph();
    expect(check).toBe(off);
    expect(dash).not.toBe(check);
    expect(b.querySelector('[data-slot="checkbox-mark"]')).toHaveAttribute(
      "data-state",
      "indeterminate",
    );
  });

  it("V4 CC-22 [unit] controlled and uncontrolled parity", async () => {
    const un = vi.fn();
    const co = vi.fn();
    const { user, unmount } = raw(
      <Checkbox defaultChecked={false} onCheckedChange={un}>
        A
      </Checkbox>,
    );
    await user.click(box());
    await user.click(box());
    expect(un.mock.calls).toEqual([[true], [false]]);
    expect(box()).toHaveAttribute("data-state", "unchecked");
    unmount();
    function Controlled() {
      const [on, setOn] = useState(false);
      return (
        <Checkbox
          checked={on}
          onCheckedChange={(v) => {
            co(v);
            setOn(v);
          }}
        >
          A
        </Checkbox>
      );
    }
    const second = raw(<Controlled />);
    await second.user.click(box());
    await second.user.click(box());
    expect(co.mock.calls).toEqual(un.mock.calls);
    expect(box()).toHaveAttribute("data-state", "unchecked");
  });

  it("V5 CHK-13 [unit][axe][keyboard] unavailable is focusable, ignores click and Space, tooltip on focus", async () => {
    const onChange = vi.fn();
    const { user, container } = raw(
      <Checkbox
        unavailable={{ reason: "Requires upstreams:write" }}
        onCheckedChange={onChange}
      >
        Allow this upstream to cache
      </Checkbox>,
    );
    const b = box();
    expect(b).toHaveAttribute("aria-disabled", "true");
    expect(b).toHaveAttribute("data-unavailable");
    expect(b).toHaveAttribute("data-disabled");
    expect(b).not.toBeDisabled();
    await user.tab();
    expect(b).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    await user.click(b);
    await user.keyboard(" ");
    expect(onChange).not.toHaveBeenCalled();
    expect(b).toHaveAttribute("data-state", "unchecked");
    expect(b).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CHK-13 CHK-05 [unit] disabled is native and not focusable, dashed edge classes", async () => {
    const onChange = vi.fn();
    const { user } = raw(
      <Checkbox disabled onCheckedChange={onChange}>
        A
      </Checkbox>,
    );
    const b = box();
    expect(b).toBeDisabled();
    expect(b).toHaveAttribute("data-disabled");
    expect(b).not.toHaveAttribute("data-unavailable");
    expect(b.className).toContain("border-dashed");
    expect(b.className).toContain("border-border-disabled");
    await user.tab();
    expect(b).not.toHaveFocus();
    await user.click(b);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("V7 CHK-14 [unit][axe] readOnly is focusable, ignores toggle, is not the disabled look", async () => {
    const onChange = vi.fn();
    const { user, container } = raw(
      <Checkbox readOnly defaultChecked onCheckedChange={onChange}>
        Managed by the organization
      </Checkbox>,
    );
    const b = box();
    expect(b).toHaveAttribute("aria-readonly", "true");
    expect(b).toHaveAttribute("data-readonly");
    expect(b).not.toHaveAttribute("data-disabled");
    expect(b).not.toHaveAttribute("aria-disabled");
    expect(b.className).not.toContain("border-dashed");
    await user.tab();
    expect(b).toHaveFocus();
    await user.click(b);
    await user.keyboard(" ");
    expect(onChange).not.toHaveBeenCalled();
    expect(b).toHaveAttribute("data-state", "checked");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 CHK-15 [unit][axe] invalid sets aria-invalid and merges aria-describedby; nothing invalid on first render", async () => {
    const { container, rerender } = raw(
      <>
        <Checkbox aria-describedby="msg">Confirm</Checkbox>
        <p id="msg">Confirm to continue.</p>
      </>,
    );
    expect(box()).not.toHaveAttribute("aria-invalid");
    expect(box()).not.toHaveAttribute("data-invalid");
    rerender(
      <>
        <Checkbox invalid aria-describedby="msg" description="Extra">
          Confirm
        </Checkbox>
        <p id="msg">Confirm to continue.</p>
      </>,
    );
    const b = box();
    expect(b).toHaveAttribute("aria-invalid", "true");
    expect(b).toHaveAttribute("data-invalid");
    const ids = (b.getAttribute("aria-describedby") ?? "").split(" ");
    expect(ids).toContain("msg");
    expect(ids.length).toBe(2);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 CHK-12 [keyboard] Space toggles, Enter and arrows do nothing, focus stays", async () => {
    const onChange = vi.fn();
    const { user } = raw(<Checkbox onCheckedChange={onChange}>A</Checkbox>);
    await user.tab();
    const b = box();
    expect(b).toHaveFocus();
    await user.keyboard(" ");
    expect(onChange.mock.calls).toEqual([[true]]);
    expect(b).toHaveFocus();
    await user.keyboard("{Enter}{ArrowDown}{ArrowUp}{ArrowLeft}{ArrowRight}");
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(b).toHaveAttribute("data-state", "checked");
    expect(b).toHaveFocus();
  });

  it("V10 CHK-12 [keyboard][unit] Shift+click and Shift+Space call onRangeToggle after onCheckedChange", async () => {
    const calls: string[] = [];
    const { user } = raw(
      <Checkbox
        variant="selection"
        target={{ row: "lodash-es 4.17.22" }}
        onCheckedChange={(v) => calls.push(`change:${v}`)}
        onRangeToggle={(v) => calls.push(`range:${v}`)}
      />,
    );
    const b = box();
    await user.click(b);
    expect(calls).toEqual(["change:true"]);
    await user.keyboard("{Shift>}");
    await user.click(b);
    await user.keyboard("{/Shift}");
    expect(calls).toEqual(["change:true", "change:false", "range:false"]);
    await user.keyboard("{Shift>} {/Shift}");
    expect(calls.slice(3)).toEqual(["change:true", "range:true"]);
    await user.keyboard(" ");
    expect(calls.slice(5)).toEqual(["change:false"]);
  });

  it("V11 CHK-07 [unit][axe] indeterminate exposes mixed, activation checks all, helper table", async () => {
    const onChange = vi.fn();
    const { user, container } = raw(
      <Checkbox checked="indeterminate" onCheckedChange={onChange}>
        Registry permissions
      </Checkbox>,
    );
    expect(box()).toHaveAttribute("aria-checked", "mixed");
    await user.click(box());
    expect(onChange.mock.calls).toEqual([[true]]);
    expect(getGroupCheckedState(1, 3)).toBe("indeterminate");
    expect(getGroupCheckedState(3, 3)).toBe(true);
    expect(getGroupCheckedState(0, 3)).toBe(false);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V12 CHK-04 [axe] clicking the label toggles; box and label are wired; gap is 8px", async () => {
    const onChange = vi.fn();
    const { user, container } = raw(
      <Checkbox onCheckedChange={onChange} description="Sent when held.">
        Quarantined packages
      </Checkbox>,
    );
    await user.click(screen.getByText("Quarantined packages"));
    expect(onChange.mock.calls).toEqual([[true]]);
    expect(box("Quarantined packages")).toHaveAccessibleDescription(
      "Sent when held.",
    );
    const row = container.querySelector('[data-slot="checkbox-row"]');
    expect(row?.className).toContain("gap-x-2");
    expect(row?.contains(box())).toBe(true);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V13 CHK-08 [axe][unit] group is a fieldset with a legend; warns for 1 or 7 options and long horizontal labels", async () => {
    const { container } = raw(
      <CheckboxGroup>
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="a">A</Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    const g = screen.getByRole("group", { name: "Notify on" });
    expect(g.tagName).toBe("FIELDSET");
    expect(g.querySelector("legend")).not.toBeNull();
    expect(g).toHaveAttribute("data-orientation", "vertical");
    expect(warns).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V13 CHK-08 [unit] warns for one option", () => {
    raw(
      <CheckboxGroup>
        <CheckboxGroupLabel>One</CheckboxGroupLabel>
        <Checkbox value="a">A</Checkbox>
      </CheckboxGroup>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("2 to 6");
  });

  it("V13 CHK-08 [unit] warns for seven options", () => {
    raw(
      <CheckboxGroup>
        <CheckboxGroupLabel>Seven</CheckboxGroupLabel>
        {"abcdefg".split("").map((c) => (
          <Checkbox key={c} value={c}>
            {c}
          </Checkbox>
        ))}
      </CheckboxGroup>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("2 to 6");
  });

  it("V13 CHK-08 [unit] warns for a horizontal group over 16 characters", () => {
    raw(
      <CheckboxGroup orientation="horizontal">
        <CheckboxGroupLabel>Wide</CheckboxGroupLabel>
        <Checkbox value="a">A very long option label</Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("horizontal");
  });

  it("V14 CHK-09 [unit] a group defaults to unchecked and calls nothing on mount", () => {
    const onValueChange = vi.fn();
    const onCheckedChange = vi.fn();
    raw(
      <CheckboxGroup onValueChange={onValueChange}>
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="a" onCheckedChange={onCheckedChange}>
          A
        </Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    for (const b of screen.getAllByRole("checkbox")) {
      expect(b).toHaveAttribute("data-state", "unchecked");
    }
    expect(onValueChange).not.toHaveBeenCalled();
    expect(onCheckedChange).not.toHaveBeenCalled();
  });

  it("V14 CHK-09 [unit] group value follows toggles in controlled and uncontrolled form", async () => {
    const un = vi.fn();
    const { user, unmount } = raw(
      <CheckboxGroup defaultValue={["a"]} onValueChange={un}>
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="a">A</Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    await user.click(box("B"));
    await user.click(box("A"));
    expect(un.mock.calls).toEqual([[["a", "b"]], [["b"]]]);
    unmount();
    const co = vi.fn();
    raw(
      <CheckboxGroup value={["a"]} onValueChange={co}>
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="a">A</Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    expect(box("A")).toHaveAttribute("data-state", "checked");
    fireEvent.click(box("B"));
    expect(co.mock.calls).toEqual([[["a", "b"]]]);
    expect(box("B")).toHaveAttribute("data-state", "unchecked");
  });

  it("V15 CHK-10 [axe] selection boxes are named from target; messages override (V18)", async () => {
    const { container } = raw(
      <>
        <Checkbox variant="selection" target={{ row: "lodash-es 4.17.22" }} />
        <Checkbox variant="selection" target="page" />
      </>,
    );
    expect(box("Select lodash-es 4.17.22")).toHaveAttribute(
      "data-variant",
      "selection",
    );
    expect(box("Select all rows on this page")).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V15 CC-36 [unit] selection box names come from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <Checkbox variant="selection" target={{ row: "lodash-es 4.17.22" }} />
        <Checkbox variant="selection" target="page" />
      </>,
      { locale: "en-XA" },
    );
    await waitFor(() =>
      expect(screen.getAllByRole("checkbox")[1]).not.toHaveAccessibleName(
        "Select all rows on this page",
      ),
    );
    expect(
      untranslatedText(container, { allow: ["lodash-es 4.17.22"] }),
    ).toEqual([]);
  });

  it("V16 CHK-06 [lint] no transform, translate or rotate class on the box or its mark", () => {
    const { container } = raw(<Checkbox defaultChecked>A</Checkbox>);
    for (const el of container.querySelectorAll(
      '[data-slot="checkbox"], [data-slot="checkbox-mark"]',
    )) {
      expect(el.className).not.toMatch(
        /(^|\s|:)(-?translate|rotate|scale|transform)/,
      );
      expect((el as HTMLElement).style.transform).toBe("");
    }
    expect(
      container.querySelector('[data-slot="checkbox-mark"]')?.className,
    ).toContain("clip-path");
  });

  it("V17 CC-25 [unit] name and value reach FormData; off submits nothing; group repeats name", async () => {
    const { user } = raw(
      <form aria-label="f">
        <Checkbox name="notifyQuarantined" value="yes">
          Quarantined
        </Checkbox>
        <Checkbox name="off">Off</Checkbox>
        <CheckboxGroup name="notify" defaultValue={["a", "c"]}>
          <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
          <Checkbox value="a">A</Checkbox>
          <Checkbox value="b">B</Checkbox>
          <Checkbox value="c">C</Checkbox>
        </CheckboxGroup>
      </form>,
    );
    const form = screen.getByRole("form") as HTMLFormElement;
    expect(new FormData(form).has("notifyQuarantined")).toBe(false);
    await user.click(box("Quarantined"));
    const data = new FormData(form);
    expect(data.get("notifyQuarantined")).toBe("yes");
    expect(data.has("off")).toBe(false);
    expect(data.getAll("notify")).toEqual(["a", "c"]);
  });

  it("V18 CC-36 [unit] messages override the selection names", () => {
    raw(
      <>
        <Checkbox
          variant="selection"
          target={{ row: "lodash-es" }}
          messages={{ selectRowLabel: (n) => `Choisir ${n}` }}
        />
        <Checkbox
          variant="selection"
          target="page"
          messages={{ selectAllLabel: "Tout choisir" }}
        />
      </>,
    );
    expect(box("Choisir lodash-es")).toBeInTheDocument();
    expect(box("Tout choisir")).toBeInTheDocument();
  });

  it("V19 CHK-16 [unit] reveal=hover uses opacity only; anySelected forces visible; focus-within reveals", () => {
    const { rerender } = raw(
      <Checkbox variant="selection" target="page" reveal="hover" />,
    );
    const b = box();
    expect(b.className).toContain("opacity-0");
    expect(b.className).toContain("group-focus-within/row:opacity-100");
    expect(b.className).toContain("group-hover/row:opacity-100");
    expect(b.className).not.toMatch(/(^|\s)(hidden|invisible|display-none)/);
    rerender(
      <Checkbox variant="selection" target="page" reveal="hover" anySelected />,
    );
    expect(box().className).not.toContain("opacity-0");
    rerender(<Checkbox variant="selection" target="page" />);
    expect(box().className).not.toContain("opacity-0");
  });

  it("V20 CHK-17 [unit] the box renders no status or live region", () => {
    const { container } = bare(
      <>
        <Checkbox>A</Checkbox>
        <Checkbox variant="selection" target="page" />
      </>,
    );
    expect(container.querySelector('[role="status"], [aria-live]')).toBeNull();
  });

  it("V21 CHK-05 [unit] the border width and size classes are identical across states", () => {
    const sizes = (c: string) =>
      c
        .split(/\s+/)
        .filter((t) => /^(size-|border$|border-\d|h-|w-)/.test(t))
        .sort()
        .join(" ");
    const states = [
      { status: "idle" },
      { status: "readonly" },
      { status: "disabled" },
      { status: "idle", invalid: true },
    ] as const;
    const base = sizes(checkboxVariants());
    for (const s of states) {
      expect(sizes(checkboxVariants(s))).toBe(base);
    }
    expect(base).toContain("size-4");
    expect(base).toContain("border");
  });

  it("V23 CHK-10 CHK-13 [axe] no axe violations in every state", async () => {
    const { container } = raw(
      <div>
        <Checkbox>Default</Checkbox>
        <Checkbox defaultChecked>Checked</Checkbox>
        <Checkbox checked="indeterminate">Mixed</Checkbox>
        <Checkbox disabled>Disabled</Checkbox>
        <Checkbox unavailable={{ reason: "Requires upstreams:write" }}>
          Unavailable
        </Checkbox>
        <Checkbox readOnly defaultChecked>
          Read-only
        </Checkbox>
        <Checkbox invalid>Invalid</Checkbox>
        <Checkbox variant="selection" target={{ row: "react 19.1.0" }} />
        <Checkbox variant="selection" target="page" checked="indeterminate" />
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-45 [unit] data mirrors: required, invalid, readonly", () => {
    raw(
      <Checkbox required invalid readOnly>
        A
      </Checkbox>,
    );
    const b = box();
    expect(b).toHaveAttribute("data-required");
    expect(b).toHaveAttribute("aria-required", "true");
    expect(b).toHaveAttribute("data-invalid");
    expect(b).toHaveAttribute("data-readonly");
  });

  it("CC-45 [unit] a group applies disabled, unavailable, invalid and name to items", async () => {
    const { user } = raw(
      <CheckboxGroup
        invalid
        unavailable={{ reason: "Requires upstreams:write" }}
      >
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="a">A</Checkbox>
        <Checkbox value="b">B</Checkbox>
      </CheckboxGroup>,
    );
    const g = screen.getByRole("group");
    expect(g).toHaveAttribute("data-invalid");
    for (const b of screen.getAllByRole("checkbox")) {
      expect(b).toHaveAttribute("aria-invalid", "true");
      expect(b).toHaveAttribute("aria-disabled", "true");
    }
    await user.click(box("A"));
    expect(box("A")).toHaveAttribute("data-state", "unchecked");
  });

  it("CC-45 [unit] dev warnings: unnamed form box, box inside a button", () => {
    const first = bare(<Checkbox />);
    expect(warns.mock.calls.flat().join(" ")).toContain("visible label");
    first.unmount();
    resetWarnOnce();
    bare(
      <div role="button" tabIndex={0}>
        <Checkbox aria-label="Nested" />
      </div>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("inside a button");
  });

  it("CheckboxBox is presentational, aria-hidden and shows the state", () => {
    const { container } = bare(
      <>
        <CheckboxBox checked />
        <CheckboxBox checked="indeterminate" />
        <CheckboxBox checked={false} disabled invalid />
      </>,
    );
    const boxes = container.querySelectorAll('[data-slot="checkbox-box"]');
    expect([...boxes].map((b) => b.getAttribute("data-state"))).toEqual([
      "checked",
      "indeterminate",
      "unchecked",
    ]);
    for (const b of boxes) expect(b).toHaveAttribute("aria-hidden", "true");
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(boxes[2]).toHaveAttribute("data-disabled");
    expect(boxes[2]).toHaveAttribute("data-invalid");
  });

  it("unavailable tooltip does not open after leaving with the keyboard", async () => {
    const { user } = raw(
      <Checkbox unavailable={{ reason: "Requires upstreams:write" }}>
        A
      </Checkbox>,
    );
    await user.tab();
    await screen.findByRole("tooltip");
    await user.keyboard("{Escape}");
    expect(tip()).toBeNull();
  });
});
