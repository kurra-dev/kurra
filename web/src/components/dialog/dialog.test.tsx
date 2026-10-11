import { Component, createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  OverlayRefusalError,
  useOverlayLayer,
} from "@/components/overlay-stack";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogSurface,
  DialogTitle,
  DialogTrigger,
  useDialog,
  type DialogContentProps,
} from "./index";

const suppress = vi.hoisted(() => vi.fn());
vi.mock("@/components/tooltip", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/components/tooltip")>()),
  suppressTooltipFocus: suppress,
}));

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  suppress.mockClear();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V16 [CC-45]: no console.error in any case that does not expect a throw.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.unstubAllEnvs();
});

type Extra = Omit<Partial<DialogContentProps>, "onSubmit"> & {
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  trigger?: boolean;
  fields?: number;
  description?: boolean;
  footer?: boolean;
  onSubmit?: () => void;
};

function Demo({
  open,
  onOpenChange,
  trigger = false,
  fields = 1,
  description = true,
  footer = true,
  onSubmit,
  ...content
}: Extra) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {trigger ? (
        <DialogTrigger asChild>
          <Button>Add upstream</Button>
        </DialogTrigger>
      ) : null}
      <DialogContent {...content}>
        <DialogHeader scope={<Chip>Tenant platform-team</Chip>}>
          <DialogTitle>Add upstream</DialogTitle>
          {description ? (
            <DialogDescription>Registry, Upstreams.</DialogDescription>
          ) : null}
        </DialogHeader>
        <DialogBody>
          <form
            id="add-upstream"
            onSubmit={(event) => {
              event.preventDefault();
              onSubmit?.();
            }}
          >
            {Array.from({ length: fields }, (_, i) => (
              <label key={i}>
                Field {i + 1}
                <input name={`f${i}`} defaultValue={`v${i}`} />
              </label>
            ))}
          </form>
        </DialogBody>
        {footer ? (
          <DialogFooter>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <Button variant="primary" type="submit" form="add-upstream">
              Save upstream
            </Button>
          </DialogFooter>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

const dialog = () => screen.findByRole("dialog");
const scrim = () =>
  document.querySelector<HTMLElement>('[data-slot="overlay-stack-scrim"]')!;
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

describe("anatomy and props", () => {
  it("V1 CC-12 [unit]: ref reaches the panel div", async () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(<Demo open ref={ref} />);
    const panel = await dialog();
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(panel);
    expect(panel).toHaveAttribute("data-slot", "dialog-content");
  });

  it("V2 CC-13 CC-14 DLG-01 [unit]: className and style merge, className last", async () => {
    renderWithProviders(
      <Demo open className="extra" style={{ color: "red" }} data-x="1" />,
    );
    const panel = await dialog();
    expect(panel).toHaveClass("extra", "bg-bg-raised", "z-dialog");
    expect(panel.className.endsWith("extra")).toBe(true);
    expect(panel.style.color).toBe("red");
    expect(panel).toHaveAttribute("data-x", "1");
  });

  it("V3 CC-20 [unit]: size mirrors data-size, default md; density is always comfortable", async () => {
    const { rerender } = renderWithProviders(<Demo open />, {
      density: "compact",
    });
    let panel = await dialog();
    expect(panel).toHaveAttribute("data-size", "md");
    expect(panel).toHaveAttribute("data-density", "comfortable");
    rerender(<Demo open size="lg" />);
    panel = await dialog();
    expect(panel).toHaveAttribute("data-size", "lg");
  });

  it("V5 DLG-01 [unit]: sizes resolve to the 400, 480 and 640 tokens, capped by the viewport", async () => {
    for (const [size, token] of [
      ["sm", "max-w-dialog-sm"],
      ["md", "max-w-dialog-md"],
      ["lg", "max-w-dialog-lg"],
    ] as const) {
      const { unmount } = renderWithProviders(<Demo open size={size} />);
      const panel = await dialog();
      expect(panel).toHaveClass(token, "w-[calc(100%-var(--space-8))]");
      unmount();
    }
  });

  it("DLG-04 DLG-05 [unit]: sheet and short classes key off the overlay root vp container", async () => {
    renderWithProviders(<Demo open />);
    const panel = await dialog();
    expect(panel.className).toContain("@max-cq-sm/vp:rounded-t-sheet");
    expect(panel.className).toContain("@max-cq-sm/vp:[[data-short]_&]:h-full");
    expect(
      within(panel).getByText("Cancel").closest("[data-slot=dialog-footer]")!
        .className,
    ).toContain("@max-cq-sm/vp:flex-col");
  });

  it("V13 DLG-12 [unit]: content carries z-dialog, the stack scrim z-scrim; a menu inside reports dialog-menu", async () => {
    function Menu() {
      const o = useOverlayLayer({
        kind: "menu",
        open: true,
        onOpenChange: () => {},
      });
      return <span data-testid-layer={o.layer}>menu</span>;
    }
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <Menu />
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    const panel = await dialog();
    expect(panel).toHaveClass("z-dialog");
    expect(panel).toHaveAttribute("data-overlay-kind", "dialog");
    expect(panel).toHaveAttribute("data-layer", "dialog");
    expect(scrim()).toHaveClass("z-scrim");
    expect(screen.getByText("menu")).toHaveAttribute(
      "data-testid-layer",
      "dialog-menu",
    );
  });

  it("V14 CC-36 [unit]: messages.closeLabel names the close button", async () => {
    renderWithProviders(<Demo open messages={{ closeLabel: "Dismiss" }} />);
    await dialog();
    expect(screen.getByRole("button", { name: "Dismiss" })).toHaveAttribute(
      "data-dialog-part",
      "close",
    );
  });

  it("scope slot renders under the title; description is wired only when present", async () => {
    const { unmount } = renderWithProviders(<Demo open />);
    const panel = await dialog();
    const scope = panel.querySelector("[data-slot=dialog-scope]")!;
    expect(scope).toHaveTextContent("Tenant platform-team");
    await waitFor(() =>
      expect(panel).toHaveAttribute(
        "aria-describedby",
        screen.getByText("Registry, Upstreams.").id,
      ),
    );
    unmount();
    renderWithProviders(<Demo open description={false} />);
    const bare = await dialog();
    expect(bare).not.toHaveAttribute("aria-describedby");
  });

  it("DialogTitle level and asChild", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle level={3}>Approve version</DialogTitle>
          </DialogHeader>
        </DialogContent>
      </Dialog>,
    );
    expect(
      await screen.findByRole("heading", { level: 3, name: "Approve version" }),
    ).toHaveAttribute("data-slot", "dialog-title");
  });

  it("DialogTitle asChild keeps the child element", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle asChild>
              <h3 className="text-sub">Approve lodash-es</h3>
            </DialogTitle>
          </DialogHeader>
        </DialogContent>
      </Dialog>,
    );
    const h = await screen.findByRole("heading", { level: 3 });
    expect(h).toHaveClass("text-sub");
    expect(await dialog()).toHaveAccessibleName("Approve lodash-es");
  });

  it("useDialog reports open state and ids, and throws outside a Dialog", async () => {
    function Probe() {
      const d = useDialog();
      return (
        <output>
          {String(d.open)} {d.size}
        </output>
      );
    }
    renderWithProviders(
      <Dialog open>
        <DialogContent size="sm">
          <DialogHeader>
            <DialogTitle>Rotate credential</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <Probe />
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    expect(await screen.findByText("true sm")).toBeInTheDocument();
    function Outside() {
      useDialog();
      return null;
    }
    const seen: Error[] = [];
    renderWithProviders(
      <Boundary onError={(e) => seen.push(e)}>
        <Outside />
      </Boundary>,
      { providers: false },
    );
    expect(seen[0]?.message).toMatch(/within Dialog/);
    errors.mockClear();
  });

  it("a Dialog without OverlayStack throws and names it", () => {
    const seen: Error[] = [];
    renderWithProviders(
      <Boundary onError={(e) => seen.push(e)}>
        <Demo open />
      </Boundary>,
      { providers: false },
    );
    expect(seen[0]?.message).toMatch(/OverlayStack/);
    errors.mockClear();
  });

  it("DialogSurface draws a static panel with the same skin", () => {
    renderWithProviders(
      <DialogSurface aria-label="Add upstream" size="sm">
        <DialogHeader scope={<Chip>Tenant platform-team</Chip>}>
          <DialogTitle>Add upstream</DialogTitle>
        </DialogHeader>
        <DialogBody>Body</DialogBody>
        <DialogFooter>
          <Button>Cancel</Button>
        </DialogFooter>
      </DialogSurface>,
    );
    const panel = screen.getByRole("dialog", { name: "Add upstream" });
    expect(panel).toHaveAttribute("data-size", "sm");
    expect(panel).toHaveClass("shadow-dialog", "rounded-dialog");
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
  });
});

