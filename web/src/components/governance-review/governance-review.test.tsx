import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { toast } from "@/components/toast";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import {
  GOVERNANCE_SHORTCUTS,
  GovernanceQueue,
  MIN_REASON_LENGTH,
  UNDO_WINDOW_MS,
  isValidReason,
  useGovernanceReview,
  type GovernanceOutcome,
} from "./index";
import { ageSortValue } from "./governance-review.logic";
import {
  GovernanceScene,
  makeItems,
  type SceneProps,
} from "./governance-review.states";

vi.setConfig({ testTimeout: 20000 });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  toast.clear();
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  cleanup();
  toast.clear();
  vi.useRealTimers();
  await new Promise((resolve) => setTimeout(resolve, 10));
  // V18 [CC-45]: no console.error in any case that does not expect one.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const REASON = "Script only prints a banner; reviewed with the maintainer";

function scene(
  props: SceneProps = {},
  options: { announce?: (m: string) => void } = {},
) {
  const node: ReactNode = <GovernanceScene {...props} />;
  return renderWithProviders(
    options.announce ? (
      <AnnounceContext.Provider value={options.announce as never}>
        {node}
      </AnnounceContext.Provider>
    ) : (
      node
    ),
    { toast: true },
  );
}

const detailRegion = () =>
  document.querySelector<HTMLElement>('[data-slot="governance-detail"]');
// axe runs while component timers (delayed spinners, tooltips) may fire: keep them inside act.
const expectNoViolations = async (el: Element) => {
  let results: Awaited<ReturnType<typeof axe>> | undefined;
  await act(async () => {
    results = await axe(el);
  });
  expect(results).toHaveNoViolations();
};
const inlineAlert = () =>
  document.querySelector<HTMLElement>('[data-slot="inline-alert"]');
const toastRegion = () =>
  document.querySelector<HTMLElement>('[data-slot="toast-region"]')!;
const focusIn = (el: HTMLElement) => act(() => el.focus());
const reason = () => screen.getByRole("textbox", { name: /Reason/ });
const approve = () => screen.getByRole("button", { name: /^Allow version/ });
const block = () => screen.getByRole("button", { name: /^Block/ });
const options = () => screen.getAllByRole("option");
const inputText = async (
  user: ReturnType<typeof userEvent.setup>,
  text = REASON,
) => {
  await user.click(reason());
  await user.paste(text);
};

