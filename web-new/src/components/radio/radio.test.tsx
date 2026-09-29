import { createRef, useState } from "react";
import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { Radio, RadioGroup, RadioGroupLabel, radioMessages } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V15 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (rule: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(rule));

// Type-only cases: never called (forbidden props, string description).
export function typeOnly() {
  // @ts-expect-error asChild is forbidden
  <Radio value="a" asChild>
    a
  </Radio>;
  // @ts-expect-error checked is owned by the group
  <Radio value="a" checked>
    a
  </Radio>;
  // @ts-expect-error type is forbidden
  <Radio value="a" type="submit">
    a
  </Radio>;
  // @ts-expect-error description is a string, so it cannot hold controls
  <Radio value="a" description={<button>x</button>}>
    a
  </Radio>;
  // @ts-expect-error a group needs a name
  <RadioGroup>
    <Radio value="a">a</Radio>
  </RadioGroup>;
}

function Scope(props: Partial<React.ComponentProps<typeof RadioGroup>> = {}) {
  return (
    <RadioGroup name="deleteScope" {...props}>
      <RadioGroupLabel>Delete scope</RadioGroupLabel>
      <Radio value="one" description="Removes 4.17.22.">
        This version only
      </Radio>
      <Radio value="all">All versions</Radio>
    </RadioGroup>
  );
}

const radios = () => screen.getAllByRole("radio");

