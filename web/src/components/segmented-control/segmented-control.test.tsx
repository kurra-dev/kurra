import { createRef, useState, type ReactNode } from "react";
import { act, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Icon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  SegmentedControl,
  useSegmentedMessages,
  type SegmentedControlProps,
} from "./index";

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

const verdicts = [
  { value: "all", label: "All", count: 128 },
  { value: "allowed", label: "Allowed", count: 110 },
  { value: "quarantined", label: "Quarantined", count: 12 },
  { value: "blocked", label: "Blocked", count: 6 },
] as const;
const plain = [
  { value: "all", label: "All" },
  { value: "allowed", label: "Allowed" },
  { value: "blocked", label: "Blocked" },
] as const;
const five = [
  { value: "1h", label: "1 hour" },
  { value: "24h", label: "24 hours" },
  { value: "7d", label: "7 days" },
  { value: "30d", label: "30 days" },
  { value: "custom", label: "Custom" },
] as const;

type Props = Partial<SegmentedControlProps>;
function Verdicts(props: Props = {}) {
  return (
    <SegmentedControl
      aria-label="Filter by verdict"
      options={[verdicts[0], verdicts[1], verdicts[2], verdicts[3]]}
      {...(props as object)}
    />
  );
}

// Type-only cases: never called.
export function typeOnly() {
  const i = (value: string) => ({
    value,
    label: value,
    icon: <Icon name="menu" />,
  });
  // 3 icon segments are allowed
  <SegmentedControl
    variant="icon"
    aria-label="V"
    options={[i("a"), i("b"), i("c")]}
  />;
  // @ts-expect-error 4 icon segments are a type error (SEG-07)
  <SegmentedControl
    variant="icon"
    aria-label="V"
    options={[i("a"), i("b"), i("c"), i("d")]}
  />;
  // @ts-expect-error a single option is a type error (SEG-01)
  <SegmentedControl aria-label="V" options={[plain[0]]} />;
  // @ts-expect-error a name is required
  <SegmentedControl options={[plain[0], plain[1]]} />;
  // @ts-expect-error name is forbidden (SEG-02)
  <SegmentedControl aria-label="V" name="x" options={[plain[0], plain[1]]} />;
  // @ts-expect-error href is forbidden (SEG-09)
  <SegmentedControl aria-label="V" href="/x" options={[plain[0], plain[1]]} />;
  // @ts-expect-error asChild is forbidden
  <SegmentedControl aria-label="V" asChild options={[plain[0], plain[1]]} />;
}

const radios = () => screen.getAllByRole("radio");
const group = () => screen.getByRole("radiogroup");

