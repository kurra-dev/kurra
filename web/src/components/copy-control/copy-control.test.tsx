import { createRef, useState } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "@/components/overlay-stack";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { axe } from "@/test/render";

import {
  CopyControl,
  SecretCopyScope,
  copyControlTimings,
  type CopyControlProps,
} from "./index";

const DIGEST =
  "sha256:9f2c41e8a0b7d3c55a1f6e2b9d40c7718ab3e5f2d6c09b4a17e83f0c2d95e41a";
const COMMAND = "npm config set registry https://kurra.example/npm/";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let writeText: ReturnType<typeof vi.fn>;
let exec: ReturnType<typeof vi.fn>;

type Mode = "ok" | "reject" | "missing";
function stubClipboard(mode: Mode, { secure = true, execOk = true } = {}) {
  writeText = vi.fn(() =>
    mode === "reject" ? Promise.reject(new Error("denied")) : Promise.resolve(),
  );
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: mode === "missing" ? undefined : { writeText },
  });
  Object.defineProperty(window, "isSecureContext", {
    configurable: true,
    value: secure,
  });
  exec = vi.fn(() => execOk);
  document.execCommand = exec as unknown as typeof document.execCommand;
}

function setPlatform(platform: string) {
  Object.defineProperty(navigator, "userAgentData", {
    configurable: true,
    value: { platform },
  });
}

