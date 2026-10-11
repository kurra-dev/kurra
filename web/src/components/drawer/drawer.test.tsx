import { Component, createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import { ModalLayer, ModalLayerContent } from "@/components/overlay-stack";
import { OverlayRefusalError } from "@/components/overlay-stack";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Drawer,
  DrawerBody,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerPageLink,
  DrawerSurface,
  DrawerTitle,
  DrawerTrigger,
  useDrawer,
  type DrawerContentProps,
  type DrawerVariant,
} from "./index";

const suppress = vi.hoisted(() => vi.fn());
vi.mock("@/components/tooltip", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/components/tooltip")>()),
  suppressTooltipFocus: suppress,
}));

const WIDE = "(min-width: 1280px)";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let media: ReturnType<typeof mockMatchMedia> | null = null;
beforeEach(() => {
  resetWarnOnce();
  suppress.mockClear();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V13 [CC-45]: no console.error in any case that does not expect a throw.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  media?.restore();
  media = null;
  vi.unstubAllEnvs();
});

const wide = (on = true) => {
  media = mockMatchMedia({ [WIDE]: on });
  return media;
};

type Extra = Omit<Partial<DrawerContentProps>, "onSubmit"> & {
  variant?: DrawerVariant;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  trigger?: boolean;
  fields?: number;
  scope?: boolean;
  pageLink?: boolean;
  description?: boolean;
  footer?: boolean;
};

function Demo({
  variant,
  open,
  defaultOpen,
  onOpenChange,
  trigger = false,
  fields = 1,
  scope = true,
  pageLink = true,
  description = true,
  footer = true,
  ...content
}: Extra) {
  return (
    <Drawer
      variant={variant}
      open={open}
      defaultOpen={defaultOpen}
      onOpenChange={onOpenChange}
    >
      {trigger ? (
        <DrawerTrigger asChild>
          <Button>Open drawer</Button>
        </DrawerTrigger>
      ) : null}
      <DrawerContent {...content}>
        <DrawerHeader
          scope={scope ? <Chip>Tenant platform-team</Chip> : undefined}
        >
          <DrawerTitle>lodash-es 4.17.22</DrawerTitle>
          {description ? (
            <DrawerDescription>Compliance, Governance.</DrawerDescription>
          ) : null}
          {pageLink ? <DrawerPageLink href="/compliance/lodash-es" /> : null}
        </DrawerHeader>
        <DrawerBody>
          {Array.from({ length: fields }, (_, i) => (
            <label key={i}>
              Field {i + 1}
              <input name={`f${i}`} defaultValue={`v${i}`} />
            </label>
          ))}
        </DrawerBody>
        {footer ? (
          <DrawerFooter>
            <DrawerClose asChild>
              <Button>Cancel</Button>
            </DrawerClose>
            <Button variant="primary">Approve version</Button>
          </DrawerFooter>
        ) : null}
      </DrawerContent>
    </Drawer>
  );
}

const panel = (name = "lodash-es 4.17.22") =>
  waitFor(() => {
    const el =
      screen.queryByRole("dialog", { name }) ??
      screen.queryByRole("complementary", { name });
    if (!el) throw new Error(`no panel named ${name}`);
    return el;
  });
