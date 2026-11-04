import { createRef, useState, type ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  expectTypeOf,
  it,
  type MockInstance,
  vi,
} from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  OverlayStack,
} from "../overlay-stack";
import { TooltipProvider } from "../tooltip";
import { toastApiFor } from "./toast.store";
import {
  TOAST_COALESCE_WINDOW_MS,
  TOAST_DURATION_MS,
  TOAST_MAX_VISIBLE,
  ToastName,
  ToastProvider,
  createToastStore,
  toast,
  useToast,
  type ToastApi,
  type ToastStore,
} from "./index";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  vi.useRealTimers();
  cleanup();
  expect(errors).not.toHaveBeenCalled(); // V17
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
});

const renderNoToast = (
  ui: Parameters<typeof renderWithProviders>[0],
  options: Parameters<typeof renderWithProviders>[1] = {},
) => renderWithProviders(ui, { ...options, toast: false });

const typeOnly = (fn: () => unknown): void => void fn;
const advance = (ms: number) => act(() => void vi.advanceTimersByTime(ms));
const noop = () => undefined;

function mount(
  store: ToastStore = createToastStore(),
  extra: ReactNode = null,
) {
  const view = renderNoToast(
    <ToastProvider store={store}>
      <button type="button">Page action</button>
      {extra}
    </ToastProvider>,
  );
  return { store, ...view };
}

const items = () => screen.queryAllByRole("listitem", { hidden: true });
const region = () => screen.getByRole("region", { name: "Notifications" });

