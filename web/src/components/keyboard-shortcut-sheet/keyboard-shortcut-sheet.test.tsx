import { createRef, useRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  KeyboardShortcutSheet,
  ShortcutRegistrationError,
  ShortcutRegistryProvider,
  defaultPageLabels,
  defaultShortcuts,
  defineShortcut,
  useKeyboardShortcutSheet,
  useShortcut,
  useShortcutRegistry,
  validateShortcuts,
  type KeyboardShortcutSheetProps,
  type ShortcutDefinition,
  type ShortcutEffect,
  type ShortcutAccess,
  type ShortcutRegistryProviderProps,
} from "./index";

vi.setConfig({ testTimeout: 15000 });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  cleanup();
  vi.useRealTimers();
  await new Promise((resolve) => setTimeout(resolve, 10));
  // V17 [CC-45]: no console.error in any case that does not expect a throw.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.unstubAllEnvs();
});

// ---- fixtures ---------------------------------------------------------------

type AppProps = Partial<ShortcutRegistryProviderProps> & {
  sheet?: KeyboardShortcutSheetProps;
  children?: ReactNode;
};

function App({ sheet, children, ...provider }: AppProps) {
  return (
    <ShortcutRegistryProvider
      shortcuts={defaultShortcuts}
      page="governance"
      pageLabels={defaultPageLabels}
      platform="other"
      {...provider}
    >
      <button type="button">Before</button>
      {children}
      <KeyboardShortcutSheet {...sheet} />
    </ShortcutRegistryProvider>
  );
}

const dialog = () => screen.getByRole("dialog", { name: "Keyboard shortcuts" });
const groupNames = () =>
  Array.from(
    document.querySelectorAll(
      '[data-slot="keyboard-shortcut-sheet-group"] > h3',
    ),
  )
    .filter((h) => !h.closest('[data-slot="keyboard-shortcut-sheet-more"]'))
    .map((h) => h.textContent);
const rowFor = (text: string) =>
  screen.getByText(text).closest('[data-slot="keyboard-shortcut-sheet-row"]')!;
const keys = (row: Element) =>
  Array.from(row.querySelectorAll("kbd")).map((k) => k.textContent);
const press = (
  key: string,
  init: KeyboardEventInit = {},
  target: Element = document.body,
) => fireEvent.keyDown(target, { key, ...init });

const single = (key: string) => ({ shape: "single" as const, key });
const def = (
  id: string,
  binding: ShortcutDefinition["binding"],
  extra: Partial<ShortcutDefinition> = {},
) =>
  defineShortcut({
    id,
    scope: "global",
    group: "navigation",
    binding,
    effect: "navigate",
    description: `Do ${id}`,
    ...extra,
  });

function Bind({ id, spy }: { id: string; spy: (e: KeyboardEvent) => void }) {
  useShortcut(id, spy);
  return null;
}

async function openSheet(user: { keyboard: (s: string) => Promise<void> }) {
  await user.keyboard("?");
  return dialog();
}

// ---- V1 KSH-01 --------------------------------------------------------------