describe("state", () => {
  it("V4 CC-22 [unit]: controlled and uncontrolled give the same callback sequence and DOM", async () => {
    const seq = (log: boolean[]) => (o: boolean) => log.push(o);
    const a: boolean[] = [];
    const un = renderWithProviders(
      <Dialog defaultOpen onOpenChange={seq(a)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add member</DialogTitle>
          </DialogHeader>
        </DialogContent>
      </Dialog>,
    );
    await un.user.click(await screen.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    un.unmount();

    const b: boolean[] = [];
    function Controlled() {
      const [open, setOpen] = useState(true);
      return (
        <Dialog
          open={open}
          onOpenChange={(o) => {
            b.push(o);
            setOpen(o);
          }}
        >
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Add member</DialogTitle>
            </DialogHeader>
          </DialogContent>
        </Dialog>
      );
    }
    const co = renderWithProviders(<Controlled />);
    await co.user.click(await screen.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(b).toEqual(a);
    expect(a).toEqual([false]);
  });

  it("the trigger opens the dialog and mirrors aria-expanded and data-state", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo trigger onOpenChange={undefined} />,
    );
    void onOpenChange;
    const trigger = screen.getByRole("button", { name: "Add upstream" });
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveAttribute("data-slot", "button");
    await user.click(trigger);
    await dialog();
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(trigger).toHaveAttribute("data-state", "open");
  });

  it("never fires onOpenChange on a prop change (CC-23)", async () => {
    const onOpenChange = vi.fn();
    const { rerender } = renderWithProviders(
      <Demo open={false} onOpenChange={onOpenChange} />,
    );
    rerender(<Demo open onOpenChange={onOpenChange} />);
    await dialog();
    rerender(<Demo open={false} onOpenChange={onOpenChange} />);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V10 DLG-10 [unit]: loading sets aria-busy and data-loading; a rejected submit keeps the dialog open and the values", async () => {
    const onOpenChange = vi.fn();
    const onSubmit = vi.fn(() => Promise.reject(new Error("no")));
    function App() {
      const [loading, setLoading] = useState(false);
      return (
        <Dialog open onOpenChange={onOpenChange}>
          <DialogContent loading={loading}>
            <DialogHeader>
              <DialogTitle>Add upstream</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <label>
                Name
                <input defaultValue="npmjs" />
              </label>
            </DialogBody>
            <DialogFooter>
              <Button
                variant="primary"
                onClick={async () => {
                  setLoading(true);
                  try {
                    await onSubmit();
                  } catch {
                    /* the consumer shows the error inline; the dialog stays */
                  }
                  setLoading(false);
                }}
              >
                Save upstream
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      );
    }
    const { user } = renderWithProviders(<App />);
    const input = (await screen.findByLabelText("Name")) as HTMLInputElement;
    await user.clear(input);
    await user.type(input, "typed");
    await user.click(screen.getByRole("button", { name: "Save upstream" }));
    await waitFor(() => expect(onSubmit).toHaveBeenCalled());
    await waitFor(() =>
      expect(screen.getByRole("dialog")).not.toHaveAttribute("aria-busy"),
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe(
      "typed",
    );
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("loading mirrors data-loading and aria-busy", async () => {
    renderWithProviders(<Demo open loading />);
    const panel = await dialog();
    expect(panel).toHaveAttribute("data-loading");
    expect(panel).toHaveAttribute("aria-busy", "true");
  });
});

describe("dismissal", () => {
  it("V6 DLG-09 [unit]: a scrim press closes a clean dialog; dirty and containsSecret ignore it; Esc, close and Cancel still close", async () => {
    const run = async (
      guard: Omit<Partial<DialogContentProps>, "onSubmit">,
      act: (user: ReturnType<typeof userEvent.setup>) => Promise<void>,
    ) => {
      const onOpenChange = vi.fn();
      const user = userEvent.setup({ pointerEventsCheck: 0 });
      const { unmount } = renderWithProviders(
        <Demo open onOpenChange={onOpenChange} {...guard} />,
      );
      await dialog();
      await act(user);
      await new Promise((r) => setTimeout(r, 20));
      unmount();
      return onOpenChange;
    };
    const press = async () => {
      const u = userEvent.setup({ pointerEventsCheck: 0 });
      await u.click(scrim());
    };
    expect(await run({}, press)).toHaveBeenCalledWith(false);
    for (const guard of [{ dirty: true }, { containsSecret: true }]) {
      expect(await run(guard, press)).not.toHaveBeenCalled();
      expect(
        await run(guard, (u) => u.keyboard("{Escape}")),
      ).toHaveBeenCalledWith(false);
      expect(
        await run(guard, (u) =>
          u.click(screen.getByRole("button", { name: "Close" })),
        ),
      ).toHaveBeenCalledWith(false);
      expect(
        await run(guard, (u) =>
          u.click(screen.getByRole("button", { name: "Cancel" })),
        ),
      ).toHaveBeenCalledWith(false);
    }
  });

  it("V9 DLG-09 [keyboard]: Esc closes the dialog; dismissible={false} ignores Esc and the scrim but the close button works", async () => {
    const onOpenChange = vi.fn();
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderWithProviders(
      <Demo open dismissible={false} onOpenChange={onOpenChange} />,
    );
    await dialog();
    await user.keyboard("{Escape}");
    await user.click(scrim());
    await new Promise((r) => setTimeout(r, 20));
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("V9 [keyboard]: Esc closes the dialog and the consumer guard can veto it", async () => {
    const onOpenChange = vi.fn();
    const veto = vi.fn((event: KeyboardEvent) => event.preventDefault());
    const { user } = renderWithProviders(
      <Demo open onOpenChange={onOpenChange} onEscapeKeyDown={veto} />,
    );
    await dialog();
    await user.keyboard("{Escape}");
    expect(veto).toHaveBeenCalled();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("onPointerDownOutside and onInteractOutside are forwarded and can cancel", async () => {
    const onOpenChange = vi.fn();
    const outside = vi.fn((event: Event) => event.preventDefault());
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderWithProviders(
      <Demo open onOpenChange={onOpenChange} onPointerDownOutside={outside} />,
    );
    await dialog();
    await user.click(scrim());
    expect(outside).toHaveBeenCalled();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V7 DLG-02 [unit][keyboard]: a dialog from a dialog is refused, one aria-modal stays, dev throws OVS-04", async () => {
    const seen: Error[] = [];
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>First</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <button onClick={() => setSecond(true)}>Open second</button>
              <Boundary onError={(e) => seen.push(e)}>
                <Dialog
                  open={second}
                  onOpenChange={(o) => {
                    calls.push(o);
                    setSecond(o);
                  }}
                >
                  <DialogContent>
                    <DialogHeader>
                      <DialogTitle>Second</DialogTitle>
                    </DialogHeader>
                  </DialogContent>
                </Dialog>
              </Boundary>
            </DialogBody>
          </DialogContent>
        </Dialog>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Open second" }),
    );
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]).toBeInstanceOf(OverlayRefusalError);
    expect(seen[0]?.message).toMatch(/OVS-04/);
    expect(calls).toEqual([false]);
    expect(modalCount()).toBe(1);
    expect(screen.queryByRole("dialog", { name: "Second" })).toBeNull();
    errors.mockClear();
  });

  it("V7 DLG-02 [unit]: production calls onOpenChange(false) once and does not throw", async () => {
    vi.stubEnv("DEV", false);
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>First</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <button onClick={() => setSecond(true)}>Open second</button>
              <Dialog
                open={second}
                onOpenChange={(o) => {
                  calls.push(o);
                  setSecond(o);
                }}
              >
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>Second</DialogTitle>
                  </DialogHeader>
                </DialogContent>
              </Dialog>
            </DialogBody>
          </DialogContent>
        </Dialog>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Open second" }),
    );
    await waitFor(() => expect(calls).toEqual([false]));
    expect(modalCount()).toBe(1);
  });
});

describe("focus", () => {
  it("V8 DLG-07 [keyboard]: initial focus on the first field; Tab and Shift+Tab wrap; focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<Demo trigger fields={2} />);
    const trigger = screen.getByRole("button", { name: "Add upstream" });
    await user.click(trigger);
    await dialog();
    await waitFor(() => expect(screen.getByLabelText("Field 1")).toHaveFocus());
    // Tab order: close, fields, Cancel, primary; from the last, Tab wraps to the first.
    const primary = screen.getByRole("button", { name: "Save upstream" });
    primary.focus();
    await user.tab();
    expect(screen.getByRole("dialog").contains(document.activeElement)).toBe(
      true,
    );
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Close" }),
    );
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(primary);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("V8 DLG-07 [keyboard]: with no field the first focusable that is not destructive takes focus", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete version</DialogTitle>
          </DialogHeader>
          <DialogBody>Removes the version.</DialogBody>
          <DialogFooter>
            <Button variant="danger">Delete version</Button>
            <Button>Keep version</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Keep version" }),
      ).toHaveFocus(),
    );
  });

  it("initialFocus maps to primary, cancel and a ref", async () => {
    const target = createRef<HTMLInputElement>();
    for (const [initialFocus, name] of [
      ["primary", "Save upstream"],
      ["cancel", "Cancel"],
    ] as const) {
      const { unmount } = renderWithProviders(
        <Demo open initialFocus={initialFocus} />,
      );
      await dialog();
      await waitFor(() =>
        expect(screen.getByRole("button", { name })).toHaveFocus(),
      );
      unmount();
    }
    renderWithProviders(
      <Dialog open>
        <DialogContent initialFocus={target}>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <input aria-label="First" />
            <input aria-label="Second" ref={target} />
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    await waitFor(() => expect(screen.getByLabelText("Second")).toHaveFocus());
  });

  it("onOpenAutoFocus can cancel the mapping", async () => {
    renderWithProviders(
      <Demo open onOpenAutoFocus={(event) => event.preventDefault()} />,
    );
    await dialog();
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByLabelText("Field 1")).not.toHaveFocus();
  });

  it("closing calls suppressTooltipFocus; a consumer that prevents onCloseAutoFocus keeps focus where it is", async () => {
    const { user, unmount } = renderWithProviders(<Demo trigger />);
    await user.click(screen.getByRole("button", { name: "Add upstream" }));
    await dialog();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(suppress).toHaveBeenCalled());
    unmount();
    suppress.mockClear();

    const prevent = vi.fn((event: Event) => event.preventDefault());
    const second = renderWithProviders(
      <Demo trigger onCloseAutoFocus={prevent} />,
    );
    const trigger = screen.getByRole("button", { name: "Add upstream" });
    await second.user.click(trigger);
    await dialog();
    await second.user.keyboard("{Escape}");
    await waitFor(() => expect(prevent).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 20));
    expect(suppress).not.toHaveBeenCalled();
    expect(trigger).not.toHaveFocus();
  });
});

