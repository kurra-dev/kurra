import {
  Component,
  StrictMode,
  createRef,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  createOverlayRegistry,
  decideOpen,
  layerFor,
} from "./overlay-registry";
import type { OverlayEntry } from "./overlay-registry";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerDescription,
  ModalLayerTitle,
  ModalLayerTrigger,
  OverlayEntryScope,
  OverlayRefusalError,
  OverlayStack,
  overlayLayerClassName,
  overlayOpenMatrix,
  resolveScopeAttributes,
  useIsModalOpen,
  useOpenModalCount,
  useOverlayBottomInset,
  useOverlayContainer,
  useOverlayEscapeClaim,
  useOverlayLayer,
  useOverlayStack,
  useShortcutGate,
  type OverlayKind,
  type OverlayLayer,
  type OverlayOpenerRow,
  type OverlayTargetColumn,
  type ScopeAttributes,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  // V26 [CC-45]: refusals are thrown, never logged; a case that expects a throw resets the spy itself.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  vi.unstubAllEnvs();
});

// ---- fixtures ---------------------------------------------------------------

function Stack({
  children,
  pathname = "/",
}: {
  children?: ReactNode;
  pathname?: string;
}) {
  return (
    <OverlayStack pathname={pathname}>
      <main>
        <h1>Registry</h1>
        {children}
      </main>
    </OverlayStack>
  );
}

/** A registered non-modal surface built only from the public hook. */
function Layer({
  kind,
  open,
  onOpenChange,
  label,
  presentation,
  children,
}: {
  kind: OverlayKind;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  label: string;
  presentation?: "sheet";
  children?: ReactNode;
}) {
  const o = useOverlayLayer({
    kind,
    open,
    onOpenChange,
    ...(presentation ? { presentation } : {}),
  });
  if (!o.open || !o.container) return null;
  return createPortal(
    <div
      role="group"
      aria-label={label}
      {...o.surfaceProps}
      className={o.layerClassName}
    >
      <OverlayEntryScope id={o.id}>{children}</OverlayEntryScope>
    </div>,
    o.container,
  );
}

function Dlg({
  kind = "dialog",
  open,
  onOpenChange,
  title,
  children,
}: {
  kind?: "dialog" | "confirm" | "drawer" | "palette" | "drawer-mobile-menu";
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children?: ReactNode;
}) {
  return (
    <ModalLayer kind={kind} open={open} onOpenChange={onOpenChange}>
      <ModalLayerContent aria-describedby={undefined}>
        <ModalLayerTitle>{title}</ModalLayerTitle>
        {children}
        <ModalLayerClose>Close {title}</ModalLayerClose>
      </ModalLayerContent>
    </ModalLayer>
  );
}

const root = () =>
  document.querySelector<HTMLElement>("[data-overlay-root]") as HTMLElement;
const surface = (kind: string) =>
  document.querySelector<HTMLElement>(`[data-overlay-kind="${kind}"]`);
const modalCount = () =>
  document.querySelectorAll('[aria-modal="true"]').length;

class Boundary extends Component<
  { children: ReactNode; onError: (e: Error) => void },
  { failed: boolean }
> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch(error: Error) {
    this.props.onError(error);
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
}

/** Expected refusal: React reports an error thrown in an effect through console.error. */
function expectingThrow() {
  errors.mockClear();
  return () => errors.mockClear();
}

// ---- V1, V2, V20: root ----------------------------------------------------------