const scrim = () =>
  document.querySelector<HTMLElement>('[data-slot="overlay-stack-scrim"]');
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
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit]: ref reaches the panel; className and style merge; data-variant, data-size and the constant marks", async () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Demo
        open
        ref={ref}
        className="extra"
        style={{ opacity: 0.99 }}
        data-x="1"
      />,
    );
    const el = await panel();
    expect(ref.current).toBe(el);
    expect(el).toHaveClass("extra");
    expect(el.className.endsWith("extra")).toBe(true);
    expect(el.style.opacity).toBe("0.99");
    expect(el).toHaveAttribute("data-x", "1");
    expect(el).toHaveAttribute("data-slot", "drawer-content");
    expect(el).toHaveAttribute("data-variant", "modal");
    expect(el).toHaveAttribute("data-size", "md");
    expect(el).toHaveAttribute("data-side", "right");
    expect(el).toHaveAttribute("data-density", "comfortable");
    expect(el).toHaveAttribute("data-overlay-kind", "drawer");
    expect(el).toHaveClass("z-drawer");
  });

  it("V2 DRW-01 [unit]: size maps to w-drawer and max-w-drawer-sm; the scrim sits at z-scrim below the panel", async () => {
    const { rerender } = renderWithProviders(<Demo open />);
    const md = await panel();
    expect(md).toHaveClass("w-drawer");
    expect(md).not.toHaveClass("max-w-drawer-sm");
    expect(scrim()).toHaveClass("z-scrim");
    rerender(<Demo open size="sm" />);
    const sm = await panel();
    expect(sm).toHaveClass("max-w-drawer-sm");
    expect(sm).not.toHaveClass("w-drawer");
    expect(sm).toHaveAttribute("data-size", "sm");
  });

  it("V2 DRW-02 [unit]: the narrow rule is a container query on the overlay root, never a viewport breakpoint", async () => {
    renderWithProviders(<Demo open />);
    const el = await panel();
    expect(el.className).toContain("@max-[639.98px]/vp:w-full");
    expect(el.className).not.toMatch(/(^|\s)(sm|md|lg):/);
  });

  it("the trigger opens it and mirrors aria-expanded, aria-haspopup and data-state", async () => {
    const { user } = renderWithProviders(<Demo trigger />);
    const trigger = screen.getByRole("button", { name: "Open drawer" });
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    await user.click(trigger);
    await panel();
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(trigger).toHaveAttribute("data-state", "open");
  });

  it("the Title names the panel and the Description describes it; level renders the heading", async () => {
    renderWithProviders(
      <Drawer open>
        <DrawerContent scoped={false}>
          <DrawerHeader>
            <DrawerTitle level={3}>Filters</DrawerTitle>
            <DrawerDescription>Narrow the list.</DrawerDescription>
          </DrawerHeader>
          <DrawerBody>Body</DrawerBody>
        </DrawerContent>
      </Drawer>,
    );
    const el = await panel("Filters");
    expect(el).toHaveAccessibleDescription("Narrow the list.");
    expect(screen.getByRole("heading", { level: 3 })).toHaveTextContent(
      "Filters",
    );
  });

  it("the header close button is named Close and closes", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo open onOpenChange={onOpenChange} />,
    );
    await panel();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });

  it("DrawerClose closes", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo open onOpenChange={onOpenChange} />,
    );
    await panel();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });

  it("the panel is comfortable density and the body declares the vp container", async () => {
    renderWithProviders(<Demo open />, { density: "compact" });
    const el = await panel();
    expect(el).toHaveAttribute("data-density", "comfortable");
    expect(el.querySelector('[data-slot="drawer-body"]')!.className).toContain(
      "@container/vp",
    );
  });

  it("useDrawer reports open, variant and effectiveModal, and throws outside a Drawer", async () => {
    function Probe() {
      const d = useDrawer();
      return <p>{`${d.open} ${d.variant} ${d.effectiveModal}`}</p>;
    }
    renderWithProviders(
      <Drawer open variant="inspector">
        <DrawerContent scoped={false}>
          <DrawerHeader>
            <DrawerTitle>Probe</DrawerTitle>
          </DrawerHeader>
          <DrawerBody>
            <Probe />
          </DrawerBody>
        </DrawerContent>
      </Drawer>,
    );
    expect(await screen.findByText("true inspector true")).toBeInTheDocument();
    function Outside() {
      useDrawer();
      return null;
    }
    const seen: Error[] = [];
    renderWithProviders(
      <Boundary onError={(e) => seen.push(e)}>
        <Outside />
      </Boundary>,
      { providers: false },
    );
    expect(seen[0]?.message).toMatch(/within Drawer/);
    errors.mockClear();
  });

  it("DrawerSurface draws a static panel with the same skin", () => {
    renderWithProviders(
      <DrawerSurface aria-label="Filters" size="sm">
        <DrawerHeader>
          <DrawerTitle>Filters</DrawerTitle>
        </DrawerHeader>
        <DrawerBody>Body</DrawerBody>
        <DrawerFooter>
          <Button>Reset</Button>
        </DrawerFooter>
      </DrawerSurface>,
    );
    const el = screen.getByRole("dialog", { name: "Filters" });
    expect(el).toHaveClass("max-w-drawer-sm");
    expect(el).toHaveAttribute("data-density", "comfortable");
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
  });
});