describe("content rules", () => {
  it("V12 DLG-03 [keyboard]: footer DOM order is Cancel then the primary; Enter submits only if the primary is enabled", async () => {
    const onSubmit = vi.fn();
    const { user, unmount } = renderWithProviders(
      <Demo open onSubmit={onSubmit} />,
    );
    await dialog();
    const buttons = within(
      document.querySelector("[data-slot=dialog-footer]") as HTMLElement,
    ).getAllByRole("button");
    expect(buttons.map((b) => b.textContent)).toEqual([
      "Cancel",
      "Save upstream",
    ]);
    await waitFor(() => expect(screen.getByLabelText("Field 1")).toHaveFocus());
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
    unmount();

    // A loading (or unavailable) primary blocks the implicit submit (CC-27).
    const blocked = vi.fn();
    function Blocked() {
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Add upstream</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <form
                id="f"
                onSubmit={(e) => {
                  e.preventDefault();
                  blocked();
                }}
              >
                <input aria-label="Name" />
              </form>
            </DialogBody>
            <DialogFooter>
              <Button variant="primary" type="submit" form="f" disabled>
                Save upstream
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      );
    }
    const second = renderWithProviders(<Blocked />);
    await screen.findByRole("dialog");
    await waitFor(() => expect(screen.getByLabelText("Name")).toHaveFocus());
    await second.user.keyboard("{Enter}");
    expect(blocked).not.toHaveBeenCalled();
  });

  it("DLG-03 [unit]: a footer with two primaries or the primary first warns in development", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogHeader>
          <DialogFooter>
            <Button variant="primary">Add upstream</Button>
            <Button>Cancel</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(expect.stringContaining("DLG-03")),
    );
  });

  it("DLG-03 [unit]: an unavailable primary last (tooltip host plus sr-only description) does not warn", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogHeader>
          <DialogFooter>
            <Button>Cancel</Button>
            <Button variant="primary" unavailable={{ reason: "Name it first" }}>
              Add upstream
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    await new Promise((r) => setTimeout(r, 50));
    expect(warns).not.toHaveBeenCalledWith(expect.stringContaining("DLG-03"));
  });

  it("an informational dialog has no footer and closes from the header (DLG-03, DLG-09)", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo open footer={false} onOpenChange={onOpenChange} />,
    );
    await dialog();
    expect(document.querySelector("[data-slot=dialog-footer]")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("V15 DLG-11 [unit]: more than 5 fields warns in development", async () => {
    renderWithProviders(<Demo open fields={6} />);
    await dialog();
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(expect.stringContaining("DLG-11")),
    );
  });

  it("5 fields do not warn", async () => {
    renderWithProviders(<Demo open fields={5} />);
    await dialog();
    await new Promise((r) => setTimeout(r, 10));
    expect(warns).not.toHaveBeenCalledWith(expect.stringContaining("DLG-11"));
  });

  it("V11 DLG-08 [axe]: a scoped dialog with neither scope nor description warns; a missing Title warns", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent scoped aria-label="Named">
          <DialogHeader>Plain</DialogHeader>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    await waitFor(() => {
      expect(warns).toHaveBeenCalledWith(expect.stringContaining("DLG-08"));
      expect(warns).toHaveBeenCalledWith(
        expect.stringContaining("DialogTitle"),
      );
    });
    // Radix reports the same gap through console.error; that is the expected signal here.
    errors.mockClear();
  });

  it("DLG-11 [unit]: a table in the body warns", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add member</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <table>
              <tbody>
                <tr>
                  <td>x</td>
                </tr>
              </tbody>
            </table>
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(expect.stringContaining("Drawer")),
    );
  });

  it("G-95: a body with no focusable child is a tab stop only when it overflows", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Token created</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <p>Copy the value now.</p>
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    // jsdom has no layout: nothing overflows, so the body is not a tab stop.
    expect(
      document.querySelector("[data-slot=dialog-body]"),
    ).not.toHaveAttribute("tabindex");
  });
});