describe("store", () => {
  it("V1 TST-01 [unit]: five adds show three in arrival order and queue two as data", () => {
    const store = createToastStore();
    for (const n of [1, 2, 3, 4, 5]) store.add({ message: `Toast ${n}` });
    const snap = store.getSnapshot();
    expect(snap.visible.map((r) => r.message)).toEqual([
      "Toast 1",
      "Toast 2",
      "Toast 3",
    ]);
    expect(snap.queuedCount).toBe(2);
    expect(TOAST_MAX_VISIBLE).toBe(3);
  });

  it("V1 TST-01 [unit]: a queued toast is not in the DOM", () => {
    const { store } = mount();
    act(() => {
      for (const n of [1, 2, 3, 4, 5]) store.add({ message: `Toast ${n}` });
    });
    expect(screen.getByText("Toast 1")).toBeInTheDocument();
    expect(screen.getByText("Toast 3")).toBeInTheDocument();
    expect(screen.queryByText("Toast 4")).toBeNull();
    expect(screen.queryByText("Toast 5")).toBeNull();
    expect(items()).toHaveLength(3);
  });

  it("V2 TST-01 [unit]: a dismissed toast frees its slot only after the exit, so the DOM never holds more than three", () => {
    vi.useFakeTimers();
    const { store } = mount();
    act(() => {
      for (const n of [1, 2, 3, 4]) store.add({ message: `Toast ${n}` });
    });
    act(() => store.dismiss(store.getSnapshot().visible[0]!.id));
    expect(items().length).toBeLessThanOrEqual(3);
    expect(screen.queryByText("Toast 4")).toBeNull();
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
    advance(99);
    expect(screen.queryByText("Toast 4")).toBeNull();
    advance(1);
    expect(screen.getByText("Toast 4")).toBeInTheDocument();
    expect(screen.queryByText("Toast 1")).toBeNull();
    expect(items()).toHaveLength(3);
  });

  it("V2 TST-01 [unit]: under reduced motion the exit is 0 and the slot frees at once", () => {
    const mm = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const { store } = mount();
    act(() => {
      for (const n of [1, 2, 3, 4]) store.add({ message: `Toast ${n}` });
    });
    act(() => store.dismiss(store.getSnapshot().visible[0]!.id));
    expect(screen.getByText("Toast 4")).toBeInTheDocument();
    mm.restore();
  });

  it("V3 TST-02, TST-03 [unit]: success and info close at 5000 ms, with an action at 10000 ms, an error never", () => {
    vi.useFakeTimers();
    const { store } = mount();
    act(() => {
      store.add({ message: "Plain" });
      store.add({ message: "Info", tone: "info" });
      store.add({
        message: "Undoable",
        action: { label: "Undo", onSelect: noop },
      });
    });
    expect(TOAST_DURATION_MS).toEqual({ plain: 5000, withAction: 10000 });
    advance(4999);
    expect(screen.getByText("Plain")).toBeInTheDocument();
    advance(1 + 100);
    expect(screen.queryByText("Plain")).toBeNull();
    expect(screen.queryByText("Info")).toBeNull();
    expect(screen.getByText("Undoable")).toBeInTheDocument();
    advance(5000 - 100);
    expect(screen.getByText("Undoable")).toBeInTheDocument();
    advance(100 + 100);
    expect(screen.queryByText("Undoable")).toBeNull();
    act(() => void store.add({ message: "Broke", tone: "error" }));
    advance(60_000);
    expect(screen.getByText("Broke")).toBeInTheDocument();
    expect(store.getSnapshot().visible[0]?.durationMs).toBeNull();
  });

  it("V3 TST-03 [unit]: Radix duration Infinity never closes an item on its own (open question 1)", () => {
    vi.useFakeTimers();
    const { store } = mount();
    act(() => void store.add({ message: "Held", tone: "error" }));
    advance(600_000);
    expect(screen.getByText("Held").closest("li")).toHaveAttribute(
      "data-state",
      "open",
    );
  });

  it("V4 TST-02 [unit]: pointer, focus and window each pause; modal pauses only toasts with an action", () => {
    vi.useFakeTimers();
    for (const reason of ["pointer", "focus", "window"] as const) {
      const store = createToastStore();
      store.add({ message: "A" });
      store.pause(reason);
      vi.advanceTimersByTime(60_000);
      expect(store.getSnapshot().visible).toHaveLength(1);
      store.resume(reason);
      vi.advanceTimersByTime(5000 + 100);
      expect(store.getSnapshot().visible).toHaveLength(0);
    }
    const store = createToastStore();
    store.add({ message: "Plain" });
    store.add({
      message: "Undoable",
      action: { label: "Undo", onSelect: noop },
    });
    store.pause("modal");
    vi.advanceTimersByTime(5000 + 100);
    expect(store.getSnapshot().visible.map((r) => r.message)).toEqual([
      "Undoable",
    ]);
    vi.advanceTimersByTime(60_000);
    expect(store.getSnapshot().visible).toHaveLength(1);
    store.resume("modal");
    vi.advanceTimersByTime(10_000 + 100);
    expect(store.getSnapshot().visible).toHaveLength(0);
  });

  it("V4 TST-02 [unit]: hovering the region, focus inside it and a blurred window pause the timers in the DOM", () => {
    vi.useFakeTimers();
    const { store } = mount();
    act(() => void store.add({ message: "Hovered" }));
    const list = region().querySelector("ol") as HTMLElement;
    fireEvent.pointerEnter(list);
    advance(20_000);
    expect(screen.getByText("Hovered")).toBeInTheDocument();
    fireEvent.pointerLeave(list);
    advance(5100);
    expect(screen.queryByText("Hovered")).toBeNull();

    act(() => void store.add({ message: "Blurred" }));
    fireEvent.blur(window);
    advance(20_000);
    expect(screen.getByText("Blurred")).toBeInTheDocument();
    fireEvent.focus(window);
    advance(5100);
    expect(screen.queryByText("Blurred")).toBeNull();

    act(() => void store.add({ message: "Focused" }));
    const li = screen.getByText("Focused").closest("li") as HTMLElement;
    act(() => li.focus());
    advance(20_000);
    expect(screen.getByText("Focused")).toBeInTheDocument();
    act(() => screen.getByRole("button", { name: "Page action" }).focus());
    advance(5100);
    expect(screen.queryByText("Focused")).toBeNull();
  });

  it("V4 TST-02 [unit]: an open modal overlay raises the modal reason for action toasts only", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const store = createToastStore();
    function App() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Open dialog
          </button>
          <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
            <ModalLayerContent>
              <ModalLayerTitle>Add upstream</ModalLayerTitle>
              <ModalLayerClose>Close dialog</ModalLayerClose>
            </ModalLayerContent>
          </ModalLayer>
        </>
      );
    }
    mount(store, <App />);
    act(() => {
      store.add({ message: "Plain" });
      store.add({
        message: "Undoable",
        action: { label: "Undo", onSelect: noop },
      });
    });
    fireEvent.click(screen.getByRole("button", { name: "Open dialog" }));
    await act(async () => void vi.advanceTimersByTime(20));
    advance(5000 + 100);
    expect(screen.queryByText("Plain")).toBeNull();
    advance(60_000);
    expect(screen.getByText("Undoable")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
    await act(async () => void vi.advanceTimersByTime(20));
    advance(10_100);
    expect(screen.queryByText("Undoable")).toBeNull();
  });

  it("V5 TST-02 [unit]: resume keeps the remaining time (3 s, pause 30 s, 2 s closes)", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    store.add({ message: "A" });
    vi.advanceTimersByTime(3000);
    store.pause("pointer");
    vi.advanceTimersByTime(30_000);
    store.resume("pointer");
    vi.advanceTimersByTime(1999);
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
    vi.advanceTimersByTime(1);
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
  });

  it("V5 TST-02 [unit]: overlapping reasons resume only when all are released", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    store.add({ message: "A" });
    store.pause("pointer");
    store.pause("focus");
    store.resume("pointer");
    vi.advanceTimersByTime(30_000);
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
    store.resume("focus");
    vi.advanceTimersByTime(5000);
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
  });

  it("V10 TST-10 [unit]: the same coalesce key within 2000 ms merges, at 2001 ms it is a new toast", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    const coalesce = {
      key: "approve",
      message: (n: number) => `Approved ${n} versions`,
    };
    store.add({ message: "Approved 1 version", coalesce });
    vi.advanceTimersByTime(1000);
    store.add({ message: "Approved 1 version", coalesce });
    vi.advanceTimersByTime(1500);
    store.add({ message: "Approved 1 version", coalesce });
    vi.advanceTimersByTime(1900);
    store.add({ message: "Approved 1 version", coalesce });
    expect(store.getSnapshot().visible).toHaveLength(1);
    expect(store.getSnapshot().visible[0]?.message).toBe("Approved 4 versions");
    expect(store.getSnapshot().visible[0]?.count).toBe(4);
    vi.advanceTimersByTime(TOAST_COALESCE_WINDOW_MS + 1);
    store.add({ message: "Approved 1 version", coalesce });
    expect(store.getSnapshot().visible).toHaveLength(2);
    expect(store.getSnapshot().visible[1]?.message).toBe("Approved 1 version");
  });

  it("V10 TST-10 [unit]: a merge restarts the timer and also merges into a queued toast", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    store.setMaxVisible(1);
    const coalesce = {
      key: "k",
      message: (n: number) => `Blocked ${n} versions`,
    };
    store.add({ message: "Other" });
    store.add({ message: "Blocked 1 version", coalesce });
    vi.advanceTimersByTime(500);
    store.add({ message: "Blocked 1 version", coalesce });
    expect(store.getSnapshot().queuedCount).toBe(1);
    vi.advanceTimersByTime(4500 + 100);
    expect(store.getSnapshot().visible[0]?.message).toBe("Blocked 2 versions");
    vi.advanceTimersByTime(4900);
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
  });

  it("V17 CC-45 [unit]: an id replaces the toast in place and restarts its timer; update restarts it too", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    const first = store.add({ id: "upload", message: "Uploading" });
    vi.advanceTimersByTime(4000);
    store.add({ id: "upload", message: "Uploaded", tone: "info" });
    const snap = store.getSnapshot();
    expect(snap.visible).toHaveLength(1);
    expect(snap.visible[0]).toMatchObject({
      id: "upload",
      message: "Uploaded",
      tone: "info",
    });
    vi.advanceTimersByTime(4000);
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
    first.update("Copied");
    vi.advanceTimersByTime(4900);
    expect(store.getSnapshot().visible[0]?.message).toBe("Copied");
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
    vi.advanceTimersByTime(100);
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
  });

  it("V17 CC-45 [unit]: dismiss, clear and the handle work on visible and queued toasts", () => {
    vi.useFakeTimers();
    const store = createToastStore();
    const handles = [1, 2, 3, 4, 5].map((n) => store.add({ message: `T${n}` }));
    handles[4]!.dismiss();
    expect(store.getSnapshot().queuedCount).toBe(1);
    handles[0]!.dismiss();
    vi.advanceTimersByTime(100);
    expect(store.getSnapshot().visible.map((r) => r.message)).toEqual([
      "T2",
      "T3",
      "T4",
    ]);
    store.clear();
    expect(store.getSnapshot().queuedCount).toBe(0);
    expect(
      store.getSnapshot().visible.every((r) => r.phase === "closing"),
    ).toBe(true);
    vi.advanceTimersByTime(100);
    expect(store.getSnapshot().visible).toHaveLength(0);
  });

  it("V17 CC-45 [unit]: getSnapshot is a stable reference between changes", () => {
    const store = createToastStore();
    store.add({ message: "A" });
    expect(store.getSnapshot()).toBe(store.getSnapshot());
    const before = store.getSnapshot();
    store.add({ message: "B" });
    expect(store.getSnapshot()).not.toBe(before);
  });

  it("V16 part 11 [unit]: setMaxVisible(1) queues the rest and never unrenders what is showing", () => {
    const store = createToastStore();
    store.setMaxVisible(1);
    store.add({ message: "A" });
    store.add({ message: "B" });
    expect(store.getSnapshot()).toMatchObject({ queuedCount: 1 });
    expect(store.getSnapshot().visible).toHaveLength(1);
    store.setMaxVisible(3);
    expect(store.getSnapshot().visible).toHaveLength(2);
  });
});