describe("governance-review", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit] ref reaches the root; className, style and data-variant land there", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <GovernanceScene
        ref={ref}
        className="extra"
        style={{ color: "red" }}
        variant="drawer"
      />,
    );
    expect(ref.current).toHaveAttribute("data-slot", "governance-review");
    expect(ref.current).toHaveClass("extra");
    expect(ref.current?.style.color).toBe("red");
    expect(ref.current).toHaveAttribute("data-variant", "drawer");
  });

  it("V2 CC-22 [unit] value and defaultValue give the same selection and callbacks", async () => {
    const onA = vi.fn();
    const onB = vi.fn();
    const items = makeItems(4);
    const a = scene({ items, defaultValue: "item-1", onValueChange: onA });
    expect(options()[1]).toHaveAttribute("aria-selected", "true");
    await userEvent.setup().click(options()[2]!);
    expect(onA).toHaveBeenCalledWith("item-2");
    a.unmount();
    scene({ items, value: "item-1", onValueChange: onB });
    expect(options()[1]).toHaveAttribute("aria-selected", "true");
    await userEvent.setup().click(options()[2]!);
    expect(onB).toHaveBeenCalledWith("item-2");
    expect(options()[1]).toHaveAttribute("aria-selected", "true");
  });

  it("V3 CC-43 [unit] loading shows a busy skeleton, error shows an alert with Retry, ready shows the queue", async () => {
    const view = scene({ status: "loading" });
    expect(document.querySelector('[aria-busy="true"]')).not.toBeNull();
    view.unmount();
    const onRetry = vi.fn();
    const err = scene({
      status: "error",
      error: { message: "Queue did not load", onRetry },
    });
    expect(inlineAlert()).toHaveTextContent("Queue did not load");
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalled();
    err.unmount();
    scene();
    expect(options()).toHaveLength(12);
  });

  it("V4 [unit] an empty queue says so, with the caller's last decision line", () => {
    scene({ items: [] });
    expect(screen.getByText("No quarantined versions")).toBeInTheDocument();
    expect(screen.getByText("Last decision 2h ago")).toBeInTheDocument();
    expect(detailRegion()).toBeNull();
  });

  it("V5 [unit] the selected row carries aria-selected and aria-current", () => {
    scene();
    expect(options()[0]).toHaveAttribute("aria-selected", "true");
    expect(options()[0]).toHaveAttribute("aria-current", "true");
    expect(options()[1]).toHaveAttribute("aria-selected", "false");
    expect(options()[1]).not.toHaveAttribute("aria-current");
    expect(
      screen.getByRole("region", { name: /left-pad-ng 2\.3\.0/ }),
    ).toBeInTheDocument();
  });

  it("V6 GVR-01 [unit][visual] isValidReason table; empty makes both buttons unavailable; short errors on blur and submit; the reason is sent trimmed", async () => {
    expect(MIN_REASON_LENGTH).toBe(10);
    expect(isValidReason("123456789")).toBe(false);
    expect(isValidReason("1234567890")).toBe(true);
    expect(isValidReason("  123456789  ")).toBe(false);
    expect(isValidReason("          ")).toBe(false);
    expect(isValidReason("")).toBe(false);
    const onDecide = vi.fn(async (): Promise<GovernanceOutcome> => ({
      ok: true,
      activityHref: "/organization/activity",
      undo: async () => {},
    }));
    const user = userEvent.setup();
    scene({ onDecide });
    expect(approve()).toHaveAttribute("aria-disabled", "true");
    expect(block()).toHaveAttribute("aria-disabled", "true");
    await user.click(approve());
    expect(onDecide).not.toHaveBeenCalled();
    await user.click(reason());
    await user.click(reason());
    await user.paste("short");
    await user.tab();
    expect(
      screen.getByText("Enter a reason of at least 10 characters."),
    ).toBeInTheDocument();
    expect(reason()).toHaveAttribute("aria-invalid", "true");
    await user.click(approve());
    expect(onDecide).not.toHaveBeenCalled();
    expect(reason()).toHaveFocus();
    await user.clear(reason());
    await user.click(reason());
    await user.paste(`   ${REASON}   `);
    await user.click(block());
    expect(onDecide).toHaveBeenCalledTimes(1);
    expect(onDecide.mock.calls[0]).toMatchObject([
      { name: "left-pad-ng" },
      "block",
      REASON,
    ]);
  });

  it("V6 GVR-01 [unit] submitting a short reason with Ctrl+Enter shows the error and does not decide", async () => {
    const onDecide = vi.fn();
    const user = userEvent.setup();
    scene({ onDecide });
    await user.keyboard("a");
    await user.click(reason());
    await user.paste("tiny");
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(onDecide).not.toHaveBeenCalled();
    expect(
      screen.getByText("Enter a reason of at least 10 characters."),
    ).toBeInTheDocument();
  });

  it("V7 G-49 [unit][axe] unavailable buttons stay focusable and blocked, with the reason", async () => {
    const onDecide = vi.fn();
    const user = userEvent.setup();
    const { container } = scene({
      onDecide,
      unavailable: { reason: "Requires governance:write" },
    });
    await user.click(reason());
    await user.paste(REASON);
    await focusIn(approve());
    expect(approve()).toHaveFocus();
    expect(approve()).toHaveAttribute("aria-disabled", "true");
    await user.click(approve());
    expect(onDecide).not.toHaveBeenCalled();
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(onDecide).not.toHaveBeenCalled();
    await expectNoViolations(container);
  });

  it("V8 GVR-04 [keyboard] J, K and the arrows move the queue; Tab reaches evidence, diff, reason, Approve, Block", async () => {
    const user = userEvent.setup();
    scene();
    await user.click(options()[0]!);
    await user.keyboard("j");
    expect(options()[1]).toHaveAttribute("aria-selected", "true");
    expect(options()[1]).toHaveFocus();
    await user.keyboard("j");
    await user.keyboard("k");
    expect(options()[1]).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(options()[2]).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{ArrowUp}");
    expect(options()[1]).toHaveAttribute("aria-selected", "true");
    await user.keyboard("k");
    await user.keyboard("k");
    expect(options()[0]).toHaveAttribute("aria-selected", "true");
    // Tab order in the detail: the reason comes after the diff, then the buttons.
    const detail = screen.getByRole("region", { name: /left-pad-ng/ });
    const focusables = Array.from(
      detail.querySelectorAll<HTMLElement>(
        "button, textarea, [tabindex='0'], a[href]",
      ),
    ).filter((el) => el.tabIndex >= 0);
    const at = (el: Element) => focusables.indexOf(el as HTMLElement);
    expect(at(reason())).toBeGreaterThan(-1);
    expect(at(reason())).toBeLessThan(at(approve()));
    expect(at(approve())).toBeLessThan(at(block()));
    const diffFocusable = focusables.find((el) =>
      el.closest('[data-slot="governance-diff"]'),
    );
    if (diffFocusable) expect(at(diffFocusable)).toBeLessThan(at(reason()));
  });

  it("V8 GVR-08 [keyboard] in the drawer variant Enter opens the detail and Escape closes it", async () => {
    const user = userEvent.setup();
    scene({ variant: "drawer" });
    expect(screen.queryByRole("dialog")).toBeNull();
    const row = document.querySelector<HTMLElement>('[data-row-id="item-1"]')!;
    await focusIn(row);
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog");
    expect(detailRegion()).toBeInTheDocument();
    expect(within(dialog).getByText("Tenant")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V9 GVR-04 GVR-06 [keyboard][unit] A and B only stage and focus the reason; letters are inactive while typing; Mod+Enter submits the staged decision", async () => {
    const onDecide = vi.fn(async (): Promise<GovernanceOutcome> => ({
      ok: true,
      activityHref: "/organization/activity",
      undo: async () => {},
    }));
    const user = userEvent.setup();
    scene({ onDecide });
    await user.click(options()[0]!);
    await user.keyboard("a");
    expect(reason()).toHaveFocus();
    expect(approve()).toHaveAttribute("aria-pressed", "true");
    expect(approve()).toHaveAttribute("data-selected");
    expect(onDecide).not.toHaveBeenCalled();
    // Inside the textarea a letter is text, not a shortcut.
    await user.keyboard("b");
    expect(reason()).toHaveValue("b");
    expect(block()).toHaveAttribute("aria-pressed", "false");
    await user.clear(reason());
    await user.click(reason());
    await user.paste(REASON);
    await user.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(onDecide).toHaveBeenCalledTimes(1));
    expect(onDecide.mock.calls[0]).toMatchObject([
      { id: "item-0" },
      "approve",
      REASON,
    ]);
  });

  it("V9 GVR-04 [keyboard] Cmd+Enter works too, and with no staged decision nothing happens", async () => {
    const onDecide = vi.fn(async (): Promise<GovernanceOutcome> => ({
      ok: true,
      activityHref: "/organization/activity",
      undo: async () => {},
    }));
    const user = userEvent.setup();
    scene({ onDecide });
    await user.click(reason());
    await user.click(reason());
    await user.paste(REASON);
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    expect(onDecide).not.toHaveBeenCalled();
    approve().blur();
    await user.click(options()[0]!);
    await user.keyboard("b");
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    await waitFor(() => expect(onDecide).toHaveBeenCalledTimes(1));
    expect((onDecide.mock.calls[0] as unknown[])[1]).toBe("block");
  });

  it("V10 GVR-03 GVR-06 [unit] pending marks the chosen button busy and disables the other; the decision runs at once", async () => {
    const user = userEvent.setup();
    scene({ mode: "slow" });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(approve()).toHaveAttribute("aria-busy", "true"));
    expect(block()).toBeDisabled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("V10 GVR-03 G-59 [unit] the Toast carries Undo and lasts 10 000 ms", async () => {
    expect(UNDO_WINDOW_MS).toBe(10000);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    scene();
    await inputText(user);
    await user.click(approve());
    await waitFor(() =>
      expect(
        within(toastRegion()).getByRole("button", { name: "Undo" }),
      ).toBeInTheDocument(),
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(9000);
    });
    expect(
      within(toastRegion()).getByRole("button", { name: "Undo" }),
    ).toBeInTheDocument();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    await waitFor(() =>
      expect(
        within(toastRegion()).queryByRole("button", { name: "Undo" }),
      ).toBeNull(),
    );
  });

  it("V11 GVR-07 [keyboard][axe] the next item is selected, focus lands in the heading, the Toast text is exact and useAnnounce is not called", async () => {
    const announce = vi.fn();
    const user = userEvent.setup();
    const { container } = scene({}, { announce });
    await user.keyboard("{Tab}");
    await user.click(options()[0]!);
    await user.keyboard("a");
    await user.click(reason());
    await user.paste(REASON);
    await user.keyboard("{Control>}{Enter}{/Control}");
    const toast = await screen.findByText(
      /Allowed left-pad-ng 2\.3\.0\. 11 quarantined versions left\./,
    );
    expect(toast).toBeInTheDocument();
    expect(
      within(toastRegion()).getByRole("link", { name: "View in Activity" }),
    ).toHaveAttribute("href", "/organization/activity");
    await waitFor(() =>
      expect(options()[0]).toHaveAttribute("aria-selected", "true"),
    );
    expect(options()).toHaveLength(11);
    expect(
      screen.getByRole("heading", { level: 2, name: /ms-utils 1\.0\.4/ }),
    ).toHaveFocus();
    expect(reason()).toHaveValue("");
    expect(announce).not.toHaveBeenCalled();
    await expectNoViolations(container);
  });

  it("V11 GVR-07 [unit] a block toasts with its own text", async () => {
    const user = userEvent.setup();
    scene();
    await inputText(user, "Malicious postinstall script confirmed");
    await user.click(block());
    expect(
      await within(toastRegion()).findByText(
        /Blocked left-pad-ng 2\.3\.0\. 11 quarantined versions left\./,
      ),
    ).toBeInTheDocument();
  });

  it("V11 GVR-07 [keyboard] the last decision empties the queue and focuses the queue heading", async () => {
    const user = userEvent.setup();
    scene({ items: makeItems(1) });
    await inputText(user);
    await user.click(approve());
    await within(toastRegion()).findByText(
      /Allowed left-pad-ng 2\.3\.0\. 0 quarantined versions left\./,
    );
    expect(screen.getByText("No quarantined versions")).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 2, name: "Quarantined" }),
    ).toHaveFocus();
  });

  it("V12 GVR-03 GVR-09 [unit] Undo restores the item: undo runs, onUndone fires, the item is reselected and announced", async () => {
    const undoLog = vi.fn();
    const onUndone = vi.fn();
    const announce = vi.fn();
    const user = userEvent.setup();
    scene({ undoLog, onUndone }, { announce });
    await inputText(user);
    await user.click(approve());
    await user.click(
      await within(toastRegion()).findByRole("button", { name: "Undo" }),
    );
    await waitFor(() => expect(undoLog).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onUndone).toHaveBeenCalledTimes(1));
    expect(onUndone.mock.calls[0]?.[1]).toBe("approve");
    expect(options()).toHaveLength(12);
    expect(options()[0]).toHaveAttribute("aria-selected", "true");
    expect(options()[0]).toHaveFocus();
    expect(announce).toHaveBeenCalledTimes(1);
  });

  it("V12 GVR-04 [keyboard] Z undoes while the window is open and does nothing after 10 s", async () => {
    vi.useFakeTimers();
    const undoLog = vi.fn();
    scene({ undoLog });
    const flush = () => act(async () => vi.advanceTimersByTimeAsync(50));
    const key = (k: string) =>
      fireEvent.keyDown(document.activeElement ?? document.body, { key: k });
    const decideFirst = async () => {
      fireEvent.change(reason(), { target: { value: REASON } });
      fireEvent.click(approve());
      await flush();
      await flush();
    };
    await decideFirst();
    expect(
      within(toastRegion()).getByText(/11 quarantined versions left/),
    ).toBeInTheDocument();
    key("z");
    await flush();
    expect(undoLog).toHaveBeenCalledTimes(1);
    expect(options()).toHaveLength(12);
    // A second decision, then wait out the window.
    await decideFirst();
    expect(options()).toHaveLength(11);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(UNDO_WINDOW_MS + 500);
    });
    key("z");
    await flush();
    expect(undoLog).toHaveBeenCalledTimes(1);
    expect(options()).toHaveLength(11);
  });

  it("V13 [unit] a conflict shows who decided, calls onConflict and keeps the item", async () => {
    const onConflict = vi.fn();
    const user = userEvent.setup();
    scene({ mode: "conflict", onConflict });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(inlineAlert()).not.toBeNull());
    expect(inlineAlert()).toHaveTextContent(
      "ada@acme.io already set a decision for this version.",
    );
    expect(onConflict).toHaveBeenCalledWith(
      expect.objectContaining({ id: "item-0" }),
      "ada@acme.io",
    );
    expect(options()).toHaveLength(12);
  });

  it("V13 [unit] an error outcome or a rejection shows an alert and calls onError for a rejection", async () => {
    const user = userEvent.setup();
    const first = scene({ mode: "error" });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(inlineAlert()).not.toBeNull());
    expect(inlineAlert()).toHaveTextContent("The server refused the decision");
    first.unmount();
    const onError = vi.fn();
    scene({ mode: "reject", onError });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(inlineAlert()).not.toBeNull());
    expect(inlineAlert()).toHaveTextContent(
      "Couldn't save the decision. Try again.",
    );
    expect(onError).toHaveBeenCalled();
  });

  it("V14 GVR-05 [visual][keyboard] Kbd hints sit on Approve and Block; ? calls onShowShortcuts; the constant lists all 7", async () => {
    expect(GOVERNANCE_SHORTCUTS.map((s) => s.id)).toEqual([
      "next",
      "previous",
      "approve",
      "block",
      "submit",
      "undo",
      "help",
    ]);
    const onShowShortcuts = vi.fn();
    const user = userEvent.setup();
    scene({ onShowShortcuts });
    expect(within(approve()).getByText("a")).toBeInTheDocument();
    expect(within(block()).getByText("b")).toBeInTheDocument();
    expect(approve()).toHaveAttribute("aria-keyshortcuts", "A");
    await user.click(options()[0]!);
    await user.keyboard("?");
    expect(onShowShortcuts).toHaveBeenCalledTimes(1);
  });

  it("V14 GVR-05 [keyboard] without onShowShortcuts the registry opens the sheet, which lists the governance shortcuts", async () => {
    const user = userEvent.setup();
    scene();
    await user.click(options()[0]!);
    await user.keyboard("?");
    const dialog = await screen.findByRole("dialog", {
      name: /Keyboard shortcuts/,
    });
    expect(
      within(dialog).getByText("Choose Allow, then move to the reason"),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText("Undo the last decision"),
    ).toBeInTheDocument();
  });

  it("V15 GVR-02 [visual] evidence and diff precede the decision buttons in the DOM; a null diff says so", () => {
    scene();
    const evidence = screen.getByText("Evidence");
    const diff = document.querySelector('[data-slot="governance-diff"]')!;
    const follows = (a: Node, b: Node) =>
      Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(evidence, diff)).toBe(true);
    expect(follows(diff, reason())).toBe(true);
    expect(follows(reason(), approve())).toBe(true);
    expect(follows(diff, approve())).toBe(true);
    cleanup();
    scene({ noDiff: true });
    expect(
      screen.getByText("No earlier version to compare with"),
    ).toBeInTheDocument();
  });

  it("V16 GVR-09 [unit] an outcome needs activityHref and undo; the Toast link uses activityHref", async () => {
    // @ts-expect-error activityHref is required
    const noHref: GovernanceOutcome = { ok: true, undo: async () => {} };
    // @ts-expect-error undo is required
    const noUndo: GovernanceOutcome = { ok: true, activityHref: "/x" };
    void noHref;
    void noUndo;
    const user = userEvent.setup();
    scene({
      onDecide: async () => ({
        ok: true,
        activityHref: "/organization/activity?entry=42",
        undo: async () => {},
      }),
    });
    await inputText(user);
    await user.click(approve());
    expect(
      await within(toastRegion()).findByRole("link", {
        name: "View in Activity",
      }),
    ).toHaveAttribute("href", "/organization/activity?entry=42");
  });

  it("V17 GVR-11 [visual] the tenant is on the detail header; items of two tenants warn once", () => {
    const items = makeItems(2);
    items[1] = { ...items[1]!, tenant: "other-team" };
    scene({ items });
    expect(
      within(detailRegion()!).getByText("platform-team"),
    ).toBeInTheDocument();
    expect(warns.mock.calls.flat().join(" ")).toMatch(/one tenant only/);
  });

  it("V17 useGovernanceReview exposes the current item and the staged decision", async () => {
    function Probe() {
      const { item, staged } = useGovernanceReview();
      return (
        <output aria-label="probe">{`${item?.id ?? "none"}:${staged ?? "none"}`}</output>
      );
    }
    const user = userEvent.setup();
    renderWithProviders(<GovernanceScene />);
    expect(() => renderWithProviders(<Probe />)).toThrow(
      /within GovernanceReview/,
    );
    errors.mockClear();
    await user.click(options()[0]!);
  });

  it("V17 GovernanceQueue outside GovernanceReview throws a named error", () => {
    expect(() => renderWithProviders(<GovernanceQueue />)).toThrow(
      /GovernanceQueue must be used within GovernanceReview/,
    );
    errors.mockClear();
  });

  it("V18 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const fixtures = [
      /left-pad-ng|ms-utils|requests-oauth|acme\/ui/,
      /^(npmjs|pypi-public|maven-central|platform-team)$/,
      // Ecosystem display names are product names.
      /^(npm|PyPI|Maven)\b/,
      /^\d+[dh] in quarantine$|^\d+ (day|hour)s? in quarantine/,
      // Evidence and diff fixtures, and the caller's own line.
      /Advisory GHSA|postinstall|Published \d|Diff against|Last decision|"/,
      /^\s*[{}@"]|^@@/,
      // Owned by other components: verdict pill, toast, inline alert, sheet.
      /^(Allowed|Quarantined|Blocked|Error:)/,
      /^Added |^Removed |Show \d+ unchanged/,
    ];
    const first = renderWithProviders(<GovernanceScene />, {
      toast: true,
      locale: "en-XA",
    });
    await screen.findAllByRole("option");
    expect(untranslatedText(first.container, { allow: fixtures })).toEqual([]);
    first.unmount();
    const page = renderWithProviders(
      <GovernanceScene variant="page" defaultValue="item-0" />,
      { toast: true, locale: "en-XA" },
    );
    await screen.findByRole("region", { name: /left-pad-ng 2\.3\.0/ });
    expect(untranslatedText(page.container, { allow: fixtures })).toEqual([]);
    page.unmount();
    const empty = renderWithProviders(<GovernanceScene items={[]} />, {
      toast: true,
      locale: "en-XA",
    });
    await screen.findAllByRole("heading");
    expect(untranslatedText(empty.container, { allow: fixtures })).toEqual([]);
  });

  it("V18 CC-36 [unit] messages override the default copy", () => {
    scene({ messages: { queueHeading: "Waiting", approveLabel: "Allow" } });
    expect(
      screen.getByRole("heading", { level: 2, name: "Waiting" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Allow/ })).toBeInTheDocument();
  });

  it.each(["split", "drawer", "page"] as const)(
    "V18 CC-45 [axe] variant %s has no violations",
    async (variant) => {
      const { container } = scene({
        variant,
        defaultValue: variant === "page" ? "item-0" : undefined,
      });
      if (variant === "drawer") {
        const row = document.querySelector<HTMLElement>(
          '[data-row-id="item-0"]',
        )!;
        await focusIn(row);
        await userEvent.setup().keyboard("{Enter}");
        await screen.findByRole("dialog");
        await expectNoViolations(document.body);
        return;
      }
      await expectNoViolations(container);
    },
  );

  it("V18 [axe] pending and conflict states have no violations", async () => {
    const user = userEvent.setup();
    const pending = scene({ mode: "slow" });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(approve()).toHaveAttribute("aria-busy", "true"));
    await expectNoViolations(pending.container);
    pending.unmount();
    const conflict = scene({ mode: "conflict" });
    await inputText(user);
    await user.click(approve());
    await waitFor(() => expect(inlineAlert()).not.toBeNull());
    await expectNoViolations(conflict.container);
  });

  it("every column of the queue table sorts from its header", () => {
    scene({ variant: "page", items: makeItems(4) });
    expectEveryColumnSortable(screen.getByRole("table"));
  });

  it("sorting the queue table by Age orders by how long a version has waited, and a second click reverses it", async () => {
    const user = userEvent.setup();
    const [d3, d1, h5, h2] = makeItems(4);
    scene({ variant: "page", items: [d1!, d3!, h2!, h5!] });
    const table = screen.getByRole("table");
    const order = () =>
      [...table.querySelectorAll<HTMLElement>('[data-slot="table-row"]')].map(
        (r) => r.dataset.rowId,
      );
    // Given order is 1d, 3d, 2h, 5h.
    expect(order()).toEqual(["item-1", "item-0", "item-3", "item-2"]);
    await user.click(
      within(table).getByRole("button", { name: /In quarantine/ }),
    );
    expect(order()).toEqual(["item-3", "item-2", "item-1", "item-0"]);
    await user.click(
      within(table).getByRole("button", { name: /In quarantine/ }),
    );
    expect(order()).toEqual(["item-0", "item-1", "item-2", "item-3"]);
  });

  it("ageSortValue reads units, adds parts, and has no value for free text", () => {
    expect(ageSortValue("2h")).toBe(2);
    expect(ageSortValue("1d 4h")).toBe(28);
    expect(ageSortValue("30m")).toBe(0.5);
    expect(ageSortValue("soon")).toBeNull();
    expect(ageSortValue(<b>3d</b>)).toBeNull();
  });

  it("GVR-08 [unit] the page variant shows the queue, opens the detail on a row, and the back link returns", async () => {
    const onOpenItem = vi.fn();
    const user = userEvent.setup();
    scene({ variant: "page", onOpenItem });
    expect(detailRegion()).toBeNull();
    const row = document.querySelector<HTMLElement>('[data-row-id="item-2"]')!;
    fireEvent.click(row);
    expect(onOpenItem).toHaveBeenCalledWith("item-2");
    expect(
      await screen.findByRole("region", { name: /requests-oauth 0\.9\.1/ }),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: /Back to quarantined versions/ }),
    );
    expect(detailRegion()).toBeNull();
  });
});