describe("accessibility", () => {
  it("V11 DLG-08 [axe]: aria-labelledby resolves to the Title, aria-modal is set once, no violations", async () => {
    const { container } = renderWithProviders(<Demo trigger open />);
    const panel = await dialog();
    expect(panel).toHaveAccessibleName("Add upstream");
    expect(panel).toHaveAttribute("aria-modal", "true");
    expect(panel).toHaveAttribute("role", "dialog");
    expect(modalCount()).toBe(1);
    expect(await axe(container)).toHaveNoViolations();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V16 CC-45 [axe]: no violations in the loading, dirty and error states", async () => {
    function Error() {
      return (
        <div role="alert">
          <b>Could not reach npmjs</b>
        </div>
      );
    }
    renderWithProviders(
      <Dialog open>
        <DialogContent loading dirty>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
            <DialogDescription>Registry, Upstreams.</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <Error />
            <label>
              URL
              <input aria-invalid="true" defaultValue="https://x" />
            </label>
          </DialogBody>
        </DialogContent>
      </Dialog>,
    );
    await dialog();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("the header close button has the Close name and tooltip, and the panel is inside the overlay root", async () => {
    renderWithProviders(<Demo open />);
    const panel = await dialog();
    expect(panel.closest("[data-overlay-root]")).not.toBeNull();
    expect(
      within(panel).getByRole("button", { name: "Close" }),
    ).toHaveAttribute("data-slot", "icon-button");
  });

  it("pseudo-locale: the open dialog has no untranslated text", async () => {
    renderWithProviders(<Demo open />, { locale: "en-XA" });
    const panel = await dialog();
    await waitFor(() =>
      expect(
        untranslatedText(panel, {
          allow: [
            "Tenant platform-team",
            "Add upstream",
            "Registry, Upstreams.",
            /^Field( \d)?$/,
            "Cancel",
            "Save upstream",
          ],
        }),
      ).toEqual([]),
    );
  });
});

// Forbidden props (contract 3): a type-only case, never called.
export function typeOnly() {
  return (
    <>
      {/* @ts-expect-error modal is not a Dialog prop: a dialog is always modal */}
      <Dialog modal={false}>x</Dialog>
      {/* @ts-expect-error density is not a DialogContent prop: dialogs are always comfortable */}
      <DialogContent density="compact" />
      {/* @ts-expect-error variant is not a DialogContent prop */}
      <DialogContent variant="danger" />
      {/* @ts-expect-error DialogContent is not asChild */}
      <DialogContent asChild />
    </>
  );
}