describe("KeyboardShortcutSheet", () => {
  it("V1 KSH-01 [keyboard][unit] ? opens a modal dialog named Keyboard shortcuts on the dialog layer with a scrim, focus on Close; ?, Esc and Close return focus", async () => {
    const { user } = renderWithProviders(<App />);
    const before = screen.getByRole("button", { name: "Before" });
    before.focus();
    const d = await openSheet(user);
    expect(d).toHaveAttribute("data-layer", "dialog");
    expect(d).toHaveAttribute("aria-modal", "true");
    expect(
      document.querySelector('[data-slot="overlay-stack-scrim"]'),
    ).not.toBeNull();
    expect(
      screen.getByRole("button", { name: "Close keyboard shortcuts" }),
    ).toHaveFocus();
    await user.keyboard("?");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(before).toHaveFocus());

    await user.keyboard("?");
    dialog();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(before).toHaveFocus());

    await user.keyboard("?");
    await user.click(
      screen.getByRole("button", { name: "Close keyboard shortcuts" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(before).toHaveFocus());
  });

  // ---- V2 KSH-02 ------------------------------------------------------------

  it("V2 KSH-02 [unit] rows equal the catalog entries for the scope, with access applied", async () => {
    let snapshot: ReturnType<typeof useShortcutRegistry> | undefined;
    function Probe() {
      snapshot = useShortcutRegistry();
      return null;
    }
    const access = (p: string): ShortcutAccess =>
      p === "governance:write" ? "denied" : "granted";
    const { user } = renderWithProviders(
      <App access={access}>
        <Probe />
      </App>,
    );
    await openSheet(user);
    const shown = Array.from(
      document.querySelectorAll(
        '[data-slot="keyboard-shortcut-sheet-group"] dt',
      ),
    ).map((dt) => dt.firstChild?.textContent);
    const expected = snapshot!.open.flatMap((g) =>
      g.rows.map((r) => r.description),
    );
    expect(shown).toEqual(expected);
    const inCatalog = defaultShortcuts
      .filter((d) => d.scope === "global" || d.scope.page === "governance")
      .map((d) => d.description);
    expect([...shown].sort()).toEqual([...inCatalog].sort());
  });

  it("V2 KSH-02 [unit] useShortcut with an unknown id throws; a visible, non-external shortcut with no handler is reported in dev", async () => {
    function Bad() {
      useShortcut("does-not-exist", () => {});
      return null;
    }
    expect(() =>
      renderWithProviders(
        <App>
          <Bad />
        </App>,
      ),
    ).toThrow(/does-not-exist/);
    errors.mockClear();
    cleanup();

    const { user } = renderWithProviders(<App />);
    await openSheet(user);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("focus-search"));
    // External rows and the sheet's own toggle are never reported.
    expect(warns).not.toHaveBeenCalledWith(
      expect.stringContaining("focus-notifications"),
    );
    expect(warns).not.toHaveBeenCalledWith(
      expect.stringContaining("toggle-shortcut-sheet"),
    );
  });

  // ---- V3 KSH-03 ------------------------------------------------------------

  describe("V3 KSH-03 [keyboard][unit] the dispatcher drops", () => {
    const setup = () => {
      const spy = vi.fn();
      const view = renderWithProviders(
        <App>
          <Bind id="focus-search" spy={spy} />
          <input aria-label="Text" />
          <textarea aria-label="Reason" />
          <select aria-label="Pick">
            <option>One</option>
          </select>
          <div
            contentEditable
            suppressContentEditableWarning
            aria-label="Rich"
          />
          <div role="textbox" tabIndex={0} aria-label="Boxed" />
          <div
            role="combobox"
            tabIndex={0}
            aria-expanded="false"
            aria-controls="x"
            aria-label="Combo"
          />
          <div role="searchbox" tabIndex={0} aria-label="Finder" />
        </App>,
      );
      return { spy, ...view };
    };

    it("fires on a plain key", () => {
      const { spy } = setup();
      press("/");
      expect(spy).toHaveBeenCalledTimes(1);
      expect(spy.mock.calls[0]![0].defaultPrevented).toBe(true);
    });

    it.each([
      ["input", "Text"],
      ["textarea", "Reason"],
      ["select", "Pick"],
      ["contenteditable", "Rich"],
      ["role textbox", "Boxed"],
      ["role combobox", "Combo"],
      ["role searchbox", "Finder"],
    ])("drops a single key while focus is in %s", (_, name) => {
      const { spy } = setup();
      const el = document.querySelector(`[aria-label="${name}"]`)!;
      press("/", {}, el);
      expect(spy).not.toHaveBeenCalled();
    });

    it("drops during IME composition, on repeat, and with Ctrl, Cmd or Alt held", () => {
      const { spy } = setup();
      press("/", { isComposing: true });
      press("/", { repeat: true });
      press("/", { ctrlKey: true });
      press("/", { metaKey: true });
      press("/", { altKey: true });
      expect(spy).not.toHaveBeenCalled();
    });

    it("drops while a modal dialog is open", () => {
      const spy = vi.fn();
      renderWithProviders(
        <App>
          <Bind id="focus-search" spy={spy} />
          <Dialog defaultOpen>
            <DialogContent aria-label="Other">
              <DialogHeader>
                <DialogTitle>Other</DialogTitle>
              </DialogHeader>
              <DialogBody>Body</DialogBody>
            </DialogContent>
          </Dialog>
        </App>,
      );
      press("/");
      expect(spy).not.toHaveBeenCalled();
    });

    it("drops while a menu owns the keyboard", async () => {
      const spy = vi.fn();
      const { user } = renderWithProviders(
        <App>
          <Bind id="focus-search" spy={spy} />
          <DropdownMenu>
            <DropdownMenuTrigger>Help</DropdownMenuTrigger>
            <DropdownMenuContent aria-label="Help">
              <DropdownMenuItem>Documentation</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </App>,
      );
      await user.click(screen.getByRole("button", { name: "Help" }));
      await screen.findByRole("menu");
      press("/", {}, screen.getByRole("menuitem"));
      expect(spy).not.toHaveBeenCalled();
    });

    it("allows Cmd or Ctrl Enter in a decision textarea and Cmd or Ctrl K per the gate", () => {
      const submit = vi.fn();
      const palette = vi.fn();
      const catalog = [
        ...defaultShortcuts.filter((d) => d.id !== "palette-open"),
        def(
          "palette-test",
          { shape: "chord", mod: true, key: "k" },
          { effect: "toggle" },
        ),
      ];
      renderWithProviders(
        <App shortcuts={catalog}>
          <Bind id="governance-submit" spy={submit} />
          <Bind id="palette-test" spy={palette} />
          <textarea aria-label="Reason" />
        </App>,
      );
      const area = screen.getByLabelText("Reason");
      press("Enter", { ctrlKey: true }, area);
      press("Enter", { metaKey: true }, area);
      expect(submit).toHaveBeenCalledTimes(2);
      press("k", { ctrlKey: true }, area);
      press("K", { metaKey: true }, area);
      expect(palette).toHaveBeenCalledTimes(2);
    });
  });

  // ---- V4 KSH-04 ------------------------------------------------------------

  it("V4 KSH-04 [visual][unit] each key is one kbd; sequences join with then, combinations with +; letters cap after a modifier only", async () => {
    const { user } = renderWithProviders(<App platform="other" />);
    await openSheet(user);
    const registry = rowFor("Go to Registry");
    expect(keys(registry)).toEqual(["g", "r"]);
    expect(registry.querySelector("dd")!.textContent).toBe("gthenr");
    const palette = rowFor("Open the command palette");
    expect(keys(palette)).toEqual(["Ctrl", "K"]);
    expect(palette.querySelector("dd")!.textContent).toBe("Ctrl+K");
    expect(keys(rowFor("Set the chosen decision"))).toEqual(["Ctrl", "Enter"]);
    expect(keys(rowFor("Next row"))).toEqual(["j"]);
    expect(keys(rowFor("Close the open dialog, menu or drawer"))).toEqual([
      "Esc",
    ]);
    expect(dialog().textContent).not.toMatch(/Ctrl or Cmd/i);
    expect(
      screen.queryByText("Use Cmd on a Mac and Ctrl on other computers."),
    ).toBeNull();
  });

  it("V4 KSH-04 [unit] Cmd on Apple platforms, and the platform note only where the platform is unknown", async () => {
    const apple = renderWithProviders(<App platform="apple" />);
    await openSheet(apple.user);
    expect(keys(rowFor("Open the command palette"))).toEqual(["Cmd", "K"]);
    cleanup();

    vi.stubGlobal("navigator", { platform: "MacIntel", userAgent: "" });
    const detected = renderWithProviders(<App platform={undefined} />);
    await openSheet(detected.user);
    expect(keys(rowFor("Open the command palette"))).toEqual(["Cmd", "K"]);
    expect(
      screen.queryByText("Use Cmd on a Mac and Ctrl on other computers."),
    ).toBeNull();
    cleanup();

    vi.stubGlobal("navigator", { platform: "", userAgent: "" });
    const unknown = renderWithProviders(<App platform={undefined} />);
    await openSheet(unknown.user);
    expect(
      screen.getByText("Use Cmd on a Mac and Ctrl on other computers."),
    ).toBeInTheDocument();
    vi.unstubAllGlobals();
  });

  // ---- V5 KSH-05 ------------------------------------------------------------

  it("V15 CC-36 [unit] every word and accessible name comes from the catalog, with the other pages expanded and a denied row", async () => {
    const { user } = renderWithProviders(
      <App
        page={null}
        access={(requires) =>
          requires === "governance:write" ? "denied" : "granted"
        }
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("button", { name: "Before" });
    await user.keyboard("?");
    await screen.findByRole("dialog");
    await user.click(
      within(document.body).getByRole("button", { expanded: false }),
    );
    // Key cap names, such as Up and Esc, are the Kbd component's own copy.
    expect(untranslatedText(document.body, { allow: ["Before"] })).toEqual([]);
  });

  it("V5 KSH-05 [visual][unit] groups appear in order, at most 4 open, Lists and tables only where defined, an empty group is not rendered", async () => {
    const { user } = renderWithProviders(<App page="governance" />);
    await openSheet(user);
    expect(groupNames()).toEqual([
      "Navigation",
      "Lists and tables",
      "Governance",
      "General",
    ]);
    cleanup();

    const noLists = defaultShortcuts.filter(
      (d) => d.group !== "lists-and-tables",
    );
    const again = renderWithProviders(
      <App page="governance" shortcuts={noLists} />,
    );
    await openSheet(again.user);
    expect(groupNames()).toEqual(["Navigation", "Governance", "General"]);
    cleanup();

    const other = renderWithProviders(<App page={null} />);
    await openSheet(other.user);
    expect(groupNames()).toEqual(["Navigation", "General"]);
  });

  it("V5 KSH-05 [unit] 13 rows in a group is a violation", () => {
    const many = Array.from({ length: 13 }, (_, i) =>
      def(`k${i}`, single(String.fromCharCode(97 + i))),
    );
    const v = validateShortcuts(many);
    expect(v).toHaveLength(1);
    expect(v[0]).toMatchObject({ ruleId: "KSH-05" });
    expect(validateShortcuts(many.slice(0, 12))).toEqual([]);
  });

  // ---- V6 KSH-06 ------------------------------------------------------------

  it("V6 KSH-06 [unit][visual] other pages sit in a collapsed disclosure, labelled by page, toggled by Enter and Space", async () => {
    const catalog = [
      ...defaultShortcuts,
      def("search-next", single("n"), {
        scope: { page: "search" },
        group: "lists-and-tables",
        description: "Next result",
      }),
    ];
    const { user } = renderWithProviders(
      <App
        shortcuts={catalog}
        pageLabels={{ ...defaultPageLabels, search: "Search results" }}
      />,
    );
    await openSheet(user);
    const button = screen.getByRole("button", {
      name: "Shortcuts on other pages",
    });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveAttribute("data-state", "collapsed");
    const panel = document.getElementById(
      button.getAttribute("aria-controls")!,
    )!;
    expect(panel).toHaveAttribute("hidden");
    expect(
      within(panel).getByRole("heading", {
        name: "Search results",
        hidden: true,
      }),
    ).toBeInTheDocument();
    expect(within(panel).getByText("Next result")).toBeInTheDocument();
    // Open groups never hold the other page's row.
    const open = document.querySelectorAll(
      '[data-slot="keyboard-shortcut-sheet-group"]',
    );
    const outside = Array.from(open).filter((g) => !panel.contains(g));
    expect(outside.some((g) => g.textContent?.includes("Next result"))).toBe(
      false,
    );

    button.focus();
    await user.keyboard("{Enter}");
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(button).toHaveAttribute("data-state", "expanded");
    expect(panel).not.toHaveAttribute("hidden");
    await user.keyboard(" ");
    expect(button).toHaveAttribute("aria-expanded", "false");
  });

  // ---- V7 KSH-07 ------------------------------------------------------------

  it("V7 KSH-07 [unit] never: no row and the key is not bound; denied: row with Requires, data-unavailable, key does nothing", async () => {
    const approve = vi.fn();
    const block = vi.fn();
    const access = (): ShortcutAccess => "never";
    const denied = (): ShortcutAccess => "denied";

    const never = renderWithProviders(
      <App access={access}>
        <Bind id="governance-approve" spy={approve} />
      </App>,
    );
    await openSheet(never.user);
    expect(
      screen.queryByText("Choose Allow, then move to the reason"),
    ).toBeNull();
    expect(groupNames()).not.toContain("Governance");
    await never.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    press("a");
    expect(approve).not.toHaveBeenCalled();
    cleanup();

    const d = renderWithProviders(
      <App access={denied}>
        <Bind id="governance-block" spy={block} />
      </App>,
    );
    await openSheet(d.user);
    const row = rowFor("Choose Block, then move to the reason");
    expect(row).toHaveAttribute("data-unavailable");
    expect(
      within(row as HTMLElement).getByText(
        "Needs the governance:write permission.",
      ),
    ).toBeInTheDocument();
    await d.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    press("b");
    expect(block).not.toHaveBeenCalled();
  });

  // ---- V8 KSH-08 ------------------------------------------------------------

  it("V8 KSH-08 [unit][keyboard] effects have no destructive member; a stages a choice and moves focus to the reason", () => {
    function typeOnly() {
      // @ts-expect-error a destructive effect does not exist
      const bad: ShortcutEffect = "delete";
      return bad;
    }
    void typeOnly;
    function Review() {
      const reason = useRef<HTMLTextAreaElement>(null);
      useShortcut("governance-approve", () => reason.current?.focus());
      return <textarea ref={reason} aria-label="Reason" />;
    }
    renderWithProviders(
      <App>
        <Review />
      </App>,
    );
    press("a");
    expect(screen.getByLabelText("Reason")).toHaveFocus();
    const effects = new Set(defaultShortcuts.map((d) => d.effect));
    expect([...effects].every((e) => !/delete|remove|destroy/.test(e))).toBe(
      true,
    );
  });

  // ---- V9 KSH-09 ------------------------------------------------------------

  it("V9 KSH-09 [unit][lint] duplicates, page-versus-global reuse and reserved keys are violations; dev throws, production ignores the offender", () => {
    const dup = [def("a1", single("x")), def("a2", single("x"))];
    expect(validateShortcuts(dup)[0]).toMatchObject({
      ruleId: "KSH-09",
      ids: ["a1", "a2"],
    });

    const shadow = [
      def("g", single("x")),
      def("p", single("x"), { scope: { page: "p" }, group: "page" }),
    ];
    expect(validateShortcuts(shadow)[0]).toMatchObject({ ruleId: "KSH-09" });
    // The same key on two different pages is fine.
    expect(
      validateShortcuts([
        def("p1", single("j"), { scope: { page: "one" }, group: "page" }),
        def("p2", single("j"), { scope: { page: "two" }, group: "page" }),
      ]),
    ).toEqual([]);

    const reserved = [
      def("bad", { shape: "chord", mod: true, key: "w" as "k" }),
    ];
    expect(validateShortcuts(reserved)[0]).toMatchObject({ ruleId: "KSH-09" });
    expect(validateShortcuts(defaultShortcuts)).toEqual([]);

    expect(() => renderWithProviders(<App shortcuts={dup} />)).toThrow(
      ShortcutRegistrationError,
    );
    errors.mockClear();
    cleanup();

    vi.stubEnv("DEV", false);
    const spy = vi.fn();
    renderWithProviders(
      <App shortcuts={dup}>
        <Bind id="a1" spy={spy} />
      </App>,
    );
    press("x");
    expect(spy).toHaveBeenCalledTimes(1);
    expect(() => {
      renderWithProviders(
        <App shortcuts={dup}>
          <Bind id="a2" spy={spy} />
        </App>,
      );
    }).toThrow(/a2/);
    errors.mockClear();
  });

  it("V9 KSH-09 [lint] Alt and other Ctrl or Cmd combinations do not compile", () => {
    function typeOnly() {
      const alt: ShortcutDefinition["binding"] = {
        shape: "single",
        key: "a",
        // @ts-expect-error Alt is unrepresentable
        alt: true,
      };
      const chord: ShortcutDefinition["binding"] = {
        shape: "chord",
        mod: true,
        // @ts-expect-error only K and Enter combine with the modifier
        key: "p",
      };
      return [alt, chord];
    }
    void typeOnly;
    expect(true).toBe(true);
  });

  // ---- V10 KSH-10 -----------------------------------------------------------

  it("V10 KSH-10 [keyboard][visual] setOpen(true) opens it with no ? key", async () => {
    function OpenButton() {
      const sheet = useKeyboardShortcutSheet();
      return (
        <button type="button" onClick={() => sheet.setOpen(true)}>
          Open sheet {String(sheet.open)}
        </button>
      );
    }
    const { user } = renderWithProviders(
      <App>
        <OpenButton />
      </App>,
    );
    await user.click(screen.getByRole("button", { name: "Open sheet false" }));
    dialog();
    // The page is inert behind the modal, so read it by text.
    expect(screen.getByText("Open sheet true")).toBeInTheDocument();
  });

  it("V10 KSH-10 [keyboard] from a help menu item the menu closes first and focus returns to the menu trigger", async () => {
    function HelpMenu() {
      const sheet = useKeyboardShortcutSheet();
      return (
        <DropdownMenu>
          <DropdownMenuTrigger>Help</DropdownMenuTrigger>
          <DropdownMenuContent aria-label="Help">
            <DropdownMenuItem onSelect={() => sheet.setOpen(true)}>
              Keyboard shortcuts
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      );
    }
    const { user } = renderWithProviders(
      <App>
        <HelpMenu />
      </App>,
    );
    const trigger = screen.getByRole("button", { name: "Help" });
    await user.click(trigger);
    await user.click(
      await screen.findByRole("menuitem", { name: "Keyboard shortcuts" }),
    );
    dialog();
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  // ---- V11 KSH-11 -----------------------------------------------------------

  it("V11 KSH-11 [axe][keyboard] labelled dialog and groups, description lists, Close first, two tab stops, no footer, axe clean open, expanded and gated", async () => {
    const catalog = [
      ...defaultShortcuts,
      def("search-next", single("n"), {
        scope: { page: "search" },
        group: "lists-and-tables",
        description: "Next result",
      }),
    ];
    const denied = (p: string): ShortcutAccess =>
      p === "governance:write" ? "denied" : "granted";
    const { user } = renderWithProviders(
      <App
        shortcuts={catalog}
        access={denied}
        pageLabels={{ ...defaultPageLabels, search: "Search results" }}
      />,
    );
    await openSheet(user);
    const d = dialog();
    const title = within(d).getByRole("heading", {
      level: 2,
      name: "Keyboard shortcuts",
    });
    expect(d.getAttribute("aria-labelledby")).toBe(title.id);
    for (const section of d.querySelectorAll(
      '[data-slot="keyboard-shortcut-sheet-group"]',
    )) {
      const heading = section.querySelector("h3")!;
      expect(section.getAttribute("aria-labelledby")).toBe(heading.id);
      expect(section.tagName).toBe("SECTION");
      expect(section.querySelector("dl > div > dt")).not.toBeNull();
    }
    expect(d.querySelector('[data-slot="dialog-footer"]')).toBeNull();
    const close = screen.getByRole("button", {
      name: "Close keyboard shortcuts",
    });
    expect(close).toHaveFocus();
    const disclosure = screen.getByRole("button", {
      name: "Shortcuts on other pages",
    });
    await user.tab();
    expect(disclosure).toHaveFocus();
    await user.tab();
    expect(close).toHaveFocus();
    expect(
      Array.from(
        d.querySelectorAll<HTMLElement>(
          "button, a[href], input, select, textarea, [tabindex]",
        ),
      ).filter((el) => el.tabIndex >= 0),
    ).toHaveLength(2);
    expect(await axe(document.body)).toHaveNoViolations();
    await user.click(disclosure);
    expect(await axe(document.body)).toHaveNoViolations();
  });

  // ---- V12 KSH-12 -----------------------------------------------------------

  it("V12 KSH-12 [viewport][visual] descriptions wrap, keys are shrink-0 at the trailing edge, two columns read the vp container", async () => {
    const { user } = renderWithProviders(<App />);
    await openSheet(user);
    const d = dialog();
    for (const dt of d.querySelectorAll("dt")) {
      expect(dt.className).not.toMatch(/truncate|line-clamp/);
      expect(dt.className).toContain("break-words");
    }
    for (const dd of d.querySelectorAll("dd"))
      expect(dd.className).toContain("shrink-0");
    for (const row of d.querySelectorAll(
      '[data-slot="keyboard-shortcut-sheet-row"]',
    )) {
      expect(row.className).toContain("justify-between");
    }
    const grid = d.querySelector("div.grid.items-start");
    expect(grid!.className).toContain("grid-cols-1");
    expect(grid!.className).toContain("@cq-sm/vp:grid-cols-2");
  });

  // ---- V13 KSH-13 -----------------------------------------------------------

  it("V13 KSH-13 [unit][keyboard] while open every other shortcut is dropped; ? closes; ? does not open it over another modal", async () => {
    const search = vi.fn();
    const first = renderWithProviders(
      <App>
        <Bind id="focus-search" spy={search} />
      </App>,
    );
    await openSheet(first.user);
    press(
      "/",
      {},
      screen.getByRole("button", { name: "Close keyboard shortcuts" }),
    );
    expect(search).not.toHaveBeenCalled();
    press(
      "?",
      {},
      screen.getByRole("button", { name: "Close keyboard shortcuts" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    cleanup();

    const onOpenChange = vi.fn();
    renderWithProviders(
      <App sheet={{ onOpenChange }}>
        <Dialog defaultOpen>
          <DialogContent aria-label="Other">
            <DialogHeader>
              <DialogTitle>Other</DialogTitle>
            </DialogHeader>
            <DialogBody>Body</DialogBody>
          </DialogContent>
        </Dialog>
      </App>,
    );
    press("?");
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(
      screen.queryByRole("dialog", { name: "Keyboard shortcuts" }),
    ).toBeNull();
  });

  // ---- V14 KSH-14 -----------------------------------------------------------

  it("V14 KSH-14 [lint] more than 25 shortcuts is reported", () => {
    const many = Array.from({ length: 26 }, (_, i) =>
      def(`s${i}`, single(`${String.fromCharCode(97 + (i % 13))}`), {
        scope: { page: `p${Math.floor(i / 13)}` },
        group: "page",
      }),
    );
    const v = validateShortcuts(many);
    expect(v.some((x) => x.ruleId === "KSH-14")).toBe(true);
    expect(
      validateShortcuts(defaultShortcuts).some((x) => x.ruleId === "KSH-14"),
    ).toBe(false);
  });

  // ---- V15 CC-12, CC-13, CC-14, CC-22, CC-36 --------------------------------

  it("V15 CC-12 CC-13 [unit] ref reaches the dialog content; className is last; data attributes pass through", async () => {
    const ref = createRef<HTMLDivElement>();
    const { user } = renderWithProviders(
      <App
        sheet={
          {
            ref,
            className: "extra-class",
            "data-probe": "x",
          } as KeyboardShortcutSheetProps
        }
      />,
    );
    await openSheet(user);
    expect(ref.current).toBe(dialog());
    expect(dialog().className.split(" ").pop()).toBe("extra-class");
    expect(dialog()).toHaveAttribute("data-probe", "x");
    expect(dialog()).toHaveAttribute("data-slot", "dialog-content");
    expect(
      dialog().querySelector('[data-slot="keyboard-shortcut-sheet"]'),
    ).not.toBeNull();
  });

  it("V15 CC-22 [unit] controlled and uncontrolled parity", async () => {
    const onOpenChange = vi.fn();
    const controlled = renderWithProviders(
      <App sheet={{ open: false, onOpenChange }} />,
    );
    await controlled.user.keyboard("?");
    expect(onOpenChange).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("dialog")).toBeNull();
    controlled.rerender(<App sheet={{ open: true, onOpenChange }} />);
    dialog();
    await controlled.user.keyboard("?");
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    cleanup();

    const uncontrolled = renderWithProviders(<App sheet={{ onOpenChange }} />);
    onOpenChange.mockClear();
    await uncontrolled.user.keyboard("?");
    expect(onOpenChange).toHaveBeenCalledWith(true);
    dialog();
    cleanup();

    renderWithProviders(<App sheet={{ defaultOpen: true }} />);
    dialog();
  });

  it("V15 CC-36 [unit] messages override the title, close label and joiners", async () => {
    const { user } = renderWithProviders(
      <App
        sheet={{
          messages: {
            title: "Raccourcis clavier",
            closeLabel: "Fermer",
            sequenceJoiner: "puis",
            combinationJoiner: "plus",
            otherPages: "Autres pages",
          },
        }}
      />,
    );
    await user.keyboard("?");
    const d = screen.getByRole("dialog", { name: "Raccourcis clavier" });
    expect(
      within(d).getByRole("button", { name: "Fermer" }),
    ).toBeInTheDocument();
    expect(rowFor("Go to Registry").querySelector("dd")!.textContent).toBe(
      "gpuisr",
    );
    expect(
      rowFor("Open the command palette").querySelector("dd")!.textContent,
    ).toBe("CtrlplusK");
  });

  // ---- V16 KSH-01, KSH-03 ---------------------------------------------------

  it("V16 KSH-01 KSH-03 [unit] a sequence fires only when the second key arrives within 1500ms; another key or a timeout cancels", () => {
    vi.useFakeTimers();
    const goRegistry = vi.fn();
    const goAccess = vi.fn();
    renderWithProviders(
      <App>
        <Bind id="go-registry" spy={goRegistry} />
        <Bind id="go-access" spy={goAccess} />
      </App>,
    );
    press("g");
    act(() => {
      vi.advanceTimersByTime(1499);
    });
    press("r");
    expect(goRegistry).toHaveBeenCalledTimes(1);

    press("g");
    act(() => {
      vi.advanceTimersByTime(1501);
    });
    press("r");
    expect(goRegistry).toHaveBeenCalledTimes(1);

    press("g");
    press("x");
    press("r");
    expect(goRegistry).toHaveBeenCalledTimes(1);

    press("g");
    press("a");
    expect(goAccess).toHaveBeenCalledTimes(1);
  });

  // ---- V18 KSH-01 -----------------------------------------------------------

  it("V18 KSH-01 [unit] the inventory lists F8, Search and the palette chord; the registry binds no F8 handler", async () => {
    const f8 = vi.fn();
    const { user } = renderWithProviders(
      <App>
        <Bind id="focus-notifications" spy={f8} />
      </App>,
    );
    press("F8");
    expect(f8).not.toHaveBeenCalled();
    await openSheet(user);
    const row = rowFor("Move focus to notifications");
    expect(keys(row)).toEqual(["F8"]);
    const general = screen.getByRole("heading", { name: "General" });
    expect(general.closest("section")).toContainElement(row as HTMLElement);
    expect(keys(rowFor("Focus the search field"))).toEqual(["/"]);
    expect(keys(rowFor("Open the command palette"))).toEqual(["Ctrl", "K"]);
  });

  it("P12 KSH-09 KSH-14 [lint] the default catalog validates clean and stays under 25 shortcuts", () => {
    expect(validateShortcuts(defaultShortcuts)).toEqual([]);
    expect(defaultShortcuts.length).toBeLessThan(25);
    for (const d of defaultShortcuts) {
      expect(d.description).not.toMatch(/[!\u2014]/);
    }
  });
});
