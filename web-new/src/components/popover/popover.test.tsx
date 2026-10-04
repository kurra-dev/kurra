import { Component, createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  configure,
  screen,
  waitFor,
} from "@testing-library/react";
import type userEvent from "@testing-library/user-event";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Button } from "../button";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";
import { resetFocusGate } from "../tooltip/focus-gate";
import {
  Popover,
  PopoverBody,
  PopoverClose,
  PopoverContent,
  PopoverDescription,
  PopoverFooter,
  PopoverTitle,
  PopoverTrigger,
  popoverContentVariants,
  usePopover,
  type PopoverBodyProps,
  type PopoverContentProps,
  type PopoverProps,
} from "./index";

// Radix portals and axe are slow under a loaded full run.
vi.setConfig({ testTimeout: 15000 });
configure({ asyncUtilTimeout: 5000 });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  resetFocusGate();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  cleanup();
  // The overlay-stack's deferred focus restore (setTimeout 0) fires inside this test.
  await new Promise((resolve) => setTimeout(resolve, 10));
  // V3 [CC-45]: nothing is logged as an error.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
  document.documentElement.removeAttribute("style");
});

type User = ReturnType<typeof userEvent.setup>;

// ---- fixtures ---------------------------------------------------------------

type FixtureProps = PopoverProps & {
  content?: Partial<PopoverContentProps>;
  body?: PopoverBodyProps;
  items?: number;
  title?: boolean;
  description?: boolean;
  close?: boolean;
  footer?: boolean;
  extra?: ReactNode;
  trigger?: ReactNode;
};

function Fixture({
  content,
  body,
  items = 3,
  title = true,
  description = false,
  close = false,
  footer = false,
  extra,
  trigger,
  ...root
}: FixtureProps) {
  return (
    <>
      <button type="button">Before</button>
      <Popover {...root}>
        <PopoverTrigger asChild>
          {trigger ?? <button type="button">Scopes</button>}
        </PopoverTrigger>
        <PopoverContent {...content}>
          {close ? <PopoverClose /> : null}
          {title ? <PopoverTitle>Scopes on ci-deploy</PopoverTitle> : null}
          {description ? (
            <PopoverDescription>Read-only list</PopoverDescription>
          ) : null}
          <PopoverBody {...body}>
            {Array.from({ length: items }, (_, i) => (
              <button key={i} type="button">{`Item ${i + 1}`}</button>
            ))}
            {extra}
          </PopoverBody>
          {footer ? (
            <PopoverFooter>
              <a href="#upstreams">View upstreams</a>
            </PopoverFooter>
          ) : null}
        </PopoverContent>
      </Popover>
      <button type="button">After</button>
    </>
  );
}

const trigger = () => screen.getByRole("button", { name: "Scopes" });
const surface = () =>
  document.querySelector<HTMLElement>('[data-slot="popover-content"]');

async function waitOpen() {
  await waitFor(() => expect(surface()).not.toBeNull());
  await waitFor(() => expect(surface()?.style.visibility).toBe(""));
}
const closed = () => waitFor(() => expect(surface()).toBeNull());
const tick = () =>
  act(() => new Promise<void>((resolve) => setTimeout(resolve, 20)));
async function open(user: User) {
  await user.click(trigger());
  await waitOpen();
}

// ---- V1, V2: escape hatches --------------------------------------------------