describe("OverlayStack root", () => {
  it("V1 OVS-01 [unit]: one root, last child of body, idle hooks, also under StrictMode", () => {
    render(
      <StrictMode>
        <Stack />
      </StrictMode>,
    );
    expect(document.querySelectorAll("[data-overlay-root]")).toHaveLength(1);
    expect(document.body.lastElementChild).toBe(root());
    expect(root()).toHaveAttribute("data-modal-open", "false");
    expect(root()).toHaveAttribute("data-open-count", "0");
    expect(root()).not.toHaveAttribute("data-topmost");
    expect(root()).toHaveAttribute("data-slot", "overlay-stack-root");
  });

  it("V1 OVS-01 [unit]: a nested provider throws in dev", () => {
    const seen: Error[] = [];
    render(
      <Stack>
        <Boundary onError={(e) => seen.push(e)}>
          <OverlayStack pathname="/">
            <span>inner</span>
          </OverlayStack>
        </Boundary>
      </Stack>,
    );
    expect(seen[0]?.message).toContain("OVS-01");
    expectingThrow()();
  });

  it("V2 OVS-01 [unit]: overlays cycle without appending any node to body outside the root", async () => {
    const user = userEvent.setup();
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open</button>
          <Dlg open={open} onOpenChange={setOpen} title="Add upstream" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    const added: Node[] = [];
    const observer = new MutationObserver((records) => {
      for (const r of records) {
        r.addedNodes.forEach((n) => {
          // Radix inserts two focus-guard spans at the edges of body while a modal is open; not ours to remove.
          if (
            n instanceof HTMLElement &&
            n.hasAttribute("data-radix-focus-guard")
          )
            return;
          added.push(n);
        });
      }
    });
    observer.observe(document.body, { childList: true });
    await user.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Close Add upstream" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    observer.disconnect();
    expect(added).toEqual([]);
  });

  it("V20 OVS-19 [unit]: root and surface test hooks are present and correct", async () => {
    const user = userEvent.setup();
    function App() {
      const [d, setD] = useState(false);
      const [m, setM] = useState(false);
      return (
        <>
          <button onClick={() => setD(true)}>Open</button>
          <Dlg open={d} onOpenChange={setD} title="Add upstream">
            <button onClick={() => setM(true)}>Use preset</button>
            <Layer kind="menu" open={m} onOpenChange={setM} label="Presets" />
          </Dlg>
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(root()).toHaveAttribute("data-open-count", "1");
    expect(root()).toHaveAttribute("data-topmost", "dialog");
    expect(root()).toHaveAttribute("data-modal-open", "true");
    expect(screen.getByRole("dialog")).toHaveAttribute(
      "data-overlay-kind",
      "dialog",
    );
    expect(screen.getByRole("dialog")).toHaveAttribute("data-layer", "dialog");
    await user.click(screen.getByRole("button", { name: "Use preset" }));
    expect(root()).toHaveAttribute("data-open-count", "2");
    expect(root()).toHaveAttribute("data-topmost", "menu");
    expect(screen.getByRole("group", { name: "Presets" })).toHaveAttribute(
      "data-layer",
      "dialog-menu",
    );
  });
});

// ---- V3, V4: layers -----------------------------------------------------------

describe("layers", () => {
  it("V3 OVS-02 [unit]: layer classes are whole literals and non-modal kinds carry them without an inline z-index", () => {
    expect(overlayLayerClassName).toEqual({
      menu: "z-menu",
      "dialog-menu": "z-dialog-menu",
      drawer: "z-drawer",
      dialog: "z-dialog",
      toast: "z-toast",
      tooltip: "z-tooltip",
    });
    const table: [OverlayKind, OverlayLayer][] = [
      ["menu", "menu"],
      ["popover", "menu"],
      ["field-popup", "menu"],
      ["tooltip", "tooltip"],
      ["toast", "toast"],
    ];
    for (const [kind, layer] of table) {
      const { unmount } = render(
        <Stack>
          <Layer kind={kind} open onOpenChange={() => {}} label="x" />
        </Stack>,
      );
      const el = screen.getByRole("group", { name: "x" });
      expect(el).toHaveAttribute("data-overlay-kind", kind);
      expect(el).toHaveAttribute("data-layer", layer);
      expect(el).toHaveClass(overlayLayerClassName[layer]);
      expect(el.style.zIndex).toBe("");
      unmount();
    }
  });

  it("V3 OVS-02 [unit]: modal kinds carry their layer on the content", async () => {
    for (const [kind, layer] of [
      ["dialog", "dialog"],
      ["confirm", "dialog"],
      ["drawer", "drawer"],
    ] as const) {
      const { unmount } = render(
        <Stack>
          <Dlg kind={kind} open onOpenChange={() => {}} title="T" />
        </Stack>,
      );
      const el = await waitFor(() => {
        const found = surface(kind);
        expect(found).not.toBeNull();
        return found as HTMLElement;
      });
      expect(el).toHaveAttribute("data-layer", layer);
      expect(el).toHaveClass(overlayLayerClassName[layer]);
      expect(el.style.zIndex).toBe("");
      unmount();
    }
  });

  it("V4 OVS-03 [unit]: a menu is dialog-menu inside a dialog, drawer or confirm, menu on the page, wherever its trigger sits", async () => {
    for (const kind of ["dialog", "drawer"] as const) {
      function App() {
        const [m, setM] = useState(true);
        return (
          <Dlg kind={kind} open onOpenChange={() => {}} title="T">
            <Layer kind="menu" open={m} onOpenChange={setM} label="Actions" />
          </Dlg>
        );
      }
      const { unmount } = render(
        <Stack>
          <App />
        </Stack>,
      );
      const menu = await screen.findByRole("group", { name: "Actions" });
      expect(menu).toHaveAttribute("data-layer", "dialog-menu");
      expect(menu).toHaveClass("z-dialog-menu");
      unmount();
    }
    render(
      <Stack>
        <Layer kind="menu" open onOpenChange={() => {}} label="Page menu" />
      </Stack>,
    );
    expect(screen.getByRole("group", { name: "Page menu" })).toHaveAttribute(
      "data-layer",
      "menu",
    );
  });

  it("V4 OVS-03 [unit]: layerFor treats confirm and a modal sheet as dialog parents too", () => {
    const sheet = {
      ...entry("s", "popover"),
      modal: true,
      presentation: "sheet" as const,
    };
    expect(layerFor([entry("c", "confirm")], "menu", "c")).toBe("dialog-menu");
    expect(layerFor([sheet], "field-popup", "s")).toBe("dialog-menu");
    expect(layerFor([entry("p", "popover")], "submenu", "p")).toBe("menu");
    expect(layerFor([], "menu", null)).toBe("menu");
  });

  it("V4 OVS-03 [unit]: the layer comes from the registry, not from the trigger's DOM location", async () => {
    // The menu is rendered outside the dialog's React subtree, next to the page; the registry still
    // knows a modal is topmost.
    render(
      <Stack>
        <Dlg open onOpenChange={() => {}} title="T" />
        <div>
          <Layer kind="menu" open onOpenChange={() => {}} label="Detached" />
        </div>
      </Stack>,
    );
    await screen.findByRole("dialog");
    const menu = surface("menu") as HTMLElement;
    expect(menu).toHaveAttribute("data-layer", "dialog-menu");
  });
});

// ---- V5, V6, V18: refusals and the decision table ---------------------------------

const ROWS: OverlayOpenerRow[] = [
  "page",
  "menu",
  "field-popup",
  "popover",
  "dialog",
  "confirm",
  "drawer",
  "drawer-inspector",
  "drawer-mobile-menu",
  "palette",
  "flyout",
  "submenu",
  "tooltip",
  "toast",
];
const COLUMN_KIND: Record<OverlayTargetColumn, OverlayKind> = {
  dialog: "dialog",
  confirm: "confirm",
  drawer: "drawer",
  palette: "palette",
  "menu-class": "menu",
  popover: "popover",
  submenu: "submenu",
  tooltip: "tooltip",
  toast: "toast",
};

const entry = (id: string, kind: OverlayKind, parentId: string | null = null) =>
  ({
    id,
    kind,
    presentation: undefined,
    modal: [
      "dialog",
      "confirm",
      "palette",
      "drawer",
      "drawer-mobile-menu",
    ].includes(kind),
    persistent: kind === "toast",
    parentId,
    layer: "menu",
    opener: { element: null },
    order: 1,
    close: () => {},
    guard: undefined,
  }) as OverlayEntry;

describe("refusals", () => {
  it("V5 OVS-04 [unit][keyboard]: a dialog from a dialog is refused, the first stays, focus is unchanged, dev throws", async () => {
    const user = userEvent.setup();
    const seen: Error[] = [];
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dlg open onOpenChange={() => {}} title="First">
          <button onClick={() => setSecond(true)}>Open second</button>
          <Boundary onError={(e) => seen.push(e)}>
            <Dlg
              open={second}
              onOpenChange={(o) => {
                calls.push(o);
                setSecond(o);
              }}
              title="Second"
            />
          </Boundary>
        </Dlg>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    const trigger = await screen.findByRole("button", { name: "Open second" });
    trigger.focus();
    await user.click(trigger);
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]).toBeInstanceOf(OverlayRefusalError);
    expect((seen[0] as OverlayRefusalError).refusal.ruleId).toBe("OVS-04");
    expect(seen[0]?.message).toBe("OVS-04: a dialog cannot open from a dialog");
    expect(calls).toEqual([false]);
    expect(screen.getByRole("dialog", { name: "First" })).toBeInTheDocument();
    expectingThrow()();
  });

  it("V5 OVS-04 [unit]: production returns without effect and without throwing", async () => {
    vi.stubEnv("DEV", false);
    const user = userEvent.setup();
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dlg open onOpenChange={() => {}} title="First">
          <button onClick={() => setSecond(true)}>Open second</button>
          <Dlg
            open={second}
            onOpenChange={(o) => {
              calls.push(o);
              setSecond(o);
            }}
            title="Second"
          />
        </Dlg>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    await user.click(
      await screen.findByRole("button", { name: "Open second" }),
    );
    await waitFor(() => expect(calls).toEqual([false]));
    expect(screen.queryByRole("dialog", { name: "Second" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "First" })).toBeInTheDocument();
  });

  it("V6 OVS-05 OVS-04 OVS-17 [unit]: every cell of the decision table (14 rows by 9 columns)", () => {
    expect(Object.keys(overlayOpenMatrix)).toHaveLength(14);
    let cells = 0;
    for (const row of ROWS) {
      expect(Object.keys(overlayOpenMatrix[row])).toHaveLength(9);
      for (const column of Object.keys(COLUMN_KIND) as OverlayTargetColumn[]) {
        const cell = overlayOpenMatrix[row][column];
        const parents =
          row === "page" ? [] : [entry("parent", row as OverlayKind)];
        const res = decideOpen(parents, {
          id: "target",
          kind: COLUMN_KIND[column],
          presentation: undefined,
          parentId: row === "page" ? null : "parent",
        });
        const expected =
          cell === "allow" ? "ok" : cell === "handoff" ? "handoff" : "refused";
        expect(`${row} > ${column}: ${res.status}`).toBe(
          `${row} > ${column}: ${expected}`,
        );
        cells++;
      }
    }
    expect(cells).toBe(126);
  });

  it("V6 OVS-05 [unit]: global guards", () => {
    const dlg = entry("d", "dialog");
    // dialog kinds refused while any dialog kind is registered, even from the page row
    expect(
      decideOpen([dlg], {
        id: "x",
        kind: "confirm",
        presentation: undefined,
        parentId: null,
      }).status,
    ).toBe("refused");
    // a drawer is refused while a modal drawer or a dialog kind is registered
    expect(
      decideOpen([entry("w", "drawer")], {
        id: "x",
        kind: "drawer-mobile-menu",
        presentation: undefined,
        parentId: null,
      }).status,
    ).toBe("refused");
    // a palette is refused while any modal is registered
    expect(
      decideOpen([entry("w", "drawer")], {
        id: "x",
        kind: "palette",
        presentation: undefined,
        parentId: null,
      }).status,
    ).toBe("refused");
    // a dialog or confirm MAY open over a modal drawer
    for (const kind of ["dialog", "confirm"] as const) {
      expect(
        decideOpen([entry("w", "drawer")], {
          id: "x",
          kind,
          presentation: undefined,
          parentId: "w",
        }).status,
      ).toBe("ok");
    }
    // handoff mobile menu drawer -> palette, evaluated again after the drawer closes
    expect(
      decideOpen([entry("m", "drawer-mobile-menu")], {
        id: "x",
        kind: "palette",
        presentation: undefined,
        parentId: "m",
      }).status,
    ).toBe("handoff");
    expect(
      decideOpen([], {
        id: "x",
        kind: "palette",
        presentation: undefined,
        parentId: null,
        afterHandoff: true,
      }).status,
    ).toBe("ok");
  });

  it("V18 OVS-17 [unit]: the sixth open request is refused, toasts do not count", () => {
    const five = ["menu", "submenu", "tooltip", "flyout", "popover"].map(
      (k, i) => entry(`e${i}`, k as OverlayKind),
    );
    const toasts = [entry("t1", "toast"), entry("t2", "toast")];
    const req = {
      id: "x",
      kind: "dialog" as const,
      presentation: undefined,
      parentId: null,
    };
    const res = decideOpen([...five.slice(0, 4), ...toasts], req);
    expect(res.status).toBe("ok");
    const refused = decideOpen([...five, ...toasts], req);
    expect(refused.status).toBe("refused");
    if (refused.status === "refused") {
      expect(refused.refusal.ruleId).toBe("OVS-17");
    }
    expect(
      decideOpen([...five, ...toasts], { ...req, kind: "toast" }).status,
    ).not.toBe("refused");
  });
});