describe("modal behavior", () => {
  it("V3 DRW-03 [keyboard]: the modal traps Tab, sets the page inert, and Escape restores focus to the trigger", async () => {
    const { user } = renderWithProviders(
      <>
        <main>
          <button>Page control</button>
        </main>
        <Demo trigger fields={2} />
      </>,
    );
    const trigger = screen.getByRole("button", { name: "Open drawer" });
    await user.click(trigger);
    const el = await panel();
    expect(el).toHaveAttribute("aria-modal", "true");
    expect(document.querySelector("main")!.closest("[inert]")).not.toBeNull();
    await waitFor(() => expect(screen.getByLabelText("Field 1")).toHaveFocus());
    const primary = screen.getByRole("button", { name: "Approve version" });
    primary.focus();
    await user.tab();
    expect(el.contains(document.activeElement)).toBe(true);
    // Header order: the page link, then Close; from the last control Tab wraps to the first.
    expect(document.activeElement).toBe(
      screen.getByRole("link", { name: "Open as page" }),
    );
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(primary);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
    expect(document.querySelector("main")!.closest("[inert]")).toBeNull();
  });

  it("initialFocus: first field by default, primary, cancel or a ref; onOpenAutoFocus can prevent it", async () => {
    const { unmount } = renderWithProviders(<Demo open />);
    await waitFor(() => expect(screen.getByLabelText("Field 1")).toHaveFocus());
    unmount();
    const primary = renderWithProviders(<Demo open initialFocus="primary" />);
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Approve version" }),
      ).toHaveFocus(),
    );
    primary.unmount();
    const cancel = renderWithProviders(<Demo open initialFocus="cancel" />);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus(),
    );
    cancel.unmount();
    const target = createRef<HTMLElement>();
    function Ref() {
      return (
        <Drawer open>
          <DrawerContent scoped={false} initialFocus={target}>
            <DrawerHeader>
              <DrawerTitle>Ref</DrawerTitle>
            </DrawerHeader>
            <DrawerBody>
              <button ref={target as never}>Target</button>
              <input aria-label="Other" />
            </DrawerBody>
          </DrawerContent>
        </Drawer>
      );
    }
    const ref = renderWithProviders(<Ref />);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Target" })).toHaveFocus(),
    );
    ref.unmount();
    const own = vi.fn((event: Event) => event.preventDefault());
    renderWithProviders(<Demo open onOpenAutoFocus={own} />);
    await panel();
    expect(own).toHaveBeenCalled();
    expect(screen.getByLabelText("Field 1")).not.toHaveFocus();
  });

  it("closing calls suppressTooltipFocus; a consumer onCloseAutoFocus that prevents default skips the suppression", async () => {
    const { user, rerender } = renderWithProviders(<Demo open trigger />);
    await panel();
    await user.keyboard("{Escape}");
    rerender(<Demo open={false} trigger />);
    await waitFor(() => expect(suppress).toHaveBeenCalled());
    suppress.mockClear();
    const own = vi.fn((event: Event) => event.preventDefault());
    rerender(<Demo open trigger onCloseAutoFocus={own} />);
    await panel();
    rerender(<Demo open={false} trigger onCloseAutoFocus={own} />);
    await waitFor(() => expect(own).toHaveBeenCalled());
    expect(suppress).not.toHaveBeenCalled();
  });
});