describe("escape hatches", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit]: ref reaches the content div, className is last, style merges, data-variant is set", async () => {
    const ref = createRef<HTMLDivElement>();
    const { user } = renderWithProviders(
      <Fixture
        content={{
          ref,
          className: "min-w-64",
          style: { color: "red" },
          ...{ "data-extra": "x" },
        }}
      />,
    );
    await open(user);
    expect(ref.current).toBe(surface());
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(surface()?.className).toContain("min-w-64");
    expect(surface()?.className).not.toContain("min-w-(--popover-min)");
    expect(surface()?.className.split(" ").pop()).toBe("min-w-64");
    expect(surface()?.style.color).toBe("red");
    expect(surface()).toHaveAttribute("data-variant", "content");
    expect(surface()).toHaveAttribute("data-extra", "x");
    expect(surface()).toHaveAttribute("data-slot", "popover-content");
  });

  it("V1 CC-20 [unit]: variant form is mirrored as data-variant", async () => {
    const { user } = renderWithProviders(
      <Fixture content={{ variant: "form" }} close />,
    );
    await open(user);
    expect(surface()).toHaveAttribute("data-variant", "form");
  });

  it("V1 [unit]: every part carries its data-slot and the body is the scroller", async () => {
    const { user } = renderWithProviders(<Fixture close description footer />);
    await open(user);
    for (const slot of [
      "popover-trigger",
      "popover-content",
      "popover-close",
      "popover-title",
      "popover-description",
      "popover-body",
      "popover-footer",
    ]) {
      expect(document.querySelector(`[data-slot="${slot}"]`)).not.toBeNull();
    }
    expect(
      document.querySelector('[data-slot="popover-body"]')?.className,
    ).toContain("overflow-y-auto");
  });

  it("V1 [unit]: the class list is the exported variants (states file draws the same surface)", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    for (const cls of popoverContentVariants().split(" ")) {
      expect(surface()?.className).toContain(cls);
    }
  });

  it("V2 CC-36 [unit]: messages.closeLabel overrides the close name; default is Close", async () => {
    const { user, unmount } = renderWithProviders(<Fixture close />);
    await open(user);
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
    unmount();
    const second = renderWithProviders(
      <Fixture close content={{ messages: { closeLabel: "Dismiss" } }} />,
    );
    await open(second.user);
    expect(screen.getByRole("button", { name: "Dismiss" })).toBeInTheDocument();
  });

  it("V2 CC-36 [unit]: messages.retryLabel overrides Retry", async () => {
    const { user } = renderWithProviders(
      <Fixture
        content={{ messages: { retryLabel: "Try again" } }}
        body={{
          status: "error",
          error: { message: "Could not load", onRetry: () => {} },
        }}
      />,
    );
    await open(user);
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("pseudo-locale: the close name and the retry button have no untranslated text", async () => {
    const { user } = renderWithProviders(
      <Fixture
        close
        body={{
          status: "error",
          error: { message: "Could not load", onRetry: () => {} },
        }}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("button", { name: "Scopes" });
    await open(user);
    await waitFor(() =>
      expect(
        untranslatedText(surface()!, {
          allow: ["Scopes on ci-deploy", "Could not load"],
        }),
      ).toEqual([]),
    );
  });
});

// ---- V4: state ---------------------------------------------------------------

function Controlled({ log }: { log: boolean[] }) {
  const [openState, setOpen] = useState(false);
  return (
    <Fixture
      open={openState}
      onOpenChange={(next) => {
        log.push(next);
        setOpen(next);
      }}
    />
  );
}

describe("state", () => {
  it("V4 CC-22 [unit]: controlled and uncontrolled behave the same; aria-expanded and aria-controls flip", async () => {
    const uncontrolled: boolean[] = [];
    const a = renderWithProviders(
      <Fixture onOpenChange={(next) => uncontrolled.push(next)} />,
    );
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    await open(a.user);
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
    expect(trigger().getAttribute("aria-controls")).toBe(surface()?.id);
    await a.user.click(trigger());
    await closed();
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    a.unmount();

    const controlled: boolean[] = [];
    const b = renderWithProviders(<Controlled log={controlled} />);
    await open(b.user);
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
    await b.user.click(trigger());
    await closed();
    expect(uncontrolled).toEqual([true, false]);
    expect(controlled).toEqual(uncontrolled);
  });

  it("V4 CC-23 [unit]: onOpenChange does not fire on a prop change", async () => {
    const onOpenChange = vi.fn();
    const { rerender } = renderWithProviders(
      <Fixture open={false} onOpenChange={onOpenChange} />,
    );
    rerender(<Fixture open onOpenChange={onOpenChange} />);
    await waitOpen();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V4 [unit]: defaultOpen opens at mount; usePopover reports open and the title id", async () => {
    function Probe() {
      const { open: isOpen, titleId } = usePopover();
      return <output>{`${isOpen}:${titleId ? "titled" : "none"}`}</output>;
    }
    renderWithProviders(
      <Popover defaultOpen>
        <PopoverTrigger asChild>
          <button type="button">Scopes</button>
        </PopoverTrigger>
        <PopoverContent>
          <Probe />
          <PopoverTitle>Scopes on ci-deploy</PopoverTitle>
          <PopoverBody>Body</PopoverBody>
        </PopoverContent>
      </Popover>,
    );
    await waitOpen();
    await waitFor(() =>
      expect(screen.getByText(/^true:/)).toHaveTextContent("true:titled"),
    );
  });
});

// ---- V5: unavailable trigger -------------------------------------------------

describe("unavailable trigger", () => {
  it("V5 CC-27 POP-07 [unit]: a trigger child that prevents the click does not open; it stays focusable", async () => {
    const { user } = renderWithProviders(
      <Fixture
        trigger={
          <button
            type="button"
            aria-disabled="true"
            onClick={(event) => event.preventDefault()}
          >
            Scopes
          </button>
        }
      />,
    );
    await user.click(trigger());
    await tick();
    expect(surface()).toBeNull();
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    trigger().focus();
    expect(trigger()).toHaveFocus();
    await user.keyboard("{Enter}");
    await tick();
    expect(surface()).toBeNull();
  });
});

// ---- V6: name and axe --------------------------------------------------------

describe("accessible name", () => {
  it("V6 POP-02 [axe]: role dialog, no aria-modal, named by the title; trigger has aria-haspopup dialog", async () => {
    const { user } = renderWithProviders(<Fixture description />);
    await open(user);
    const dialog = screen.getByRole("dialog", { name: "Scopes on ci-deploy" });
    expect(dialog).toBe(surface());
    expect(dialog).not.toHaveAttribute("aria-modal");
    expect(dialog.getAttribute("aria-labelledby")).toBe(
      document.querySelector('[data-slot="popover-title"]')?.id,
    );
    expect(dialog.getAttribute("aria-describedby")).toBe(
      document.querySelector('[data-slot="popover-description"]')?.id,
    );
    expect(trigger()).toHaveAttribute("aria-haspopup", "dialog");
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V6 POP-02 [axe]: aria-label and an explicit aria-labelledby win over the title", async () => {
    const a = renderWithProviders(
      <Fixture title={false} content={{ "aria-label": "All scopes" }} />,
    );
    await open(a.user);
    expect(screen.getByRole("dialog", { name: "All scopes" })).toBe(surface());
    expect(await axe(document.body)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(
      <>
        <h2 id="scopes-title">Ecosystems in scope</h2>
        <Fixture content={{ "aria-labelledby": "scopes-title" }} />
      </>,
    );
    await open(b.user);
    expect(screen.getByRole("dialog", { name: "Ecosystems in scope" })).toBe(
      surface(),
    );
  });

  it("V6 POP-02 [unit]: a title level and asChild are honoured", async () => {
    const { user } = renderWithProviders(
      <Popover>
        <PopoverTrigger asChild>
          <button type="button">Scopes</button>
        </PopoverTrigger>
        <PopoverContent>
          <PopoverTitle level={5}>Level five</PopoverTitle>
          <PopoverTitle asChild>
            <h4>Inherited from Organization</h4>
          </PopoverTitle>
          <PopoverBody>Body</PopoverBody>
        </PopoverContent>
      </Popover>,
    );
    await open(user);
    expect(
      screen.getByRole("heading", { level: 5, name: "Level five" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", {
        level: 4,
        name: "Inherited from Organization",
      }),
    ).toHaveAttribute("data-slot", "popover-title");
  });

  it("V6 POP-02 [unit]: a dev warning fires once when no name resolves", async () => {
    const { user } = renderWithProviders(<Fixture title={false} />);
    await open(user);
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(
        expect.stringContaining("needs a name"),
      ),
    );
    expect(
      warns.mock.calls.filter((c: unknown[]) =>
        String(c[0]).includes("needs a name"),
      ),
    ).toHaveLength(1);
  });

  it("V6 [unit]: a named popover does not warn about its name", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    await tick();
    await tick();
    expect(
      warns.mock.calls.some((c: unknown[]) =>
        String(c[0]).includes("needs a name"),
      ),
    ).toBe(false);
  });
});

