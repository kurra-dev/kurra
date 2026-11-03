import { createRef, type ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";
import { act, renderHook, screen, waitFor } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Kbd,
  KbdProvider,
  useAriaKeyShortcuts,
  useKbdPlatform,
  type KbdBinding,
  type KbdPlatform,
} from "./index";
import { createStaticKbdRegistry, specimenBindings } from "./kbd.fixtures";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V14 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

function setup(
  ui: ReactNode,
  opts: { platform?: KbdPlatform; bindings?: Record<string, KbdBinding> } = {},
) {
  const registry = createStaticKbdRegistry(opts.bindings ?? specimenBindings);
  const utils = renderWithProviders(
    <KbdProvider registry={registry} platform={opts.platform ?? "other"}>
      {ui}
    </KbdProvider>,
  );
  return { registry, ...utils };
}

const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="kbd"]') as HTMLElement;
const keys = (c: HTMLElement) => [
  ...c.querySelectorAll('[data-slot="kbd-key"]'),
];

describe("Kbd", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20: ref reaches the root span, className last, style merged, data mirrors", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = setup(
      <Kbd
        ref={ref}
        shortcut="search.focus"
        size="md"
        variant="on-brand"
        className="ms-2"
        style={{ marginInlineStart: 3 }}
      />,
    );
    expect(ref.current).toBe(root(container));
    expect(root(container).tagName).toBe("SPAN");
    expect(root(container).getAttribute("class")?.split(" ").at(-1)).toBe(
      "ms-2",
    );
    expect(root(container).style.marginInlineStart).toBe("3px");
    expect(root(container)).toHaveAttribute("data-variant", "on-brand");
    expect(root(container)).toHaveAttribute("data-size", "md");
  });

  it("V2 KBD-01 [unit]: a chord is one kbd per key; separators are text outside every kbd", () => {
    const { container } = setup(<Kbd shortcut="palette.open" />);
    const chips = container.querySelectorAll("kbd");
    expect(chips).toHaveLength(2);
    expect([...chips].map((k) => k.textContent)).toEqual(["Ctrl", "K"]);
    for (const k of chips) expect(k.textContent).not.toContain("+");
    const seps = container.querySelectorAll('[data-slot="kbd-separator"]');
    expect(seps).toHaveLength(1);
    expect(seps[0]?.textContent).toBe("+");
    expect(seps[0]?.closest("kbd")).toBeNull();
  });

  it("V3 KBD-03 KBD-11 [unit]: unknown id or id without an active binding renders nothing; registry changes re-render", () => {
    const { container, registry } = setup(
      <div>
        <Kbd shortcut="does.not.exist" />
        <Kbd shortcut="late" />
      </div>,
    );
    expect(container.querySelectorAll("kbd")).toHaveLength(0);
    act(() => registry.set("late", { form: "key", key: { char: "x" } }));
    expect(container.querySelectorAll("kbd")).toHaveLength(1);
    act(() => registry.set("late", null));
    expect(container.querySelectorAll("kbd")).toHaveLength(0);
  });

  it("renders nothing and warns once, naming the provider, outside KbdProvider", () => {
    const { container, rerender } = renderWithProviders(
      <Kbd shortcut="search.focus" />,
    );
    expect(container.querySelector('[data-slot="kbd"]')).toBeNull();
    rerender(<Kbd shortcut="search.focus" />);
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("KbdProvider");
  });

  it("V4 KBD-04 [unit]: apple gives Cmd, other gives Ctrl; the platform is read once", () => {
    const registry = createStaticKbdRegistry(specimenBindings);
    const { rerender, container } = renderWithProviders(
      <KbdProvider registry={registry} platform="apple">
        <Kbd shortcut="palette.open" />
      </KbdProvider>,
    );
    expect(keys(container)[0]?.textContent).toBe("Cmd");
    rerender(
      <KbdProvider registry={registry} platform="other">
        <Kbd shortcut="palette.open" />
      </KbdProvider>,
    );
    expect(keys(container)[0]?.textContent).toBe("Cmd"); // a later platform prop is ignored
  });

  it("V4 KBD-04: userAgentData is used before navigator.platform when no override is given", () => {
    const nav = navigator as Navigator & {
      userAgentData?: { platform: string };
    };
    const platformSpy = vi
      .spyOn(navigator, "platform", "get")
      .mockReturnValue("Win32");
    Object.defineProperty(nav, "userAgentData", {
      configurable: true,
      value: { platform: "macOS" },
    });
    const registry = createStaticKbdRegistry(specimenBindings);
    const { result } = renderHook(() => useKbdPlatform(), {
      wrapper: ({ children }) => (
        <KbdProvider registry={registry}>{children}</KbdProvider>
      ),
    });
    expect(result.current).toBe("apple");
    Reflect.deleteProperty(nav, "userAgentData");
    platformSpy.mockRestore();
  });

  it("V5 KBD-04 KBD-05 [unit]: order, case, sequence word, no glyphs, arrows carry sr-only text", () => {
    const bindings: Record<string, KbdBinding> = {
      ...specimenBindings,
      shifted: {
        form: "chord",
        modifiers: ["shift", "mod"],
        key: { char: "p" },
      },
      shiftOnly: { form: "chord", modifiers: ["shift"], key: { char: "a" } },
    };
    const { container } = setup(
      <div>
        <Kbd shortcut="shifted" />
        <Kbd shortcut="shiftOnly" />
        <Kbd shortcut="nav.go-registry" />
        <Kbd shortcut="nav.up" />
        <Kbd shortcut="governance.approve" />
      </div>,
      { bindings },
    );
    const roots = [...container.querySelectorAll('[data-slot="kbd"]')];
    expect(roots[0]?.textContent).toBe("Ctrl+Shift+P"); // Ctrl or Cmd, then Shift, then the key
    expect(roots[1]?.textContent).toBe("Shift+A"); // uppercase after any modifier, Shift included
    expect(roots[2]?.textContent).toBe("gthenr"); // as typed, joined by the word
    expect(
      roots[2]?.querySelector('[data-slot="kbd-separator"]')?.textContent,
    ).toBe("then");
    expect(roots[3]?.querySelector(".sr-only")?.textContent).toBe("Up arrow");
    expect(roots[4]?.textContent).toBe("a"); // bare key as typed
    expect(container.textContent).not.toMatch(/[⌘⌥⇧⌃↩]/);
  });

  it("V6 KBD-11 [unit]: a disabled or unavailable host renders nothing", () => {
    const { container } = setup(
      <div>
        <Kbd shortcut="search.focus" hostState="disabled" />
        <Kbd shortcut="search.focus" hostState="unavailable" />
      </div>,
    );
    expect(container.querySelector('[data-slot="kbd"]')).toBeNull();
  });

  it("V7 KBD-07 [axe]: hint root is aria-hidden, reference is readable text; no violations", async () => {
    const { container } = setup(
      <div>
        <button type="button">
          Search <Kbd shortcut="search.focus" />
        </button>
        <Kbd shortcut="palette.open" usage="reference" />
      </div>,
    );
    const [hint, reference] = container.querySelectorAll('[data-slot="kbd"]');
    expect(hint).toHaveAttribute("aria-hidden", "true");
    expect(reference).not.toHaveAttribute("aria-hidden");
    expect(reference?.textContent).toBe("Ctrl+K");
    expect(screen.getByRole("button", { name: "Search" })).toBeInTheDocument(); // the hint adds nothing to the name
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V7 KBD-07 R-35: useAriaKeyShortcuts per platform, bothPlatforms, sequences and unknown ids", () => {
    const at = (id: string, platform: KbdPlatform, both?: boolean) => {
      const registry = createStaticKbdRegistry(specimenBindings);
      return renderHook(
        () =>
          useAriaKeyShortcuts(id, both ? { bothPlatforms: true } : undefined),
        {
          wrapper: ({ children }) => (
            <KbdProvider registry={registry} platform={platform}>
              {children}
            </KbdProvider>
          ),
        },
      ).result.current;
    };
    expect(at("palette.open", "other")).toBe("Control+K");
    expect(at("palette.open", "apple")).toBe("Meta+K");
    expect(at("palette.open", "other", true)).toBe("Control+K Meta+K");
    expect(at("search.focus", "other")).toBe("/");
    expect(at("governance.approve", "other")).toBe("A");
    expect(at("form.submit", "other")).toBe("Control+Enter");
    expect(at("nav.go-registry", "other")).toBeUndefined();
    expect(at("missing", "other")).toBeUndefined();
  });

  it("V8 KBD-09 [keyboard][axe]: no tabindex, no role, Tab skips the chip; handler props do not type-check", async () => {
    const { container, user } = setup(
      <div data-testid="app-node">
        <button type="button">Approve</button>
        <Kbd shortcut="governance.approve" />
        <button type="button">Block</button>
      </div>,
    );
    const app = screen.getByTestId("app-node");
    expect(container.querySelector("[tabindex]")).toBeNull();
    expect(app.querySelector('[role]:not([role="button"])')).toBeNull();
    await user.tab();
    expect(screen.getByRole("button", { name: "Approve" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Block" })).toHaveFocus();
    const typeOnly = (fn: () => unknown): void => void fn;
    typeOnly(() => [
      // @ts-expect-error not interactive (KBD-09)
      <Kbd key="a" shortcut="x" onClick={() => {}} />,
      // @ts-expect-error not focusable (KBD-09)
      <Kbd key="b" shortcut="x" tabIndex={0} />,
      // @ts-expect-error keys come from the registry (KBD-03)
      <Kbd key="c" shortcut="x">
        A
      </Kbd>,
      // @ts-expect-error lg is for the reference usage only (KBD-02)
      <Kbd key="d" shortcut="x" size="lg" />,
    ]);
  });

  it("V9 KBD-08 [unit]: every id a Kbd renders resolves to a binding the registry lists", () => {
    const { container } = setup(
      <div>
        {Object.keys(specimenBindings).map((id) => (
          <Kbd key={id} shortcut={id} usage="reference" />
        ))}
      </div>,
    );
    expect(container.querySelectorAll('[data-slot="kbd"]')).toHaveLength(
      Object.keys(specimenBindings).length,
    );
  });

  it("V10 KBD-06 [unit]: hint classes hide on coarse pointers, non-hover devices and small hosts; reference never hides", () => {
    const { container } = setup(
      <div>
        <Kbd shortcut="search.focus" hideBelow="host" />
        <Kbd shortcut="search.focus" hideBelow="page" />
        <Kbd shortcut="search.focus" usage="reference" />
      </div>,
    );
    const [host, page, reference] = [
      ...container.querySelectorAll('[data-slot="kbd"]'),
    ].map((n) => n.getAttribute("class") ?? "");
    for (const c of [host, page]) {
      expect(c).toContain("pointer-coarse:hidden");
      expect(c).toContain("[@media(hover:none)]:hidden");
      expect(c).not.toContain("not-hover:hidden"); // compiles to :not(:hover) in Tailwind 4.3: would hide until hovered
    }
    expect(host).toContain("@max-[240px]/x-kbd-host:hidden");
    expect(page).toContain("@max-cq-sm/vp:hidden");
    expect(reference).not.toMatch(/hidden/);
  });

  it("V11 CC-36 [unit]: messages override replaces Ctrl and then", () => {
    const { container } = setup(
      <div>
        <Kbd shortcut="palette.open" messages={{ modCtrl: "Strg" }} />
        <Kbd
          shortcut="nav.go-registry"
          messages={{ sequenceSeparator: "dann" }}
        />
      </div>,
    );
    expect(container.textContent).toContain("Strg");
    expect(container.textContent).toContain("dann");
  });

  it("V11 CC-36 [unit]: every key name and separator comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <KbdProvider
        registry={createStaticKbdRegistry(specimenBindings)}
        platform="other"
      >
        <Kbd shortcut="palette.open" usage="reference" />
        <Kbd shortcut="nav.go-registry" usage="reference" />
        <Kbd shortcut="nav.up" usage="reference" />
        <Kbd shortcut="form.submit" usage="reference" />
      </KbdProvider>,
      { locale: "en-XA" },
    );
    await waitFor(() => expect(container.querySelector("kbd")).not.toBeNull());
    expect(untranslatedText(container, { allow: [/^[a-z]$/i] })).toEqual([]);
  });

  it("V12 KBD-12 [unit]: warns in development for more than 3 hints and for a hint inside a tooltip", () => {
    const first = setup(
      <div>
        {[1, 2, 3, 4].map((n) => (
          <Kbd key={n} shortcut="search.focus" />
        ))}
      </div>,
    );
    expect(
      warns.mock.calls
        .map((c) => String(c[0]))
        .some((m) => m.includes("More than 3")),
    ).toBe(true);

    warns.mockClear();
    resetWarnOnce();
    first.unmount(); // one LiveRegionProvider per document (LVR-01)
    setup(
      <div data-slot="tooltip-content">
        <Kbd shortcut="search.focus" />
      </div>,
    );
    expect(
      warns.mock.calls
        .map((c) => String(c[0]))
        .some((m) => m.includes("tooltip")),
    ).toBe(true);
  });

  it("does not count reference chips toward the 3-hint budget", () => {
    setup(
      <div>
        {[1, 2, 3, 4, 5].map((n) => (
          <Kbd key={n} shortcut="search.focus" usage="reference" />
        ))}
      </div>,
    );
    expect(warns).not.toHaveBeenCalled();
  });
});
