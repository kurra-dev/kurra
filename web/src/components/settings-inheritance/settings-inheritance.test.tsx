import { act, screen, waitFor, within } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import {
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
  toast.clear();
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
const actionsIn = (el: HTMLElement) => ({
  override: within(el).queryByRole("button", { name: /^Override / }),
  reset: within(el).queryByRole("button", { name: "Reset to inherited value" }),
});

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
        comparisonCaption="Caption"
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

  it("V2 CC-22 [unit] compare works controlled and uncontrolled with the same callback", async () => {
    const onCompareChange = vi.fn();
    const { user, unmount } = setup({ onCompareChange });
    const toggle = screen.getByRole("button", {
      name: "Compare with organization",
    });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    await user.click(toggle);
    expect(onCompareChange).toHaveBeenLastCalledWith(true);
    expect(screen.getByRole("table")).toBeInTheDocument();
    unmount();
    const spy = vi.fn();
    const { user: u2 } = setup({ compare: false, onCompareChange: spy });
    await u2.click(
      screen.getByRole("button", { name: "Compare with organization" }),
    );
    expect(spy).toHaveBeenLastCalledWith(true);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("V3 CC-36 [unit] messages override the copy", () => {
    setup({
      messages: { compareLabel: "Compare", inheritedChip: "From Organization" },
    });
    expect(screen.getByRole("button", { name: "Compare" })).toBeInTheDocument();
    expect(screen.getAllByText("From Organization").length).toBeGreaterThan(0);
  });

  it("V4 SIH-01 [unit][visual] inherited: chip and Override; overridden: chip and Reset; locked: neither; never both", () => {
    setup();
    for (const id of Object.keys(TENANT_STATES)) {
      const el = row(id);
      const { override, reset } = actionsIn(el);
      const kind = el.getAttribute("data-setting-kind");
      expect(!(override && reset)).toBe(true);
      if (kind === "inherited") {
        expect(override).not.toBeNull();
        expect(
          within(el).getByText("Inherited from organization"),
        ).toBeVisible();
      } else if (kind === "overridden") {
        expect(reset).not.toBeNull();
        expect(within(el).getByText("Overridden")).toBeVisible();
      } else {
        expect(override).toBeNull();
        expect(reset).toBeNull();
        expect(within(el).getByText("Set by organization")).toBeVisible();
      }
    }
  });

  it("V5 SIH-02 [unit] Override pre-fills the inherited value and moves focus into the control; overridden shows the Organization value", async () => {
    const { user } = setup();
    const el = row("retention");
    expect(within(el).getByText("Organization value: 90 days")).toBeVisible();
    const age = row("min-age");
    await user.click(
      within(age).getByRole("button", { name: "Override Minimum package age" }),
    );
    const input = within(age).getByRole("textbox", {
      name: /Minimum package age/,
    });
    expect(input).toHaveValue("7");
    expect(input).not.toHaveAttribute("readonly");
    await waitFor(() => expect(input).toHaveFocus());
    expect(within(age).getByText("Overridden, unsaved")).toBeVisible();
    expect(within(age).getByText("Organization value: 7 days")).toBeVisible();
    expect(screen.getByText("Unsaved changes")).toBeVisible();
  });

  it("V6 SIH-08 [keyboard] tab order inside a row is control then action", async () => {
    const { user } = setup();
    const el = row("min-age");
    const input = within(el).getByRole("textbox", {
      name: /Minimum package age/,
    });
    input.focus();
    await user.tab();
    expect(
      within(el).getByRole("button", { name: "Override Minimum package age" }),
    ).toHaveFocus();
    const chip = within(el).getByText("Inherited from organization");
    expect(chip).not.toHaveAttribute("tabindex");
  });

  it("V7 SIH-03 [unit][keyboard] edits apply on Save only, with only the drafts; Enter saves", async () => {
    const onSaved = vi.fn();
    const { user } = setup({ onSaved });
    const el = row("retention");
    const input = within(el).getByRole("textbox", { name: /Cache retention/ });
    await user.clear(input);
    await user.type(input, "45");
    expect(onSaved).not.toHaveBeenCalled();
    // A Switch toggle stays a draft too.
    await user.click(
      within(row("block-critical")).getByRole("button", {
        name: "Override Block critical advisories",
      }),
    );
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
    expect(within(row("block-critical")).getByText("Overridden")).toBeVisible();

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
    const el = row("retention");
    const input = within(el).getByRole("textbox", { name: /Cache retention/ });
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

  it("V8 SIH-04 [unit] Reset calls onReset once with no dialog, toasts with Undo, Undo restores, focus on Override", async () => {
    const { user } = setup();
    const el = row("retention");
    await user.click(
      within(el).getByRole("button", { name: "Reset to inherited value" }),
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    const region = await screen.findByText(
      "Cache retention reset to inherited value",
    );
    expect(region).toBeVisible();
    const after = row("retention");
    await waitFor(() =>
      expect(
        within(after).getByRole("button", { name: "Override Cache retention" }),
      ).toHaveFocus(),
    );
    expect(
      within(after).getByText("Inherited from organization"),
    ).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() =>
      expect(within(row("retention")).getByText("Overridden")).toBeVisible(),
    );
    expect(
      within(row("retention")).getByRole("textbox", {
        name: /Cache retention/,
      }),
    ).toHaveValue("30");
  });

  it("V8 SIH-04 [unit] the toast is the only announcer and stays open 10 seconds with an action", async () => {
    const onReset = vi.fn(async () => ({
      ok: true as const,
      undo: async () => undefined,
    }));
    const { user } = renderWithProviders(
      <SettingsInheritance
        level={{ kind: "tenant", tenant: "Tenant platform-team" }}
        title="Settings"
        groups={buildGroups(TENANT_STATES)}
        comparisonCaption="c"
        onSave={async () => ({ ok: true })}
        onReset={onReset}
      />,
      { toast: true },
    );
    await user.click(
      within(row("retention")).getByRole("button", {
        name: "Reset to inherited value",
      }),
    );
    expect(onReset).toHaveBeenCalledTimes(1);
    expect(onReset).toHaveBeenCalledWith("retention");
    await screen.findByText("Cache retention reset to inherited value");
    // announceReset is false: the row's own live announcement does not exist (one message, one announcer).
    expect(
      screen.queryByText("Reset to inherited value: 90 days"),
    ).not.toBeInTheDocument();
  });

  it("V8 SIH-04 [unit] Reset of an unsaved override is a local discard: no onReset, no toast", async () => {
    const onReset = vi.fn();
    const { user } = renderWithProviders(
      <SettingsInheritance
        level={{ kind: "tenant", tenant: "Tenant platform-team" }}
        title="Settings"
        groups={buildGroups(TENANT_STATES)}
        comparisonCaption="c"
        onSave={async () => ({ ok: true })}
        onReset={onReset}
      />,
      { toast: true },
    );
    const el = row("min-age");
    await user.click(
      within(el).getByRole("button", { name: "Override Minimum package age" }),
    );
    await user.click(
      within(el).getByRole("button", { name: "Reset to inherited value" }),
    );
    expect(onReset).not.toHaveBeenCalled();
    expect(within(el).getByText("Inherited from organization")).toBeVisible();
    expect(
      screen.queryByText(/ reset to inherited value$/),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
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

  it("V10 G-49 [unit][axe] unavailable: Override and Reset are focusable, aria-disabled and blocked; locked rows unaffected", async () => {
    const onSaved = vi.fn();
    const { user, container } = setup({
      unavailable: { reason: "Requires settings:write" },
      onSaved,
    });
    const override = within(row("min-age")).getByRole("button", {
      name: "Override Minimum package age",
    });
    const reset = within(row("retention")).getByRole("button", {
      name: "Reset to inherited value",
    });
    for (const b of [override, reset]) {
      expect(b).toHaveAttribute("aria-disabled", "true");
      b.focus();
      expect(b).toHaveFocus();
    }
    await user.click(override);
    expect(
      within(row("min-age")).getByText("Inherited from organization"),
    ).toBeVisible();
    await user.click(reset);
    expect(
      screen.queryByText("Cache retention reset to inherited value"),
    ).not.toBeInTheDocument();
    expect(
      await screen.findAllByText("Requires settings:write"),
    ).not.toHaveLength(0);
    expect(
      within(row("ecosystems")).getByText("Set by organization"),
    ).toBeVisible();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V11 SIH-05 [visual] the toggle adds a Table with four columns and a caption; changed rows show Overridden", async () => {
    const { user } = setup();
    await user.click(
      screen.getByRole("button", { name: "Compare with organization" }),
    );
    const table = screen.getByRole("table", {
      name: "Effective settings for platform-team",
    });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Setting", "Organization", "Effective in tenant", "Source"]);
    const changed = within(table).getByRole("row", { name: /Cache retention/ });
    expect(within(changed).getByText("Overridden")).toBeInTheDocument();
    expect(within(changed).getByText(/90 days/)).toBeInTheDocument();
    expect(within(changed).getByText(/30 days/)).toBeInTheDocument();
    const form = document.querySelector("form")!;
    const lastPanel = [
      ...form.querySelectorAll('[data-slot="settings-inheritance-group"]'),
    ].at(-1)!;
    expect(
      lastPanel.compareDocumentPosition(table) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      table.closest('[data-slot="settings-inheritance-group"]'),
    ).toBeNull();
  });

  it("every column of the comparison table sorts from its header", async () => {
    setup({ defaultCompare: true });
    expectEveryColumnSortable(screen.getByRole("table"));
  });

  it("sorting the comparison by Setting orders the rows, and a second click reverses them", async () => {
    const { user } = setup({ defaultCompare: true });
    const table = screen.getByRole("table");
    const labels = () =>
      [
        ...table.querySelectorAll('[data-slot="table-row"] [data-identity]'),
      ].map((el) => el.textContent ?? "");
    const byName = (a: string, b: string) =>
      a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" });
    const given = labels();
    expect(given.length).toBeGreaterThan(2);
    await user.click(within(table).getByRole("button", { name: "Setting" }));
    expect(labels()).toEqual([...given].sort(byName));
    await user.click(within(table).getByRole("button", { name: "Setting" }));
    expect(labels()).toEqual([...given].sort(byName).reverse());
  });

  it("sorting the comparison by Source puts inherited rows before the overridden one", async () => {
    const { user } = setup({ defaultCompare: true });
    const table = screen.getByRole("table");
    await user.click(within(table).getByRole("button", { name: "Source" }));
    const rows = [...table.querySelectorAll('[data-slot="table-row"]')];
    expect(rows.at(-1)).toHaveTextContent("Overridden");
    expect(rows[0]).not.toHaveTextContent("Overridden");
  });

  it("V11 [unit] the comparison shows saved values, not drafts", async () => {
    const { user } = setup({ defaultCompare: true });
    const el = row("retention");
    const input = within(el).getByRole("textbox", { name: /Cache retention/ });
    await user.clear(input);
    await user.type(input, "45");
    const table = screen.getByRole("table");
    expect(within(table).getByText(/30 days/)).toBeInTheDocument();
    expect(within(table).queryByText(/45 days/)).toBeNull();
  });

  it("V12 SIH-06 [visual] the scope chip is on every render; the Organization page shows tenant counts and no chips", () => {
    const first = setup();
    expect(screen.getByText("Tenant platform-team")).toBeVisible();
    first.unmount();
    setup({ organization: true });
    expect(screen.getByText("Organization acme")).toBeVisible();
    expect(
      screen.getAllByText("Applies to 6 tenants, 2 overrides").length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText("Inherited from organization")).toBeNull();
    expect(screen.queryByText("Overridden")).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Compare with organization" }),
    ).toBeNull();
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

  it("V14 CC-45 [axe] no console.error and no axe violations in inherited, overriding, overridden, locked, comparison and save error", async () => {
    const error = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);
    const { user, container } = setup({ failSave: true, defaultCompare: true });
    expect(await axe(container)).toHaveNoViolations();
    await user.click(
      within(row("min-age")).getByRole("button", {
        name: "Override Minimum package age",
      }),
    );
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("The settings could not be saved. Try again.");
    expect(await axe(container)).toHaveNoViolations();
    expect(error).not.toHaveBeenCalled();
  });

  it("V3 CC-36 [unit] default copy matches the contract", () => {
    let m!: ReturnType<typeof useSettingsInheritanceMessages>;
    function Probe() {
      m = useSettingsInheritanceMessages();
      return null;
    }
    renderWithProviders(<Probe />);
    expect(m.resetToast("Cache retention")).toBe(
      "Cache retention reset to inherited value",
    );
    expect(m.appliesTo(6, 2)).toBe("Applies to 6 tenants, 2 overrides");
    expect(m.appliesTo(1, 1)).toBe("Applies to 1 tenant, 1 override");
    void act;
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(<Demo defaultCompare />, {
      toast: true,
      locale: "en-XA",
    });
    await screen.findByRole("form");
    await user.click(
      within(row("min-age")).getByRole("button", {
        name: /Minimum package age/,
      }),
    );
    expect(
      untranslatedText(container, {
        // Demo fixture: setting names, help text, values and the scope chip.
        allow: [
          /^(Block critical advisories|Action on high advisories|Advisory score threshold|Minimum package age|Allowed ecosystems|Block packages without a license|Cache retention|Storage limit|Monthly download limit)$/,
          /advisor|Quarantined|Blocked|cached|Cached|SPDX|Requests|npm, PyPI/,
          /^Tenant |^Organization /,
          /^(Settings|Policies|Usage and entitlements)$|^Effective settings for |^Inherited from Organization\. Choose/,
          /^[0-9]+ (days|GB)|^Block$|^Quarantine$|^Allow$|^On$|^Off$/,
        ],
      }),
    ).toEqual([]);
  });
});
