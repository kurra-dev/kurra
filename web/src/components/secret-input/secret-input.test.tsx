import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { createRef, useState } from "react";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";

import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  SECRET_MASK_LENGTH,
  SECRET_REVEAL_TIMEOUT_MS,
  SecretInput,
  type SecretInputProps,
} from "./index";

// A fixture secret: no assertion or announcement in this file may contain it outside the field itself.
const FIXTURE = "npm_FIXTURE0123456789abcdef";
const TOKEN = "kur_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8s9t0u1v2w3x4";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
let writeText: ReturnType<typeof vi.fn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  try {
    // V17 [CC-45]: no console.error during any case.
    expect(errors).not.toHaveBeenCalled();
  } finally {
    errors.mockRestore();
    warns.mockRestore();
    vi.restoreAllMocks();
    vi.useRealTimers();
    // A failed assertion above must not leave this case's tree mounted for the next one (LVR-01).
    cleanup();
  }
});

// Type-only cases: never called (V2, V12).
export function typeOnly() {
  // @ts-expect-error data-secret is fixed (SEC-01, G-55).
  void (<SecretInput aria-label="x" data-secret />);
  // @ts-expect-error autoComplete is fixed.
  void (<SecretInput aria-label="x" autoComplete="on" />);
  // @ts-expect-error type is fixed.
  void (<SecretInput aria-label="x" type="text" />);
  // @ts-expect-error pattern is forbidden (SEC-08).
  void (<SecretInput aria-label="x" pattern="[a-z]+" />);
  // @ts-expect-error maxLength is forbidden (SEC-08).
  void (<SecretInput aria-label="x" maxLength={10} />);
  // @ts-expect-error a stored secret has no value (SEC-02).
  void (<SecretInput variant="stored" updatedAt="" value="x" />);
  // @ts-expect-error created-once is not a form value.
  void (<SecretInput variant="created-once" value="x" name="t" />);
}

const NAME = "Access token for npmjs";
const entry = (props: Partial<SecretInputProps> = {}) => (
  <SecretInput aria-label={NAME} {...(props as object)} />
);
const input = () => screen.getByLabelText(NAME) as HTMLInputElement;
const toggle = () =>
  screen.getByRole("button", { name: /^(Show|Hide) value$/ });
const AGO = new Date(Date.now() - 3 * 86_400_000).toISOString();
const stored = (props: Record<string, unknown> = {}) => (
  <SecretInput
    variant="stored"
    aria-label={NAME}
    updatedAt={AGO}
    {...(props as object)}
  />
);
const once = (props: Record<string, unknown> = {}) => (
  <SecretInput
    variant="created-once"
    aria-label="Token value"
    value={TOKEN}
    {...(props as object)}
  />
);

function stubClipboard() {
  writeText = vi.fn(() => Promise.resolve());
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  Object.defineProperty(window, "isSecureContext", {
    configurable: true,
    value: true,
  });
}