describe("segmented-control", () => {
  it("V1 CC-12 [unit] ref reaches the root div", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(<Verdicts ref={ref} />);
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(
      container.querySelector('[data-slot="segmented-control"]'),
    );
  });

  it("V2 CC-13 CC-14 [unit] className last, style and data-* on the root", () => {
    const { container } = renderWithProviders(
      <Verdicts className="mine" style={{ opacity: 0.9 }} data-x="1" />,
    );
    const root = container.querySelector<HTMLElement>(
      '[data-slot="segmented-control"]',
    )!;
    expect(root.className.split(" ").pop()).toBe("mine");
    expect(root.style.opacity).toBe("0.9");
    expect(root).toHaveAttribute("data-x", "1");
    expect(group()).not.toHaveAttribute("data-x");
  });

  it("V3 CC-20 [unit] data attributes mirror variant, orientation, surface and state", () => {
    const { container } = renderWithProviders(<Verdicts />);
    const root = container.querySelector('[data-slot="segmented-control"]')!;
    expect(root).toHaveAttribute("data-variant", "text");
    expect(
      container.querySelector('[data-slot="segmented-control-inner"]'),
    ).not.toBeNull();
    expect(group()).toHaveAttribute("data-slot", "segmented-control-group");
    expect(group()).toHaveAttribute("data-variant", "text");
    expect(group()).toHaveAttribute("data-orientation", "horizontal");
    expect(group()).toHaveAttribute("data-surface", "surface");
    expect(radios()[0]).toHaveAttribute(
      "data-slot",
      "segmented-control-segment",
    );
    expect(radios()[0]).toHaveAttribute("data-state", "checked");
    expect(radios()[1]).toHaveAttribute("data-state", "unchecked");
  });

  it("V4 CC-22 [unit] controlled and uncontrolled behave the same; default is the first option", async () => {
    const un = vi.fn();
    const first = renderWithProviders(<Verdicts onValueChange={un} />);
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await first.user.click(radios()[2]!);
    first.unmount();
    const co = vi.fn();
    function C() {
      const [v, setV] = useState("all");
      return (
        <Verdicts
          value={v}
          onValueChange={(n: string) => {
            co(n);
            setV(n);
          }}
        />
      );
    }
    const second = renderWithProviders(<C />);
    await second.user.click(radios()[2]!);
    expect(un.mock.calls).toEqual(co.mock.calls);
    expect(un).toHaveBeenCalledTimes(1);
    expect(un).toHaveBeenCalledWith("quarantined");
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
  });

  it("V4 CC-22 [unit] defaultValue and a controlled value the parent refuses", async () => {
    const { user, unmount } = renderWithProviders(
      <Verdicts defaultValue="blocked" />,
    );
    expect(radios()[3]).toHaveAttribute("aria-checked", "true");
    unmount();
    const onValueChange = vi.fn();
    const r = renderWithProviders(
      <Verdicts value="all" onValueChange={onValueChange} />,
    );
    await r.user.click(radios()[1]!);
    expect(onValueChange).toHaveBeenCalledWith("allowed");
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    void user;
  });

  it("V5 SEG-01 [unit] dev warnings for 1 or 8 options and long labels", () => {
    let view: ReturnType<typeof renderWithProviders>;
    view = renderWithProviders(
      <SegmentedControl aria-label="One" options={[plain[0]] as never} />,
    );
    expect(warned("SEG-01")).toBe(true);
    view.unmount();
    warns.mockClear();
    resetWarnOnce();
    const eight = Array.from({ length: 8 }, (_, i) => ({
      value: `v${i}`,
      label: `V${i}`,
    }));
    view = renderWithProviders(
      <SegmentedControl aria-label="Eight" options={eight as never} />,
    );
    expect(warned("SEG-01")).toBe(true);
    view.unmount();
    warns.mockClear();
    resetWarnOnce();
    view = renderWithProviders(
      <SegmentedControl
        aria-label="Long"
        options={[
          { value: "a", label: "All ecosystems" },
          { value: "b", label: "Fifteen chars!!" },
        ]}
      />,
    );
    expect(warned("14 characters")).toBe(true);
    view.unmount();
    warns.mockClear();
    resetWarnOnce();
    view = renderWithProviders(
      <SegmentedControl
        aria-label="Fine"
        options={[
          { value: "a", label: "All ecosystems" },
          { value: "b", label: "Maven" },
        ]}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V5 SEG-07 [unit] icon variant warns for 4 options and for counts, allows 3", () => {
    let view: ReturnType<typeof renderWithProviders>;
    const icon = (v: string) => ({
      value: v,
      label: v,
      icon: <Icon name="menu" />,
    });
    view = renderWithProviders(
      <SegmentedControl
        variant="icon"
        aria-label="Three"
        options={[icon("a"), icon("b"), icon("c")]}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
    view.unmount();
    view = renderWithProviders(
      <SegmentedControl
        variant="icon"
        aria-label="Four"
        options={[icon("a"), icon("b"), icon("c"), icon("d")] as never}
      />,
    );
    expect(warned("SEG-07")).toBe(true);
  });

  it("V6 CC-27 [unit][axe] unavailable segment stays focusable, aria-disabled, selection blocked", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <SegmentedControl
        aria-label="Usage measure"
        onValueChange={onValueChange}
        options={[
          { value: "requests", label: "Requests" },
          {
            value: "storage",
            label: "Storage",
            unavailable: { reason: "Requires usage:read" },
          },
          { value: "bytes", label: "Bytes served" },
        ]}
      />,
    );
    const storage = screen.getByRole("radio", { name: "Storage" });
    expect(storage).toHaveAttribute("aria-disabled", "true");
    expect(storage).toHaveAttribute("data-unavailable");
    expect(storage).not.toBeDisabled();
    await user.click(storage);
    expect(onValueChange).not.toHaveBeenCalled();
    act(() => screen.getByRole("radio", { name: "Requests" }).focus());
    await user.keyboard("{ArrowRight}");
    expect(storage).toHaveFocus();
    expect(storage).toHaveAttribute("aria-checked", "false");
    await user.keyboard(" ");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27 [unit] the tooltip opens with the reason on keyboard focus", async () => {
    const { user } = renderWithProviders(
      <SegmentedControl
        aria-label="Usage measure"
        defaultValue="storage"
        options={[
          {
            value: "storage",
            label: "Storage",
            unavailable: { reason: "Requires usage:read" },
          },
          { value: "requests", label: "Requests" },
        ]}
      />,
    );
    await user.tab();
    expect(screen.getByRole("radio", { name: "Storage" })).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByRole("tooltip")).toHaveTextContent(
        "Requires usage:read",
      ),
    );
  });

  it("V6 CC-27 [unit] a whole-control unavailable blocks every segment; disabled is native", async () => {
    const onValueChange = vi.fn();
    const first = renderWithProviders(
      <Verdicts
        unavailable={{ reason: "Requires access:read" }}
        onValueChange={onValueChange}
      />,
    );
    expect(group()).toHaveAttribute("aria-disabled", "true");
    expect(group()).toHaveAttribute("data-unavailable");
    await first.user.click(radios()[1]!);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(
      radios().every((r) => r.getAttribute("aria-disabled") === "true"),
    ).toBe(true);
    first.unmount();
    const second = renderWithProviders(
      <Verdicts disabled onValueChange={onValueChange} />,
    );
    expect(radios().every((r) => (r as HTMLButtonElement).disabled)).toBe(true);
    await second.user.click(radios()[1]!);
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V6 CC-27 [unit] an option disabled is native and skipped by arrows", async () => {
    const { user } = renderWithProviders(
      <SegmentedControl
        aria-label="Usage measure"
        options={[
          { value: "requests", label: "Requests" },
          { value: "storage", label: "Storage", disabled: true },
          { value: "bytes", label: "Bytes served" },
        ]}
      />,
    );
    expect(screen.getByRole("radio", { name: "Storage" })).toBeDisabled();
    act(() => screen.getByRole("radio", { name: "Requests" }).focus());
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("radio", { name: "Bytes served" })).toHaveFocus();
  });

  it("V7 SEG-02 SEG-09 [unit] selection calls only onValueChange, once, and never for the current value", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <Verdicts onValueChange={onValueChange} />,
    );
    await user.click(radios()[1]!);
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenCalledWith("allowed");
    await user.click(radios()[1]!);
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(container.querySelector("a, form, input[name]")).toBeNull();
    expect(radios().every((r) => !r.hasAttribute("href"))).toBe(true);
  });

  it("V8 SEG-04 [keyboard] one tab stop; arrows move and select and wrap; Home and End; Space", async () => {
    const { user } = renderWithProviders(
      <>
        <button>before</button>
        <Verdicts />
        <button>after</button>
      </>,
    );
    await user.tab();
    await user.tab();
    expect(radios()[0]).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
    await user.tab({ shift: true });
    expect(radios()[0]).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(radios()[1]).toHaveFocus();
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowDown}");
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowLeft}");
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowUp}{ArrowUp}");
    expect(radios()[3]).toHaveFocus();
    expect(radios()[3]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowRight}");
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{End}");
    expect(radios()[3]).toHaveFocus();
    expect(radios()[3]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{Home}");
    expect(radios()[0]).toHaveFocus();
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    act(() => radios()[2]!.focus());
    await user.keyboard(" ");
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
  });

  it("V8 SEG-04 [keyboard] Home and End pick the first and last available segment", async () => {
    const { user } = renderWithProviders(
      <SegmentedControl
        aria-label="M"
        defaultValue="b"
        options={[
          { value: "a", label: "A", unavailable: { reason: "No" } },
          { value: "b", label: "B" },
          { value: "c", label: "C" },
          { value: "d", label: "D", unavailable: { reason: "No" } },
        ]}
      />,
    );
    await user.tab();
    await user.keyboard("{Home}");
    expect(screen.getByRole("radio", { name: "B" })).toHaveFocus();
    await user.keyboard("{End}");
    expect(screen.getByRole("radio", { name: "C" })).toHaveFocus();
    expect(screen.getByRole("radio", { name: "C" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
  });

  it("V8 SEG-04 [axe] radiogroup with a name and radios", async () => {
    const { container } = renderWithProviders(<Verdicts />);
    expect(
      screen.getByRole("radiogroup", { name: "Filter by verdict" }),
    ).toBeInTheDocument();
    expect(radios()).toHaveLength(4);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 SEG-03 SEG-05 [unit] the selected segment cannot be deselected; every label has a hidden bold copy", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <Verdicts onValueChange={onValueChange} />,
    );
    await user.click(radios()[0]!);
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    expect(onValueChange).not.toHaveBeenCalled();
    const labels = container.querySelectorAll<HTMLElement>(
      '[data-slot="segmented-control-label"]',
    );
    expect(labels).toHaveLength(4);
    labels.forEach((l, i) => {
      expect(l).toHaveAttribute("data-text", verdicts[i]!.label);
      expect(l.className).toContain("after:text-body-strong");
      expect(l.className).toContain("after:invisible");
    });
    expect(radios()[0]!.className).toContain("aria-checked:text-body-strong");
    expect(radios()[0]!.className).toContain("text-body-medium");
  });

  it("V10 SEG-07 [axe] icon segments are named by label and carry a tooltip", async () => {
    const { user, container } = renderWithProviders(
      <SegmentedControl
        variant="icon"
        aria-label="View"
        options={[
          { value: "list", label: "List view", icon: <Icon name="menu" /> },
          { value: "grid", label: "Grid view", icon: <Icon name="package" /> },
        ]}
      />,
    );
    expect(
      screen.getByRole("radio", { name: "List view" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("radio", { name: "Grid view" }),
    ).toBeInTheDocument();
    expect(
      container.querySelectorAll('[data-slot="segmented-control-label"]'),
    ).toHaveLength(0);
    expect(screen.getByRole("radiogroup")).toHaveAttribute(
      "data-variant",
      "icon",
    );
    await user.tab();
    await waitFor(() =>
      expect(screen.getByRole("tooltip")).toHaveTextContent("List view"),
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V11 SEG-10 [unit] the count sits in a shrink-0 badge; the name carries ', 12'", () => {
    const { container } = renderWithProviders(<Verdicts />);
    const badge = container.querySelector('[data-slot="count-badge"]')!;
    expect(badge.className).toContain("shrink-0");
    expect(
      badge.closest('[data-slot="segmented-control-count"]')!.className,
    ).toContain("@max-cq-sm/vp:hidden");
    expect(
      screen.getByRole("radio", { name: "Quarantined, 12" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "All, 128" })).toBeInTheDocument();
  });

  it("V11 SEG-10 [unit] the labelWithCount override reaches the name", () => {
    renderWithProviders(
      <Verdicts
        messages={{
          labelWithCount: (l: string, c: number) => `${l} (${c} items)`,
        }}
      />,
    );
    expect(
      screen.getByRole("radio", { name: "Quarantined (12 items)" }),
    ).toBeInTheDocument();
  });

  it("V12 SEG-06 [unit] 5 options render the Select with the same value; 4 do not", async () => {
    const first = renderWithProviders(
      <SegmentedControl
        aria-label="Period"
        defaultValue="24h"
        options={[...five] as never}
      />,
    );
    const root = first.container.querySelector(
      '[data-slot="segmented-control-select"]',
    )!;
    expect(root).not.toBeNull();
    expect(root.className).toContain("@max-cq-sm/vp:block");
    const trigger = screen.getByRole("combobox", { name: "Period" });
    expect(trigger).toHaveTextContent("24 hours");
    expect(radios()).toHaveLength(5);
    expect(group().className).toContain("@max-cq-sm/vp:hidden");
    await first.user.click(trigger);
    await first.user.click(
      await screen.findByRole("option", { name: "7 days" }),
    );
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    first.unmount();
    const second = renderWithProviders(<Verdicts />);
    expect(
      second.container.querySelector('[data-slot="segmented-control-select"]'),
    ).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
  });

  it("V12 SEG-06 [unit] the collapsed select lists counts through labelWithCount", async () => {
    const { user } = renderWithProviders(
      <SegmentedControl
        aria-label="Decision"
        options={[
          { value: "all", label: "All", count: 128 },
          { value: "a", label: "Allowed", count: 110 },
          { value: "q", label: "Quarantined", count: 12 },
          { value: "b", label: "Blocked", count: 6 },
          { value: "n", label: "No decision", count: 0 },
        ]}
      />,
    );
    await user.click(screen.getByRole("combobox", { name: "Decision" }));
    expect(
      await screen.findByRole("option", { name: "Quarantined, 12" }),
    ).toBeInTheDocument();
  });

  it("V13 SEG-08 [unit] warns for a second instance in a toolbar and inside a table row", () => {
    const first = renderWithProviders(
      <div role="toolbar" aria-label="Filters">
        <Verdicts />
        <SegmentedControl aria-label="Other" options={[plain[0], plain[1]]} />
      </div>,
    );
    expect(warned("per toolbar")).toBe(true);
    first.unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <table>
        <tbody>
          <tr>
            <td>
              <Verdicts />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warned("table row")).toBe(true);
  });

  it("V14 CC-36 [unit] messages override and the defaults", () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <AppProviders>{children}</AppProviders>
    );
    const { result } = renderHook(() => useSegmentedMessages(), { wrapper });
    expect(result.current.labelWithCount("Quarantined", 12)).toBe(
      "Quarantined, 12",
    );
    expect(result.current.labelWithCount("All", 1280)).toBe("All, 1,280");
  });

  it("V14 CC-36 [unit] every word comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <SegmentedControl
        aria-label="Decision"
        defaultValue="all"
        options={[
          { value: "all", label: "All", count: 12 },
          { value: "quarantined", label: "Quarantined", count: 3 },
        ]}
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("radio");
    expect(
      untranslatedText(container, {
        allow: ["Decision", /^(All|Quarantined)(, \d+)?$/],
      }),
    ).toEqual([]);
  });

  it("V15 CC-45 [axe] no violations: default, count, icon, unavailable, 5 options", async () => {
    const icon = (v: string) => ({
      value: v,
      label: `${v} view`,
      icon: <Icon name="menu" />,
    });
    const { container } = renderWithProviders(
      <>
        <SegmentedControl aria-label="Plain" options={[plain[0], plain[1]]} />
        <Verdicts />
        <SegmentedControl
          variant="icon"
          aria-label="View"
          options={[icon("a"), icon("b")]}
        />
        <SegmentedControl
          aria-label="Usage"
          options={[
            { value: "a", label: "A", unavailable: { reason: "No access" } },
            { value: "b", label: "B" },
          ]}
        />
        <SegmentedControl aria-label="Period" options={[...five] as never} />
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V15 CC-45 [unit] aria-labelledby names the group and the select", () => {
    renderWithProviders(
      <>
        <span id="lbl">Period</span>
        <SegmentedControl aria-labelledby="lbl" options={[...five] as never} />
      </>,
    );
    expect(
      screen.getByRole("radiogroup", { name: "Period" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("combobox", { name: "Period" }),
    ).toBeInTheDocument();
  });

  it("V15 CC-45 [unit] onKeyDown and onFocus pass through to the root", async () => {
    const onKeyDown = vi.fn();
    const onFocus = vi.fn();
    const { user } = renderWithProviders(
      <Verdicts onKeyDown={onKeyDown} onFocus={onFocus} />,
    );
    await user.tab();
    await user.keyboard("{ArrowRight}");
    expect(onFocus).toHaveBeenCalled();
    expect(onKeyDown).toHaveBeenCalled();
  });
});