describe("inspector", () => {
  function Rows({ variant = "inspector" }: { variant?: DrawerVariant }) {
    const [selected, setSelected] = useState<string | null>(null);
    return (
      <>
        <main>
          {["lodash-es", "react"].map((name) => (
            <button key={name} onClick={() => setSelected(name)}>
              Row {name}
            </button>
          ))}
        </main>
        <Drawer
          variant={variant}
          open={selected !== null}
          onOpenChange={(o) => !o && setSelected(null)}
        >
          <DrawerContent scoped={false}>
            <DrawerHeader>
              <DrawerTitle>{selected ?? "none"}</DrawerTitle>
            </DrawerHeader>
            <DrawerBody>
              <p>Advisory evidence</p>
            </DrawerBody>
          </DrawerContent>
        </Drawer>
      </>
    );
  }

  it("V4 DRW-08 [keyboard]: at 1280 the inspector is a complementary landmark with no scrim, no aria-modal and an interactive page; focus enters and returns to the row", async () => {
    wide();
    const { user } = renderWithProviders(<Rows />);
    const row = screen.getByRole("button", { name: "Row lodash-es" });
    await user.click(row);
    const el = await screen.findByRole("complementary", { name: "lodash-es" });
    expect(el).not.toHaveAttribute("aria-modal");
    expect(el).toHaveAttribute("data-variant", "inspector");
    expect(el).toHaveAttribute("data-overlay-kind", "drawer-inspector");
    expect(scrim()).toBeNull();
    expect(modalCount()).toBe(0);
    expect(document.querySelector("main")!.closest("[inert]")).toBeNull();
    expect(document.documentElement.style.overflow).not.toBe("hidden");
    await waitFor(() => expect(el.contains(document.activeElement)).toBe(true));
    // The list stays interactive: another row replaces the subject without closing.
    await user.click(screen.getByRole("button", { name: "Row react" }));
    expect(
      await screen.findByRole("complementary", { name: "react" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Row react" })).toHaveFocus(),
    );
  });

  it("V4 DRW-08 [keyboard]: Tab is not trapped inside the inspector", async () => {
    wide();
    const { user } = renderWithProviders(
      <>
        <Rows />
        <button>After</button>
      </>,
    );
    await user.click(screen.getByRole("button", { name: "Row lodash-es" }));
    const el = await screen.findByRole("complementary");
    await waitFor(() => expect(el.contains(document.activeElement)).toBe(true));
    await user.tab();
    expect(el.contains(document.activeElement)).toBe(false);
  });

  it("V4 DRW-08 [keyboard]: below 1280 the inspector renders modal", async () => {
    wide(false);
    const { user } = renderWithProviders(<Rows />);
    await user.click(screen.getByRole("button", { name: "Row lodash-es" }));
    const el = await screen.findByRole("dialog", { name: "lodash-es" });
    expect(el).toHaveAttribute("aria-modal", "true");
    expect(el).toHaveAttribute("data-variant", "modal");
    expect(scrim()).not.toBeNull();
    expect(document.querySelector("main")!.closest("[inert]")).not.toBeNull();
  });

  it("V4 DRW-08 [unit]: crossing 1280 while open re-registers and keeps focus inside the drawer", async () => {
    const m = wide();
    const { user } = renderWithProviders(<Rows />);
    const row = screen.getByRole("button", { name: "Row lodash-es" });
    await user.click(row);
    await screen.findByRole("complementary");
    m.set(WIDE, false);
    const el = await screen.findByRole("dialog", { name: "lodash-es" });
    expect(el).toHaveAttribute("aria-modal", "true");
    await waitFor(() => expect(el.contains(document.activeElement)).toBe(true));
    expect(scrim()).not.toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(row).toHaveFocus());
  });

  it("DRW-09 [unit]: an outside press does not dismiss the inspector; Esc and the header close do", async () => {
    wide();
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <>
        <button>Outside</button>
        <Demo
          variant="inspector"
          open
          onOpenChange={onOpenChange}
          scope={false}
        />
      </>,
    );
    await screen.findByRole("complementary");
    await user.click(screen.getByRole("button", { name: "Outside" }));
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });

  describe("dismissOnOutsidePress", () => {
    it("a press on the page closes it; a press inside does not; Escape and the header close still do", async () => {
      wide();
      const onOpenChange = vi.fn();
      const { user } = renderWithProviders(
        <>
          <p>Page text</p>
          <Demo
            variant="inspector"
            open
            dismissOnOutsidePress
            onOpenChange={onOpenChange}
            scope={false}
          />
        </>,
      );
      const el = await screen.findByRole("complementary");
      await user.click(el);
      await user.click(screen.getByText("Compliance, Governance."));
      expect(onOpenChange).not.toHaveBeenCalled();
      await user.click(screen.getByText("Page text"));
      expect(onOpenChange).toHaveBeenCalledTimes(1);
      expect(onOpenChange).toHaveBeenLastCalledWith(false);
      onOpenChange.mockClear();
      await user.keyboard("{Escape}");
      expect(onOpenChange).toHaveBeenLastCalledWith(false);
      onOpenChange.mockClear();
      await user.click(screen.getByRole("button", { name: "Close" }));
      expect(onOpenChange).toHaveBeenLastCalledWith(false);
    });

    it("a press on a link does not close it, so a row link can switch the subject", async () => {
      wide();
      const onOpenChange = vi.fn();
      const { user } = renderWithProviders(
        <>
          <a href="#other" onClick={(event) => event.preventDefault()}>
            Other row
          </a>
          <Demo
            variant="inspector"
            open
            dismissOnOutsidePress
            onOpenChange={onOpenChange}
            scope={false}
          />
        </>,
      );
      await screen.findByRole("complementary");
      await user.click(screen.getByRole("link", { name: "Other row" }));
      expect(onOpenChange).not.toHaveBeenCalled();
    });

    it("a press inside a dialog opened over it is not outside", async () => {
      wide();
      const onOpenChange = vi.fn();
      const { user } = renderWithProviders(
        <>
          <Demo
            variant="inspector"
            open
            dismissOnOutsidePress
            onOpenChange={onOpenChange}
            scope={false}
          />
          <Dialog open>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Delete</DialogTitle>
              </DialogHeader>
              <DialogBody>Dialog body</DialogBody>
            </DialogContent>
          </Dialog>
        </>,
      );
      await screen.findByRole("dialog", { name: "Delete" });
      await user.click(screen.getByText("Dialog body"));
      await user.click(screen.getByRole("heading", { name: "Delete" }));
      expect(onOpenChange).not.toHaveBeenCalled();
    });

    it("a dirty or non-dismissible drawer stays open", async () => {
      wide();
      const onOpenChange = vi.fn();
      const { user } = renderWithProviders(
        <>
          <p>Page text</p>
          <Demo
            variant="inspector"
            open
            dirty
            dismissOnOutsidePress
            onOpenChange={onOpenChange}
            scope={false}
          />
        </>,
      );
      await screen.findByRole("complementary");
      await user.click(screen.getByText("Page text"));
      expect(onOpenChange).not.toHaveBeenCalled();
    });

    it("is off by default", async () => {
      wide();
      const onOpenChange = vi.fn();
      const { user } = renderWithProviders(
        <>
          <p>Page text</p>
          <Demo
            variant="inspector"
            open
            onOpenChange={onOpenChange}
            scope={false}
          />
        </>,
      );
      await screen.findByRole("complementary");
      await user.click(screen.getByText("Page text"));
      expect(onOpenChange).not.toHaveBeenCalled();
    });
  });

  it("a dialog opened over the inspector makes the panel inert; the inspector still closes with the page", async () => {
    wide();
    const { rerender } = renderWithProviders(
      <>
        <Demo variant="inspector" open scope={false} />
        <Dialog open={false}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Delete</DialogTitle>
            </DialogHeader>
            <DialogBody>Body</DialogBody>
          </DialogContent>
        </Dialog>
      </>,
    );
    const el = await screen.findByRole("complementary");
    expect(el).not.toHaveAttribute("inert");
    rerender(
      <>
        <Demo variant="inspector" open scope={false} />
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Delete</DialogTitle>
            </DialogHeader>
            <DialogBody>Body</DialogBody>
          </DialogContent>
        </Dialog>
      </>,
    );
    await screen.findByRole("dialog", { name: "Delete" });
    await waitFor(() => expect(el).toHaveAttribute("inert"));
  });

  it("the inspector warns for size sm (Filters is modal)", async () => {
    wide();
    renderWithProviders(
      <Demo variant="inspector" size="sm" open scope={false} />,
    );
    await screen.findByRole("complementary");
    await waitFor(() =>
      expect(warns.mock.calls.flat().join(" ")).toMatch(/inspector drawer/),
    );
  });
});