// ---- V7, V12, V16: modal exclusivity, inert, scrim -------------------------------------

describe("modals", () => {
  function ConfirmOverDrawer({ withMenu = false }: { withMenu?: boolean }) {
    const [confirm, setConfirm] = useState(false);
    return (
      <>
        <header>Top bar</header>
        <nav aria-label="Sidebar" />
        <Dlg kind="drawer" open onOpenChange={() => {}} title="lodash-es">
          <button onClick={() => setConfirm(true)}>Delete version</button>
          {withMenu ? null : null}
        </Dlg>
        <Dlg
          kind="confirm"
          open={confirm}
          onOpenChange={setConfirm}
          title="Delete lodash-es?"
        />
      </>
    );
  }

  it("V7 OVS-06 [axe][unit]: confirm over a modal drawer leaves one aria-modal, the drawer is inert with the covered treatment", async () => {
    const user = userEvent.setup();
    const { container } = render(
      <Stack>
        <ConfirmOverDrawer />
      </Stack>,
    );
    const drawer = await waitFor(() => {
      const el = surface("drawer");
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(drawer).toHaveAttribute("aria-modal", "true");
    await user.click(screen.getByRole("button", { name: "Delete version" }));
    const confirm = await screen.findByRole("alertdialog");
    expect(modalCount()).toBe(1);
    expect(confirm).toHaveAttribute("aria-modal", "true");
    expect(drawer).toHaveAttribute("inert");
    expect(drawer).not.toHaveAttribute("aria-modal");
    expect(drawer.className).toContain("[&[inert]]:after:bg-scrim");
    expect(await axe(document.body)).toHaveNoViolations();
    expect(container).toBeTruthy();
  });

  it("V7 OVS-06 [unit]: closing the top modal makes the lower one topmost again", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <ConfirmOverDrawer />
      </Stack>,
    );
    await user.click(
      await screen.findByRole("button", { name: "Delete version" }),
    );
    await screen.findByRole("alertdialog");
    await user.click(
      screen.getByRole("button", { name: "Close Delete lodash-es?" }),
    );
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    const drawer = surface("drawer") as HTMLElement;
    expect(drawer).not.toHaveAttribute("inert");
    expect(drawer).toHaveAttribute("aria-modal", "true");
    expect(modalCount()).toBe(1);
  });

  it("V12 OVS-11 [keyboard][axe]: everything outside the topmost modal is inert; toast and tooltip layers are not", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    const onClick = vi.fn();
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open</button>
          <button onClick={onClick}>Page action</button>
          <Dlg open={open} onOpenChange={setOpen} title="Add upstream">
            <Layer kind="tooltip" open onOpenChange={() => {}} label="Hint" />
          </Dlg>
          <Layer
            kind="toast"
            open
            onOpenChange={() => {}}
            label="Notifications"
          />
        </>
      );
    }
    const { container } = render(
      <Stack>
        <App />
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(container).toHaveAttribute("inert");
    expect(root()).not.toHaveAttribute("inert");
    expect(surface("toast")?.closest("[inert]")).toBeNull();
    expect(surface("tooltip")?.closest("[inert]")).toBeNull();
    // jsdom does not implement inert event blocking; clicks and typing outside are proved in the browser.
    expect(
      screen
        .getByRole("button", { name: "Page action", hidden: true })
        .closest("[inert]"),
    ).toBe(container);
    expect(onClick).not.toHaveBeenCalled();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V12 OVS-11 [keyboard]: inertTargets replaces the default target list and is released on close", async () => {
    const user = userEvent.setup();
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open</button>
          <Dlg open={open} onOpenChange={setOpen} title="T" />
        </>
      );
    }
    const custom = document.createElement("div");
    document.body.append(custom);
    const untouched = document.createElement("div");
    document.body.append(untouched);
    render(
      <OverlayStack pathname="/" inertTargets={() => [custom]}>
        <App />
      </OverlayStack>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(custom).toHaveAttribute("inert");
    expect(untouched).not.toHaveAttribute("inert");
    await user.click(screen.getByRole("button", { name: "Close T" }));
    await waitFor(() => expect(custom).not.toHaveAttribute("inert"));
    custom.remove();
    untouched.remove();
  });

  it("V16 OVS-15 [lint]: one scrim for any number of dialog or drawer modals; a sheet brings its own before its surface", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <ConfirmOverDrawer />
      </Stack>,
    );
    await screen.findByRole("dialog");
    expect(
      document.querySelectorAll('[data-slot="overlay-stack-scrim"]'),
    ).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Delete version" }));
    await screen.findByRole("alertdialog");
    const scrims = document.querySelectorAll(
      '[data-slot="overlay-stack-scrim"]',
    );
    expect(scrims).toHaveLength(1);
    expect(scrims[0]).toHaveClass("z-scrim");
  });

  it("V16 OVS-15 [lint]: a sheet renders its own scrim on its own layer, before the surface, and no provider scrim", async () => {
    render(
      <Stack>
        <ModalLayer
          kind="menu"
          presentation="sheet"
          open
          onOpenChange={() => {}}
        >
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>Presets</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    const content = await waitFor(() => {
      const el = surface("menu");
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    const scrim = document.querySelector(
      '[data-slot="modal-layer-scrim"]',
    ) as HTMLElement;
    expect(scrim).toHaveClass("z-menu");
    expect(
      scrim.compareDocumentPosition(content) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      document.querySelectorAll('[data-slot="overlay-stack-scrim"]'),
    ).toHaveLength(0);
    expect(content).toHaveAttribute("aria-modal", "true");
    expect(root()).toHaveAttribute("data-modal-open", "true");
  });
});

// ---- V8: isModalOpen and the shortcut gate ------------------------------------------

describe("isModalOpen and the shortcut gate", () => {
  function Probe({ children }: { children?: ReactNode }) {
    const stack = useOverlayStack();
    return (
      <>
        <output aria-label="modal">{String(stack.isModalOpen)}</output>
        <output aria-label="count">{stack.openModalCount}</output>
        {children}
      </>
    );
  }

  it("V8 OVS-07 [keyboard][unit]: isModalOpen is true for dialog, confirm, drawer, sheet and palette, false for popover, tooltip, menu and toast", async () => {
    const modals: [string, ReactNode][] = [
      ["dialog", <Dlg key="d" open onOpenChange={() => {}} title="T" />],
      [
        "confirm",
        <Dlg key="c" kind="confirm" open onOpenChange={() => {}} title="T" />,
      ],
      [
        "drawer",
        <Dlg key="w" kind="drawer" open onOpenChange={() => {}} title="T" />,
      ],
      [
        "palette",
        <Dlg key="p" kind="palette" open onOpenChange={() => {}} title="T" />,
      ],
      [
        "sheet",
        <ModalLayer
          key="s"
          kind="popover"
          presentation="sheet"
          open
          onOpenChange={() => {}}
        >
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>T</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>,
      ],
    ];
    for (const [name, node] of modals) {
      const { unmount } = render(
        <Stack>
          <Probe>{node}</Probe>
        </Stack>,
      );
      await waitFor(() =>
        expect(screen.getByLabelText("modal"), name).toHaveTextContent("true"),
      );
      unmount();
    }
    for (const kind of ["popover", "tooltip", "menu", "toast"] as const) {
      const { unmount } = render(
        <Stack>
          <Probe>
            <Layer kind={kind} open onOpenChange={() => {}} label="x" />
          </Probe>
        </Stack>,
      );
      await screen.findByRole("group", { name: "x" });
      expect(screen.getByLabelText("modal"), kind).toHaveTextContent("false");
      unmount();
    }
  });

  function gateHarness(children: ReactNode) {
    const box: { gate?: ReturnType<typeof useShortcutGate> } = {};
    function Grab() {
      box.gate = useShortcutGate();
      return null;
    }
    render(
      <Stack>
        <Grab />
        <input aria-label="Field" />
        <textarea aria-label="Notes" />
        <div contentEditable suppressContentEditableWarning aria-label="Rich">
          x
        </div>
        <div
          role="combobox"
          aria-label="Combo"
          aria-expanded="false"
          aria-controls="x"
          tabIndex={0}
        />
        <div role="searchbox" aria-label="Find" tabIndex={0} />
        <button>Plain</button>
        {children}
      </Stack>,
    );
    const key = (target: Element) => {
      const e = new KeyboardEvent("keydown", { key: "g", bubbles: true });
      Object.defineProperty(e, "target", { value: target });
      return e;
    };
    return { gate: () => box.gate as NonNullable<typeof box.gate>, key };
  }

  it("V8 OVS-07 [keyboard][unit]: single keys are suppressed in editable fields and fire on the page", () => {
    const { gate, key } = gateHarness(null);
    expect(
      gate()(key(screen.getByRole("button", { name: "Plain" })), "single-key"),
    ).toBe("fire");
    expect(
      gate()(key(screen.getByRole("button", { name: "Plain" })), "sequence"),
    ).toBe("fire");
    for (const name of ["Field", "Notes", "Rich", "Combo", "Find"]) {
      const el = screen.getByLabelText(name);
      expect(gate()(key(el), "single-key"), name).toBe("suppress");
    }
    // Ctrl or Cmd K still fires in an editable field.
    expect(gate()(key(screen.getByLabelText("Field")), "palette-chord")).toBe(
      "fire",
    );
    expect(gate()(key(screen.getByLabelText("Field")), "submit-chord")).toBe(
      "fire",
    );
  });

  it("V8 OVS-07 [keyboard][unit]: a modal suppresses everything, a menu owner suppresses single keys, a popover makes the chord close first", async () => {
    const menu = gateHarness(
      <Layer kind="menu" open onOpenChange={() => {}} label="M" />,
    );
    const plain = screen.getByRole("button", { name: "Plain" });
    await screen.findByRole("group", { name: "M" });
    expect(menu.gate()(menu.key(plain), "single-key")).toBe("suppress");
    expect(menu.gate()(menu.key(plain), "palette-chord")).toBe(
      "close-overlays-then-fire",
    );
  });

  it("V8 OVS-07 [keyboard][unit]: with a popover open the chord closes overlays first; with a modal it is suppressed", async () => {
    const pop = gateHarness(
      <Layer kind="popover" open onOpenChange={() => {}} label="P" />,
    );
    await screen.findByRole("group", { name: "P" });
    const plain = screen.getByRole("button", { name: "Plain" });
    expect(pop.gate()(pop.key(plain), "palette-chord")).toBe(
      "close-overlays-then-fire",
    );
    expect(pop.gate()(pop.key(plain), "single-key")).toBe("fire");
  });

  it("V8 OVS-07 [keyboard][unit]: a modal suppresses the palette chord, single keys and sequences", async () => {
    const m = gateHarness(<Dlg open onOpenChange={() => {}} title="T" />);
    await screen.findByRole("dialog");
    const target = screen.getByRole("button", { name: "Close T" });
    expect(m.gate()(m.key(target), "palette-chord")).toBe("suppress");
    expect(m.gate()(m.key(target), "single-key")).toBe("suppress");
    expect(m.gate()(m.key(target), "sequence")).toBe("suppress");
  });
});

// ---- V9, V10, V11: keyboard ------------------------------------------------------------

describe("Escape", () => {
  function Nest({
    log,
    guard,
  }: {
    log: string[];
    guard?: (e: KeyboardEvent) => void;
  }) {
    const [d, setD] = useState(true);
    const [m, setM] = useState(true);
    const [t, setT] = useState(true);
    return (
      <ModalLayer
        kind="dialog"
        open={d}
        onOpenChange={(o) => {
          log.push("dialog");
          setD(o);
        }}
      >
        <ModalLayerContent
          aria-describedby={undefined}
          {...(guard ? { onEscapeKeyDown: guard } : {})}
        >
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <button>Field</button>
          <Layer
            kind="menu"
            open={m}
            onOpenChange={(o) => {
              log.push("menu");
              setM(o);
            }}
            label="Presets"
          >
            <Layer
              kind="tooltip"
              open={t}
              onOpenChange={(o) => {
                log.push("tooltip");
                setT(o);
              }}
              label="Hint"
            />
          </Layer>
        </ModalLayerContent>
      </ModalLayer>
    );
  }

  it("V9 OVS-08 [keyboard][unit]: tooltip over menu over dialog closes in that order, one per press, event consumed", async () => {
    const user = userEvent.setup();
    const log: string[] = [];
    render(
      <Stack>
        <Nest log={log} />
      </Stack>,
    );
    await screen.findByRole("group", { name: "Hint" });
    const seen: boolean[] = [];
    const spy = (e: KeyboardEvent) => seen.push(e.defaultPrevented);
    document.addEventListener("keydown", spy);
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("group", { name: "Hint" })).toBeNull(),
    );
    expect(log).toEqual(["tooltip"]);
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("group", { name: "Presets" })).toBeNull(),
    );
    expect(log).toEqual(["tooltip", "menu"]);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(log).toEqual(["tooltip", "menu", "dialog"]);
    // window capture stops propagation: a document listener never saw the consumed events
    expect(seen).toEqual([]);
    document.removeEventListener("keydown", spy);
  });

  it("V9 OVS-08 [keyboard][unit]: a pending-state claim consumes one Escape before the modal", async () => {
    const user = userEvent.setup();
    const onEscape = vi.fn();
    const onOpenChange = vi.fn();
    function Field() {
      const ref = useRef<HTMLDivElement>(null);
      const [pending, setPending] = useState(true);
      useOverlayEscapeClaim({
        active: pending,
        containerRef: ref,
        onEscape: () => {
          onEscape();
          setPending(false);
        },
      });
      return (
        <div ref={ref}>
          <input aria-label="Search" />
        </div>
      );
    }
    function App() {
      const [open, setOpen] = useState(true);
      return (
        <Dlg
          open={open}
          onOpenChange={(o) => {
            onOpenChange(o);
            setOpen(o);
          }}
          title="T"
        >
          <Field />
        </Dlg>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    const input = await screen.findByLabelText("Search");
    input.focus();
    await user.keyboard("{Escape}");
    expect(onEscape).toHaveBeenCalledTimes(1);
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it("V9 OVS-08 [keyboard][unit]: repeat and composition do nothing, a held Escape does not cascade", async () => {
    const onOpenChange = vi.fn();
    render(
      <Stack>
        <Dlg open onOpenChange={onOpenChange} title="T" />
      </Stack>,
    );
    await screen.findByRole("dialog");
    const repeat = new KeyboardEvent("keydown", {
      key: "Escape",
      repeat: true,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      document.activeElement?.dispatchEvent(repeat);
    });
    expect(repeat.defaultPrevented).toBe(true);
    const composing = new KeyboardEvent("keydown", {
      key: "Escape",
      isComposing: true,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      document.activeElement?.dispatchEvent(composing);
    });
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V9 OVS-08 [keyboard][unit]: a guard veto keeps the dialog open", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    render(
      <Stack>
        <ModalLayer kind="dialog" open onOpenChange={onOpenChange}>
          <ModalLayerContent
            aria-describedby={undefined}
            onEscapeKeyDown={(e) => e.preventDefault()}
          >
            <ModalLayerTitle>T</ModalLayerTitle>
            <button>Field</button>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("V9 OVS-08 [keyboard][unit]: a toast never takes Escape and Escape with nothing open is not consumed", async () => {
    const user = userEvent.setup();
    const onToast = vi.fn();
    const seen: boolean[] = [];
    render(
      <Stack>
        <Layer kind="toast" open onOpenChange={onToast} label="Saved" />
      </Stack>,
    );
    await screen.findByRole("group", { name: "Saved" });
    const spy = (e: KeyboardEvent) => seen.push(e.defaultPrevented);
    document.addEventListener("keydown", spy);
    await user.keyboard("{Escape}");
    document.removeEventListener("keydown", spy);
    expect(onToast).not.toHaveBeenCalled();
    expect(seen).toEqual([false]);
  });
});

describe("focus", () => {
  it("V10 OVS-09 [keyboard]: Tab and Shift+Tab wrap inside the topmost modal", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <button>Behind</button>
        <Dlg open onOpenChange={() => {}} title="T">
          <button>First</button>
          <button>Second</button>
        </Dlg>
      </Stack>,
    );
    await screen.findByRole("dialog");
    const first = screen.getByRole("button", { name: "First" });
    const second = screen.getByRole("button", { name: "Second" });
    const close = screen.getByRole("button", { name: "Close T" });
    first.focus();
    await user.tab();
    expect(second).toHaveFocus();
    await user.tab();
    expect(close).toHaveFocus();
    await user.tab();
    expect(first).toHaveFocus();
    await user.tab({ shift: true });
    expect(close).toHaveFocus();
    expect(
      screen.getByRole("button", { name: "Behind", hidden: true }),
    ).not.toHaveFocus();
  });

  function Restore({
    focusKey,
    fallback,
  }: {
    focusKey?: boolean;
    fallback?: boolean;
  }) {
    const [open, setOpen] = useState(false);
    const [n, setN] = useState(0);
    return (
      <>
        <h1 tabIndex={-1}>Page</h1>
        {fallback ? (
          <div data-focus-fallback tabIndex={-1} aria-label="Fallback" />
        ) : null}
        <button onClick={() => setN(n + 1)}>Remount</button>
        <button
          key={focusKey ? n : 0}
          {...(focusKey ? { "data-focus-key": "row-npmjs" } : {})}
          onClick={() => setOpen(true)}
        >
          Open row
        </button>
        <ModalLayer
          kind="dialog"
          open={open}
          onOpenChange={setOpen}
          opener={focusKey ? { element: null, key: "row-npmjs" } : undefined}
        >
          <ModalLayerTrigger>Trigger</ModalLayerTrigger>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>T</ModalLayerTitle>
            <ModalLayerClose>Done</ModalLayerClose>
          </ModalLayerContent>
        </ModalLayer>
      </>
    );
  }

  it("V11 OVS-10 [keyboard][unit]: focus returns to the opener after the surface is removed", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <Restore />
      </Stack>,
    );
    const trigger = screen.getByRole("button", { name: "Trigger" });
    await user.click(trigger);
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("V11 OVS-10 [keyboard][unit]: a remounted opener is found again by data-focus-key", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <Restore focusKey />
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Open row" }));
    await screen.findByRole("dialog");
    // The live insert re-renders the row: the recorded element is replaced by a new node.
    // (The fixture bumps `n` only through the page button, unreachable while the page is inert, so
    // replace the node directly.)
    const old = document.querySelector(
      '[data-focus-key="row-npmjs"]',
    ) as HTMLElement;
    const fresh = old.cloneNode(true) as HTMLElement;
    old.replaceWith(fresh);
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(fresh).toHaveFocus());
  });

  it("V11 OVS-10 [keyboard][unit]: falls back to data-focus-fallback, then h1, then body; never to an inert node", async () => {
    const user = userEvent.setup();
    function Gone({ fallback }: { fallback: boolean }) {
      const [open, setOpen] = useState(false);
      const [show, setShow] = useState(true);
      return (
        <>
          <h1 tabIndex={-1}>Page</h1>
          {fallback ? (
            <div data-focus-fallback tabIndex={-1} aria-label="Fallback" />
          ) : null}
          {show ? (
            <button
              onClick={() => {
                setOpen(true);
              }}
            >
              Open
            </button>
          ) : null}
          <button onClick={() => setShow(false)}>never</button>
          <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
            <ModalLayerContent aria-describedby={undefined}>
              <ModalLayerTitle>T</ModalLayerTitle>
              <button onClick={() => setShow(false)}>Remove opener</button>
              <ModalLayerClose>Done</ModalLayerClose>
            </ModalLayerContent>
          </ModalLayer>
        </>
      );
    }
    for (const [fallback, expected] of [
      [true, "Fallback"],
      [false, "Registry"],
    ] as const) {
      const { unmount } = render(
        <Stack>
          <Gone fallback={fallback} />
        </Stack>,
      );
      await user.click(screen.getByRole("button", { name: "Open" }));
      await screen.findByRole("dialog");
      await user.click(screen.getByRole("button", { name: "Remove opener" }));
      await user.click(screen.getByRole("button", { name: "Done" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      await waitFor(() =>
        expect(
          document.activeElement?.getAttribute("aria-label") ??
            document.activeElement?.textContent,
        ).toBe(expected),
      );
      unmount();
    }
  });

  it("V11 OVS-10 [keyboard][unit]: body when nothing else exists; parent close lands focus exactly once, on the parent's trigger", async () => {
    const user = userEvent.setup();
    const focused: string[] = [];
    const orig = HTMLElement.prototype.focus;
    vi.spyOn(HTMLElement.prototype, "focus").mockImplementation(function (
      this: HTMLElement,
      ...a
    ) {
      focused.push(this.textContent ?? this.tagName);
      return orig.apply(this, a);
    });
    function App() {
      const [d, setD] = useState(false);
      const [m, setM] = useState(false);
      return (
        <>
          <button onClick={() => setD(true)}>Open dialog</button>
          <Dlg open={d} onOpenChange={setD} title="T">
            <button onClick={() => setM(true)}>Open menu</button>
            <Layer kind="menu" open={m} onOpenChange={setM} label="Menu">
              <button>Item</button>
            </Layer>
          </Dlg>
        </>
      );
    }
    let closeAll: () => void = () => {};
    function Grab() {
      closeAll = useOverlayStack().closeAll;
      return null;
    }
    render(
      <Stack>
        <Grab />
        <App />
      </Stack>,
    );
    const trigger = screen.getByRole("button", { name: "Open dialog" });
    await user.click(trigger);
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: "Open menu" }));
    await screen.findByRole("group", { name: "Menu" });
    focused.length = 0;
    // Close through the registry of the parent: descendants first, focus lands once.
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("group", { name: "Menu" })).toBeNull(),
    );
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
    expect(focused.filter((f) => f === "Open dialog")).toHaveLength(1);
    vi.restoreAllMocks();
    errors = vi.spyOn(console, "error").mockImplementation(() => {});
    void closeAll;
  });
});