beforeEach(() => {
  resetWarnOnce();
  vi.useFakeTimers();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
  stubClipboard("ok");
  setPlatform("Linux");
  // RTL only advances fake timers for user-event when a jest global exists.
  vi.stubGlobal("jest", { advanceTimersByTime: vi.advanceTimersByTime });
});
afterEach(() => {
  // V18 [CC-45]: no console.error during any case (V12 opts out, it throws on purpose).
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

// userEvent.setup() installs its own clipboard stub, so ours goes in after it.
const renderApp = (ui: React.ReactElement) =>
  render(ui, { wrapper: AppProviders });
const mkUser = () => {
  const user = userEvent.setup({ delay: null });
  stubClipboard("ok");
  return user;
};

const button = (name = "Copy digest") => screen.getByRole("button", { name });
const state = (el: HTMLElement) => el.getAttribute("data-state");
const press = async (el: HTMLElement) => {
  await act(async () => {
    fireEvent.click(el);
    await vi.advanceTimersByTimeAsync(0);
  });
};
const tick = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
const polite = () => screen.getByRole("status");

const digest = (props: Partial<CopyControlProps> = {}) => (
  <CopyControl noun="digest" value={DIGEST} {...(props as object)} />
);

describe("copy-control", () => {
  it("V1 CPY-01 [unit]: three variants, data-variant mirrors, buttonVariant and showNoun only when labelled", () => {
    renderApp(
      <>
        <CopyControl noun="digest" value="a" />
        <CopyControl noun="hostname" value="b" variant="standalone" />
        <CopyControl
          noun="command"
          value="c"
          variant="labelled"
          buttonVariant="ghost"
          showNoun
        />
      </>,
    );
    expect(button("Copy digest").dataset.variant).toBe("inline");
    expect(button("Copy hostname").dataset.variant).toBe("standalone");
    expect(button("Copy command").dataset.variant).toBe("labelled");
    // Type-only: never called.
    const typeOnly = () => {
      // @ts-expect-error no fourth variant
      <CopyControl noun="a" value="a" variant="link" />;
      // @ts-expect-error buttonVariant only with labelled
      <CopyControl noun="a" value="a" buttonVariant="ghost" />;
      // @ts-expect-error showNoun only with labelled
      <CopyControl noun="a" value="a" showNoun />;
    };
    void typeOnly;
  });

  it("V2 CPY-02 [unit]: writes the full raw value, a function value once at click, nothing added or stripped", async () => {
    const fn = vi.fn(() => COMMAND);
    renderApp(
      <>
        <span>sha256:9f2c41…e41a</span>
        {digest()}
        <CopyControl noun="command" value={fn} variant="standalone" />
      </>,
    );
    expect(fn).not.toHaveBeenCalled();
    await press(button());
    expect(writeText).toHaveBeenCalledWith(DIGEST);
    expect(DIGEST).toHaveLength(71);
    await press(button("Copy command"));
    expect(fn).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenLastCalledWith(COMMAND);
    expect(writeText.mock.calls[1]?.[0]).not.toMatch(/\n$|^\$/);
  });

  it("V3 CPY-03 [unit]: writes only on click, Enter or Space; async API in a secure context; fallback and failed", async () => {
    const user = mkUser();
    renderApp(digest());
    await tick(3000);
    button().focus();
    await user.hover(button());
    await user.unhover(button());
    expect(writeText).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(writeText).toHaveBeenCalledTimes(1);
    await user.keyboard(" ");
    expect(writeText).toHaveBeenCalledTimes(2);
    expect(exec).not.toHaveBeenCalled();
  });

  it("V3 CPY-03 [unit]: a missing API, an insecure context or a rejection falls back to execCommand", async () => {
    stubClipboard("missing");
    const view = renderApp(digest());
    await press(button());
    expect(exec).toHaveBeenCalledWith("copy");
    expect(state(button())).toBe("copied");
    view.unmount();

    stubClipboard("ok", { secure: false });
    const insecure = renderApp(digest());
    await press(button());
    expect(writeText).not.toHaveBeenCalled();
    expect(exec).toHaveBeenCalledWith("copy");
    insecure.unmount();

    stubClipboard("reject");
    renderApp(digest());
    await press(button());
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(exec).toHaveBeenCalledWith("copy");
    expect(state(button())).toBe("copied");
  });

  it("V3 CPY-03 [unit]: both failing enters the failed state", async () => {
    stubClipboard("reject", { execOk: false });
    renderApp(digest());
    await press(button());
    expect(state(button())).toBe("failed");
  });

  it("V4 CPY-04 [unit]: Copied lasts 1600 ms (1500 stays, 1700 reverts) and re-activation restarts", async () => {
    const onStateChange = vi.fn();
    renderApp(digest({ onStateChange }));
    await press(button());
    expect(state(button())).toBe("copied");
    await tick(1500);
    expect(state(button())).toBe("copied");
    await press(button());
    await tick(1500);
    expect(state(button())).toBe("copied");
    await tick(200);
    expect(state(button())).toBe("idle");
    expect(copyControlTimings.copiedMs).toBe(1600);
    expect(onStateChange.mock.calls.map((c) => c[0])).toEqual([
      "copied",
      "idle",
    ]);
  });

  it("V4 CPY-04 [unit]: another control copying ends this one's Copied, a value change and unmount clear it", async () => {
    function Two() {
      const [v, setV] = useState("one");
      return (
        <>
          <CopyControl noun="digest" value={v} />
          <CopyControl noun="hostname" value="host" />
          <button type="button" onClick={() => setV("two")}>
            Change
          </button>
        </>
      );
    }
    const view = renderApp(<Two />);
    await press(button());
    expect(state(button())).toBe("copied");
    await press(button("Copy hostname"));
    expect(state(button())).toBe("idle");
    expect(state(button("Copy hostname"))).toBe("copied");
    await press(button());
    fireEvent.click(screen.getByRole("button", { name: "Change" }));
    expect(state(button())).toBe("idle");
    await press(button());
    view.unmount();
    await tick(2000);
    expect(warns).not.toHaveBeenCalled();
  });

  it("V5 CPY-05 [axe][unit]: one polite announcement per copy, never the value", async () => {
    const onStateChange = vi.fn();
    const { container } = renderApp(
      <CopyControl
        noun="token prefix"
        value="kur_live_8f3a"
        onStateChange={onStateChange}
      />,
    );
    await press(button("Copy token prefix"));
    await tick(200);
    expect(polite().textContent).toBe("Copied token prefix");
    expect(document.body.innerHTML).not.toContain("kur_live_8f3a");
    expect(JSON.stringify(onStateChange.mock.calls)).not.toContain("kur_live");
    vi.useRealTimers();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 CPY-05 [unit]: a failure announces once through the same region", async () => {
    stubClipboard("reject", { execOk: false });
    renderApp(digest());
    await press(button());
    await tick(200);
    expect(polite().textContent).toBe("Couldn't copy digest");
  });

  it("V6 CPY-08 [axe]: the name is constant, glyphs are hidden, the tooltip and label change", async () => {
    const user = mkUser();
    renderApp(
      <>
        <CopyControl noun="digest" value={DIGEST} />
        <CopyControl noun="hostname" value="h" variant="standalone" />
        <CopyControl noun="command" value="c" variant="labelled" />
      </>,
    );
    const inline = button();
    expect(inline.getAttribute("aria-label")).toBe("Copy digest");
    expect(
      inline
        .querySelector('[data-slot="copy-control-glyph"]')
        ?.closest("[aria-hidden=true]"),
    ).not.toBeNull();
    await user.hover(inline);
    await tick(600);
    expect(screen.getByRole("tooltip").textContent).toBe("Copy digest");
    await user.click(inline);
    await tick(0);
    expect(state(inline)).toBe("copied");
    expect(screen.getByRole("tooltip").textContent).toBe("Copied");
    expect(button()).toBe(inline);
    await tick(1700);
    expect(state(inline)).toBe("idle");
    const labelled = button("Copy command");
    expect(labelled.textContent).toContain("Copy");
    expect(labelled.querySelector("[data-text]")).toHaveAttribute(
      "data-text",
      "Copied",
    );
    await press(labelled);
    const visible = [
      ...labelled.querySelectorAll<HTMLElement>(
        '[data-slot="copy-control-label"] span',
      ),
    ].filter((el) => !el.className.includes("invisible"));
    expect(visible.map((el) => el.textContent || el.dataset.text)).toEqual([
      "Copied",
    ]);
    expect(labelled.getAttribute("aria-label")).toBe("Copy command");
  });

  it("V6 CPY-08 [axe]: showNoun shows Copy plus the noun as the visible label", () => {
    renderApp(
      <CopyControl noun="command" value="c" variant="labelled" showNoun />,
    );
    const el = button("Copy command");
    expect(
      el.querySelector('[data-slot="copy-control-label"] span')?.textContent,
    ).toBe("Copy command");
  });

  it("V7 CPY-06 [unit]: failure shows the message with the platform shortcut, selects the value, keeps focus", async () => {
    stubClipboard("reject", { execOk: false });
    const ref = createRef<HTMLElement>();
    function Row() {
      return (
        <>
          <code ref={ref}>sha256:9f2c41…e41a</code>
          {digest({ valueRef: ref })}
        </>
      );
    }
    renderApp(<Row />);
    const el = button();
    el.focus();
    await press(el);
    expect(state(el)).toBe("failed");
    const message = document.querySelector(
      '[data-slot="copy-control-message"]',
    );
    expect(message?.textContent).toBe(
      "Couldn't copy. Select the value and press Ctrl+C.",
    );
    expect(el.getAttribute("aria-describedby")).toBe(message?.id);
    expect(window.getSelection()?.toString()).toBe("sha256:9f2c41…e41a");
    expect(document.activeElement).toBe(el);
    expect(
      el
        .querySelector('[data-slot="copy-control-glyph"] svg')
        ?.getAttribute("class"),
    ).toBeTruthy();
  });

  it("V7 CPY-06 [unit]: Cmd+C on an Apple platform", async () => {
    setPlatform("macOS");
    stubClipboard("reject", { execOk: false });
    renderApp(digest());
    await press(button());
    expect(
      document.querySelector('[data-slot="copy-control-message"]')?.textContent,
    ).toContain("Cmd+C");
  });

  it("V7 CPY-06 [unit]: ends on the next activation, blur, or after 8000 ms", async () => {
    stubClipboard("reject", { execOk: false });
    renderApp(
      <>
        {digest()}
        <button type="button">Other</button>
      </>,
    );
    const el = button();
    el.focus();
    await press(el);
    expect(state(el)).toBe("failed");
    stubClipboard("ok");
    await press(el);
    expect(state(el)).toBe("copied");
    stubClipboard("reject", { execOk: false });
    await tick(2000);
    await press(el);
    expect(state(el)).toBe("failed");
    act(() => screen.getByRole("button", { name: "Other" }).focus());
    expect(state(el)).toBe("idle");
    el.focus();
    await press(el);
    await tick(7900);
    expect(state(el)).toBe("failed");
    await tick(200);
    expect(state(el)).toBe("idle");
    expect(copyControlTimings.failedMs).toBe(8000);
  });

  it("V7 CPY-06 [unit]: the standalone form shows the failure text in the tooltip, no sibling message", async () => {
    const user = mkUser();
    stubClipboard("reject", { execOk: false });
    renderApp(<CopyControl noun="hostname" value="h" variant="standalone" />);
    const el = button("Copy hostname");
    await user.hover(el);
    await user.click(el);
    await tick(0);
    expect(state(el)).toBe("failed");
    expect(
      document.querySelector('[data-slot="copy-control-message"]'),
    ).toBeNull();
    expect(screen.getByRole("tooltip").textContent).toContain("Couldn't copy.");
  });

  it("V8 CPY-06, OVS-08 [keyboard]: Escape in a dialog ends the failed state first, then closes the dialog", async () => {
    const onOpenChange = vi.fn();
    const user = mkUser();
    stubClipboard("reject", { execOk: false });
    renderApp(
      <ModalLayer kind="dialog" open onOpenChange={onOpenChange}>
        <ModalLayerContent aria-describedby={undefined}>
          <ModalLayerTitle>New token</ModalLayerTitle>
          {digest()}
        </ModalLayerContent>
      </ModalLayer>,
    );
    const el = button();
    el.focus();
    await press(el);
    expect(state(el)).toBe("failed");
    expect(document.activeElement).toBe(el);
    await user.keyboard("{Escape}");
    expect(state(el)).toBe("idle");
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("V9 CPY-10 [unit]: the glyphs stack in one cell, the labelled form reserves Copied, the message is a sibling outside the button", async () => {
    stubClipboard("reject", { execOk: false });
    renderApp(
      <>
        {digest()}
        <CopyControl noun="command" value="c" variant="labelled" />
      </>,
    );
    const inline = button();
    const glyphs = inline.querySelectorAll(
      '[data-slot="copy-control-glyph"] > span',
    );
    expect(glyphs).toHaveLength(3);
    const labelled = button("Copy command");
    const labels = labelled.querySelectorAll<HTMLElement>(
      '[data-slot="copy-control-label"] > span',
    );
    expect([...labels].map((l) => l.textContent || l.dataset.text)).toEqual([
      "Copy",
      "Copied",
    ]);
    expect(labels[1]?.getAttribute("aria-hidden")).toBe("true");
    await press(inline);
    const message = document.querySelector(
      '[data-slot="copy-control-message"]',
    )!;
    expect(inline.contains(message)).toBe(false);
    expect(message.parentElement).toBe(inline.parentElement);
  });

  it("V10 CPY-12 [unit]: nothing renders for undefined, null, empty and the en dash", () => {
    const { container } = renderApp(
      <>
        <CopyControl noun="digest" value={undefined} />
        <CopyControl noun="digest" value={null} />
        <CopyControl noun="digest" value="" />
        <CopyControl noun="digest" value="–" />
      </>,
    );
    expect(container.querySelector("button")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    const typeOnly = () => {
      // @ts-expect-error no disabled form
      <CopyControl noun="a" value="a" disabled />;
      // @ts-expect-error no unavailable form
      <CopyControl noun="a" value="a" unavailable={{ reason: "x" }} />;
      const named: CopyControlProps = {
        noun: "a",
        value: "a",
        // @ts-expect-error the name is computed
        "aria-label": "x",
      };
      void named;
    };
    void typeOnly;
  });

  it("V11 CPY-14 [keyboard]: the value then the control is one adjacent tab pair", async () => {
    const user = mkUser();
    renderApp(
      <>
        <a href="#a">Before</a>
        <code tabIndex={0}>sha256:9f2c41…e41a</code>
        {digest()}
        <a href="#b">After</a>
      </>,
    );
    await user.tab();
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(button());
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("link", { name: "After" }),
    );
  });

  it("V12 CPY-07 [unit][lint]: secret without SecretCopyScope throws in development; inside the scope it copies", async () => {
    errors.mockImplementation(() => { });
    expect(() =>
      render(
        <AppProviders>
          <CopyControl noun="token" value="tok" secret />
        </AppProviders>,
      ),
    ).toThrow(/SecretCopyScope/);
    errors.mockClear();
    renderApp(
      <SecretCopyScope>
        <CopyControl noun="token" value={() => "kur_live_full"} secret />
      </SecretCopyScope>,
    );
    await press(button("Copy token"));
    expect(writeText).toHaveBeenCalledWith("kur_live_full");
    await tick(200);
    expect(polite().textContent).toBe("Copied token");
    expect(polite().textContent).not.toContain("kur_live");
  });

  it("V13 CPY-13 [axe][lint]: a sibling layout has no nested-interactive violation; nesting warns once", async () => {
    const { container, unmount } = renderApp(
      <div>
        <code>{DIGEST}</code>
        {digest()}
      </div>,
    );
    vi.useRealTimers();
    expect(await axe(container)).toHaveNoViolations();
    expect(warns).not.toHaveBeenCalled();
    unmount();
    renderApp(
      <>
        <a href="#x">
          <CopyControl noun="digest" value="a" />
        </a>
        <button type="button">
          <CopyControl noun="hostname" value="b" />
        </button>
      </>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    errors.mockClear(); // React warns about a button inside a link, on purpose here
  });

  it("V14 CPY-15 [unit]: only the copy, check and warning glyphs, only the allow and block colour tokens", () => {
    renderApp(digest());
    const el = button();
    expect(
      el.querySelectorAll('[data-slot="copy-control-glyph"] svg'),
    ).toHaveLength(3);
    expect(el.className).toContain("text-verdict-allow");
    expect(el.className).toContain("text-verdict-block");
    expect(el.className).not.toMatch(/text-(red|green|amber|blue)-/);
    expect(el.className).toContain("motion-reduce:transition-none");
  });

  it("V15 CC-12, CC-13, CC-14, CC-20, CC-36 [unit]: ref, className last, style, data attributes, messages", async () => {
    const ref = createRef<HTMLButtonElement>();
    renderApp(
      <CopyControl
        ref={ref}
        noun="digest"
        value={DIGEST}
        className="ms-4"
        style={{ opacity: 0.9 }}
        data-probe="x"
        messages={{
          copyLabel: (noun) => `Copier ${noun}`,
          copiedAnnouncement: (noun) => `${noun} copie`,
        }}
      />,
    );
    const el = screen.getByRole("button", { name: "Copier digest" });
    expect(ref.current).toBe(el);
    expect(el.className.endsWith("ms-4")).toBe(true);
    expect(el.style.opacity).toBe("0.9");
    expect(el.dataset.probe).toBe("x");
    expect(el.dataset.slot).toBe("copy-control");
    expect(el.dataset.state).toBe("idle");
    await press(el);
    await tick(200);
    expect(polite().textContent).toBe("digest copie");
  });

  it("V16 CC-23 [unit]: native onClick runs first and preventDefault cancels the copy", async () => {
    const order: string[] = [];
    const first = vi.fn((e: React.MouseEvent) => {
      order.push("native");
      e.preventDefault();
    });
    renderApp(digest({ onClick: first }));
    await press(button());
    expect(first).toHaveBeenCalledTimes(1);
    expect(writeText).not.toHaveBeenCalled();
    expect(state(button())).toBe("idle");
  });

  it("V17 CPY-01, CPY-11 [unit]: nothing is hover-revealed", () => {
    renderApp(
      <>
        {digest()}
        <CopyControl noun="command" value="c" variant="labelled" />
      </>,
    );
    for (const el of [button(), button("Copy command")]) {
      expect(el.className).not.toMatch(/group-hover:|(^|\s)opacity-0/);
      const active = el.querySelector(
        '[data-slot="copy-control-glyph"] [data-on="true"]',
      );
      expect(active?.className).not.toMatch(/(^|\s)opacity-0|invisible|hidden/);
    }
  });

  it("V18 CC-45 [unit]: idle, copied and failed pass axe with no console.error", async () => {
    vi.useRealTimers();
    const click = async (el: HTMLElement) => {
      await act(async () => {
        fireEvent.click(el);
        await new Promise((resolve) => setTimeout(resolve, 0));
      });
    };
    const { container } = renderApp(
      <>
        {digest()}
        <CopyControl noun="command" value="c" variant="labelled" />
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
    await click(button());
    expect(state(button())).toBe("copied");
    expect(await axe(container)).toHaveNoViolations();
    stubClipboard("reject", { execOk: false });
    await click(button("Copy command"));
    expect(state(button("Copy command"))).toBe("failed");
    expect(await axe(container)).toHaveNoViolations();
  });
});