describe("dismissal", () => {
  it("V5 DRW-09 [keyboard][unit]: Escape closes; dismissible=false ignores it; dirty still closes", async () => {
    const run = async (props: Partial<DrawerContentProps>) => {
      const onOpenChange = vi.fn();
      const user = userEvent.setup();
      const { unmount } = renderWithProviders(
        <Demo open onOpenChange={onOpenChange} {...props} />,
      );
      await panel();
      await user.keyboard("{Escape}");
      await new Promise((r) => setTimeout(r, 20));
      unmount();
      return onOpenChange;
    };
    expect(await run({})).toHaveBeenCalledWith(false);
    expect(await run({ dirty: true })).toHaveBeenCalledWith(false);
    expect(await run({ dismissible: false })).not.toHaveBeenCalled();
  });

  it("V5 DRW-09 [unit]: a consumer onEscapeKeyDown can veto the close", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo
        open
        onOpenChange={onOpenChange}
        onEscapeKeyDown={(event) => event.preventDefault()}
      />,
    );
    await panel();
    await user.keyboard("{Escape}");
    await new Promise((r) => setTimeout(r, 20));
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V6 DRW-09 [unit]: a scrim press closes a clean drawer and is ignored when dirty or not dismissible; the close button always works", async () => {
    const run = async (
      props: Partial<DrawerContentProps>,
      act: (user: ReturnType<typeof userEvent.setup>) => Promise<void>,
    ) => {
      const onOpenChange = vi.fn();
      const user = userEvent.setup({ pointerEventsCheck: 0 });
      const { unmount } = renderWithProviders(
        <Demo open onOpenChange={onOpenChange} {...props} />,
      );
      await panel();
      await act(user);
      await new Promise((r) => setTimeout(r, 20));
      unmount();
      return onOpenChange;
    };
    const press = (user: ReturnType<typeof userEvent.setup>) =>
      user.click(scrim()!);
    expect(await run({}, press)).toHaveBeenCalledWith(false);
    expect(await run({ dirty: true }, press)).not.toHaveBeenCalled();
    expect(await run({ dismissible: false }, press)).not.toHaveBeenCalled();
    expect(
      await run({ dirty: true }, (user) =>
        user.click(screen.getByRole("button", { name: "Close" })),
      ),
    ).toHaveBeenCalledWith(false);
  });

  it("V7 DRW-05 [unit]: loading sets aria-busy and data-loading; a failed submit leaves the values", async () => {
    function App() {
      const [loading, setLoading] = useState(false);
      return (
        <Drawer open>
          <DrawerContent loading={loading} scoped={false}>
            <DrawerHeader>
              <DrawerTitle>Edit upstream</DrawerTitle>
            </DrawerHeader>
            <DrawerBody>
              <label>
                Name
                <input defaultValue="npmjs" />
              </label>
            </DrawerBody>
            <DrawerFooter>
              <Button
                variant="primary"
                onClick={async () => {
                  setLoading(true);
                  await Promise.resolve();
                  setLoading(false);
                }}
              >
                Save upstream
              </Button>
            </DrawerFooter>
          </DrawerContent>
        </Drawer>
      );
    }
    const { user } = renderWithProviders(<App />);
    const input = (await screen.findByLabelText("Name")) as HTMLInputElement;
    await user.clear(input);
    await user.type(input, "typed");
    await user.click(screen.getByRole("button", { name: "Save upstream" }));
    await waitFor(() =>
      expect(screen.getByRole("dialog")).not.toHaveAttribute("aria-busy"),
    );
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe(
      "typed",
    );
  });

  it("loading mirrors data-loading and aria-busy", async () => {
    renderWithProviders(<Demo open loading />);
    const el = await panel();
    expect(el).toHaveAttribute("data-loading");
    expect(el).toHaveAttribute("aria-busy", "true");
  });
});