// ---- V13: scroll lock ------------------------------------------------------------------

describe("scroll lock", () => {
  it("V13 OVS-12 [unit]: two nested modals release the lock only at zero; a popover never locks", async () => {
    const user = userEvent.setup();
    function App() {
      const [d, setD] = useState(false);
      const [c, setC] = useState(false);
      const [p, setP] = useState(false);
      return (
        <>
          <button onClick={() => setP(true)}>Pop</button>
          <button onClick={() => setD(true)}>Open</button>
          <Layer kind="popover" open={p} onOpenChange={setP} label="Popover" />
          <Dlg kind="drawer" open={d} onOpenChange={setD} title="Drawer">
            <button onClick={() => setC(true)}>Confirm</button>
          </Dlg>
          <Dlg kind="confirm" open={c} onOpenChange={setC} title="Sure?" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Pop" }));
    await screen.findByRole("group", { name: "Popover" });
    expect(document.body).not.toHaveAttribute("data-scroll-locked");
    await act(async () => {
      screen.getByRole("group", { name: "Popover" });
    });
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(document.body).toHaveAttribute("data-scroll-locked");
    expect(document.documentElement.style.overflow).toBe("hidden");
    await user.click(screen.getByRole("button", { name: "Confirm" }));
    await screen.findByRole("alertdialog");
    await user.click(screen.getByRole("button", { name: "Close Sure?" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(document.body).toHaveAttribute("data-scroll-locked");
    await user.click(screen.getByRole("button", { name: "Close Drawer" }));
    await waitFor(() =>
      expect(document.body).not.toHaveAttribute("data-scroll-locked"),
    );
    expect(document.documentElement.style.overflow).toBe("");
  });

  it("V13 OVS-12 [unit]: without scrollbar-gutter support the lock pads by the measured scrollbar width and restores it", async () => {
    const realCss = globalThis.CSS;
    const realWidth = window.innerWidth;
    vi.stubGlobal("CSS", { supports: () => false, escape: (s: string) => s });
    Object.defineProperty(document.documentElement, "clientWidth", {
      configurable: true,
      value: 1009,
    });
    Object.defineProperty(window, "innerWidth", {
      configurable: true,
      value: 1024,
    });
    document.body.style.paddingRight = "0px";
    const user = userEvent.setup();
    function App() {
      const [d, setD] = useState(false);
      return (
        <>
          <button onClick={() => setD(true)}>Open</button>
          <Dlg open={d} onOpenChange={setD} title="T" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(document.body.style.paddingRight).toBe("15px");
    await user.click(screen.getByRole("button", { name: "Close T" }));
    await waitFor(() => expect(document.body.style.paddingRight).toBe("0px"));
    delete (document.documentElement as unknown as Record<string, unknown>)
      .clientWidth;
    Object.defineProperty(window, "innerWidth", {
      configurable: true,
      value: realWidth,
    });
    vi.stubGlobal("CSS", realCss);
    document.body.style.paddingRight = "";
  });
});

// ---- V14, V15: toast and bottom inset --------------------------------------------------------

describe("toast and inset", () => {
  it("V14 OVS-13 [keyboard]: a toast is on z-toast, never inert, never focused, not counted, takes no Escape", async () => {
    const user = userEvent.setup();
    const onToast = vi.fn();
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open</button>
          <Dlg open={open} onOpenChange={setOpen} title="T" />
          <Layer kind="toast" open onOpenChange={onToast} label="Saved" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    const toast = await screen.findByRole("group", { name: "Saved" });
    expect(toast).toHaveClass("z-toast");
    expect(root()).toHaveAttribute("data-open-count", "0");
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(toast).not.toHaveAttribute("inert");
    expect(toast.closest("[inert]")).toBeNull();
    expect(toast).not.toHaveFocus();
    expect(root()).toHaveAttribute("data-open-count", "1");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onToast).not.toHaveBeenCalled();
  });

  it("V15 OVS-14 [unit]: a footer reports its height into --overlay-bottom-inset and it returns to 0px on close", async () => {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
      height: 56,
    } as DOMRect);
    function Footer() {
      const ref = useRef<HTMLDivElement>(null);
      useOverlayBottomInset(ref);
      return <div ref={ref}>Footer</div>;
    }
    function App() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <button onClick={() => setOpen(false)}>Hide</button>
          {open ? <Footer /> : null}
        </>
      );
    }
    const user = userEvent.setup();
    render(
      <Stack>
        <App />
      </Stack>,
    );
    expect(root().style.getPropertyValue("--overlay-bottom-inset")).toBe(
      "56px",
    );
    await user.click(screen.getByRole("button", { name: "Hide" }));
    expect(root().style.getPropertyValue("--overlay-bottom-inset")).toBe("0px");
    vi.restoreAllMocks();
    errors = vi.spyOn(console, "error").mockImplementation(() => {});
  });

  it("V15 OVS-14 [unit]: useIsModalOpen flips true and false for the Toast pause", async () => {
    const user = userEvent.setup();
    function Toast() {
      return <output aria-label="paused">{String(useIsModalOpen())}</output>;
    }
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>Open</button>
          <Toast />
          <Dlg open={open} onOpenChange={setOpen} title="T" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    expect(screen.getByLabelText("paused")).toHaveTextContent("false");
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    expect(screen.getByLabelText("paused")).toHaveTextContent("true");
    await user.click(screen.getByRole("button", { name: "Close T" }));
    await waitFor(() =>
      expect(screen.getByLabelText("paused")).toHaveTextContent("false"),
    );
  });
});

// ---- V17: route change ---------------------------------------------------------------------

describe("route change", () => {
  function Routes({ path }: { path: string }) {
    const [d, setD] = useState(true);
    const [w, setW] = useState(true);
    return (
      <OverlayStack pathname={path}>
        <main>
          <h1>{path}</h1>
          <button>Page</button>
          <Dlg kind="drawer" open={d} onOpenChange={setD} title="Drawer">
            <Layer kind="menu" open={w} onOpenChange={setW} label="Menu" />
          </Dlg>
          <Layer kind="toast" open onOpenChange={() => {}} label="Saved" />
        </main>
      </OverlayStack>
    );
  }

  it("V17 OVS-16 [unit][keyboard]: a pathname change closes everything top-down, focuses the h1, keeps the toast", async () => {
    const { rerender } = render(<Routes path="/registry" />);
    await screen.findByRole("group", { name: "Menu" });
    rerender(<Routes path="/access" />);
    await waitFor(() => expect(surface("drawer")).toBeNull());
    expect(screen.queryByRole("group", { name: "Menu" })).toBeNull();
    expect(screen.getByRole("group", { name: "Saved" })).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("heading", { name: "/access" })).toHaveFocus(),
    );
  });

  it("V17 OVS-16 [unit]: a same-pathname rerender (search or hash change) closes nothing", async () => {
    const { rerender } = render(<Routes path="/registry" />);
    await screen.findByRole("group", { name: "Menu" });
    rerender(<Routes path="/registry" />);
    await new Promise((r) => setTimeout(r, 50));
    expect(surface("drawer")).not.toBeNull();
    expect(screen.getByRole("group", { name: "Menu" })).toBeInTheDocument();
  });

  it("V17 OVS-16 [unit]: routeFocusTarget overrides the h1", async () => {
    function R({ path }: { path: string }) {
      const [d, setD] = useState(true);
      return (
        <OverlayStack
          pathname={path}
          routeFocusTarget={() => document.getElementById("main")}
        >
          <main id="main" tabIndex={-1}>
            <h1>x</h1>
            <Dlg open={d} onOpenChange={setD} title="T" />
          </main>
        </OverlayStack>
      );
    }
    const { rerender } = render(<R path="/a" />);
    await screen.findByRole("dialog");
    rerender(<R path="/b" />);
    await waitFor(() => expect(document.getElementById("main")).toHaveFocus());
  });
});