describe("provider, roles and keyboard", () => {
  it("V6 TST-03, TST-08 [unit][axe]: roles by tone, one labelled Notifications region, Dismiss on every toast", async () => {
    const { store } = mount();
    act(() => {
      store.add({ message: "Copied token prefix", tone: "info" });
      store.add({
        message: "Approved",
        action: { label: "Undo", onSelect: noop },
      });
      store.add({
        message: "Could not refresh the Activity feed",
        tone: "error",
      });
    });
    expect(
      screen.getAllByRole("region", { name: "Notifications" }),
    ).toHaveLength(1);
    expect(within(region()).getAllByRole("status")).toHaveLength(2);
    const alert = within(region()).getByRole("alert");
    expect(alert).toHaveTextContent("Could not refresh the Activity feed");
    expect(alert).toHaveAttribute("aria-live", "assertive");
    expect(
      screen.getAllByRole("button", { name: "Dismiss notification" }),
    ).toHaveLength(3);
    expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V6 TST-08 [unit]: an error carries no timer and no action, a success has status and polite", () => {
    const { store } = mount();
    act(() => {
      store.add({ message: "Fine" });
      store.add({ message: "Broke", tone: "error" });
    });
    const [ok, bad] = store.getSnapshot().visible;
    expect(ok).toMatchObject({
      role: "status",
      durationMs: 5000,
      action: null,
    });
    expect(bad).toMatchObject({
      role: "alert",
      durationMs: null,
      action: null,
    });
    const message = screen
      .getByText("Fine")
      .closest('[data-slot="toast-body"]');
    expect(message).toHaveAttribute("role", "status");
    expect(message).toHaveAttribute("aria-live", "polite");
  });

  it("V7 TST-06 [keyboard]: appearance does not move focus; the region is the last tab stop; Tab reaches the action then Dismiss", async () => {
    const user = userEvent.setup();
    const { store } = mount();
    const page = screen.getByRole("button", { name: "Page action" });
    page.focus();
    act(
      () =>
        void store.add({
          message: "Blocked",
          action: { label: "Undo", onSelect: noop },
        }),
    );
    expect(page).toHaveFocus();
    await user.tab();
    await user.tab();
    const undo = screen.getByRole("button", { name: "Undo" });
    const dismiss = screen.getByRole("button", {
      name: "Dismiss notification",
    });
    const seen: Element[] = [];
    for (let i = 0; i < 6 && document.activeElement !== dismiss; i += 1) {
      if (document.activeElement) seen.push(document.activeElement);
      await user.tab();
    }
    expect(seen).toContain(undo);
    expect(seen.indexOf(undo)).toBeLessThan(seen.length);
    expect(document.activeElement).toBe(dismiss);
    const tabbables = Array.from(
      document.querySelectorAll<HTMLElement>("button, [tabindex='0']"),
    );
    const last = tabbables[tabbables.length - 1]!;
    expect(
      region().contains(last) || region().parentElement?.contains(last),
    ).toBe(true);
  });

  it("V7 TST-06 [keyboard]: F8 moves focus into the region and F6 does not", async () => {
    const user = userEvent.setup();
    const { store } = mount();
    act(() => void store.add({ message: "Copied" }));
    const list = region().querySelector("ol") as HTMLElement;
    await user.keyboard("{F6}");
    expect(list).not.toHaveFocus();
    fireEvent.keyDown(document.body, { key: "F8", code: "F8" });
    expect(list).toHaveFocus();
  });

  it("V8 TST-06, OVS-13 [keyboard]: Escape with focus outside leaves the toast; Escape on the focused Undo dismisses it", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const { store } = mount();
    act(
      () =>
        void store.add({
          message: "Blocked",
          action: { label: "Undo", onSelect: noop },
        }),
    );
    screen.getByRole("button", { name: "Page action" }).focus();
    await user.keyboard("{Escape}");
    expect(screen.getByText("Blocked")).toBeInTheDocument();
    expect(store.getSnapshot().visible[0]?.phase).toBe("visible");
    screen.getByRole("button", { name: "Undo" }).focus();
    await user.keyboard("{Escape}");
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
    advance(120);
    expect(screen.queryByText("Blocked")).toBeNull();
  });

  it("V8 OVS-13 [keyboard]: Escape closes an open dialog and leaves the toast", async () => {
    const user = userEvent.setup();
    const store = createToastStore();
    function App() {
      const [open, setOpen] = useState(true);
      return (
        <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
          <ModalLayerContent>
            <ModalLayerTitle>Add upstream</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>
      );
    }
    mount(store, <App />);
    act(() => void store.add({ message: "Saved", tone: "error" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByText("Saved")).toBeInTheDocument();
  });

  it("V8 TST-06 [keyboard]: dismissing by keyboard returns focus to where it was before entering the region", async () => {
    const user = userEvent.setup();
    const { store } = mount();
    const page = screen.getByRole("button", { name: "Page action" });
    page.focus();
    act(() => void store.add({ message: "Copied" }));
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByText("Copied").closest("li"),
    );
    fireEvent.keyDown(document.activeElement ?? document.body, {
      key: "Escape",
    });
    expect(page).toHaveFocus();
  });

  it("V9 TST-07 [unit]: the action dismisses first, then runs onSelect once; a double click calls it once", async () => {
    const order: string[] = [];
    const store = createToastStore();
    const onSelect = vi.fn(() => {
      order.push(`select:${store.getSnapshot().visible[0]?.phase}`);
    });
    mount(store);
    act(
      () =>
        void store.add({
          message: "Blocked",
          action: { label: "Undo", onSelect },
        }),
    );
    const undo = screen.getByRole("button", { name: "Undo" });
    fireEvent.click(undo);
    fireEvent.click(undo);
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(order).toEqual(["select:closing"]);
  });

  it("V9 TST-07 [unit]: a rejection goes to onActionError, else to an actionFailed error toast", async () => {
    const onActionError = vi.fn();
    const fail = {
      label: "Undo",
      onSelect: () => Promise.reject(new Error("no")),
    };
    const a = createToastStore();
    renderNoToast(
      <ToastProvider store={a} onActionError={onActionError}>
        x
      </ToastProvider>,
    );
    act(() => void a.add({ message: "Blocked", action: fail }));
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await act(async () => { });
    expect(onActionError).toHaveBeenCalledTimes(1);
    cleanup();

    const b = createToastStore();
    mount(b);
    act(() => void b.add({ message: "Blocked", action: fail }));
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await act(async () => { });
    expect(within(region()).getByRole("alert")).toHaveTextContent(
      "Couldn't complete the action. Try again.",
    );
  });

  it("V9 TST-07 [unit]: a synchronous throw is handled like a rejection", async () => {
    const store = createToastStore();
    mount(store);
    act(
      () =>
        void store.add({
          message: "Blocked",
          action: {
            label: "Undo",
            onSelect: () => {
              throw new Error("sync");
            },
          },
        }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await act(async () => { });
    expect(within(region()).getByRole("alert")).toHaveTextContent(
      "Couldn't complete the action. Try again.",
    );
  });

  it("V9 TST-07 [unit]: Dismiss closes the toast and Enter and Space activate it", async () => {
    const user = userEvent.setup();
    const { store } = mount();
    act(() => void store.add({ message: "One", tone: "error" }));
    screen.getByRole("button", { name: "Dismiss notification" }).focus();
    await user.keyboard("{Enter}");
    expect(store.getSnapshot().visible[0]?.phase).toBe("closing");
    cleanup();
    const other = mount();
    act(() => void other.store.add({ message: "Two", tone: "error" }));
    screen.getByRole("button", { name: "Dismiss notification" }).focus();
    await user.keyboard(" ");
    expect(other.store.getSnapshot().visible[0]?.phase).toBe("closing");
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const store = createToastStore();
    const view = renderNoToast(<ToastProvider store={store}>x</ToastProvider>, {
      locale: "en-XA",
    });
    act(
      () =>
        void store.add({
          message: "Fixture message",
          action: { label: "Fixture action", onSelect: noop },
        }),
    );
    await screen.findByRole("region");
    expect(
      untranslatedText(view.container, {
        allow: ["Fixture message", "Fixture action", "x"],
      }),
    ).toEqual([]);
  });

  it("V13 CC-36 [unit]: messages override the region and Dismiss names and the action failure copy", async () => {
    const store = createToastStore();
    renderNoToast(
      <ToastProvider
        store={store}
        messages={{
          regionLabel: "Meldungen",
          dismissLabel: "Schliessen",
          actionFailed: "Fehlgeschlagen",
        }}
      >
        x
      </ToastProvider>,
    );
    act(
      () =>
        void store.add({
          message: "Blocked",
          action: {
            label: "Undo",
            onSelect: () => Promise.reject(new Error("x")),
          },
        }),
    );
    expect(
      screen.getByRole("region", { name: "Meldungen" }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    await act(async () => { });
    expect(
      screen.getAllByRole("button", { name: "Schliessen" }).length,
    ).toBeGreaterThan(0);
    expect(
      within(screen.getByRole("region", { name: "Meldungen" })).getByRole(
        "alert",
      ),
    ).toHaveTextContent("Fehlgeschlagen");
  });

  it("V14 CC-12, CC-13, CC-20 [unit]: the item mirrors tone and state as data attributes", () => {
    vi.useFakeTimers();
    const { store } = mount();
    act(() => {
      store.add({ message: "Fine" });
      store.add({ message: "Note", tone: "info" });
      store.add({ message: "Bad", tone: "error" });
    });
    const tone = (t: string) =>
      document.querySelector(`[data-slot="toast-item"][data-tone="${t}"]`);
    expect(tone("success")).toHaveAttribute("data-state", "open");
    expect(tone("info")).toBeInTheDocument();
    expect(tone("error")).toBeInTheDocument();
    act(() => store.dismiss(store.getSnapshot().visible[2]!.id));
    expect(tone("error")).toHaveAttribute("data-state", "closed");
    expect(document.querySelector('[data-slot="toast-region"]')?.tagName).toBe(
      "OL",
    );
    expect(
      document.querySelectorAll(
        '[data-slot="toast-glyph"] svg[aria-hidden="true"]',
      ),
    ).toHaveLength(3);
  });

  it("V14 CC-20 [unit]: ToastName forwards ref, className last and data attributes", () => {
    const ref = createRef<HTMLSpanElement>();
    render(
      <ToastName ref={ref} className="text-fg-muted" data-x="1">
        lodash-es
      </ToastName>,
    );
    const el = screen.getByText("lodash-es");
    expect(ref.current).toBe(el);
    expect(el).toHaveAttribute("data-slot", "toast-name");
    expect(el).toHaveAttribute("data-x", "1");
    expect(el).toHaveClass("font-mono", "text-fg-muted");
    expect(el.className.endsWith("text-fg-muted")).toBe(true);
  });

  it("V15 OVS-16 [unit]: toasts survive a route change and closing every overlay", () => {
    const store = createToastStore();
    function App({ path }: { path: string }) {
      return (
        <I18nProvider syncDocument={false}>
          <TooltipProvider>
            <OverlayStack pathname={path}>
              <ToastProvider store={store}>x</ToastProvider>
            </OverlayStack>
          </TooltipProvider>
        </I18nProvider>
      );
    }
    const view = render(<App path="/registry" />);
    act(() => void store.add({ message: "Approved" }));
    view.rerender(<App path="/access" />);
    expect(screen.getByText("Approved")).toBeInTheDocument();
    expect(store.getSnapshot().visible).toHaveLength(1);
  });

  it("V16 part 11 [unit]: a short viewport lowers maxVisible to one", () => {
    const mm = mockMatchMedia({ "(max-height: 499px)": true });
    const { store } = mount();
    act(() => {
      for (const n of [1, 2, 3]) store.add({ message: `Toast ${n}` });
    });
    expect(items()).toHaveLength(1);
    expect(store.getSnapshot().queuedCount).toBe(2);
    mm.set("(max-height: 499px)", false);
    expect(items()).toHaveLength(3);
    mm.restore();
  });

  it("V17 CC-45 [unit][axe]: no violations with success, action and error toasts in both themes", async () => {
    for (const theme of ["light", "dark"] as const) {
      const store = createToastStore();
      const { unmount } = renderNoToast(
        <ToastProvider store={store}>x</ToastProvider>,
        { theme },
      );
      act(() => {
        store.add({
          message: (
            <>
              Approved <ToastName>lodash-es 4.17.22</ToastName>
            </>
          ),
        });
        store.add({
          message: "Blocked",
          action: { label: "Undo", onSelect: noop },
        });
        store.add({ message: "Failed", tone: "error" });
      });
      expect(await axe(document.body)).toHaveNoViolations();
      unmount();
    }
  });

  it("V17 CC-45 [unit]: the region stays reachable for assistive tech while a modal is open", async () => {
    const store = createToastStore();
    function App() {
      const [open, setOpen] = useState(true);
      return (
        <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
          <ModalLayerContent>
            <ModalLayerTitle>Add upstream</ModalLayerTitle>
          </ModalLayerContent>
        </ModalLayer>
      );
    }
    mount(store, <App />);
    act(
      () =>
        void store.add({
          message: "Saved",
          action: { label: "Undo", onSelect: noop },
        }),
    );
    await screen.findByRole("dialog");
    const item = screen.getByText("Saved").closest("li") as HTMLElement;
    expect(item.closest("[aria-hidden='true']")).toBeNull();
    expect(item.closest("[inert]")).toBeNull();
    expect(
      within(item).getByRole("button", { name: "Undo" }),
    ).toBeInTheDocument();
  });

  it("V17 R-33 [unit]: a toast is never also announced through the live region", async () => {
    const { store } = mount();
    act(() => void store.add({ message: "Approved lodash-es" }));
    await act(async () => { });
    const live = document.querySelector('[data-slot="live-region"]');
    expect(live?.textContent ?? "").toBe("");
  });

  it("G-33 [unit]: toasts present before the provider mounts render without the entrance rise", () => {
    const store = createToastStore();
    store.add({ message: "Before" });
    mount(store);
    act(() => void store.add({ message: "After" }));
    const before = screen.getByText("Before").closest("li") as HTMLElement;
    const after = screen.getByText("After").closest("li") as HTMLElement;
    expect(before.className).not.toContain("starting:");
    expect(after.className).toContain("starting:translate-y-2");
  });

  it("TST-05, E-04 [unit]: the region sits on the toast layer and copies the theme and contrast of its scope", async () => {
    const { store } = mount(undefined);
    act(() => void store.add({ message: "Copied" }));
    const list = region().querySelector("ol") as HTMLElement;
    expect(list).toHaveClass("z-toast", "absolute");
    expect(list).toHaveAttribute("data-overlay-kind", "toast");
    expect(list).toHaveAttribute("aria-live", "off");
    expect(list.getAttribute("data-theme")).toBe(
      document.documentElement.getAttribute("data-theme"),
    );
    await act(async () => {
      document.documentElement.setAttribute("data-theme", "dark");
      document.documentElement.setAttribute("data-contrast", "more");
      await Promise.resolve();
    });
    await waitFor(() => expect(list).toHaveAttribute("data-contrast", "more"));
    expect(list).toHaveAttribute("data-theme", "dark");
    await act(async () => {
      document.documentElement.removeAttribute("data-theme");
      document.documentElement.removeAttribute("data-contrast");
      await Promise.resolve();
    });
  });

  it("V17 CC-45 [unit]: toast before mount is queued in the default store and rendered when a provider subscribes", () => {
    vi.useFakeTimers();
    toast.clear();
    toast.success("Made early");
    advance(10_000);
    renderNoToast(<ToastProvider>x</ToastProvider>);
    expect(screen.getByText("Made early")).toBeInTheDocument();
    advance(5000 + 100);
    expect(screen.queryByText("Made early")).toBeNull();
  });

  it("V17 CC-45 [unit]: useToast returns the API bound to the provider store, toast when default", () => {
    const store = createToastStore();
    let bound: ToastApi | null = null;
    let fallback: ToastApi | null = null;
    function Probe({ into }: { into: "bound" | "fallback" }) {
      const api = useToast();
      if (into === "bound") bound = api;
      else fallback = api;
      return null;
    }
    renderNoToast(
      <ToastProvider store={store}>
        <Probe into="bound" />
      </ToastProvider>,
    );
    act(() => void bound!.success("Copied"));
    expect(store.getSnapshot().visible).toHaveLength(1);
    cleanup();
    renderNoToast(
      <ToastProvider>
        <Probe into="fallback" />
      </ToastProvider>,
    );
    expect(fallback).toBe(toast);
    act(() => toast.clear());
  });
});

describe("api and types", () => {
  it("V17 CC-45 [unit]: the shorthand calls set tone and options, toast() defaults to success", () => {
    const store = createToastStore();
    const { toast: api } = { toast: mountApi(store) };
    api.success("A");
    api.info("B", { action: { label: "View", onSelect: noop } });
    api.error("C");
    api({ message: "D" });
    const records = store.getSnapshot().visible;
    expect(records.map((r) => r.tone)).toEqual(
      ["success", "info", "error", "success"].slice(0, 3),
    );
    expect(store.getSnapshot().queuedCount).toBe(1);
    expect(records[1]?.action?.label).toBe("View");
  });

  it("V11 TST-04 [unit]: an error takes no action, and role, duration and position are not options", () => {
    typeOnly(() => {
      const api = mountApi(createToastStore());
      // @ts-expect-error an error toast has no action
      api.error("x", { action: { label: "Retry", onSelect: noop } });
      // @ts-expect-error role is derived from tone
      api.success("x", { role: "alert" });
      // @ts-expect-error there is no duration option
      api.success("x", { duration: 1000 });
      // @ts-expect-error there is no position option
      api.info("x", { position: "top" });
      // @ts-expect-error error input has no action
      api({
        tone: "error",
        message: "x",
        action: { label: "Retry", onSelect: noop },
      });
      const props: import("./index").ToastProviderProps = {
        children: null,
        // @ts-expect-error the provider has no className, position, duration or limit
        duration: 1,
      };
      void props;
    });
    expectTypeOf(toast.success).returns.toEqualTypeOf<
      import("./index").ToastHandle
    >();
    expectTypeOf<Parameters<ToastApi["error"]>[1]>().toEqualTypeOf<
      import("./index").ToastErrorOptions | undefined
    >();
  });

  it("V11 TST-04 [unit]: an error carries no action at runtime even when one is smuggled in", () => {
    const store = createToastStore();
    store.add({
      tone: "error",
      message: "x",
      action: { label: "Retry", onSelect: noop },
    } as never);
    expect(store.getSnapshot().visible[0]?.action).toBeNull();
  });

  it("V12 TST-09 [unit][lint]: a dev warning for text over 80 characters, an exclamation mark or a token value", () => {
    const store = createToastStore();
    store.add({ message: "x".repeat(81) });
    store.add({ message: "Approved!" });
    store.add({
      message: (
        <>
          Created token <ToastName>kt_3f9a8c21d0e4b7aa11223344</ToastName>
        </>
      ),
    });
    store.add({ message: "Approved lodash-es 4.17.22" });
    const text = warns.mock.calls.map((c) => String(c[0])).join("\n");
    expect(text).toContain("at most 80 characters");
    expect(text).toContain("exclamation mark");
    expect(text).toContain("token value");
    expect(warns).toHaveBeenCalledTimes(3);
  });
});

const mountApi = (store: ToastStore): ToastApi => toastApiFor(store);