describe("nesting", () => {
  it("V8 DRW-04 [unit][keyboard]: a drawer from a dialog is refused (OVS-05), one aria-modal stays, dev throws", async () => {
    const seen: Error[] = [];
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Add member</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <button onClick={() => setSecond(true)}>Open drawer</button>
              <Boundary onError={(e) => seen.push(e)}>
                <Drawer
                  open={second}
                  onOpenChange={(o) => {
                    calls.push(o);
                    setSecond(o);
                  }}
                >
                  <DrawerContent scoped={false}>
                    <DrawerHeader>
                      <DrawerTitle>Roles</DrawerTitle>
                    </DrawerHeader>
                  </DrawerContent>
                </Drawer>
              </Boundary>
            </DialogBody>
          </DialogContent>
        </Dialog>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Open drawer" }),
    );
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]).toBeInstanceOf(OverlayRefusalError);
    expect(seen[0]?.message).toMatch(/OVS-05/);
    expect(calls).toEqual([false]);
    expect(modalCount()).toBe(1);
    expect(screen.queryByRole("dialog", { name: "Roles" })).toBeNull();
    errors.mockClear();
  });

  it("V8 DRW-04 [unit]: a drawer from a drawer is refused; production calls onOpenChange(false) once", async () => {
    vi.stubEnv("DEV", false);
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Drawer open>
          <DrawerContent scoped={false}>
            <DrawerHeader>
              <DrawerTitle>First</DrawerTitle>
            </DrawerHeader>
            <DrawerBody>
              <button onClick={() => setSecond(true)}>Open second</button>
              <Drawer
                open={second}
                onOpenChange={(o) => {
                  calls.push(o);
                  setSecond(o);
                }}
              >
                <DrawerContent scoped={false}>
                  <DrawerHeader>
                    <DrawerTitle>Second</DrawerTitle>
                  </DrawerHeader>
                </DrawerContent>
              </Drawer>
            </DrawerBody>
          </DrawerContent>
        </Drawer>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Open second" }),
    );
    await waitFor(() => expect(calls).toEqual([false]));
    expect(modalCount()).toBe(1);
  });

  it("V8 DRW-04 [unit]: a confirm dialog may open over a drawer; one aria-modal is exposed and the drawer is covered", async () => {
    function App() {
      const [confirm, setConfirm] = useState(false);
      return (
        <Drawer open>
          <DrawerContent scoped={false}>
            <DrawerHeader>
              <DrawerTitle>lodash-es 4.17.22</DrawerTitle>
            </DrawerHeader>
            <DrawerBody>
              <button onClick={() => setConfirm(true)}>Delete version</button>
              <ModalLayer
                kind="confirm"
                open={confirm}
                onOpenChange={setConfirm}
              >
                <ModalLayerContent aria-label="Delete lodash-es 4.17.22?">
                  Confirm
                </ModalLayerContent>
              </ModalLayer>
            </DrawerBody>
          </DrawerContent>
        </Drawer>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Delete version" }),
    );
    await screen.findByRole("alertdialog");
    expect(modalCount()).toBe(1);
    expect(
      document.querySelector('[data-slot="drawer-content"]'),
    ).toHaveAttribute("inert");
  });
});