// ---- V7: nesting -------------------------------------------------------------

class Boundary extends Component<
  { children: ReactNode; onError: (error: Error) => void },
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

describe("nesting", () => {
  it("V7 POP-01 [unit][keyboard]: a popover opened from inside popover content is refused in dev with a message naming both", async () => {
    const caught: Error[] = [];
    const { user } = renderWithProviders(
      <Fixture
        extra={
          <Boundary onError={(error) => caught.push(error)}>
            <Popover>
              <PopoverTrigger asChild>
                <button type="button">Nested</button>
              </PopoverTrigger>
              <PopoverContent aria-label="Nested">
                <PopoverBody>Nested body</PopoverBody>
              </PopoverContent>
            </Popover>
          </Boundary>
        }
      />,
    );
    await open(user);
    await user.click(screen.getByRole("button", { name: "Nested" }));
    await waitFor(() => expect(caught).toHaveLength(1));
    errors.mockClear();
    expect(caught[0]?.message).toMatch(/a popover cannot open from a popover/);
  });

  it("V7 POP-01 [unit]: Radix modal stays false, so the page behind stays interactive", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    expect(document.body.style.pointerEvents).not.toBe("none");
    expect(document.body.getAttribute("data-scroll-locked")).toBeNull();
    expect(
      document.querySelector("[data-aria-hidden], [aria-hidden='true']"),
    ).toBeNull();
    await user.click(screen.getByRole("button", { name: "After" }));
    await closed();
  });
});

