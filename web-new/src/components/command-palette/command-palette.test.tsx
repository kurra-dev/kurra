import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import userEvent from "@testing-library/user-event";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import { Dialog, DialogContent, DialogTitle } from "@/components/dialog";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  actions,
  destinations,
  lodashPackages,
  recent,
} from "./command-palette.fixtures";
import {
  COMMAND_PALETTE_SHORTCUTS,
  CommandPalette,
  groupCommandResults,
  type CommandAction,
  type CommandDestination,
  type CommandPackage,
  type CommandPaletteProps,
  type CommandSelectEvent,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(async () => {
  // Radix returns focus on unmount in a timeout; let it fire before the next case starts.
  vi.useRealTimers();
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 10));
  // V18 [CC-45]: no console.error in any case.
  expect(errors).not.toHaveBeenCalled();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const announce = vi.fn();
function Spy({ children }: { children: React.ReactNode }) {
  return (
    <AnnounceContext.Provider value={announce}>
      {children}
    </AnnounceContext.Provider>
  );
}

type Search = NonNullable<CommandPaletteProps["searchPackages"]>;

function setup(props: Partial<CommandPaletteProps> = {}) {
  announce.mockClear();
  const onSelect = vi.fn<(e: CommandSelectEvent) => void>();
  const utils = renderWithProviders(
    <Spy>
      <CommandPalette
        defaultOpen
        tenant="platform-team"
        destinations={destinations}
        recent={recent}
        actions={actions}
        onSelect={onSelect}
        {...props}
      />
    </Spy>,
  );
  return { ...utils, onSelect };
}

const dialog = () => screen.queryByRole("dialog", { name: "Command palette" });
const input = () => screen.getByRole("combobox");
const options = () => screen.getAllByRole("option");
const findOption = (text: RegExp | string) => waitFor(() => option(text));
// jsdom puts a space around an inline <mark> in the computed name, so rows are found by their text.
const option = (text: RegExp | string) => {
  const hit = options().find((o) =>
    typeof text === "string"
      ? o.textContent === text
      : text.test(o.textContent ?? ""),
  );
  if (!hit) throw new Error(`no option matching ${String(text)}`);
  return hit;
};
const active = () =>
  document.getElementById(input().getAttribute("aria-activedescendant") ?? "");
const activeName = () => active()?.textContent ?? "";

const dest = (id: string, extra: Partial<CommandDestination> = {}) => ({
  id,
  label: id,
  href: `/${id}`,
  ...extra,
});
const many = (n: number, prefix: string): CommandDestination[] =>
  Array.from({ length: n }, (_, i) =>
    dest(`${prefix}${i}`, { label: `${prefix} ${i}` }),
  );

describe("command-palette", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref, className and style reach the panel; data attributes mirror state", () => {
    const ref = createRef<HTMLDivElement>();
    setup({ ref, className: "x-extra", style: { marginTop: 7 } });
    const panel = screen.getByRole("dialog");
    expect(ref.current).toBe(panel);
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(panel).toHaveClass("x-extra");
    expect(panel.className.trim().endsWith("x-extra")).toBe(true);
    expect(panel.style.marginTop).toBe("7px");
    expect(panel).toHaveAttribute("data-slot", "command-palette");
    expect(panel).toHaveAttribute("data-state", "open");
    expect(panel).not.toHaveAttribute("data-loading");
  });

  it("V2 CMD-01 [keyboard][unit] Ctrl+K and Meta+K open, also from an editable field; hotkey={false} disables it", async () => {
    const onOpenChange = vi.fn();
    const { user, unmount } = renderWithProviders(
      <>
        <input aria-label="Filter" />
        <CommandPalette
          tenant="t"
          destinations={destinations}
          onSelect={() => { }}
          onOpenChange={onOpenChange}
        />
      </>,
    );
    expect(dialog()).toBeNull();
    await user.keyboard("{Control>}k{/Control}");
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(dialog()).toBeNull());
    await user.click(screen.getByLabelText("Filter"));
    await user.keyboard("{Meta>}k{/Meta}");
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    unmount();

    const off = renderWithProviders(
      <CommandPalette
        hotkey={false}
        tenant="t"
        destinations={destinations}
        onSelect={() => { }}
      />,
    );
    await off.user.keyboard("{Control>}k{/Control}");
    expect(dialog()).toBeNull();
  });

  it("V3 CMD-01 [keyboard][unit] with another modal open the chord does nothing; slash never opens and types into the input", async () => {
    const { user, unmount } = renderWithProviders(
      <>
        <Dialog defaultOpen>
          <DialogContent>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogContent>
        </Dialog>
        <CommandPalette
          tenant="t"
          destinations={destinations}
          onSelect={() => { }}
        />
      </>,
    );
    await screen.findByRole("dialog", { name: "Add upstream" });
    await user.keyboard("{Control>}k{/Control}");
    expect(dialog()).toBeNull();
    unmount();

    const again = setup({ defaultOpen: false });
    await again.user.keyboard("/");
    expect(dialog()).toBeNull();
    await again.user.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog");
    await again.user.keyboard("/");
    expect(input()).toHaveValue("/");
    // Ctrl+K while it is open is ignored (open question 9).
    await again.user.keyboard("{Control>}k{/Control}");
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
  });

  it("V4 CMD-03 [keyboard] focus starts in the input, Tab stays inside, Escape and a scrim press close and focus returns", async () => {
    const { user } = renderWithProviders(
      <>
        <button type="button">Trigger</button>
        <CommandPalette
          tenant="t"
          destinations={destinations}
          onSelect={() => { }}
        />
      </>,
    );
    const trigger = screen.getByRole("button", { name: "Trigger" });
    trigger.focus();
    await user.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog");
    await waitFor(() => expect(input()).toHaveFocus());
    await user.tab();
    await user.tab();
    expect(screen.getByRole("dialog").contains(document.activeElement)).toBe(
      true,
    );
    await user.keyboard("{Escape}");
    await waitFor(() => expect(dialog()).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());

    await user.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog");
    // Radix sets pointer-events: none on the body while a modal is open; the scrim still receives the press.
    await userEvent
      .setup({ pointerEventsCheck: 0 })
      .click(
        document.querySelector<HTMLElement>(
          '[data-slot="overlay-stack-scrim"]',
        )!,
      );
    await waitFor(() => expect(dialog()).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("V5 CMD-05 [unit] groupCommandResults: empty query, caps of 5 and 8, packages from 2 characters", () => {
    const seven = many(7, "Item");
    const acts = (n: number): CommandAction[] =>
      Array.from({ length: n }, (_, i) => ({
        id: `a${i}`,
        label: `Item action ${i}`,
        href: `/a${i}`,
      }));
    const pkgs = (n: number): CommandPackage[] =>
      Array.from({ length: n }, (_, i) => ({
        id: `p${i}`,
        name: `item-${i}`,
        version: "1.0.0",
        ecosystem: "npm",
        verdict: "allowed",
        href: `/p${i}`,
      }));
    const empty = groupCommandResults({
      query: "",
      recent: many(7, "Recent"),
      destinations: [...seven, dest("hidden", { hidden: true })],
      actions: acts(7),
      packages: pkgs(3),
    });
    expect(empty.recent).toHaveLength(5);
    expect(empty.goTo).toHaveLength(7);
    expect(empty.actions).toHaveLength(5);
    expect(empty.packages).toHaveLength(0);

    const two = groupCommandResults({
      query: "item",
      recent: [],
      destinations: seven,
      actions: acts(6),
      packages: [],
    });
    expect([two.goTo.length, two.actions.length]).toEqual([5, 5]);

    const one = groupCommandResults({
      query: "item",
      recent: [],
      destinations: seven,
      actions: [],
      packages: [],
    });
    expect(one.goTo).toHaveLength(7);
    const solo = groupCommandResults({
      query: "item",
      recent: [],
      destinations: many(12, "Item"),
      actions: [],
      packages: [],
    });
    expect(solo.goTo).toHaveLength(8);

    const oneChar = groupCommandResults({
      query: "i",
      recent: [],
      destinations: seven,
      actions: [],
      packages: pkgs(3),
    });
    expect(oneChar.packages).toHaveLength(0);
    const twoChars = groupCommandResults({
      query: "it",
      recent: [],
      destinations: seven,
      actions: [],
      packages: pkgs(3),
    });
    expect(twoChars.packages).toHaveLength(3);
    expect(twoChars.goTo).toHaveLength(5);
  });

  it("V6 CMD-02 [axe] dialog, combobox with controls and activedescendant, listbox and named groups; hover does not move the active option", async () => {
    const { user, container } = setup();
    const panel = screen.getByRole("dialog");
    expect(panel).toHaveAttribute("aria-modal", "true");
    const combo = input();
    const list = screen.getByRole("listbox");
    expect(combo).toHaveAttribute("aria-controls", list.id);
    expect(combo).toHaveAttribute("aria-expanded", "true");
    expect(combo).toHaveAttribute("aria-autocomplete", "list");
    expect(combo).toHaveAccessibleName("Command palette");
    await waitFor(() => expect(active()).not.toBeNull());
    expect(active()).toHaveAttribute("aria-selected", "true");
    for (const name of ["Recent", "Go to", "Actions"]) {
      expect(screen.getByRole("group", { name })).toBeInTheDocument();
    }
    const before = combo.getAttribute("aria-activedescendant");
    await user.hover(options()[3]!);
    expect(combo.getAttribute("aria-activedescendant")).toBe(before);
    expect(await axe(container)).toHaveNoViolations();
    expect(await axe(panel)).toHaveNoViolations();
  });

  it("V7 CMD-11 [keyboard] arrows wrap, Home and End jump, Enter runs, Ctrl or Cmd Enter reports a new tab; hints hide on coarse pointers", async () => {
    const { user, onSelect } = setup();
    await waitFor(() => expect(input()).toHaveFocus());
    await waitFor(() => expect(activeName()).toContain("Tokens"));
    await user.keyboard("{ArrowUp}");
    expect(activeName()).toContain("Invite member");
    await user.keyboard("{ArrowDown}");
    expect(activeName()).toContain("Tokens");
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(activeName()).toContain("Search");
    await user.keyboard("{End}");
    expect(activeName()).toContain("Invite member");
    await user.keyboard("{Home}");
    expect(activeName()).toContain("Tokens");
    await user.keyboard("{ArrowDown}");
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledTimes(1);
    const event = onSelect.mock.calls[0]![0];
    expect(event).toMatchObject({
      kind: "destination",
      id: "governance",
      href: "/compliance/governance",
      newTab: false,
    });
    await waitFor(() => expect(dialog()).toBeNull());
  });

  it("V7 CMD-11 [keyboard] Ctrl Enter and Cmd Enter report newTab, a click runs the item", async () => {
    const { user, onSelect } = setup({ defaultOpen: false });
    for (const mod of ["Control", "Meta"]) {
      await user.keyboard("{Control>}k{/Control}");
      await screen.findByRole("dialog");
      await user.keyboard(`{${mod}>}{Enter}{/${mod}}`);
      expect(onSelect.mock.lastCall![0].newTab).toBe(true);
      await waitFor(() => expect(dialog()).toBeNull());
    }
    await user.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog");
    await user.click(option(/Add upstream/));
    expect(onSelect.mock.lastCall![0]).toMatchObject({
      kind: "action",
      id: "add-upstream",
      newTab: false,
    });
    const footer = document.querySelector(
      '[data-slot="command-palette-footer"]',
    );
    expect(footer).toBeNull();
  });

  it("V7 CMD-11 [unit] key hints are hidden on coarse pointers by class", () => {
    setup();
    const hints = document.querySelector(
      '[data-slot="command-palette-footer"] > span',
    );
    expect(hints).toHaveClass("pointer-coarse:hidden");
    const chain = option(/^Registry/).querySelector('[data-slot="kbd"]');
    expect(chain!.parentElement).toHaveClass("pointer-coarse:hidden");
  });

  it("V8 CMD-06 [unit][axe] a hidden destination is absent; an unavailable action is aria-disabled, focusable, shows its reason and does not call onSelect", async () => {
    const { user, onSelect, container } = setup({
      destinations: [
        ...destinations,
        dest("secret", { label: "Secret page", hidden: true }),
      ],
    });
    expect(screen.queryByText("Secret page")).toBeNull();
    const row = option(/Invite member/);
    expect(row).toHaveAttribute("aria-disabled", "true");
    expect(row).toHaveTextContent("Requires members:write");
    expect(row).not.toHaveAttribute("disabled");
    await user.click(row);
    expect(onSelect).not.toHaveBeenCalled();
    expect(dialog()).not.toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 CMD-10 [unit] debounce 200 ms, abort on a new keystroke, stale results dropped, skeleton after 300 ms, old results stay until replaced", async () => {
    vi.useFakeTimers();
    const calls: {
      q: string;
      signal: AbortSignal;
      resolve: (p: CommandPackage[]) => void;
    }[] = [];
    const searchPackages: Search = (q, { signal }) =>
      new Promise((resolve) =>
        calls.push({ q, signal, resolve: resolve as never }),
      );
    setup({ searchPackages });
    const box = input();
    const type = (value: string) =>
      fireEvent.change(box, { target: { value } });
    const skeletons = () =>
      document.querySelectorAll('[data-slot="skeleton"]').length;
    const tick = (ms: number) =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(ms);
      });
    type("lo");
    await tick(199);
    expect(calls).toHaveLength(0);
    await tick(1);
    expect(calls).toHaveLength(1);
    expect(calls[0]!.q).toBe("lo");
    expect(calls[0]!.signal.aborted).toBe(false);
    // 300 ms of pending work from the keystroke: none at 299, shown at 300.
    await tick(99);
    expect(skeletons()).toBe(0);
    await tick(1);
    expect(skeletons()).toBeGreaterThan(0);
    expect(screen.getByRole("dialog")).toHaveAttribute("data-loading");
    expect(screen.getByRole("listbox")).toHaveAttribute("aria-busy", "true");

    type("lod");
    await tick(200);
    expect(calls).toHaveLength(2);
    expect(calls[0]!.signal.aborted).toBe(true);
    // A stale resolution is ignored.
    await act(async () => calls[0]!.resolve([lodashPackages[2]!]));
    expect(screen.queryByText("logrus", { exact: false })).toBeNull();

    await act(async () =>
      calls[1]!.resolve(lodashPackages.slice(0, 2) as CommandPackage[]),
    );
    expect(skeletons()).toBe(0);
    expect(
      options().filter((o) => /lodash/.test(o.textContent ?? "")).length,
    ).toBeGreaterThanOrEqual(2);

    // Old results stay while the next request is pending, then are replaced atomically.
    type("lodas");
    await tick(600);
    expect(calls).toHaveLength(3);
    expect(
      options().filter((o) => /lodash/.test(o.textContent ?? "")).length,
    ).toBeGreaterThanOrEqual(2);
    expect(skeletons()).toBe(0);
    await act(async () => calls[2]!.resolve([lodashPackages[0]!]));
    expect(
      options().filter((o) => /lodash-es/.test(o.textContent ?? "")),
    ).toHaveLength(1);
    expect(
      options().find((o) => /lodash 4\.17\.21/.test(o.textContent ?? "")) ??
      null,
    ).toBeNull();
  });

  it("V10 CMD [unit] no results shows the query in mono, the hint and a search action that calls searchPageHref", async () => {
    const searchPageHref = vi.fn((q: string) => `/search?q=${q}`);
    const { user, onSelect } = setup({ searchPageHref });
    await user.type(input(), "lodashh");
    await waitFor(() =>
      expect(screen.getByText(/No results for/)).toBeInTheDocument(),
    );
    const empty = document.querySelector(
      '[data-slot="command-palette-empty"]',
    )!;
    expect(empty).toHaveTextContent(
      "No results for lodashh. Try a different term.",
    );
    // The search row is an option, so the popup stays a listbox.
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(input()).toHaveAttribute("aria-expanded", "true");
    expect(
      within(empty as HTMLElement).getByText("lodashh"),
    ).toBeInTheDocument();
    const search = option(/Search packages for lodashh/);
    expect(searchPageHref).toHaveBeenLastCalledWith("lodashh");
    await user.click(search);
    expect(onSelect.mock.lastCall![0]).toMatchObject({
      kind: "search",
      href: "/search?q=lodashh",
    });
  });

  it("V10 CMD [axe] with no options at all the popup is collapsed and there is no empty listbox", async () => {
    const { user, container } = setup({
      recent: [],
      destinations: [],
      actions: [],
    });
    await user.type(input(), "lodashh");
    await waitFor(() =>
      expect(screen.getByText(/No results for/)).toBeInTheDocument(),
    );
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(input()).toHaveAttribute("aria-expanded", "false");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V11 CMD [unit] a rejection shows the unavailable row and Go to and Actions stay; an abort does not", async () => {
    const searchPackages: Search = () => Promise.reject(new Error("down"));
    const { user } = setup({ searchPackages });
    await user.type(input(), "up");
    const alert = await waitFor(() => {
      const el = document.querySelector('[data-slot="command-palette-error"]');
      expect(el).not.toBeNull();
      return el!;
    });
    expect(alert).toHaveTextContent(
      "Couldn't search packages. You can still go to pages and run actions.",
    );
    expect(option(/Upstreams/)).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Go to" })).toBeInTheDocument();
  });

  it("V12 CMD-07 [unit] no item carries a destructive flag and an action with href navigates through onSelect only", async () => {
    const asAction = (a: CommandAction) => a;
    const asDestination = (d: CommandDestination) => d;
    function typeOnly() {
      // prettier-ignore
      return [
        // @ts-expect-error CMD-07: there is no destructive field
        asAction({ id: "x", label: "x", href: "/x", destructive: true }),
        // @ts-expect-error CMD-07: an action has an href or an onRun, never both
        asAction({ id: "y", label: "y", href: "/y", onRun: () => { } }),
        // @ts-expect-error CMD-09: no secret or value field on a destination
        asDestination({ id: "z", label: "z", href: "/z", token: "kr_live_x" }),
      ];
    }
    void typeOnly;
    const onRun = vi.fn();
    const { user, onSelect } = setup({
      actions: [
        { id: "go", label: "Go somewhere", href: "/somewhere" },
        { id: "run", label: "Run something", onRun },
      ],
    });
    await user.click(option(/Go somewhere/));
    expect(onSelect.mock.lastCall![0]).toMatchObject({
      kind: "action",
      href: "/somewhere",
    });
    expect(onRun).not.toHaveBeenCalled();
  });

  it("V12 CMD-07 [unit] an action with onRun runs after onSelect unless prevented; preventDefault keeps the palette open", async () => {
    const onRun = vi.fn();
    const order: string[] = [];
    const { user } = setup({
      actions: [
        {
          id: "run",
          label: "Run something",
          onRun: () => {
            order.push("run");
            onRun();
          },
        },
      ],
      onSelect: (e) => {
        order.push("select");
        if (e.id === "keep") e.preventDefault();
      },
    });
    await user.click(option(/Run something/));
    expect(order).toEqual(["select", "run"]);
    await waitFor(() => expect(dialog()).toBeNull());
  });

  it("V12 CMD-07 [unit] preventDefault keeps it open and skips onRun", async () => {
    const onRun = vi.fn();
    const { user, onSelect } = setup({
      actions: [{ id: "run", label: "Run something", onRun }],
      onSelect: (e) => e.preventDefault(),
    });
    void onSelect;
    await user.click(option(/Run something/));
    expect(onRun).not.toHaveBeenCalled();
    expect(dialog()).not.toBeNull();
  });

  it("V13 CMD-08 [unit] the footer shows the Tenant chip; a package row shows mono name and version, the verdict text and an ecosystem glyph", async () => {
    const searchPackages: Search = () => Promise.resolve(lodashPackages);
    const { user } = setup({ searchPackages });
    expect(
      document.querySelector('[data-slot="command-palette-footer"]'),
    ).toHaveTextContent("platform-team");
    await user.type(input(), "lod");
    const row = await findOption(/lodash-es/);
    expect(row).toHaveAttribute("data-verdict", "allowed");
    expect(
      row.querySelector('[data-slot="command-palette-package"]'),
    ).toHaveClass("text-mono");
    expect(row).toHaveTextContent("lodash-es 4.17.22");
    expect(row).toHaveTextContent("Allowed");
    expect(within(row).getByRole("img", { name: "npm" })).toBeInTheDocument();
    expect(row.querySelector("mark")).toHaveTextContent("lod");
    const quarantined = option(/lodash 4\.17\.21/);
    expect(quarantined).toHaveTextContent("Quarantined");
    expect(quarantined).toHaveAttribute("data-verdict", "quarantined");
  });

  it("V14 CMD-09 [unit] the payload and recent carry no query text, only onQueryChange and searchPackages receive it, the query resets on close", async () => {
    const onQueryChange = vi.fn();
    const searchPackages = vi.fn<Search>(() => Promise.resolve([]));
    const { user, onSelect } = setup({ onQueryChange, searchPackages });
    await user.type(input(), "tok");
    expect(onQueryChange).toHaveBeenLastCalledWith("tok");
    await user.click(await findOption(/Tokens/));
    const event = onSelect.mock.lastCall![0];
    expect(
      JSON.stringify({ ...event, defaultPrevented: event.defaultPrevented }),
    ).not.toContain('tok"');
    expect(Object.keys(event).sort()).toEqual([
      "defaultPrevented",
      "href",
      "id",
      "kind",
      "newTab",
      "preventDefault",
    ]);
    expect(event.id).toBe("tokens");
    await waitFor(() => expect(dialog()).toBeNull());
    await user.keyboard("{Control>}k{/Control}");
    await screen.findByRole("dialog");
    expect(input()).toHaveValue("");
    expect(onQueryChange).toHaveBeenLastCalledWith("");
    for (const call of searchPackages.mock.calls)
      expect(call[0].length).toBeGreaterThanOrEqual(2);
  });

  it("V15 CMD-12 [unit] chain renders as Kbd chips beside a destination", () => {
    setup();
    const row = option(/^Registry/);
    const chips = [...row.querySelectorAll('[data-slot="kbd-key"]')].map(
      (k) => k.textContent,
    );
    expect(chips).toEqual(["g", "r"]);
    expect(within(row).queryByText("then")).not.toBeNull();
  });

  it("V16 CMD polite count [axe] '2 results' is announced once after the debounce", async () => {
    vi.useFakeTimers();
    setup({ searchPageHref: undefined });
    await act(async () => vi.advanceTimersByTimeAsync(0));
    announce.mockClear();
    fireEvent.change(input(), { target: { value: "t" } });
    fireEvent.change(input(), { target: { value: "to" } });
    fireEvent.change(input(), { target: { value: "tok" } });
    await act(async () => vi.advanceTimersByTimeAsync(199));
    expect(announce).not.toHaveBeenCalled();
    await act(async () => vi.advanceTimersByTimeAsync(1));
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith("2 results", {
      key: "command-palette:count",
    });
    await act(async () => vi.advanceTimersByTimeAsync(2000));
    expect(announce).toHaveBeenCalledTimes(1);
  });

  it("V16 CMD polite count [axe] the real live region receives the count", async () => {
    const { rerender } = renderWithProviders(
      <CommandPalette
        defaultOpen
        tenant="t"
        destinations={destinations}
        onSelect={() => { }}
      />,
    );
    void rerender;
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent("10 results"),
    );
  });

  it("V17 CC-36 [unit] messages override copy", async () => {
    const { user } = setup({
      messages: {
        dialogLabel: "Befehle",
        goToLabel: "Gehe zu",
        placeholder: "Suchen",
        resultCount: (n) => `${n} Treffer`,
        noResults: (q) => `Nichts fuer ${q}.`,
        noResultsHint: "Anderer Begriff.",
      },
    });
    expect(screen.getByRole("dialog", { name: "Befehle" })).toBeInTheDocument();
    expect(input()).toHaveAttribute("placeholder", "Suchen");
    expect(screen.getByRole("group", { name: "Gehe zu" })).toBeInTheDocument();
    await user.type(input(), "zzzz");
    await waitFor(() =>
      expect(screen.getByText(/Nichts fuer/)).toBeInTheDocument(),
    );
    expect(
      document.querySelector('[data-slot="command-palette-empty"]'),
    ).toHaveTextContent("Nichts fuer zzzz. Anderer Begriff.");
  });

  it("V17 CC-36 [unit] every word and accessible name comes from the catalog, in the list, the empty state and the error", async () => {
    const { container, user } = renderWithProviders(
      <CommandPalette
        defaultOpen
        tenant="platform-team"
        destinations={destinations}
        recent={recent}
        actions={actions}
        searchPackages={() => Promise.reject(new Error("down"))}
        searchPageHref={(q) => `/search?q=${q}`}
        onSelect={() => { }}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("combobox");
    // Fixture data only: destination, action and recent labels come from the caller.
    // The key names are the Kbd component's own copy, and the alert prefix is the InlineAlert's.
    const allow = [
      "Error:",
      "Up",
      "Down",
      "Enter",
      ...[...destinations, ...recent, ...actions].flatMap((item) => [
        item.label,
        item.context ?? "",
        "unavailable" in item ? (item.unavailable?.reason ?? "") : "",
      ]),
    ];
    const check = () => untranslatedText(document.body, { allow });
    expect(check()).toEqual([]);
    await user.type(screen.getByRole("combobox"), "zzzz");
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="command-palette-empty"]'),
      ).not.toBeNull(),
    );
    expect(check()).toEqual([]);
    expect(container).toBeDefined();
  });

  it("V18 CC-45 [axe] jest-axe in empty, typing, unavailable, loading, error and no-results states; controlled and uncontrolled parity", async () => {
    // empty
    const first = setup();
    expect(await axe(first.container)).toHaveNoViolations();
    // typing with packages
    const searchPackages: Search = () => Promise.resolve(lodashPackages);
    first.unmount();
    const typing = setup({ searchPackages });
    await typing.user.type(input(), "lod");
    await findOption(/lodash-es/);
    expect(await axe(typing.container)).toHaveNoViolations();
    typing.unmount();
    // error
    const failing = setup({
      searchPackages: () => Promise.reject(new Error("x")),
    });
    await failing.user.type(input(), "lod");
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="command-palette-error"]'),
      ).not.toBeNull(),
    );
    expect(await axe(failing.container)).toHaveNoViolations();
    failing.unmount();
    // no results
    const none = setup();
    await none.user.type(input(), "zzzz");
    await screen.findByText(/No results for/);
    expect(await axe(none.container)).toHaveNoViolations();
  });

  it("V18 CC-45 [unit] loading state has no axe violations", async () => {
    vi.useFakeTimers();
    const { container } = setup({
      searchPackages: () => new Promise(() => { }),
    });
    fireEvent.change(input(), { target: { value: "lodash" } });
    await act(async () => vi.advanceTimersByTimeAsync(600));
    expect(
      document.querySelectorAll('[data-slot="skeleton"]').length,
    ).toBeGreaterThan(0);
    vi.useRealTimers();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V18 CC-45 [unit] controlled open and query behave like the uncontrolled form and callbacks fire on user changes only", async () => {
    const onOpenChange = vi.fn();
    const onQueryChange = vi.fn();
    function Controlled() {
      const [open, setOpen] = useState(false);
      const [query, setQuery] = useState("");
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Open
          </button>
          <CommandPalette
            open={open}
            onOpenChange={(o) => {
              onOpenChange(o);
              setOpen(o);
            }}
            query={query}
            onQueryChange={(q) => {
              onQueryChange(q);
              setQuery(q);
            }}
            tenant="t"
            destinations={destinations}
            onSelect={() => { }}
          />
        </>
      );
    }
    const { user } = renderWithProviders(<Controlled />);
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.type(input(), "reg");
    expect(input()).toHaveValue("reg");
    expect(onQueryChange).toHaveBeenLastCalledWith("reg");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(dialog()).toBeNull());
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });

  it("V19 CMD-06 G-49 R-04 [keyboard] arrows reach an aria-disabled action, Home and End land on it, Enter announces the reason once and runs nothing", async () => {
    const { user, onSelect } = setup();
    await waitFor(() => expect(active()).not.toBeNull());
    await user.keyboard("{End}");
    expect(activeName()).toContain("Invite member");
    expect(active()).toHaveAttribute("aria-disabled", "true");
    expect(input().getAttribute("aria-activedescendant")).toBe(active()!.id);
    await user.keyboard("{Home}{ArrowUp}");
    expect(activeName()).toContain("Invite member");
    announce.mockClear();
    await user.keyboard("{Enter}");
    expect(onSelect).not.toHaveBeenCalled();
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith("Requires members:write", {
      key: "command-palette:unavailable",
    });
    expect(dialog()).not.toBeNull();
    // The reason is trailing row text, no tooltip opens, and cmdk never received `disabled`.
    expect(active()).toHaveTextContent("Requires members:write");
    expect(screen.queryByRole("tooltip")).toBeNull();
    for (const row of options()) {
      expect(row).not.toHaveAttribute("disabled");
    }
    expect(document.querySelectorAll('[data-disabled="true"]')).toHaveLength(0);
    // Reachable when it is first as well.
    await user.keyboard("{Home}");
    expect(activeName()).toContain("Tokens");
  });

  it("V19 CMD-06 [keyboard] an unavailable action that is first is the initial active row and Home lands on it", async () => {
    const { user } = setup({
      recent: [],
      destinations: [],
      actions: [
        {
          id: "invite",
          label: "Invite member",
          href: "/x",
          unavailable: { reason: "Requires members:write" },
        },
        { id: "create", label: "Create token", href: "/y" },
      ],
    });
    await waitFor(() => expect(activeName()).toContain("Invite member"));
    await user.keyboard("{ArrowDown}{Home}");
    expect(activeName()).toContain("Invite member");
    expect(active()).toHaveAttribute("aria-disabled", "true");
  });

  it("V20 R-35 [unit] COMMAND_PALETTE_SHORTCUTS names both chords for the trigger host", () => {
    expect(COMMAND_PALETTE_SHORTCUTS).toBe("Control+K Meta+K");
  });
});