describe("content rules", () => {
  it("V9 DRW-07 [unit]: a scoped drawer with no scope warns; a scope renders the chip and the page link is named Open as page", async () => {
    const { unmount } = renderWithProviders(<Demo open scope={false} />);
    await panel();
    await waitFor(() =>
      expect(warns.mock.calls.flat().join(" ")).toMatch(/scope/),
    );
    unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(<Demo open />);
    const el = await panel();
    expect(screen.getByText("Tenant platform-team")).toBeInTheDocument();
    expect(el.querySelector('[data-slot="drawer-scope"]')).not.toBeNull();
    const link = screen.getByRole("link", { name: "Open as page" });
    expect(link).toHaveAttribute("href", "/compliance/lodash-es");
    await new Promise((r) => setTimeout(r, 20));
    expect(warns.mock.calls.flat().join(" ")).not.toMatch(/scope/);
  });

  it("V9 DRW-07 [unit]: scoped=false silences the warning; the page link takes asChild for a router link and a custom label through messages", async () => {
    renderWithProviders(
      <Drawer open>
        <DrawerContent scoped={false} messages={{ openAsPageLabel: "Ouvrir" }}>
          <DrawerHeader>
            <DrawerTitle>Roles</DrawerTitle>
            <DrawerPageLink asChild>
              <a href="/router/roles">Open roles as a page</a>
            </DrawerPageLink>
            <DrawerPageLink href="/x" />
          </DrawerHeader>
        </DrawerContent>
      </Drawer>,
    );
    await panel("Roles");
    expect(
      screen.getByRole("link", { name: "Open roles as a page" }),
    ).toHaveAttribute("href", "/router/roles");
    expect(screen.getByRole("link", { name: "Ouvrir" })).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 20));
    expect(warns.mock.calls.flat().join(" ")).not.toMatch(/Tenant|scope/);
  });

  it("V10 DRW-06 [keyboard]: footer order is secondary then primary; a primary that is not last, or two primaries, warns", async () => {
    const { unmount } = renderWithProviders(<Demo open />);
    await panel();
    const buttons = screen
      .getAllByRole("button")
      .filter((b) => b.closest('[data-slot="drawer-footer"]'));
    expect(buttons.map((b) => b.textContent)).toEqual([
      "Cancel",
      "Approve version",
    ]);
    await new Promise((r) => setTimeout(r, 20));
    expect(warns.mock.calls.flat().join(" ")).not.toMatch(/primary action/);
    unmount();
    renderWithProviders(
      <Drawer open>
        <DrawerContent scoped={false}>
          <DrawerHeader>
            <DrawerTitle>Two</DrawerTitle>
          </DrawerHeader>
          <DrawerFooter>
            <Button variant="primary">One</Button>
            <Button variant="primary">Two</Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>,
    );
    await panel("Two");
    await waitFor(() =>
      expect(warns.mock.calls.flat().join(" ")).toMatch(/primary action/),
    );
  });

  it("V12 DRW-10 [unit]: more than 5 editable fields warns; 5 does not", async () => {
    const { unmount } = renderWithProviders(<Demo open fields={5} />);
    await panel();
    await new Promise((r) => setTimeout(r, 20));
    expect(warns.mock.calls.flat().join(" ")).not.toMatch(/at most 5/);
    unmount();
    renderWithProviders(<Demo open fields={6} />);
    await panel();
    await waitFor(() =>
      expect(warns.mock.calls.flat().join(" ")).toMatch(/at most 5/),
    );
  });

  it("a Drawer without a Title warns", async () => {
    renderWithProviders(
      <Drawer open>
        <DrawerContent scoped={false} aria-label="Untitled">
          <DrawerBody>Body</DrawerBody>
        </DrawerContent>
      </Drawer>,
    );
    await screen.findByRole("dialog", { name: "Untitled" });
    await waitFor(() =>
      expect(warns.mock.calls.flat().join(" ")).toMatch(/DrawerTitle/),
    );
  });
});