describe("radio", () => {
  it("V1 CC-12 [unit] ref reaches the button", () => {
    const ref = createRef<HTMLButtonElement>();
    const groupRef = createRef<HTMLDivElement>();
    renderWithProviders(
      <RadioGroup aria-label="G" ref={groupRef}>
        <Radio value="a" ref={ref}>
          A
        </Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    expect(ref.current).toBeInstanceOf(HTMLButtonElement);
    expect(ref.current).toBe(radios()[0]);
    expect(groupRef.current).toBe(screen.getByRole("radiogroup"));
  });

  it("V2 CC-13 CC-14 [unit] className last, style merged", () => {
    renderWithProviders(
      <RadioGroup aria-label="G" className="mine" style={{ opacity: 0.9 }}>
        <Radio value="a" className="mine-r" style={{ opacity: 0.8 }}>
          A
        </Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    const g = screen.getByRole("radiogroup");
    expect(g.className.split(" ").pop()).toBe("mine");
    expect(g.style.opacity).toBe("0.9");
    const r = radios()[0]!;
    expect(r.className.split(" ").pop()).toBe("mine-r");
    expect(r.style.opacity).toBe("0.8");
  });

  it("V3 CC-20 RAD-05 [unit] data attributes mirror state; selected renders ring and dot", async () => {
    const { user, container } = renderWithProviders(
      <Scope defaultValue="one" invalid required />,
    );
    const g = screen.getByRole("radiogroup");
    expect(g).toHaveAttribute("data-slot", "radio-group");
    expect(g).toHaveAttribute("data-orientation", "vertical");
    expect(g).toHaveAttribute("data-invalid");
    expect(g).toHaveAttribute("data-required");
    expect(g).toHaveAttribute("aria-invalid", "true");
    const [one, all] = radios();
    expect(one).toHaveAttribute("data-state", "checked");
    expect(one).toHaveAttribute("aria-checked", "true");
    expect(all).toHaveAttribute("data-state", "unchecked");
    expect(one!.className).toContain("data-[state=checked]:border-brand");
    expect(
      container.querySelectorAll('[data-slot="radio-circle"]'),
    ).toHaveLength(1);
    expect(
      one!.querySelector('[data-slot="radio-circle"]')!.className,
    ).toContain("bg-brand");
    await user.click(all!);
    expect(one).toHaveAttribute("data-state", "unchecked");
    expect(all).toHaveAttribute("data-state", "checked");
  });

  it("V3 CC-20 [unit] horizontal orientation is mirrored", () => {
    renderWithProviders(<Scope orientation="horizontal" />);
    expect(screen.getByRole("radiogroup")).toHaveAttribute(
      "data-orientation",
      "horizontal",
    );
  });

  it("V4 CC-22 [unit] controlled and uncontrolled behave the same", async () => {
    const un = vi.fn();
    const first = renderWithProviders(<Scope onValueChange={un} />);
    await first.user.click(radios()[1]!);
    first.unmount();
    const co = vi.fn();
    function C() {
      const [v, setV] = useState<string | null>(null);
      return (
        <Scope
          value={v}
          onValueChange={(n) => {
            co(n);
            setV(n);
          }}
        />
      );
    }
    const second = renderWithProviders(<C />);
    await second.user.click(radios()[1]!);
    expect(un.mock.calls).toEqual([["all"]]);
    expect(co.mock.calls).toEqual(un.mock.calls);
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
  });

  it("V4 CC-22 [unit] a controlled value that the parent refuses does not change", async () => {
    const { user } = renderWithProviders(
      <Scope value="one" onValueChange={() => {}} />,
    );
    await user.click(radios()[1]!);
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    expect(radios()[1]).toHaveAttribute("aria-checked", "false");
  });

  it("V5 RAD-01 [unit] warns for 1 or 5 radios, not for 2 to 4", () => {
    const one = renderWithProviders(
      <RadioGroup aria-label="G">
        <Radio value="a">A</Radio>
      </RadioGroup>,
    );
    expect(warned("RAD-01")).toBe(true);
    one.unmount();
    warns.mockClear();
    resetWarnOnce();
    const five = renderWithProviders(
      <RadioGroup aria-label="G">
        {["a", "b", "c", "d", "e"].map((v) => (
          <Radio key={v} value={v}>
            {v}
          </Radio>
        ))}
      </RadioGroup>,
    );
    expect(warned("RAD-01")).toBe(true);
    five.unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(<Scope />);
    expect(warned("RAD-01")).toBe(false);
  });

  it("V6 CC-27 [unit][axe] unavailable stays focusable, aria-disabled, selection blocked, tooltip on focus", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <RadioGroup
        aria-label="Credential type"
        defaultValue="basic"
        onValueChange={onValueChange}
      >
        <Radio value="basic">Basic auth</Radio>
        <Radio
          value="bearer"
          unavailable={{ reason: "Requires credentials:write" }}
        >
          Bearer token
        </Radio>
        <Radio value="oidc">OIDC</Radio>
      </RadioGroup>,
    );
    const bearer = screen.getByRole("radio", { name: "Bearer token" });
    expect(bearer).toHaveAttribute("aria-disabled", "true");
    expect(bearer).toHaveAttribute("data-unavailable");
    expect(bearer).not.toBeDisabled();
    await user.click(bearer);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(bearer).toHaveAttribute("aria-checked", "false");
    // Arrow focus lands on it but does not select it.
    act(() => screen.getByRole("radio", { name: "Basic auth" }).focus());
    await user.keyboard("{ArrowDown}");
    expect(bearer).toHaveFocus();
    expect(bearer).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("radio", { name: "Basic auth" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(onValueChange).not.toHaveBeenCalled();
    await user.keyboard(" ");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27 [unit] the tooltip opens with the reason on keyboard focus", async () => {
    const { user } = renderWithProviders(
      <RadioGroup aria-label="Credential type">
        <Radio
          value="bearer"
          unavailable={{ reason: "Requires credentials:write" }}
        >
          Bearer token
        </Radio>
        <Radio value="basic">Basic auth</Radio>
      </RadioGroup>,
    );
    await user.tab();
    expect(screen.getByRole("radio", { name: "Bearer token" })).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByRole("tooltip")).toHaveTextContent(
        "Requires credentials:write",
      ),
    );
  });

  it("V6 CC-27 [unit] a group unavailable blocks every option and marks the group", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scope
        unavailable={{ reason: "Requires credentials:write" }}
        onValueChange={onValueChange}
      />,
    );
    const g = screen.getByRole("radiogroup");
    expect(g).toHaveAttribute("aria-disabled", "true");
    expect(g).toHaveAttribute("data-unavailable");
    await user.click(radios()[1]!);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(
      radios().every((r) => r.getAttribute("aria-disabled") === "true"),
    ).toBe(true);
  });

  it("V6 CC-27 [unit] disabled is native and unfocusable", async () => {
    const { user } = renderWithProviders(
      <RadioGroup aria-label="G">
        <Radio value="a" disabled>
          A
        </Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    const a = screen.getByRole("radio", { name: "A" });
    expect(a).toBeDisabled();
    expect(a).toHaveAttribute("data-disabled");
    await user.tab();
    expect(a).not.toHaveFocus();
  });

  it("V7 RAD-02 [unit] clicking the selected radio does not deselect and never reports null", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scope defaultValue="one" onValueChange={onValueChange} />,
    );
    await user.click(radios()[0]!);
    await user.click(radios()[0]!);
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    expect(onValueChange).not.toHaveBeenCalled();
    await user.click(radios()[1]!);
    expect(onValueChange.mock.calls).toEqual([["all"]]);
    expect(onValueChange.mock.calls.flat()).not.toContain(null);
  });

  it("V8 G-67 [unit] invalid sets aria-invalid and keeps the consumer aria-describedby", () => {
    renderWithProviders(
      <>
        <RadioGroup aria-label="G" invalid aria-describedby="msg">
          <Radio value="a">A</Radio>
          <Radio value="b">B</Radio>
        </RadioGroup>
        <p id="msg">Choose one.</p>
      </>,
    );
    const g = screen.getByRole("radiogroup");
    expect(g).toHaveAttribute("aria-invalid", "true");
    expect(g).toHaveAttribute("aria-describedby", "msg");
    expect(g).toHaveAccessibleDescription("Choose one.");
  });

  it("V9 RAD-03 [keyboard][axe] one tab stop, arrows move and select and wrap, Space selects, Enter inert", async () => {
    const { user, container } = renderWithProviders(
      <>
        <button>before</button>
        <RadioGroup aria-label="Role" name="role">
          <Radio value="a">A</Radio>
          <Radio value="b">B</Radio>
          <Radio value="c">C</Radio>
        </RadioGroup>
        <button>after</button>
      </>,
    );
    const [a, b, c] = radios();
    await user.tab();
    await user.tab();
    expect(a).toHaveFocus();
    // Space selects the focused radio when none is chosen.
    await user.keyboard(" ");
    expect(a).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowDown}");
    expect(b).toHaveFocus();
    expect(b).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowRight}");
    expect(c).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(a).toHaveFocus();
    expect(a).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowUp}");
    expect(c).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(b).toHaveFocus();
    expect(b).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{Enter}");
    expect(b).toHaveAttribute("aria-checked", "true");
    // One Tab stop: the next Tab leaves the group.
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
    // Shift+Tab returns to the checked radio.
    await user.tab({ shift: true });
    expect(b).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 RAD-03 [keyboard] Home and End move to the first and last option and select it", async () => {
    const { user } = renderWithProviders(
      <RadioGroup aria-label="Role" defaultValue="b">
        <Radio value="a">A</Radio>
        <Radio value="b">B</Radio>
        <Radio value="c">C</Radio>
      </RadioGroup>,
    );
    const [a, b, c] = radios();
    await user.tab();
    expect(b).toHaveFocus();
    await user.keyboard("{End}");
    expect(c).toHaveFocus();
    expect(c).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{Home}");
    expect(a).toHaveFocus();
    expect(a).toHaveAttribute("aria-checked", "true");
    expect(b).toHaveAttribute("aria-checked", "false");
  });

  it("V9 RAD-03 [keyboard] Home lands on an unavailable option but does not select it; End skips disabled", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <RadioGroup
        aria-label="Role"
        defaultValue="b"
        onValueChange={onValueChange}
      >
        <Radio value="a" unavailable={{ reason: "Not now" }}>
          A
        </Radio>
        <Radio value="b">B</Radio>
        <Radio value="c" disabled>
          C
        </Radio>
      </RadioGroup>,
    );
    const [a, b] = radios();
    await user.tab();
    await user.keyboard("{Home}");
    expect(a).toHaveFocus();
    expect(a).toHaveAttribute("aria-checked", "false");
    await user.keyboard("{End}");
    expect(b).toHaveFocus();
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V10 RAD-04 [unit] onValueChange is the only signal and the form value is read at submit", async () => {
    const onSubmit = vi.fn((e: React.FormEvent) => e.preventDefault());
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <Scope onValueChange={onValueChange} defaultValue="one" />
        <button type="submit">Delete</button>
      </form>,
    );
    await user.click(radios()[1]!);
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onSubmit).not.toHaveBeenCalled();
    const form = document.querySelector("form")!;
    expect(new FormData(form).get("deleteScope")).toBe("all");
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V11 RAD-06 [unit] warns when the initial value is a caution radio", () => {
    renderWithProviders(
      <RadioGroup aria-label="G" defaultValue="all">
        <Radio value="one">One</Radio>
        <Radio value="all" caution>
          All
        </Radio>
      </RadioGroup>,
    );
    expect(warned("RAD-06")).toBe(true);
  });

  it("V11 RAD-06 [unit] no warning for a safe default or no default", () => {
    renderWithProviders(
      <RadioGroup aria-label="G" defaultValue="one">
        <Radio value="one">One</Radio>
        <Radio value="all" caution>
          All
        </Radio>
      </RadioGroup>,
    );
    expect(warned("RAD-06")).toBe(false);
  });

  it("V12 RAD-07 [axe] description is linked by aria-describedby", async () => {
    const { container } = renderWithProviders(<Scope />);
    const one = screen.getByRole("radio", { name: "This version only" });
    expect(one).toHaveAccessibleDescription("Removes 4.17.22.");
    const desc = container.querySelector('[data-slot="radio-description"]')!;
    expect(one.getAttribute("aria-describedby")).toContain(desc.id);
    expect(
      screen.getByRole("radio", { name: "All versions" }),
    ).not.toHaveAttribute("aria-describedby");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V13 RAD-08 [unit] horizontal warns for more than 3 options or labels over 16 characters", () => {
    const many = renderWithProviders(
      <RadioGroup aria-label="G" orientation="horizontal">
        {["a", "b", "c", "d"].map((v) => (
          <Radio key={v} value={v}>
            {v}
          </Radio>
        ))}
      </RadioGroup>,
    );
    expect(warned("RAD-08")).toBe(true);
    many.unmount();
    warns.mockClear();
    resetWarnOnce();
    const long = renderWithProviders(
      <RadioGroup aria-label="G" orientation="horizontal">
        <Radio value="a">All versions of lodash-es</Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    expect(warned("RAD-08")).toBe(true);
    long.unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <RadioGroup aria-label="G" orientation="horizontal">
        <Radio value="a">Basic auth</Radio>
        <Radio value="b">Bearer token</Radio>
      </RadioGroup>,
    );
    expect(warned("RAD-08")).toBe(false);
  });

  it("V14 CC-25 [unit] name reaches FormData; null submits nothing", async () => {
    const { user } = renderWithProviders(
      <form>
        <Scope />
      </form>,
    );
    const form = document.querySelector("form")!;
    expect(new FormData(form).has("deleteScope")).toBe(false);
    await user.click(radios()[0]!);
    expect(new FormData(form).get("deleteScope")).toBe("one");
  });

  it("V15 CC-45 [axe] jest-axe in default, selected, error and unavailable", async () => {
    const cases = [
      <Scope key="d" />,
      <Scope key="s" defaultValue="one" />,
      <Scope key="e" invalid aria-describedby="m" />,
      <Scope key="u" unavailable={{ reason: "Requires credentials:write" }} />,
    ];
    for (const ui of cases) {
      const { container, unmount } = renderWithProviders(ui);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("CC-45 [unit] the group is named by the label, or by aria-label", () => {
    const named = renderWithProviders(<Scope />);
    expect(
      screen.getByRole("radiogroup", { name: "Delete scope" }),
    ).toBeInTheDocument();
    named.unmount();
    renderWithProviders(
      <RadioGroup aria-label="Credential type">
        <Radio value="a">A</Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    expect(
      screen.getByRole("radiogroup", { name: "Credential type" }),
    ).toBeInTheDocument();
  });

  it("CC-45 [unit] messages: the component owns no copy", () => {
    expect(radioMessages).toEqual({});
  });

  it("CC-45 [unit] native events pass through and Radio needs a group", async () => {
    const onFocus = vi.fn();
    const onKeyDown = vi.fn();
    const { user } = renderWithProviders(
      <RadioGroup aria-label="G">
        <Radio value="a" onFocus={onFocus} onKeyDown={onKeyDown}>
          A
        </Radio>
        <Radio value="b">B</Radio>
      </RadioGroup>,
    );
    await user.tab();
    await user.keyboard("{Enter}");
    expect(onFocus).toHaveBeenCalled();
    expect(onKeyDown).toHaveBeenCalled();
    expect(() => renderWithProviders(<Radio value="a">A</Radio>)).toThrow();
    // React logs the render error; the case above is expected to.
    errors.mockClear();
  });
});