// ---- V8: keyboard ------------------------------------------------------------

describe("keyboard", () => {
  it("V8 POP-03 [keyboard]: Enter and Space open; focus enters the popover", async () => {
    for (const key of ["{Enter}", " "]) {
      const { user, unmount } = renderWithProviders(<Fixture />);
      trigger().focus();
      await user.keyboard(key);
      await waitOpen();
      await waitFor(() =>
        expect(surface()?.contains(document.activeElement)).toBe(true),
      );
      unmount();
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
  });

  it("V8 POP-03 [keyboard]: Escape closes and restores focus to the trigger", async () => {
    const { user } = renderWithProviders(<Fixture />);
    trigger().focus();
    await user.keyboard("{Enter}");
    await waitOpen();
    await user.keyboard("{Escape}");
    await closed();
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V8 POP-03 [keyboard]: an outside press closes it", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Fixture onOpenChange={onOpenChange} />,
    );
    await open(user);
    await user.click(document.body);
    await closed();
    expect(onOpenChange.mock.calls).toEqual([[true], [false]]);
  });

  it("V8 POP-03 [keyboard]: Tab from the last item closes and focuses the next tabbable after the trigger; no loop", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    trigger().focus();
    await user.tab();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Item 1" })).toHaveFocus(),
    );
    await user.tab();
    await user.tab();
    expect(screen.getByRole("button", { name: "Item 3" })).toHaveFocus();
    await user.tab();
    await closed();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "After" })).toHaveFocus(),
    );
  });

  it("V8 POP-03 [keyboard]: Shift+Tab from the first item closes and focuses the trigger", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    screen.getByRole("button", { name: "Item 1" }).focus();
    await user.tab({ shift: true });
    await closed();
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V8 POP-03 [keyboard]: a popover with no tabbable content closes on Tab and focus moves on", async () => {
    const { user } = renderWithProviders(<Fixture items={0} />);
    await open(user);
    await user.tab();
    await closed();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "After" })).toHaveFocus(),
    );
  });
});

// ---- V9: body status ---------------------------------------------------------