describe("secret-input", () => {
  it("V1 CC-12 CC-13 CC-14 R-09 [unit]: ref reaches the input, the value box and the root; className and style on the root; inputClassName on the input", () => {
    const inputRef = createRef<HTMLInputElement>();
    const { container, rerender } = renderWithProviders(
      entry({
        ref: inputRef,
        className: "mt-4",
        style: { opacity: 0.9 },
        inputClassName: "tracking-wide",
      }),
    );
    expect(inputRef.current).toBe(input());
    const root = container.querySelector('[data-slot="secret-input"]')!;
    expect(root).toHaveClass("mt-4");
    expect(root.className.split(" ").at(-1)).toBe("mt-4");
    expect(root).toHaveStyle({ opacity: "0.9" });
    expect(input()).toHaveClass("tracking-wide");

    const boxRef = createRef<HTMLDivElement>();
    rerender(once({ ref: boxRef }));
    expect(boxRef.current).toBe(
      container.querySelector('[data-slot="secret-input-value"]'),
    );

    const rootRef = createRef<HTMLDivElement>();
    rerender(stored({ ref: rootRef }));
    expect(rootRef.current).toBe(
      container.querySelector('[data-slot="secret-input"]'),
    );
  });

  it("V2 SEC-01 [unit][lint]: entry is a password field with the off-switches, data-secret on the root, no consumer override", () => {
    const { container } = renderWithProviders(
      entry({
        ...({
          "data-secret": "no",
          autoComplete: "on",
          type: "text",
        } as object),
      }),
    );
    const el = input();
    expect(el).toHaveAttribute("type", "password");
    expect(el).toHaveAttribute("autocomplete", "off");
    expect(el).toHaveAttribute("spellcheck", "false");
    expect(el).toHaveAttribute("autocapitalize", "none");
    expect(el).toHaveAttribute("data-1p-ignore");
    expect(el).toHaveAttribute("data-lpignore", "true");
    const root = container.querySelector('[data-slot="secret-input"]')!;
    expect(root).toHaveAttribute("data-secret", "");
    expect(root).toHaveAttribute("data-variant", "entry");
    expect(root).toHaveAttribute("data-density", "comfortable");
  });

  it("V3 SEC-02 SEC-03 [unit]: stored renders no input, no value and exactly 12 dots; the toggle is absent until the person types and for a prefilled value", async () => {
    const view = renderWithProviders(stored());
    expect(view.container.querySelector("input")).toBeNull();
    expect(view.container.innerHTML).not.toContain("value=");
    const mask = view.container.querySelector(
      '[data-slot="secret-input-mask"]',
    )!;
    expect(mask).toHaveAttribute("aria-hidden", "true");
    expect(mask.textContent).toBe("•".repeat(SECRET_MASK_LENGTH));
    expect(SECRET_MASK_LENGTH).toBe(12);
    view.unmount();

    const fresh = renderWithProviders(entry());
    expect(screen.queryByRole("button", { name: /credential/ })).toBeNull();
    await fresh.user.type(input(), FIXTURE);
    expect(toggle()).toHaveAccessibleName("Show value");
    fresh.unmount();

    renderWithProviders(entry({ value: FIXTURE }));
    expect(screen.queryByRole("button", { name: /credential/ })).toBeNull();
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("prefilled"));
  });

  it("V4 SEC-03 [axe][keyboard]: toggle name, aria-pressed, Visible text when revealed, Tab order input then toggle then Clear", async () => {
    const { user, container } = renderWithProviders(
      entry({ onClear: () => { } }),
    );
    await user.type(input(), FIXTURE);
    const t = toggle();
    expect(t).toHaveAttribute("aria-pressed", "false");
    const visible = container.querySelector(
      '[data-slot="secret-input-visible"]',
    )!;
    expect(visible).toHaveClass("invisible");
    await user.click(t);
    expect(toggle()).toHaveAccessibleName("Hide value");
    expect(toggle()).toHaveAttribute("aria-pressed", "true");
    expect(input()).toHaveAttribute("type", "text");
    expect(visible).not.toHaveClass("invisible");
    expect(visible).toHaveTextContent("Visible");
    expect(await axe(container)).toHaveNoViolations();

    await user.click(input());
    await user.tab();
    expect(toggle()).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Clear value" })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(input()).toHaveValue("");
    expect(input()).toHaveFocus();
  });

  it("V5 SEC-04 [unit]: re-masks on focus leaving the component, on a hidden tab and after 30 s; focus on the toggle keeps it", async () => {
    const { user } = renderWithProviders(
      <>
        {entry()}
        <button type="button">Outside</button>
      </>,
    );
    await user.type(input(), FIXTURE);
    await user.click(toggle());
    expect(input()).toHaveAttribute("type", "text");
    await user.click(input());
    await user.tab();
    expect(toggle()).toHaveFocus();
    expect(input()).toHaveAttribute("type", "text");
    await user.tab();
    expect(screen.getByRole("button", { name: "Outside" })).toHaveFocus();
    expect(input()).toHaveAttribute("type", "password");

    await user.click(toggle());
    expect(input()).toHaveAttribute("type", "text");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "hidden",
    });
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(input()).toHaveAttribute("type", "password");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
  });

  it("V5 SEC-04 [unit]: re-masks after 30 s (fake timers)", () => {
    vi.useFakeTimers();
    renderWithProviders(entry());
    const el = input();
    fireEvent.change(el, { target: { value: FIXTURE } });
    fireEvent.click(toggle());
    expect(input()).toHaveAttribute("type", "text");
    act(() => {
      vi.advanceTimersByTime(SECRET_REVEAL_TIMEOUT_MS - 1);
    });
    expect(input()).toHaveAttribute("type", "text");
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(input()).toHaveAttribute("type", "password");
  });

  it("V6 SEC-05 SEC-09 [unit]: created-once shows the full value, the notice and Copy; nothing is stored or re-displayed", () => {
    const push = vi.spyOn(history, "pushState");
    const set = vi.spyOn(Storage.prototype, "setItem");
    const title = document.title;
    const { container, unmount } = renderWithProviders(once());
    const box = screen.getByRole("textbox", { name: "Token value" });
    expect(box).toHaveTextContent(TOKEN);
    expect(box).toHaveAttribute("aria-readonly", "true");
    expect(box).toHaveAttribute("tabindex", "0");
    expect(box.className).toContain("[overflow-wrap:anywhere]");
    expect(container.querySelector("input")).toBeNull();
    const notice = container.querySelector(
      '[data-slot="secret-input-notice"]',
    )!;
    expect(notice).toHaveTextContent(
      "Copy this token now. Kurra won't show it again.",
    );
    expect(box.getAttribute("aria-describedby")).toContain(notice.id);
    expect(screen.getByRole("button", { name: "Copy token" })).toBeVisible();
    unmount();
    expect(document.body.innerHTML).not.toContain(TOKEN);
    expect(push).not.toHaveBeenCalled();
    expect(set).not.toHaveBeenCalled();
    expect(document.title).toBe(title);
  });

  it("V7 SEC-06 [unit][axe]: copy only through the Copy control; the announcement is the message and never the value; no key copies", async () => {
    const { user, container } = renderWithProviders(once());
    stubClipboard();
    const box = screen.getByRole("textbox", { name: "Token value" });
    box.focus();
    await user.keyboard("{Control>}c{/Control}");
    expect(writeText).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Copy token" }));
    expect(writeText).toHaveBeenCalledWith(TOKEN);
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent("Token copied"),
    );
    expect(screen.getByRole("status").textContent).not.toContain(TOKEN);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 SEC-10 [unit]: stored shows Stored, a relative time in a time element with an absolute tooltip, and Replace", async () => {
    const { container, user } = renderWithProviders(stored());
    expect(screen.getByText("Stored")).toBeVisible();
    const time = container.querySelector("time")!;
    expect(time).toHaveAttribute("datetime", AGO);
    expect(time).toHaveTextContent("Updated 3 days ago");
    expect(
      screen.getByRole("button", { name: "Replace value" }),
    ).toHaveTextContent("Replace");
    await user.hover(time);
    expect(await screen.findByRole("tooltip")).toHaveTextContent(/^\d{4}-/);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 SEC-10 [unit]: Replace shows the entry with Cancel, focus moves to the entry then back; controlled and uncontrolled parity", async () => {
    const onCancel = vi.fn();
    const onReplacingChange = vi.fn();
    const { user, container } = renderWithProviders(
      stored({ onCancel, onReplacingChange, name: "token" }),
    );
    await user.click(screen.getByRole("button", { name: /Replace/ }));
    expect(input()).toBeInTheDocument();
    expect(input()).toHaveFocus();
    expect(input()).toHaveValue("");
    expect(
      container.querySelector('[data-slot="secret-input-mask"]'),
    ).toBeNull();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(onReplacingChange.mock.calls).toEqual([[true], [false]]);
    expect(container.querySelector("input")).toBeNull();
    expect(screen.getByRole("button", { name: /Replace/ })).toHaveFocus();
  });

  it("V9 CC-22 [unit]: controlled replacing follows the prop and reports the request", async () => {
    const onReplacingChange = vi.fn();
    function Host() {
      const [replacing, set] = useState(false);
      return stored({
        replacing,
        onReplacingChange: (r: boolean) => {
          onReplacingChange(r);
          set(r);
        },
      });
    }
    const { user } = renderWithProviders(<Host />);
    await user.click(screen.getByRole("button", { name: /Replace/ }));
    expect(input()).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onReplacingChange.mock.calls).toEqual([[true], [false]]);
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("V10 SEC-12 [unit]: the Caps Lock hint shows while focused with Caps Lock on and hides on blur, or when capsLockHint is off", async () => {
    const { user, rerender } = renderWithProviders(
      <>
        {entry()}
        <button type="button">Outside</button>
      </>,
    );
    await user.click(input());
    expect(screen.queryByText("Caps Lock is on")).toBeNull();
    fireEvent.keyDown(input(), { key: "a", modifierCapsLock: true });
    expect(screen.getByText("Caps Lock is on")).toBeVisible();
    expect(input().getAttribute("aria-describedby")).toBeTruthy();
    fireEvent.keyUp(input(), { key: "CapsLock", modifierCapsLock: false });
    expect(screen.queryByText("Caps Lock is on")).toBeNull();
    fireEvent.keyDown(input(), { key: "a", modifierCapsLock: true });
    await user.click(screen.getByRole("button", { name: "Outside" }));
    expect(screen.queryByText("Caps Lock is on")).toBeNull();

    rerender(<>{entry({ capsLockHint: false })}</>);
    await user.click(input());
    fireEvent.keyDown(input(), { key: "a", modifierCapsLock: true });
    expect(screen.queryByText("Caps Lock is on")).toBeNull();
  });

  it("V11 SEC-07 [unit]: the value is in no tooltip, title, live region or error; a validation message that contains it warns", async () => {
    const validate = vi.fn((v: string) => ({
      tone: "error" as const,
      message: `Rejected ${v}`,
    }));
    const { user, container } = renderWithProviders(entry({ validate }));
    await user.type(input(), FIXTURE);
    await user.tab();
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("SEC-07"));
    for (const call of warns.mock.calls) {
      expect(String(call[0])).not.toContain(FIXTURE);
    }
    await user.hover(toggle());
    for (const tip of screen.queryAllByRole("tooltip")) {
      expect(tip.textContent).not.toContain(FIXTURE);
    }
    expect(container.querySelector("[title]")).toBeNull();
    expect(container.innerHTML).not.toContain(`title="${FIXTURE}`);
    for (const live of screen.queryAllByRole("status")) {
      expect(live.textContent).not.toContain(FIXTURE);
    }
  });

  it("V12 SEC-08 [unit]: a 60-character paste is accepted; no strength meter, no complexity message", async () => {
    const long = "a".repeat(60);
    const { user, container } = renderWithProviders(entry());
    await user.click(input());
    await user.paste(long);
    expect(input()).toHaveValue(long);
    expect(
      container.querySelector('[role="meter"],[role="progressbar"]'),
    ).toBeNull();
    expect(container.textContent).not.toMatch(/strong|weak|complex/i);
  });

  it("V13 SEC-13 [keyboard][unit]: copyControlRef reaches Copy; no timer dismisses the created-once view", () => {
    const copyRef = createRef<HTMLButtonElement>();
    renderWithProviders(once({ copyControlRef: copyRef }));
    vi.useFakeTimers();
    expect(copyRef.current).toBe(
      screen.getByRole("button", { name: "Copy token" }),
    );
    // Inside act: after an earlier case's Tab, the focus gate lets the Copy tooltip open on this focus.
    act(() => copyRef.current?.focus());
    expect(copyRef.current).toHaveFocus();
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(
      screen.getByRole("textbox", { name: "Token value" }),
    ).toHaveTextContent(TOKEN);
    expect(copyRef.current).toBeInTheDocument();
  });

  it("V14 CC-25 [unit]: entry name reaches FormData; created-once has no name and no input", async () => {
    const { container, user } = renderWithProviders(
      <form>{entry({ name: "token" })}</form>,
    );
    await user.type(input(), FIXTURE);
    const data = new FormData(container.querySelector("form")!);
    expect(data.get("token")).toBe(FIXTURE);
  });

  it("V14 CC-25 [unit]: created-once has no name and no input", () => {
    const { container } = renderWithProviders(once());
    expect(container.querySelector("[name]")).toBeNull();
    expect(container.querySelector("input")).toBeNull();
  });

  it("V14 CC-25 [unit]: a secret is kept exactly as typed, spaces included", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(entry({ onValueChange }));
    await user.type(input(), " a b ");
    await user.tab();
    expect(input()).toHaveValue(" a b ");
  });

  it("V15 CC-27 [unit]: unavailable on entry and on Replace is focusable, blocked and explained", async () => {
    const { user, rerender } = renderWithProviders(
      entry({ unavailable: { reason: "Requires credentials:write" } }),
    );
    expect(input()).toHaveAttribute("data-unavailable");
    expect(input()).toHaveAttribute("readonly");
    expect(screen.queryByRole("button", { name: /credential/ })).toBeNull();
    await user.tab();
    expect(input()).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires credentials:write",
    );
    rerender(stored({ unavailable: { reason: "Requires credentials:write" } }));
    const replace = screen.getByRole("button", { name: "Replace value" });
    expect(replace).toHaveAttribute("aria-disabled", "true");
    await user.click(replace);
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("V16 CC-36 [unit]: messages override each key", async () => {
    const messages = {
      showLabel: "S1",
      hideLabel: "H1",
      visibleLabel: "V1",
      clearLabel: "C1",
      capsLockHint: "K1",
      onceOnlyNotice: "N1",
      copiedAnnouncement: "A1",
      copyNoun: "n1",
      setLabel: "T1",
      replaceLabel: "R1",
      replaceShort: "RS",
      cancelLabel: "X1",
      updatedLabel: (r: string) => `U ${r}`,
    };
    const { user, unmount } = renderWithProviders(
      entry({ messages, onClear: () => { } }),
    );
    await user.type(input(), "a");
    await user.click(screen.getByRole("button", { name: "S1" }));
    expect(screen.getByRole("button", { name: "H1" })).toBeInTheDocument();
    expect(screen.getByText("V1")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "C1" })).toBeInTheDocument();
    fireEvent.keyDown(input(), { key: "a", modifierCapsLock: true });
    expect(screen.getByText("K1")).toBeInTheDocument();
    unmount();

    cleanup();
    const o = renderWithProviders(once({ messages }));
    expect(screen.getByText("N1")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy n1" })).toBeInTheDocument();
    stubClipboard();
    await o.user.click(screen.getByRole("button", { name: "Copy n1" }));
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent("A1"),
    );
    o.unmount();

    cleanup();
    const s = renderWithProviders(stored({ messages }));
    expect(screen.getByText("T1")).toBeInTheDocument();
    expect(screen.getByText(/^U 3 days ago$/)).toBeInTheDocument();
    await s.user.click(screen.getByRole("button", { name: "R1" }));
    expect(screen.getByRole("button", { name: "X1" })).toBeInTheDocument();
  });

  it("V17 CC-45 [axe]: no violations in every variant and state", async () => {
    const a = renderWithProviders(entry({ invalid: true }));
    expect(await axe(a.container)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(entry({ disabled: true }));
    expect(await axe(b.container)).toHaveNoViolations();
    b.unmount();
    const c = renderWithProviders(once());
    expect(await axe(c.container)).toHaveNoViolations();
    c.unmount();
    const d = renderWithProviders(stored());
    expect(await axe(d.container)).toHaveNoViolations();
    d.unmount();
    const e = renderWithProviders(stored({ defaultReplacing: true }));
    expect(await axe(e.container)).toHaveNoViolations();
  });

  it("V18 SEC-11 [unit]: rendering inside a table row, drawer content or toast warns once", () => {
    const { rerender } = renderWithProviders(
      <div data-slot="table-row">{entry()}</div>,
    );
    expect(
      warns.mock.calls.filter((c) => String(c[0]).includes("SEC-11")),
    ).toHaveLength(1);
    rerender(<div data-slot="drawer-content">{entry()}</div>);
    rerender(<div data-slot="toast-item">{once()}</div>);
    expect(
      warns.mock.calls.filter((c) => String(c[0]).includes("SEC-11")),
    ).toHaveLength(1);
  });

  it("CC-26 [unit]: inside a Field the label names the input and the created-once box", () => {
    const { rerender } = renderWithProviders(
      <Field>
        <FieldLabel>Access token for npmjs</FieldLabel>
        <FieldDescription>Create a read-only token.</FieldDescription>
        <SecretInput />
      </Field>,
    );
    const el = screen.getByLabelText("Access token for npmjs");
    expect(el).toHaveAttribute("type", "password");
    expect(el.getAttribute("aria-describedby")).toBeTruthy();
    rerender(
      <Field>
        <FieldLabel>New token</FieldLabel>
        <SecretInput variant="created-once" value={TOKEN} />
      </Field>,
    );
    expect(
      screen.getByRole("textbox", { name: "New token" }),
    ).toHaveTextContent(TOKEN);
  });

  it("SEC-05 [unit]: an empty onceOnlyNotice omits the notice for a consumer that frames it elsewhere", () => {
    const { container } = renderWithProviders(
      once({ messages: { onceOnlyNotice: "" } }),
    );
    expect(
      container.querySelector('[data-slot="secret-input-notice"]'),
    ).toBeNull();
  });

  it("SEC-02 [unit]: the stored replace step never shows or prefills the old secret", async () => {
    const { user, container } = renderWithProviders(stored());
    await user.click(screen.getByRole("button", { name: /Replace/ }));
    expect(within(container).getByLabelText(NAME)).toHaveValue("");
    expect(container.innerHTML).not.toContain(FIXTURE);
  });

  it("P9 SEC-07 [lint]: production sources never log, toast, push history or touch the page title", () => {
    const dir = __dirname;
    const files = readdirSync(dir).filter(
      (f) => /\.(ts|tsx)$/.test(f) && !/\.(test|states)\./.test(f),
    );
    expect(files.length).toBeGreaterThan(3);
    for (const file of files) {
      const text = readFileSync(join(dir, file), "utf8");
      expect(text, file).not.toMatch(/\bconsole\./);
      expect(text, file).not.toMatch(/\btoast\(/);
      expect(text, file).not.toMatch(/\bhistory\./);
      expect(text, file).not.toMatch(/document\.title/);
      expect(text, file).not.toMatch(/localStorage|sessionStorage/);
    }
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <>
        <SecretInput aria-label="Fixture entry" defaultValue="" />
        <SecretInput
          variant="stored"
          aria-label="Fixture stored"
          updatedAt={AGO}
        />
        <SecretInput
          variant="created-once"
          aria-label="Fixture token"
          value={TOKEN}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    await user.type(screen.getByLabelText("Fixture entry"), "x");
    await user.click(screen.getAllByRole("button")[0] as HTMLElement);
    expect(
      untranslatedText(container, {
        // "Copy" and "Copied" come from the copy control, which has its own catalog entries.
        allow: [
          "Fixture entry",
          "Fixture stored",
          "Fixture token",
          TOKEN,
          "Copy",
          "Copied",
        ],
      }),
    ).toEqual([]);
  });
});
