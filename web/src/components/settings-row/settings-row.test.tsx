import { createRef, useState, type ReactElement } from "react";
import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Button } from "@/components/button";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowGroup,
  SettingsRowLabel,
  settingsRowVariants,
  type SettingsRowProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  // V14 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const DESC = "Holds versions with a critical advisory until reviewed.";
const LABEL = "Quarantine on critical advisory";

function SwitchRow(props: Partial<SettingsRowProps>) {
  const [on, setOn] = useState(true);
  return (
    <SettingsRow label={LABEL} {...props}>
      <SettingsRowLabel />
      <SettingsRowDescription>{DESC}</SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => {
          void readOnly;
          return (
            <Switch
              {...p}
              variant="inline"
              aria-label={LABEL}
              checked={on}
              onCheckedChange={setOn}
            />
          );
        }}
      </SettingsRowControl>
    </SettingsRow>
  );
}

function TextRow({
  onValue,
  ...props
}: Partial<SettingsRowProps> & { onValue?: (v: string) => void }) {
  return (
    <SettingsRow label="Package retention" {...props}>
      <SettingsRowLabel />
      <SettingsRowDescription>Removes cached versions.</SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => (
          <TextInput
            {...p}
            readOnly={readOnly}
            defaultValue="30"
            onValueChange={onValue}
          />
        )}
      </SettingsRowControl>
    </SettingsRow>
  );
}

const raw = (c: ReactElement) => renderWithProviders(c);
const root = () =>
  document.querySelector('[data-slot="settings-row"]') as HTMLElement;
const inherited = (over = vi.fn()) =>
  ({ state: "inherited", onOverride: over }) as const;
const overridden = (reset = vi.fn(), value = "On") =>
  ({
    state: "overridden",
    inheritedValueLabel: value,
    onReset: reset,
  }) as const;

// Type-only cases: never called (CC-22).
export function typeOnly() {
  // @ts-expect-error the label element takes no children (the row's label prop feeds it)
  <SettingsRowLabel>x</SettingsRowLabel>;
  // @ts-expect-error role is owned by the row
  <SettingsRow label="x" role="group" />;
}