describe("body status", () => {
  it("V9 CC-43 [unit]: loading shows loadingRows skeleton rows, aria-busy and data-loading, capped at 6", async () => {
    const a = renderWithProviders(
      <Fixture body={{ status: "loading", loadingRows: 4 }} />,
    );
    await open(a.user);
    const body = document.querySelector('[data-slot="popover-body"]');
    expect(body).toHaveAttribute("aria-busy", "true");
    expect(body).toHaveAttribute("data-loading");
    expect(body?.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(4);
    expect(body?.querySelector("button")).toBeNull();
    a.unmount();
    const b = renderWithProviders(
      <Fixture body={{ status: "loading", loadingRows: 20 }} />,
    );
    await open(b.user);
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(6);
  });

  it("V9 CC-43 [unit]: default is three rows; ready has no busy attribute", async () => {
    const a = renderWithProviders(<Fixture body={{ status: "loading" }} />);
    await open(a.user);
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(3);
    a.unmount();
    const b = renderWithProviders(<Fixture />);
    await open(b.user);
    const body = document.querySelector('[data-slot="popover-body"]');
    expect(body).not.toHaveAttribute("aria-busy");
    expect(body).not.toHaveAttribute("data-loading");
  });

  it("V9 G-12 [unit]: error shows an icon and text; Retry only when onRetry is given", async () => {
    const onRetry = vi.fn();
    const a = renderWithProviders(
      <Fixture
        body={{
          status: "error",
          error: { message: "Could not load scopes", onRetry },
        }}
      />,
    );
    await open(a.user);
    const body = document.querySelector('[data-slot="popover-body"]');
    expect(body?.querySelector("svg")).not.toBeNull();
    expect(body).toHaveTextContent("Could not load scopes");
    await a.user.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    a.unmount();
    const b = renderWithProviders(
      <Fixture
        body={{ status: "error", error: { message: "Could not load scopes" } }}
      />,
    );
    await open(b.user);
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("V9 G-83 [unit]: the inline size locked while loading is kept for the open session", async () => {
    const rect = vi
      .spyOn(HTMLElement.prototype, "getBoundingClientRect")
      .mockReturnValue({
        width: 288,
        height: 100,
        top: 0,
        left: 0,
        right: 288,
        bottom: 100,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      });
    const { user, rerender } = renderWithProviders(
      <Fixture body={{ status: "loading" }} />,
    );
    await open(user);
    await waitFor(() => expect(surface()?.style.minWidth).toBe("288px"));
    rerender(<Fixture body={{ status: "ready" }} />);
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Item 1" }),
      ).toBeInTheDocument(),
    );
    expect(surface()?.style.minWidth).toBe("288px");
    rect.mockRestore();
  });
});

const warned = (needle: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(needle));

describe("scroll region", () => {
  it("POP-04 [unit]: the body takes a tab stop only while it overflows, and is not counted as a focusable item", async () => {
    const a = renderWithProviders(<Fixture />);
    await open(a.user);
    expect(
      document.querySelector('[data-slot="popover-body"]'),
    ).not.toHaveAttribute("tabindex");
    a.unmount();
    const spy = vi
      .spyOn(HTMLElement.prototype, "scrollHeight", "get")
      .mockReturnValue(500);
    const b = renderWithProviders(<Fixture items={6} />);
    await open(b.user);
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="popover-body"]'),
      ).toHaveAttribute("tabindex", "0"),
    );
    await tick();
    await tick();
    expect(warned("at most 6 focusable")).toBe(false);
    spy.mockRestore();
  });
});

// ---- V10: layer --------------------------------------------------------------

describe("layer", () => {
  it("V10 POP-05 [unit]: the content mounts in the overlay-stack root on the menu layer", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    expect(surface()?.closest("[data-overlay-root]")).not.toBeNull();
    expect(surface()).toHaveAttribute("data-layer", "menu");
    expect(surface()?.className).toContain("z-menu");
    expect(surface()?.className).not.toMatch(/\bz-\d/);
  });

  it("V10 POP-05 [unit]: inside a dialog the layer is dialog-menu", async () => {
    renderWithProviders(
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent>
          <ModalLayerTitle>Settings</ModalLayerTitle>
          <Fixture />
        </ModalLayerContent>
      </ModalLayer>,
    );
    const user = (await import("@testing-library/user-event")).default.setup();
    await user.click(await screen.findByRole("button", { name: "Scopes" }));
    await waitOpen();
    expect(surface()).toHaveAttribute("data-layer", "dialog-menu");
    expect(surface()?.className).toContain("z-dialog-menu");
  });

  it("V10 POP-05 [unit]: a second popover opening closes the first (one per view)", async () => {
    const { user } = renderWithProviders(
      <>
        <Fixture />
        <Popover>
          <PopoverTrigger asChild>
            <button type="button">Second</button>
          </PopoverTrigger>
          <PopoverContent aria-label="Second">
            <PopoverBody>Second body</PopoverBody>
          </PopoverContent>
        </Popover>
      </>,
    );
    await open(user);
    await user.click(screen.getByRole("button", { name: "Second" }));
    await waitFor(() =>
      expect(
        screen.getByRole("dialog", { name: "Second" }),
      ).toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(
        document.querySelectorAll('[data-slot="popover-content"]'),
      ).toHaveLength(1),
    );
  });
});

// ---- V11, V12: dev warnings --------------------------------------------------