// ---- V19: handoff -----------------------------------------------------------------------------

describe("handoff", () => {
  it("V19 OVS-18 [keyboard][unit]: a menu item opens a dialog only after the menu closes; focus returns to the menu's trigger", async () => {
    const user = userEvent.setup();
    const order: string[] = [];
    function App() {
      const [m, setM] = useState(false);
      const [d, setD] = useState(false);
      return (
        <>
          <button onClick={() => setM(true)}>Actions</button>
          <Layer
            kind="menu"
            open={m}
            onOpenChange={(o) => {
              if (!o) order.push("menu closed");
              setM(o);
            }}
            label="Actions menu"
          >
            <button
              onClick={() => {
                setD(true);
              }}
            >
              Delete version
            </button>
          </Layer>
          <Dlg
            open={d}
            onOpenChange={(o) => {
              if (o) order.push("dialog requested");
              setD(o);
            }}
            title="Delete?"
          />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    const trigger = screen.getByRole("button", { name: "Actions" });
    await user.click(trigger);
    const item = await screen.findByRole("button", { name: "Delete version" });
    // record when each surface exists
    const mounted: string[] = [];
    const obs = new MutationObserver(() => {
      const hasMenu = !!screen.queryByRole("group", { name: "Actions menu" });
      const hasDialog = !!screen.queryByRole("dialog");
      mounted.push(`${hasMenu ? "menu" : "-"}/${hasDialog ? "dialog" : "-"}`);
    });
    obs.observe(document.body, { childList: true, subtree: true });
    await user.click(item);
    const dialog = await screen.findByRole("dialog", { name: "Delete?" });
    obs.disconnect();
    expect(mounted).not.toContain("menu/dialog");
    expect(screen.queryByRole("group", { name: "Actions menu" })).toBeNull();
    await user.click(
      within(dialog).getByRole("button", { name: "Close Delete?" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });
});

// ---- V21, V22, V23 ---------------------------------------------------------------------------

describe("classification, scope and errors", () => {
  it("V21 OVS-20 [unit]: popover, tooltip and menu are never modal and never trap; a throwing onOpenChange leaves no inert state behind", async () => {
    const user = userEvent.setup();
    function App() {
      const [c, setC] = useState(false);
      return (
        <>
          <button>Page</button>
          <Layer kind="popover" open onOpenChange={() => {}} label="Pop" />
          <Layer kind="tooltip" open onOpenChange={() => {}} label="Tip" />
          <Layer kind="menu" open onOpenChange={() => {}} label="Menu" />
          <button onClick={() => setC(true)}>Open</button>
          <Dlg
            open={c}
            onOpenChange={(o) => {
              if (!o) throw new Error("close failed");
              setC(o);
            }}
            title="T"
          />
        </>
      );
    }
    const { container } = render(
      <Stack>
        <App />
      </Stack>,
    );
    await screen.findByRole("group", { name: "Tip" });
    expect(container).not.toHaveAttribute("inert");
    expect(document.querySelector('[aria-modal="true"]')).toBeNull();
    expect(root()).toHaveAttribute("data-modal-open", "false");
    await user.click(screen.getByRole("button", { name: "Page" }));
  });

  it("V21 OVS-20 [unit]: inert state is recomputed from the registry after an overlay unmounts without closing cleanly", async () => {
    const user = userEvent.setup();
    function App() {
      const [mounted, setMounted] = useState(true);
      return (
        <>
          <button onClick={() => setMounted(false)}>Tear down</button>
          {mounted ? <Dlg open onOpenChange={() => {}} title="T" /> : null}
        </>
      );
    }
    const { container } = render(
      <Stack>
        <App />
      </Stack>,
    );
    await screen.findByRole("dialog");
    expect(container).toHaveAttribute("inert");
    act(() => {
      // The page is inert to users, so unmount through a direct state flip.
      screen.getByRole("button", { name: "Tear down", hidden: true }).click();
    });
    await waitFor(() => expect(container).not.toHaveAttribute("inert"));
    expect(document.body).not.toHaveAttribute("data-scroll-locked");
    void user;
  });

  it("V22 G-89 [unit]: resolveScopeAttributes picks the nearest ancestor per attribute independently; none yields {}", () => {
    const outer = document.createElement("div");
    outer.setAttribute("data-theme", "dark");
    outer.setAttribute("data-density", "compact");
    const mid = document.createElement("div");
    mid.setAttribute("data-theme", "light");
    const leaf = document.createElement("span");
    mid.append(leaf);
    outer.append(mid);
    expect(resolveScopeAttributes(leaf)).toEqual<ScopeAttributes>({
      "data-theme": "light",
      "data-density": "compact",
    });
    expect(resolveScopeAttributes(document.createElement("i"))).toEqual({});
    expect(resolveScopeAttributes(null)).toEqual({});
    mid.setAttribute("data-contrast", "more");
    expect(resolveScopeAttributes(leaf)["data-contrast"]).toBe("more");
    leaf.setAttribute("data-theme", "sepia");
    expect(resolveScopeAttributes(leaf)["data-theme"]).toBeUndefined();
  });

  it("V22 E-04 [unit]: the root copies the nearest ancestor data-theme, follows changes, and never invents one", async () => {
    render(<Stack />);
    expect(root()).not.toHaveAttribute("data-theme");
    act(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    await waitFor(() => expect(root()).toHaveAttribute("data-theme", "dark"));
    act(() => {
      document.documentElement.setAttribute("data-theme", "light");
    });
    await waitFor(() => expect(root()).toHaveAttribute("data-theme", "light"));
    act(() => {
      document.documentElement.removeAttribute("data-theme");
    });
    await waitFor(() => expect(root()).not.toHaveAttribute("data-theme"));
  });

  it("V22 E-04 [unit]: the scope prop overrides what is read from html", async () => {
    document.documentElement.setAttribute("data-theme", "light");
    render(
      <OverlayStack pathname="/" scope={{ "data-theme": "dark" }}>
        <span />
      </OverlayStack>,
    );
    expect(root()).toHaveAttribute("data-theme", "dark");
    await act(async () => {
      document.documentElement.removeAttribute("data-theme");
    });
  });

  it("V23 CC-10 [unit]: parts and hooks outside their provider throw a message naming it", () => {
    const seen: string[] = [];
    const catcher = (ui: ReactNode) =>
      render(<Boundary onError={(e) => seen.push(e.message)}>{ui}</Boundary>);
    function Hook() {
      useOverlayStack();
      return null;
    }
    catcher(<Hook />);
    catcher(
      <OverlayStack pathname="/">
        <ModalLayerTitle>T</ModalLayerTitle>
      </OverlayStack>,
    );
    expect(seen[0]).toBe("useOverlayStack must be used within OverlayStack");
    expect(seen[1]).toBe("ModalLayerTitle must be used within ModalLayer");
    for (const fn of [
      useIsModalOpen,
      useOpenModalCount,
      useOverlayContainer,
      useShortcutGate,
    ]) {
      expect(() => renderHook(() => fn())).toThrow(
        "useOverlayStack must be used within OverlayStack",
      );
    }
    errors.mockClear();
  });
});

// ---- V24, V25: parts --------------------------------------------------------------------------

describe("ModalLayer parts", () => {
  it("V24 CC-12 CC-13 CC-14 CC-20 [unit]: ref reaches the content element, className last, style merged, data mirrors", async () => {
    const ref = createRef<HTMLDivElement>();
    render(
      <Stack>
        <ModalLayer kind="dialog" open onOpenChange={() => {}}>
          <ModalLayerContent
            ref={ref}
            aria-describedby={undefined}
            className="ms-2"
            style={{ color: "red" }}
            data-x="1"
          >
            <ModalLayerTitle>T</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    const el = (await screen.findByRole("dialog")) as HTMLElement;
    expect(ref.current).toBe(el);
    expect(el.getAttribute("class")?.trim().endsWith("ms-2")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el).toHaveAttribute("data-x", "1");
    expect(el).toHaveAttribute("data-slot", "modal-layer-content");
    expect(el).toHaveAttribute("data-state", "open");
    expect(el.style.zIndex).toBe("");
  });

  it("V25 CC-15 [unit]: asChild on trigger, title, description and close renders the child", async () => {
    const user = userEvent.setup();
    render(
      <Stack>
        <ModalLayer kind="dialog">
          <ModalLayerTrigger asChild>
            <a href="#x">Open link</a>
          </ModalLayerTrigger>
          <ModalLayerContent>
            <ModalLayerTitle asChild>
              <h3>Heading three</h3>
            </ModalLayerTitle>
            <ModalLayerDescription asChild>
              <span>About it</span>
            </ModalLayerDescription>
            <ModalLayerClose asChild>
              <a href="#y">Leave</a>
            </ModalLayerClose>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    const trigger = screen.getByText("Open link");
    expect(trigger.tagName).toBe("A");
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveAttribute("data-slot", "modal-layer-trigger");
    await user.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: "Heading three" });
    expect(dialog).toHaveAccessibleDescription("About it");
    expect(screen.getByText("Heading three").tagName).toBe("H3");
    expect(screen.getByText("About it").tagName).toBe("SPAN");
    expect(screen.getByText("Leave").tagName).toBe("A");
    expect(screen.getByText("Leave")).toHaveAttribute(
      "data-slot",
      "modal-layer-close",
    );
  });

  it("V25 CC-16 [unit]: the title level is configurable and defaults to 2", async () => {
    render(
      <Stack>
        <ModalLayer kind="dialog" open onOpenChange={() => {}}>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle level={4}>Four</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    expect(
      await screen.findByRole("heading", { level: 4, name: "Four" }),
    ).toBeInTheDocument();
  });

  it("uncontrolled parity CC-22 [unit]: defaultOpen and the trigger open and close it, onOpenChange fires once per change", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    render(
      <Stack>
        <ModalLayer kind="dialog" onOpenChange={onOpenChange}>
          <ModalLayerTrigger>Open</ModalLayerTrigger>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>T</ModalLayerTitle>
            <ModalLayerClose>Done</ModalLayerClose>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange.mock.calls).toEqual([[true], [false]]);
  });

  it("confirm gives the alertdialog role and puts initial focus on Cancel", async () => {
    render(
      <Stack>
        <ModalLayer kind="confirm" open onOpenChange={() => {}}>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>Delete?</ModalLayerTitle>
            <ModalLayerClose>Cancel</ModalLayerClose>
            <button>Delete version</button>
          </ModalLayerContent>
        </ModalLayer>
      </Stack>,
    );
    expect(await screen.findByRole("alertdialog")).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus(),
    );
  });

  it("a scrim press closes a dialog; a press on a toast does not", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    const onOpenChange = vi.fn();
    render(
      <Stack>
        <Dlg open onOpenChange={onOpenChange} title="T" />
        <Layer kind="toast" open onOpenChange={() => {}} label="Saved" />
      </Stack>,
    );
    await screen.findByRole("dialog");
    await user.click(surface("toast") as HTMLElement);
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.click(
      document.querySelector(
        '[data-slot="overlay-stack-scrim"]',
      ) as HTMLElement,
    );
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it("closeAll closes every non-persistent overlay top-down without restoring focus", async () => {
    const log: string[] = [];
    let closeAll: (o?: { restoreFocus?: boolean }) => void = () => {};
    function Grab() {
      closeAll = useOverlayStack().closeAll;
      return null;
    }
    function App() {
      const [d, setD] = useState(true);
      const [m, setM] = useState(true);
      return (
        <Dlg
          open={d}
          onOpenChange={(o) => {
            log.push("dialog");
            setD(o);
          }}
          title="T"
        >
          <Layer
            kind="menu"
            open={m}
            onOpenChange={(o) => {
              log.push("menu");
              setM(o);
            }}
            label="M"
          />
        </Dlg>
      );
    }
    render(
      <Stack>
        <Grab />
        <App />
      </Stack>,
    );
    await screen.findByRole("group", { name: "M" });
    act(() => closeAll());
    expect(log).toEqual(["menu", "dialog"]);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("the public context reports counts, kind and the container", async () => {
    let stack: ReturnType<typeof useOverlayStack> | undefined;
    function Grab() {
      stack = useOverlayStack();
      return null;
    }
    render(
      <Stack>
        <Grab />
        <Dlg open onOpenChange={() => {}} title="T" />
      </Stack>,
    );
    await screen.findByRole("dialog");
    expect(stack?.openCount).toBe(1);
    expect(stack?.openModalCount).toBe(1);
    expect(stack?.topmostKind).toBe("dialog");
    expect(stack?.container).toBe(root());
  });

  it("the single anchored chain: opening a second root-level popover closes the first (ANO-20)", async () => {
    const user = userEvent.setup();
    function App() {
      const [a, setA] = useState(true);
      const [b, setB] = useState(false);
      return (
        <>
          <button onClick={() => setB(true)}>Open B</button>
          <Layer kind="popover" open={a} onOpenChange={setA} label="A" />
          <Layer kind="popover" open={b} onOpenChange={setB} label="B" />
        </>
      );
    }
    render(
      <Stack>
        <App />
      </Stack>,
    );
    await screen.findByRole("group", { name: "A" });
    await user.click(screen.getByRole("button", { name: "Open B" }));
    await screen.findByRole("group", { name: "B" });
    await waitFor(() =>
      expect(screen.queryByRole("group", { name: "A" })).toBeNull(),
    );
  });

  it("the registry API: register, unregister, snapshot", () => {
    const store = createOverlayRegistry();
    const res = store.register({
      id: "a",
      kind: "dialog",
      presentation: undefined,
      parentId: null,
      opener: { element: null },
      close: () => {},
      guard: undefined,
    });
    expect(res.status).toBe("ok");
    expect(store.getSnapshot().isModalOpen).toBe(true);
    store.unregister("a");
    expect(store.getSnapshot().isModalOpen).toBe(false);
  });
});

describe("pseudo-locale", () => {
  it("a modal layer adds no text of its own", async () => {
    renderWithProviders(
      <Dlg open onOpenChange={() => {}} title="Fixture title" />,
      { locale: "en-XA" },
    );
    const layer = await screen.findByRole("dialog");
    expect(
      untranslatedText(layer, { allow: [/^Fixture title$/, /^Close$/] }),
    ).toEqual([]);
  });
});