describe("SettingsRow", () => {
  it("V1 SET-01 [unit] local: no chip and no action", () => {
    raw(<SwitchRow />);
    expect(screen.queryByText("Inherited from organization")).toBeNull();
    expect(screen.queryByText("Overridden")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    expect(root()).toHaveAttribute("data-variant", "local");
  });

  it("V2 SET-01 SET-02 [unit][keyboard] inherited: chip, aria-disabled yet focusable control, edits ignored, Override present", async () => {
    const onValue = vi.fn();
    const { user } = raw(
      <TextRow inheritance={inherited()} onValue={onValue} />,
    );
    expect(screen.getByText("Inherited from organization")).toBeVisible();
    const input = screen.getByRole("textbox", { name: "Package retention" });
    expect(input).toHaveAttribute("aria-disabled", "true");
    expect(input).toHaveAttribute("readonly");
    act(() => input.focus());
    expect(input).toHaveFocus();
    await user.keyboard("abc");
    expect(onValue).not.toHaveBeenCalled();
    expect(input).toHaveValue("30");
    expect(
      screen.getByRole("button", { name: `Override Package retention` }),
    ).toBeInTheDocument();
    expect(
      root().querySelector('[data-slot="settings-row-control"]'),
    ).toHaveAttribute("data-readonly");
  });

  it("V2 SET-02 [unit][keyboard] an inherited switch ignores Space and clicks", async () => {
    const { user } = raw(<SwitchRow inheritance={inherited()} />);
    const sw = screen.getByRole("switch", { name: LABEL });
    expect(sw).toHaveAttribute("aria-disabled", "true");
    act(() => sw.focus());
    expect(sw).toHaveFocus();
    await user.keyboard(" ");
    await user.click(sw);
    expect(sw).toBeChecked();
  });

  it("V3 SET-01 [axe] overridden: chip, Reset action, tooltip names the inherited value", async () => {
    const { user, container } = raw(
      <TextRow inheritance={overridden(vi.fn(), "30 days")} />,
    );
    expect(screen.getByText("Overridden")).toBeVisible();
    const reset = screen.getByRole("button", {
      name: "Reset to inherited value",
    });
    await user.tab();
    await user.tab();
    expect(reset).toHaveFocus();
    const tip = await screen.findByRole("tooltip");
    expect(tip).toHaveTextContent(
      "Resets to the organization's value: 30 days",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 SET-03 [keyboard] Enter on Override then a state change moves focus to the control, Tab order control then action", async () => {
    function Host() {
      const [state, setState] = useState<"inherited" | "overridden">(
        "inherited",
      );
      return (
        <TextRow
          inheritance={
            state === "inherited"
              ? { state, onOverride: () => setState("overridden") }
              : { state, inheritedValueLabel: "30", onReset: () => { } }
          }
        />
      );
    }
    const { user } = raw(<Host />);
    const input = screen.getByRole("textbox", { name: "Package retention" });
    await user.tab();
    expect(input).toHaveFocus();
    await user.tab();
    expect(
      screen.getByRole("button", { name: "Override Package retention" }),
    ).toHaveFocus();
    await user.keyboard("{Enter}");
    // The input remounts when its unavailable tooltip goes away: query again.
    const editable = screen.getByRole("textbox", { name: "Package retention" });
    expect(editable).toHaveFocus();
    expect(editable).not.toHaveAttribute("aria-disabled");
    await user.tab();
    expect(
      screen.getByRole("button", { name: "Reset to inherited value" }),
    ).toHaveFocus();
  });

  it("V5 SET-03 [keyboard] Enter on Reset announces once and focuses the Override that replaces it", async () => {
    function Host({ announceReset }: { announceReset?: boolean }) {
      const [state, setState] = useState<"inherited" | "overridden">(
        "overridden",
      );
      return (
        <SwitchRow
          announceReset={announceReset}
          inheritance={
            state === "inherited"
              ? { state, onOverride: () => setState("overridden") }
              : {
                state,
                inheritedValueLabel: "On",
                onReset: () => setState("inherited"),
              }
          }
        />
      );
    }
    const { user } = raw(<Host />);
    const reset = screen.getByRole("button", {
      name: "Reset to inherited value",
    });
    act(() => reset.focus());
    await user.keyboard("{Enter}");
    expect(
      screen.getByRole("button", { name: `Override ${LABEL}` }),
    ).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent(
        "Reset to inherited value: On",
      ),
    );
  });

  it("V5 SET-03 R-33 [unit] announceReset false makes no announcement", async () => {
    const { user } = raw(
      <SwitchRow announceReset={false} inheritance={overridden()} />,
    );
    await user.click(
      screen.getByRole("button", { name: "Reset to inherited value" }),
    );
    await act(async () => {
      await new Promise((r) => setTimeout(r, 700));
    });
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  it("V6 CC-27 G-49 [axe] unavailable: control and actions aria-disabled, tooltip on focus", async () => {
    const { user, container } = raw(
      <SwitchRow
        inheritance={inherited()}
        unavailable={{ reason: "Requires settings:write" }}
      />,
    );
    expect(screen.getByRole("switch")).toHaveAttribute("aria-disabled", "true");
    const override = screen.getByRole("button", { name: `Override ${LABEL}` });
    expect(override).toHaveAttribute("aria-disabled", "true");
    expect(root()).toHaveAttribute("data-unavailable");
    await user.tab();
    await user.tab();
    expect(override).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires settings:write",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27 [unit] an unavailable Override does not fire", async () => {
    const over = vi.fn();
    const { user } = raw(
      <SwitchRow
        inheritance={inherited(over)}
        unavailable={{ reason: "Requires settings:write" }}
      />,
    );
    await user.click(screen.getByRole("button", { name: `Override ${LABEL}` }));
    expect(over).not.toHaveBeenCalled();
  });

  it("V6 SET-01 [unit] the inherited control names why it is read only", async () => {
    const { user } = raw(<TextRow inheritance={inherited()} />);
    act(() => screen.getByRole("textbox").focus());
    await user.keyboard("{Escape}");
    await user.hover(screen.getByRole("textbox"));
    const tip = await screen.findByRole("tooltip");
    expect(tip).toHaveTextContent(
      "This value is inherited from the organization. Choose Override to set a value for this tenant.",
    );
  });

  it("V7 SET-03 [unit] a server-driven state change without a click does not move focus", () => {
    const { rerender } = raw(<TextRow inheritance={inherited()} />);
    const input = screen.getByRole("textbox");
    rerender(<TextRow inheritance={overridden(vi.fn(), "30")} />);
    expect(input).not.toHaveFocus();
    expect(
      screen.getByRole("button", { name: "Reset to inherited value" }),
    ).not.toHaveFocus();
  });

  it("V8 SET-04 [unit] apply save group with an immediate row warns; 13 rows warn", () => {
    const first = raw(
      <SettingsRowGroup apply="save">
        <SwitchRow apply="immediate" />
      </SettingsRowGroup>,
    );
    expect(warns).toHaveBeenCalledWith(
      expect.stringContaining("one model per page"),
    );
    warns.mockClear();
    resetWarnOnce();
    first.unmount();
    raw(
      <SettingsRowGroup apply="save">
        {Array.from({ length: 13 }, (_, i) => (
          <TextRow key={i} />
        ))}
      </SettingsRowGroup>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("at most 12"));
  });

  it("V8 SET-04 [unit] a matching group is silent", () => {
    raw(
      <SettingsRowGroup apply="immediate">
        <SwitchRow apply="immediate" />
      </SettingsRowGroup>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V9 G-67 [unit] error sets aria-invalid, aria-describedby and keeps the value", () => {
    raw(<TextRow error="Enter a size in MB or GB." />);
    const input = screen.getByRole("textbox");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveValue("30");
    const desc = input.getAttribute("aria-describedby") ?? "";
    expect(desc.split(" ")).toHaveLength(2);
    expect(document.getElementById(desc.split(" ")[1]!)).toHaveTextContent(
      "Enter a size in MB or GB.",
    );
    expect(root()).toHaveAttribute("data-invalid");
    expect(
      document.querySelector('[data-slot="settings-row"] [role="alert"]'),
    ).toBeNull();
  });

  it("V10 CC-42 [unit] saving shows the spinner after 300 ms and keeps the label", () => {
    vi.useFakeTimers();
    raw(<TextRow saving />);
    expect(root()).toHaveAttribute("aria-busy", "true");
    expect(
      root().querySelector('[data-slot="settings-row-controls"] svg'),
    ).toBeNull();
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(
      root().querySelector('[data-slot="settings-row-controls"] svg'),
    ).not.toBeNull();
    expect(screen.getByText("Package retention")).toBeVisible();
  });

  it("V11 SET-08 [unit] locked names the feature, keeps the row, hides the control", () => {
    raw(
      <TextRow locked={{ feature: "Governance" }} inheritance={inherited()} />,
    );
    expect(screen.getByText("Requires Governance")).toBeVisible();
    expect(screen.getByText("Package retention")).toBeVisible();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V12 SET-07 [unit] a danger control inside the row warns", () => {
    raw(
      <SettingsRow label="Cache">
        <SettingsRowLabel />
        <SettingsRowControl>
          {() => <Button variant="danger">Delete all cached packages</Button>}
        </SettingsRowControl>
      </SettingsRow>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("Danger zone"));
  });

  it("V13 CC-12 CC-13 CC-14 CC-20 CC-36 [unit] ref, class order, style, data-variant, messages", () => {
    const ref = createRef<HTMLDivElement>();
    raw(
      <SettingsRow
        ref={ref}
        label="Retention"
        className="custom-x"
        style={{ opacity: 0.99 }}
        data-extra="1"
        inheritance={inherited()}
        messages={{
          inheritedChipLabel: "Vererbt",
          overrideLabel: "Ändern",
          overrideName: (s) => `Ändern ${s}`,
        }}
      >
        <SettingsRowLabel />
        <SettingsRowControl>
          {(p) => <TextInput {...p} defaultValue="1" />}
        </SettingsRowControl>
      </SettingsRow>,
    );
    expect(ref.current).toBe(root());
    expect(root().className.split(" ").pop()).toBe("custom-x");
    expect(root().style.opacity).toBe("0.99");
    expect(root()).toHaveAttribute("data-extra", "1");
    expect(root()).toHaveAttribute("data-variant", "inherited");
    expect(screen.getByText("Vererbt")).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Ändern Retention" }),
    ).toHaveTextContent("Ändern");
    expect(settingsRowVariants({ variant: "local" })).toContain("min-h-row2");
  });

  it("V13 [unit] controls multiple is a labelled group; single has no role", () => {
    const { unmount } = raw(<TextRow controls="multiple" />);
    const group = screen.getByRole("group", { name: "Package retention" });
    expect(group).toBe(root());
    unmount();
    raw(<TextRow />);
    expect(screen.queryByRole("group")).toBeNull();
  });

  it("V13 [unit] the label is associated with the control and the description with aria-describedby", () => {
    raw(<TextRow />);
    const input = screen.getByRole("textbox", { name: "Package retention" });
    expect(input.getAttribute("aria-describedby")).toContain(
      document.querySelector('[data-slot="settings-row-description"]')!.id,
    );
  });

  it("V13 [unit] the description accepts asChild", () => {
    raw(
      <SettingsRow label="x">
        <SettingsRowLabel />
        <SettingsRowDescription asChild>
          <span>Custom</span>
        </SettingsRowDescription>
        <SettingsRowControl>{(p) => <TextInput {...p} />}</SettingsRowControl>
      </SettingsRow>,
    );
    const d = document.querySelector('[data-slot="settings-row-description"]')!;
    expect(d.tagName).toBe("SPAN");
  });

  it("V13 SET-05 [unit] scope renders in the heading and dirty shows the unsaved text", () => {
    raw(<TextRow scope={<span>platform-team</span>} dirty />);
    expect(
      within(
        document.querySelector('[data-slot="settings-row-heading"]')!,
      ).getByText("platform-team"),
    ).toBeVisible();
    expect(screen.getByText("Unsaved change")).toBeVisible();
    expect(root()).toHaveAttribute("data-dirty");
  });

  it("V14 SET-09 CC-45 [axe] the description is not truncated; axe in local, inherited, overridden, error", async () => {
    const { container, unmount } = raw(<SwitchRow />);
    const d = document.querySelector('[data-slot="settings-row-description"]')!;
    expect(d.className).toContain("max-w-[68ch]");
    expect(d.className).not.toMatch(/truncate|line-clamp|overflow-hidden/);
    expect(await axe(container)).toHaveNoViolations();
    unmount();
    for (const ui of [
      <TextRow key="a" inheritance={inherited()} />,
      <TextRow key="b" inheritance={overridden(vi.fn(), "30")} />,
      <TextRow key="c" error="Enter a number of days." />,
    ]) {
      const r = raw(ui);
      expect(await axe(r.container)).toHaveNoViolations();
      r.unmount();
    }
  });

  it("every word and accessible name comes from the catalog", async () => {
    const fixtures = [
      <TextRow key="a" inheritance={inherited()} />,
      <TextRow key="b" inheritance={overridden(vi.fn(), "30 days")} dirty />,
      <TextRow key="c" locked={{ feature: "Enterprise" }} />,
    ];
    for (const ui of fixtures) {
      const r = renderWithProviders(ui, { locale: "en-XA" });
      await screen.findByText("Package retention");
      expect(
        untranslatedText(r.container, {
          // Fixture label, description and values.
          allow: [
            "Package retention",
            "Removes cached versions.",
            "Enterprise",
            "30 days",
          ],
        }),
      ).toEqual([]);
      r.unmount();
    }
  });
});
