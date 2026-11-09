import { act, screen, waitFor, within } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  BELOW_MINIMUM_STATES,
  ORGANIZATION_STATES,
  TENANT_STATES,
  Demo,
  buildGroups,
  type DemoOptions,
} from "./settings-inheritance.demo";
import {
  MAX_ROWS_PER_GROUP,
  MAX_SETTING_GROUPS,
  SettingsInheritance,
  useSettingsInheritanceMessages,
  type NavigationBlocker,
} from "./index";

afterEach(() => {
  vi.restoreAllMocks();
  resetWarnOnce();
});

const setup = (o: DemoOptions = {}) =>
  renderWithProviders(<Demo {...o} />, { toast: true });

const row = (label: string) => {
  const el = document.querySelector<HTMLElement>(`[data-setting="${label}"]`);
  if (!el) throw new Error(`no row ${label}`);
  return el;
};
const minimumButton = (el: HTMLElement) =>
  within(el).queryByRole("button", { name: "Use organization minimum" });
const visibleRows = () =>
  [...document.querySelectorAll("[data-setting]")].map((el) =>
    el.getAttribute("data-setting"),
  );

describe("settings-inheritance", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit] ref on the form, className, style, data-variant", () => {
    const ref = createRef<HTMLFormElement>();
    renderWithProviders(
      <SettingsInheritance
        ref={ref}
        className="extra"
        style={{ marginTop: 3 }}
        level={{ kind: "tenant", tenant: "Tenant platform-team" }}
        title="Settings"
        groups={buildGroups(TENANT_STATES)}
        onSave={async () => ({ ok: true })}
        onReset={async () => ({ ok: false, error: "x" })}
      />,
    );
    expect(ref.current?.tagName).toBe("FORM");
    expect(ref.current).toHaveClass("extra");
    expect(ref.current?.style.marginTop).toBe("3px");
    expect(ref.current).toHaveAttribute("data-variant", "tenant");
    expect(ref.current).toHaveAttribute("data-slot", "settings-inheritance");
    expect(ref.current).toHaveAttribute("novalidate");
  });

  it("V3 CC-36 [unit] messages override the copy", () => {
    setup({
      messages: { stricterChip: "Tightened", resetAction: "Back to minimum" },
    });
    expect(screen.getAllByText("Tightened").length).toBeGreaterThan(0);
    expect(
      screen.getAllByRole("button", { name: "Back to minimum" }).length,
    ).toBeGreaterThan(0);
  });

  it("V4 SIH-01 [unit][visual] a stricter row has its chip and the way back; a following row neither; a locked row only its lock", () => {
    setup();
    for (const id of Object.keys(TENANT_STATES)) {
      const el = row(id);
      const standing = el.getAttribute("data-standing");
      expect(
        within(el).queryByRole("button", { name: /^Override/ }),
      ).toBeNull();
      if (standing === "stricter") {
        expect(minimumButton(el)).not.toBeNull();
        expect(within(el).getByText("Stricter here")).toBeVisible();
      } else if (standing === "follows") {
        expect(minimumButton(el)).toBeNull();
        expect(within(el).queryByText("Stricter here")).toBeNull();
      } else {
        expect(standing).toBe("locked");
        expect(minimumButton(el)).toBeNull();
        expect(within(el).getByText("Set by organization")).toBeVisible();
      }
    }
  });

  it("V5 SIH-02 [unit] a following row is edited in place and names the organization's minimum", async () => {
    const { user } = setup();
    expect(
      within(row("retention")).getByText("Organization minimum: 90 days"),
    ).toBeVisible();
    const age = row("min-age");
    expect(within(age).getByText("Organization minimum: 7 days")).toBeVisible();
    const input = within(age).getByRole("textbox", {
      name: /Minimum package age/,
    });
    expect(input).not.toHaveAttribute("readonly");
    await user.clear(input);
    await user.type(input, "14");
    expect(within(age).getByText("Unsaved changes")).toBeVisible();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeVisible();
    // Back to the saved value is no change at all.
    await user.clear(input);
    await user.type(input, "7");
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("V6 SIH-08 [keyboard] tab order inside a row is control then action; the chip is not a stop", async () => {
    const { user } = setup();
    const el = row("retention");
    within(el)
      .getByRole("textbox", { name: /Cache retention/ })
      .focus();
    await user.tab();
    expect(minimumButton(el)).toHaveFocus();
    expect(within(el).getByText("Stricter here")).not.toHaveAttribute(
      "tabindex",
    );
  });

  it("V7 SIH-03 [unit][keyboard] edits apply on Save only, with only the drafts; Enter saves", async () => {
    const onSaved = vi.fn();
    const { user } = setup({ onSaved });
    const input = within(row("retention")).getByRole("textbox", {
      name: /Cache retention/,
    });
    await user.clear(input);
    await user.type(input, "45");
    expect(onSaved).not.toHaveBeenCalled();
    // A Switch toggle stays a draft too.
    await user.click(within(row("block-critical")).getByRole("switch"));
    expect(onSaved).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(onSaved).toHaveBeenCalledWith([
      { id: "block-critical", value: false },
      { id: "retention", value: 45 },
    ]);
    await waitFor(() =>
      expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument(),
    );
    expect(
      within(row("block-critical")).getByText("Stricter here"),
    ).toBeVisible();

    const input2 = within(row("retention")).getByRole("textbox", {
      name: /Cache retention/,
    });
    await user.clear(input2);
    await user.type(input2, "60{Enter}");
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(2));
    expect(onSaved).toHaveBeenLastCalledWith([{ id: "retention", value: 60 }]);
  });

  it("V7 SIH-03 [unit] a save error shows an alert and keeps the edits; Discard drops them", async () => {
    const { user } = setup({ failSave: true });
    const input = within(row("retention")).getByRole("textbox", {
      name: /Cache retention/,
    });
    await user.clear(input);
    await user.type(input, "45");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText("The settings could not be saved. Try again."),
    ).toBeVisible();
    expect(input).toHaveValue("45");
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(input).toHaveValue("30");
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("V7 SIH-03 [unit] a blocked navigation while dirty shows the guard; Keep editing resets the blocker, Discard proceeds", async () => {
    const reset = vi.fn();
    const proceed = vi.fn();
    const blocker = (state: NavigationBlocker["state"]): NavigationBlocker => ({
      state,
      reset,
      proceed,
    });
    const { user, rerender } = renderWithProviders(
      <Demo navigationBlocker={blocker("unblocked")} />,
      { toast: true },
    );
    const input = within(row("retention")).getByRole("textbox", {
      name: /Cache retention/,
    });
    await user.clear(input);
    await user.type(input, "45");
    rerender(<Demo navigationBlocker={blocker("blocked")} />);
    const guard = await screen.findByRole("group", {
      name: "Discard changes?",
    });
    const keep = within(guard).getByRole("button", { name: "Keep editing" });
    expect(keep).toHaveFocus();
    await user.click(keep);
    expect(reset).toHaveBeenCalledTimes(1);
    expect(proceed).not.toHaveBeenCalled();

    rerender(<Demo navigationBlocker={blocker("unblocked")} />);
    rerender(<Demo navigationBlocker={blocker("blocked")} />);
    const again = await screen.findByRole("group", {
      name: "Discard changes?",
    });
    await user.click(
      within(again).getByRole("button", { name: "Discard changes" }),
    );
    expect(proceed).toHaveBeenCalledTimes(1);
    expect(reset).toHaveBeenCalledTimes(1);
  });

  it("V8 SIH-04 [unit] Use organization minimum calls onReset once with no dialog, toasts with Undo, Undo restores, focus on the control", async () => {
    const { user } = setup();
    await user.click(minimumButton(row("retention"))!);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(
      await screen.findByText(
        "Cache retention now uses the organization minimum",
      ),
    ).toBeVisible();
    const after = row("retention");
    expect(after).toHaveAttribute("data-standing", "follows");
    await waitFor(() =>
      expect(
        within(after).getByRole("textbox", { name: /Cache retention/ }),
      ).toHaveFocus(),
    );
    await user.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() =>
      expect(within(row("retention")).getByText("Stricter here")).toBeVisible(),
    );
    expect(
      within(row("retention")).getByRole("textbox", {
        name: /Cache retention/,
      }),
    ).toHaveValue("30");
  });

  it("V8 SIH-04 [unit] the toast is the only announcer", async () => {
    const onReset = vi.fn(async () => ({
      ok: true as const,
      undo: async () => undefined,
    }));
    const { user } = renderWithProviders(
      <SettingsInheritance
        level={{ kind: "tenant", tenant: "Tenant platform-team" }}
        title="Settings"
        groups={buildGroups(TENANT_STATES)}
        onSave={async () => ({ ok: true })}
        onReset={onReset}
      />,
      { toast: true },
    );
    await user.click(minimumButton(row("retention"))!);
    expect(onReset).toHaveBeenCalledTimes(1);
    expect(onReset).toHaveBeenCalledWith("retention");
    await screen.findByText(
      "Cache retention now uses the organization minimum",
    );
    // announceReset is false: the row's own live announcement does not exist (one message, one announcer).
    expect(
      screen.queryByText("Reset to inherited value: 90 days"),
    ).not.toBeInTheDocument();
  });

  it("V9 SIH-07 [axe][visual] a locked row is shown read-only with a lock chip, not hidden", async () => {
    const { container } = setup();
    const el = row("ecosystems");
    expect(within(el).getByText("Set by organization")).toBeVisible();
    expect(within(el).getByRole("textbox")).toHaveAttribute(
      "aria-readonly",
      "true",
    );
    expect(within(el).queryByRole("button")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 G-49 [unit][axe] unavailable: every control is read-only, the way back is aria-disabled and blocked", async () => {
    const { user, container } = setup({
      unavailable: { reason: "Requires settings:write" },
    });
    expect(
      within(row("min-age")).getByRole("textbox", {
        name: /Minimum package age/,
      }),
    ).toHaveAttribute("readonly");
    const back = minimumButton(row("retention"))!;
    expect(back).toHaveAttribute("aria-disabled", "true");
    back.focus();
    expect(back).toHaveFocus();
    await user.click(back);
    expect(
      screen.queryByText("Cache retention now uses the organization minimum"),
    ).not.toBeInTheDocument();
    expect(
      await screen.findAllByText("Requires settings:write"),
    ).not.toHaveLength(0);
    expect(
      within(row("ecosystems")).getByText("Set by organization"),
    ).toBeVisible();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V11 [unit] a tenant value below the organization's minimum says so and offers the way back", () => {
    setup({ initial: BELOW_MINIMUM_STATES });
    const el = row("min-age");
    expect(el).toHaveAttribute("data-standing", "ignored");
    expect(within(el).getByText("Below organization minimum")).toBeVisible();
    expect(
      within(el).getByText("This tenant's 3 days is ignored; 7 days applies."),
    ).toBeVisible();
    expect(minimumButton(el)).not.toBeNull();
  });

  it("V11 [unit] every row is shown, in its group, whatever its standing", () => {
    setup();
    expect(visibleRows()).toHaveLength(Object.keys(TENANT_STATES).length);
    expect(screen.queryByRole("radiogroup")).toBeNull();
  });

  it("V12 SIH-06 [visual] the scope chip is on every render; the Organization page shows tenant counts and no chips", () => {
    const first = setup();
    expect(screen.getByText("Tenant platform-team")).toBeVisible();
    first.unmount();
    setup({ organization: true });
    expect(screen.getByText("Organization acme")).toBeVisible();
    expect(
      screen.getAllByText("Applies to 6 tenants, 2 set their own value").length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText("Stricter here")).toBeNull();
    expect(document.querySelector("form")).toHaveAttribute(
      "data-variant",
      "organization",
    );
    expect(Object.keys(ORGANIZATION_STATES).length).toBeGreaterThan(0);
  });

  it("V13 SIH-10 [visual] six groups or nine rows log a dev warning", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    const layout = Array.from({ length: MAX_SETTING_GROUPS + 1 }, (_, i) => ({
      id: `g${i}`,
      title: `Group ${i}`,
      ids: ["min-age"],
    }));
    const first = renderWithProviders(<Demo layout={layout} />);
    expect(warn.mock.calls.some((c) => String(c[0]).includes("SIH-10"))).toBe(
      true,
    );
    first.unmount();
    warn.mockClear();
    resetWarnOnce();
    const rows = {
      id: "big",
      title: "Big",
      ids: Array.from({ length: MAX_ROWS_PER_GROUP + 1 }, () => "min-age"),
    };
    renderWithProviders(<Demo layout={[rows]} />);
    expect(warn.mock.calls.some((c) => String(c[0]).includes("SIH-10"))).toBe(
      true,
    );
  });

  it("V13 SIH-10 [unit] the limits are 5 groups of 8 rows and Panels are not nested", () => {
    expect(MAX_SETTING_GROUPS).toBe(5);
    expect(MAX_ROWS_PER_GROUP).toBe(8);
    setup();
    const panels = document.querySelectorAll(
      '[data-slot="settings-inheritance-group"]',
    );
    expect(panels).toHaveLength(3);
    for (const p of panels)
      expect(p.parentElement?.closest("section")).toBeNull();
  });

  it("V14 CC-45 [axe] no console.error and no axe violations following, editing, below the minimum and save error", async () => {
    const error = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);
    const { user, container } = setup({
      failSave: true,
      initial: BELOW_MINIMUM_STATES,
    });
    expect(await axe(container)).toHaveNoViolations();
    const input = within(row("advisory-threshold")).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "8");
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("The settings could not be saved. Try again.");
    expect(await axe(container)).toHaveNoViolations();
    expect(error).not.toHaveBeenCalled();
  });

  it("V3 CC-36 [unit] default copy", () => {
    let m!: ReturnType<typeof useSettingsInheritanceMessages>;
    function Probe() {
      m = useSettingsInheritanceMessages();
      return null;
    }
    renderWithProviders(<Probe />);
    expect(m.resetToast("Cache retention")).toBe(
      "Cache retention now uses the organization minimum",
    );
    expect(m.appliesTo(6, 2)).toBe(
      "Applies to 6 tenants, 2 set their own value",
    );
    expect(m.appliesTo(1, 1)).toBe("Applies to 1 tenant, 1 sets its own value");
    void act;
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <Demo initial={BELOW_MINIMUM_STATES} />,
      { toast: true, locale: "en-XA" },
    );
    await screen.findByRole("form");
    const input = within(row("advisory-threshold")).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "8");
    expect(
      untranslatedText(container, {
        // Demo fixture: setting names, help text, values and the scope chip.
        allow: [
          /^(Block critical advisories|Action on high advisories|Advisory score threshold|Minimum package age|Allowed ecosystems|Block packages without a license|Cache retention|Storage limit|Monthly download limit)$/,
          /advisor|Quarantined|Blocked|cached|Cached|SPDX|Requests|npm, PyPI/,
          /^Tenant |^Organization /,
          /^(Settings|Policies|Usage and entitlements)$|^Set by the organization\. Tenants/,
          /^[0-9]+ (days|GB|thousand)|^Block$|^Quarantine$|^Allow$|^On$|^Off$/,
        ],
      }),
    ).toEqual([]);
  });
});