describe("dev warnings", () => {
  it("V11 POP-06 [unit]: a primary Button warns", async () => {
    const { user } = renderWithProviders(
      <Fixture extra={<Button variant="primary">Save</Button>} />,
    );
    await open(user);
    await waitFor(() => expect(warned("no primary button")).toBe(true));
  });

  it("V11 POP-06 [unit]: a danger Button warns", async () => {
    const { user } = renderWithProviders(
      <Fixture extra={<Button variant="danger">Delete token</Button>} />,
    );
    await open(user);
    await waitFor(() => expect(warned("destructive")).toBe(true));
  });

  it("V11 POP-06 [unit]: 7 focusable elements warn; 6 do not", async () => {
    const a = renderWithProviders(<Fixture items={6} />);
    await open(a.user);
    await tick();
    await tick();
    expect(warned("at most 6 focusable")).toBe(false);
    a.unmount();
    resetWarnOnce();
    const b = renderWithProviders(<Fixture items={7} />);
    await open(b.user);
    await waitFor(() => expect(warned("at most 6 focusable")).toBe(true));
  });

  it("V11 POP-06 [unit]: 3 form controls in the form variant warn", async () => {
    const { user } = renderWithProviders(
      <Fixture
        items={0}
        close
        content={{ variant: "form" }}
        extra={
          <>
            <input aria-label="One" />
            <input aria-label="Two" />
            <input aria-label="Three" />
          </>
        }
      />,
    );
    await open(user);
    await waitFor(() => expect(warned("at most 2 controls")).toBe(true));
  });

  it("V11 [unit]: a form popover with 2 controls and a close is clean; without a close it hints", async () => {
    const a = renderWithProviders(
      <Fixture
        items={0}
        close
        content={{ variant: "form" }}
        extra={
          <>
            <input aria-label="One" />
            <input aria-label="Two" />
          </>
        }
      />,
    );
    await open(a.user);
    await tick();
    await tick();
    expect(warned("at most 2 controls")).toBe(false);
    expect(warned("should offer a PopoverClose")).toBe(false);
    a.unmount();
    const b = renderWithProviders(
      <Fixture items={1} content={{ variant: "form" }} />,
    );
    await open(b.user);
    await waitFor(() =>
      expect(warned("should offer a PopoverClose")).toBe(true),
    );
  });

  it("V12 POP-09 [unit]: a [data-secret] descendant warns", async () => {
    const { user } = renderWithProviders(
      <Fixture extra={<span data-secret="">kurra_pat_abc</span>} />,
    );
    await open(user);
    await waitFor(() => expect(warned("never shows a secret")).toBe(true));
  });
});

// ---- V13: hover --------------------------------------------------------------

describe("hover", () => {
  it("V13 POP-08 [keyboard]: pointer hover alone never opens; there is no openOnHover or modal prop", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await user.hover(trigger());
    await tick();
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    expect(surface()).toBeNull();
    // @ts-expect-error openOnHover is forbidden (POP-08)
    void (() => <Popover openOnHover />);
    // @ts-expect-error modal is forbidden (POP-03)
    void (() => <Popover modal />);
  });
});

// ---- close part and the tooltip gate ------------------------------------------

describe("close", () => {
  it("V8 POP-03 [keyboard]: PopoverClose closes and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<Fixture close />);
    await open(user);
    await user.click(screen.getByRole("button", { name: "Close" }));
    await closed();
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V8 CC-15 [unit]: PopoverClose takes asChild", async () => {
    const { user } = renderWithProviders(
      <Popover defaultOpen>
        <PopoverTrigger asChild>
          <button type="button">Scopes</button>
        </PopoverTrigger>
        <PopoverContent aria-label="All scopes">
          <PopoverClose asChild>
            <button type="button">Done</button>
          </PopoverClose>
          <PopoverBody>Body</PopoverBody>
        </PopoverContent>
      </Popover>,
    );
    await waitOpen();
    const done = screen.getByRole("button", { name: "Done" });
    expect(done).toHaveAttribute("data-slot", "popover-close");
    await user.click(done);
    await closed();
  });

  it("TIP-03 [unit]: closing with Escape gates the trigger's tooltip (suppressTooltipFocus)", async () => {
    const gate = await import("../tooltip/focus-gate");
    const spy = vi.spyOn(gate, "suppressTooltipFocus");
    const { user } = renderWithProviders(<Fixture />);
    await open(user);
    await user.keyboard("{Escape}");
    await closed();
    // The component imports the index binding; the gate window itself is what matters.
    expect(gate.focusMayOpen(trigger())).toBe(false);
    spy.mockRestore();
  });
});

// ---- width and layout classes -------------------------------------------------

describe("layout classes", () => {
  it("POP-04 [unit]: 200 to 360 wide, body scrolls at 60dvh, full width under 480", () => {
    const cls = popoverContentVariants();
    expect(cls).toContain("min-w-(--popover-min)");
    expect(cls).toContain("max-w-popover");
    expect(cls).toContain("60dvh");
    expect(cls).toContain(
      "@max-cq-sm/vp:w-[var(--radix-popover-content-available-width,auto)]",
    );
    expect(cls).toContain("p-4");
    expect(cls).toContain("compact:p-3");
  });
});