describe("accessibility and parity", () => {
  it("V11 part 12 [axe]: the modal is a named dialog and the inspector a named complementary landmark, with no violations", async () => {
    const modal = renderWithProviders(<Demo open />);
    const dialogEl = await panel();
    expect(dialogEl).toHaveAttribute("role", "dialog");
    expect(await axe(dialogEl)).toHaveNoViolations();
    modal.unmount();
    wide();
    renderWithProviders(<Demo open variant="inspector" />);
    const landmark = await screen.findByRole("complementary", {
      name: "lodash-es 4.17.22",
    });
    expect(await axe(landmark)).toHaveNoViolations();
  });

  it("the inspector accepts an aria-label different from the Title", async () => {
    wide();
    renderWithProviders(
      <Demo open variant="inspector" aria-label="Advisory evidence" />,
    );
    expect(
      await screen.findByRole("complementary", { name: "Advisory evidence" }),
    ).toBeInTheDocument();
  });

  it("V13 CC-22 [unit]: controlled open never fires onOpenChange on a prop change (CC-23)", async () => {
    const onOpenChange = vi.fn();
    const { rerender } = renderWithProviders(
      <Demo open={false} onOpenChange={onOpenChange} />,
    );
    rerender(<Demo open onOpenChange={onOpenChange} />);
    await panel();
    rerender(<Demo open={false} onOpenChange={onOpenChange} />);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V13 CC-22 [unit]: uncontrolled open (defaultOpen, trigger, Escape) matches the controlled one", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Demo defaultOpen trigger onOpenChange={onOpenChange} />,
    );
    await panel();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    await user.click(screen.getByRole("button", { name: "Open drawer" }));
    await panel();
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
  });

  it("V13 CC-36 [unit]: messages override the close label; the defaults are exported", async () => {
    renderWithProviders(<Demo open messages={{ closeLabel: "Fermer" }} />);
    await panel();
    expect(screen.getByRole("button", { name: "Fermer" })).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Open as page" }),
    ).toBeInTheDocument();
  });

  it("pseudo-locale: the open drawer has no untranslated text", async () => {
    renderWithProviders(<Demo open />, { locale: "en-XA" });
    const el = await panel();
    await waitFor(() =>
      expect(
        untranslatedText(el, {
          allow: [
            "Tenant platform-team",
            "lodash-es 4.17.22",
            "Compliance, Governance.",
            /^Field( \d)?$/,
            "Cancel",
            "Approve version",
          ],
        }),
      ).toEqual([]),
    );
  });

  it("forwards native handlers: onPointerDownOutside and onInteractOutside run before the guard", async () => {
    const outside = vi.fn();
    const interact = vi.fn();
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderWithProviders(
      <Demo
        open
        dirty
        onPointerDownOutside={outside}
        onInteractOutside={interact}
      />,
    );
    await panel();
    await user.click(scrim()!);
    expect(outside).toHaveBeenCalled();
    expect(interact).toHaveBeenCalled();
    act(() => undefined);
  });
});
