import { readFileSync, readdirSync } from "node:fs";
import { createRef, useState } from "react";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders as render } from "@/test/render";

import {
  MASK_LENGTH,
  MAX_VISIBLE_SNIPPET_TABS,
  REVEAL_TIMEOUT_MS,
  SecretRevealDialog,
  SecretRevealStep,
  type SecretRevealDismissGuard,
  type SecretRevealStepProps,
  type SecretSnippet,
} from "./index";

const SECRET = "kur_9f2c7Qm3vT1xLd0aZbN8pYc2WkE5hRfUj4Gs";
const REST = SECRET.slice("kur_9f2c".length);

const snippet = (
  ecosystem: string,
  label: string,
  code = "",
): SecretSnippet => ({
  ecosystem,
  label,
  language: "shell",
  code: code || `# ${label}\nclient login --token $KURRA_TOKEN`,
});
const six = [
  snippet("npm", "npm"),
  snippet("pypi", "PyPI"),
  snippet("go", "Go"),
  snippet("cargo", "Cargo"),
  snippet("oci", "OCI (Docker)"),
  snippet("terraform", "Terraform"),
];
const seven = [...six, snippet("nuget", "NuGet")];

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let writeText: ReturnType<typeof vi.fn>;
let exec: ReturnType<typeof vi.fn>;

let rejecting = false;
function stubClipboard(reject = rejecting) {
  rejecting = reject;
  writeText = vi.fn(() =>
    reject ? Promise.reject(new Error("denied")) : Promise.resolve(),
  );
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  Object.defineProperty(window, "isSecureContext", {
    configurable: true,
    value: true,
  });
  exec = vi.fn(() => !reject);
  document.execCommand = exec as unknown as typeof document.execCommand;
}

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  stubClipboard(false);
});
afterEach(() => {
  // V17 [CC-45]: no console.error (the omitted-snippet case expects its own and clears the spy).
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

// userEvent.setup() installs its own clipboard stub, so ours goes in after it.
function renderWithProviders(ui: Parameters<typeof render>[0]) {
  const view = render(ui);
  stubClipboard();
  return view;
}

type Guard = SecretRevealDismissGuard & { ask: () => boolean };
function makeGuard(): Guard {
  let blocks: (() => boolean) | null = null;
  return {
    register: (fn) => {
      blocks = fn;
      return () => {
        if (blocks === fn) blocks = null;
      };
    },
    ask: () => blocks?.() ?? false,
  };
}

type StepOverrides = Partial<Omit<SecretRevealStepProps, "kind">> & {
  kind?: SecretRevealStepProps["kind"];
};
function step(
  over: StepOverrides = {},
  guard: SecretRevealDismissGuard = makeGuard(),
) {
  return (
    <SecretRevealStep
      kind="token"
      title="Token created"
      secret={SECRET}
      prefix="kur_9f2c"
      tenant="Tenant platform-team"
      meta={{
        name: "ci-platform",
        scope: "packages:read",
        expiry: "Expires in 90 days",
      }}
      snippets={six}
      onDone={() => {}}
      onCleared={() => {}}
      dismissGuard={guard}
      {...(over as object)}
    />
  );
}

const input = () =>
  document.querySelector<HTMLInputElement>(
    '[data-slot="secret-reveal-secret"] input',
  )!;
const reveal = () =>
  screen.getByRole("button", { name: /^(Reveal|Hide) token$/ });
const copy = () => screen.getByRole("button", { name: "Copy token" });
const done = () => screen.getByRole("button", { name: "Done" });
const checkbox = () => screen.getByRole("checkbox");
const region = () => screen.getByRole("status");
const whole = () => document.body.innerHTML;

describe("secret-reveal", () => {
  it("V1 CC-12 to CC-14, CC-20 [unit]: ref reaches the root, className last, style, data-variant, rest attributes", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      step({
        ref,
        className: "extra-class",
        style: { minWidth: 123 },
        "data-probe": "x",
      } as StepOverrides),
    );
    const root = screen.getByRole("group", { name: "Token created" });
    expect(ref.current).toBe(root);
    expect(root).toHaveAttribute("data-slot", "secret-reveal");
    expect(root).toHaveAttribute("data-variant", "token");
    expect(root).toHaveAttribute("data-probe", "x");
    expect(root.className.split(" ").pop()).toBe("extra-class");
    expect(root.style.minWidth).toBe("123px");
  });

  it("V2 CC-36 [unit]: messages override every visible string", () => {
    renderWithProviders(
      step({
        messages: {
          oneTimeNotice: () => "Once only. Save it.",
          revealLabel: "Show",
          revealName: () => "Show token",
          copyLabel: "Duplicate",
          copyName: () => "Duplicate token",
          acknowledgeLabel: () => "Saved it",
          doneLabel: "Finish",
          clipboardReminder: "Clipboard keeps it.",
          snippetNote: "Uses the env variable",
          fieldLabel: () => "Secret",
        },
      }),
    );
    expect(screen.getByText("Once only.")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Show token" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Duplicate token" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "Saved it" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Finish" })).toBeInTheDocument();
    expect(screen.getByText("Clipboard keeps it.")).toBeInTheDocument();
    expect(screen.getByText("Uses the env variable")).toBeInTheDocument();
    expect(screen.getByText("Secret")).toBeInTheDocument();
  });

  it("V3 OSR-01 [unit]: masked by default; after onCleared a re-render with no secret shows the prefix only", () => {
    function Host() {
      const [secret, setSecret] = useState<string>(SECRET);
      return step({ secret, onCleared: () => setSecret("") });
    }
    const { rerender } = renderWithProviders(<Host />);
    expect(reveal()).toHaveAttribute("aria-pressed", "false");
    expect(whole()).not.toContain(REST);
    rerender(step({ secret: "" }));
    expect(screen.getByText("kur_9f2c")).toBeInTheDocument();
    expect(input().value).toBe("");
    expect(whole()).not.toContain(REST);
    expect(screen.queryByRole("button", { name: "Copy token" })).toBeNull();
  });

  it("V4 OSR-01, OSR-10 [unit]: masked, textContent and input.value never hold the secret; a second mount is masked after a prior reveal", async () => {
    const first = renderWithProviders(step());
    expect(document.body.textContent).not.toContain(REST);
    expect(input().value).toBe("");
    expect(input().placeholder).toBe(" " + "●".repeat(MASK_LENGTH));
    await first.user.click(reveal());
    expect(input().value).toBe(REST);
    first.unmount();
    renderWithProviders(step());
    expect(reveal()).toHaveAttribute("aria-pressed", "false");
    expect(input().value).toBe("");
    expect(document.body.textContent).not.toContain(REST);
  });

  it("V5 OSR-01 [unit][keyboard]: Reveal toggles aria-pressed and label; the value shows only while revealed", async () => {
    const { user } = renderWithProviders(step());
    const button = reveal();
    expect(button).toHaveAttribute("aria-pressed", "false");
    button.focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("button", { name: "Hide token" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(input().value).toBe(REST);
    await user.keyboard(" ");
    expect(reveal()).toHaveAttribute("aria-pressed", "false");
    expect(input().value).toBe("");
    expect(screen.getByText("Reveal")).toBeInTheDocument();
  });

  it("V6 OSR-07 [unit]: 60 000 ms re-masks, a hidden page re-masks, unmount calls onCleared", async () => {
    expect(REVEAL_TIMEOUT_MS).toBe(60_000);
    vi.useFakeTimers();
    vi.stubGlobal("jest", { advanceTimersByTime: vi.advanceTimersByTime });
    const onCleared = vi.fn();
    const view = renderWithProviders(step({ onCleared }));
    fireEvent.click(reveal());
    expect(input().value).toBe(REST);
    act(() => {
      vi.advanceTimersByTime(REVEAL_TIMEOUT_MS - 1);
    });
    expect(input().value).toBe(REST);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(input().value).toBe("");

    fireEvent.click(reveal());
    expect(input().value).toBe(REST);
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "hidden",
    });
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(input().value).toBe("");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });

    expect(onCleared).not.toHaveBeenCalled();
    view.unmount();
    expect(onCleared).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  it("V7 OSR-02 [unit]: Copy works while masked, Copied resets at 1600 ms, the live region never holds the value", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("jest", { advanceTimersByTime: vi.advanceTimersByTime });
    renderWithProviders(step());
    expect(input().value).toBe("");
    await act(async () => {
      fireEvent.click(copy());
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    expect(writeText).toHaveBeenCalledWith(SECRET);
    expect(copy()).toHaveAttribute("data-state", "copied");
    expect(copy().querySelector("[data-text]")).toHaveAttribute(
      "data-text",
      "Copied",
    );
    expect(region().textContent).toBe("Token copied");
    expect(region().textContent).not.toContain(REST);
    act(() => {
      vi.advanceTimersByTime(1399);
    });
    expect(copy()).toHaveAttribute("data-state", "copied");
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(copy()).toHaveAttribute("data-state", "idle");
    vi.unstubAllGlobals();
  });

  it("V8 OSR-02 [unit]: a copy failure shows the inline text; no value in a tooltip, toast or title", async () => {
    const { user } = renderWithProviders(step());
    stubClipboard(true);
    await user.click(copy());
    expect(
      await screen.findByText(
        "Couldn't copy. Reveal the value and copy it manually.",
      ),
    ).toBeInTheDocument();
    expect(document.title).not.toContain(REST);
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(document.querySelector("[data-slot=toast-item]")).toBeNull();
    expect(whole()).not.toContain(REST);
  });

  it("V9 OSR-06 [unit]: Done is unavailable with its reason until acknowledged; onDone is not called", async () => {
    const onDone = vi.fn();
    const onCleared = vi.fn();
    const onAcknowledgedChange = vi.fn();
    const { user } = renderWithProviders(
      step({ onDone, onCleared, onAcknowledgedChange }),
    );
    const button = done();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-unavailable");
    const reason = button.getAttribute("aria-describedby")!;
    expect(document.getElementById(reason)).toHaveTextContent(
      "Select the checkbox to confirm before closing.",
    );
    await user.click(button);
    expect(onDone).not.toHaveBeenCalled();
    await user.click(checkbox());
    expect(onAcknowledgedChange).toHaveBeenLastCalledWith(true);
    expect(done()).not.toHaveAttribute("aria-disabled");
    await user.click(done());
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(onCleared).toHaveBeenCalledTimes(1);
  });

  it("V10 OSR-06 [keyboard][unit]: a dismiss attempt unacknowledged moves focus to the checkbox with a warning strip and no second dialog", async () => {
    const guard = makeGuard();
    const { user } = renderWithProviders(step({}, guard));
    expect(screen.queryByText(/can't be shown again/)).toBeNull();
    let blocked = false;
    act(() => {
      blocked = guard.ask();
    });
    expect(blocked).toBe(true);
    expect(checkbox()).toHaveFocus();
    const warning = screen.getByText(
      "This token can't be shown again. Select the checkbox to confirm before closing.",
    );
    expect(warning.closest("[data-slot=inline-alert]")).toHaveAttribute(
      "data-tone",
      "warning",
    );
    expect(checkbox().getAttribute("aria-describedby")).toBe(
      warning.closest("[data-slot=inline-alert]")!.id,
    );
    expect(screen.queryAllByRole("dialog")).toHaveLength(0);
    await user.click(checkbox());
    expect(screen.queryByText(/can't be shown again/)).toBeNull();
    let again = true;
    act(() => {
      again = guard.ask();
    });
    expect(again).toBe(false);
  });

  it("V10 OSR-06 [keyboard][unit]: in the dialog Escape, the close control and the scrim never close an unacknowledged reveal", async () => {
    const onOpenChange = vi.fn();
    const onDone = vi.fn();
    const { user } = renderWithProviders(
      <SecretRevealDialog
        defaultOpen
        onOpenChange={onOpenChange}
        onDone={onDone}
        kind="token"
        title="Token created"
        secret={SECRET}
        prefix="kur_9f2c"
        tenant="Tenant platform-team"
        meta={{
          name: "ci-platform",
          scope: "packages:read",
          expiry: "Expires in 90 days",
        }}
        snippets={six}
        onCleared={() => {}}
      />,
    );
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    await waitFor(() => expect(copy()).toHaveFocus());
    await user.keyboard("{Escape}");
    expect(checkbox()).toHaveFocus();
    expect(screen.getByText(/can't be shown again/)).toBeInTheDocument();
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(onOpenChange).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(onOpenChange).not.toHaveBeenCalled();

    fireEvent.pointerDown(document.body);
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(onOpenChange).not.toHaveBeenCalled();

    await user.click(checkbox());
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("V11 OSR-07 [unit]: Done fires onCleared and the caller's state leaves no secret in the DOM", async () => {
    const onDone = vi.fn();
    function Host() {
      const [secret, setSecret] = useState<string>(SECRET);
      return step({ secret, onDone, onCleared: () => setSecret("") });
    }
    const { user } = renderWithProviders(<Host />);
    await user.click(reveal());
    expect(input().value).toBe(REST);
    await user.click(checkbox());
    await user.click(done());
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(input().value).toBe("");
    expect(whole()).not.toContain(REST);
  });

  it("V12 OSR-05 [visual][unit]: seven snippets give six tabs plus More; arrows, Home and End move; More swaps a tab in", async () => {
    expect(MAX_VISIBLE_SNIPPET_TABS).toBe(6);
    const { user } = renderWithProviders(step({ snippets: seven }));
    const tabs = screen
      .getAllByRole("tab")
      .filter((t) => t.textContent !== "More");
    expect(tabs.map((t) => t.textContent)).toEqual([
      "npm",
      "PyPI",
      "Go",
      "Cargo",
      "OCI (Docker)",
      "Terraform",
    ]);
    expect(screen.getByRole("tab", { name: /More/ })).toBeInTheDocument();
    act(() => tabs[0]!.focus());
    await user.keyboard("{ArrowRight}");
    expect(tabs[1]).toHaveFocus();
    expect(tabs[1]).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{End}");
    expect(tabs[5]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(tabs[0]).toHaveFocus();
    await user.click(screen.getByRole("tab", { name: /More/ }));
    await user.click(await screen.findByRole("menuitem", { name: "NuGet" }));
    const after = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(after).toContain("NuGet");
    expect(after).not.toContain("Terraform");
    expect(screen.getByRole("tab", { name: "NuGet" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("V12 OSR-05 [unit]: six snippets have no More; the Tab order runs Copy, Reveal, tabs, snippet Copy, checkbox, Done", async () => {
    const { user } = renderWithProviders(step());
    expect(screen.queryByRole("tab", { name: /More/ })).toBeNull();
    const order: HTMLElement[] = [];
    act(() => (document.body.querySelector("button") as HTMLElement).focus());
    for (let i = 0; i < 24; i++) {
      await user.tab();
      order.push(document.activeElement as HTMLElement);
    }
    const names = order.map(
      (el) => el.getAttribute("aria-label") ?? el.textContent ?? "",
    );
    const at = (needle: RegExp) => names.findIndex((n) => needle.test(n));
    const wanted = [
      /^Copy token$/,
      /token$/,
      /^npm$/,
      /Copy snippet/,
      /copied this token/,
      /^Done$/,
    ];
    let last = -1;
    for (const needle of wanted) {
      const i = names.findIndex((n, idx) => idx > last && needle.test(n));
      expect(i, String(needle)).toBeGreaterThan(last);
      last = i;
    }
    expect(at(/^Copy token$/)).toBeLessThan(at(/^(Reveal|Hide) token$/));
  });

  it("V13 OSR-04 [unit][lint]: snippet Copy copies the code with $KURRA_TOKEN; a snippet that contains the secret is not rendered and logs in dev", async () => {
    const first = renderWithProviders(step());
    const { user } = first;
    await user.click(screen.getByRole("button", { name: "Copy snippet" }));
    expect(writeText).toHaveBeenCalledWith(six[0]!.code);
    expect(six[0]!.code).toContain("$KURRA_TOKEN");
    expect(whole()).not.toContain(REST);

    first.unmount();
    const leaky = snippet("cargo", "Leaky", `token = ${SECRET}`);
    renderWithProviders(step({ snippets: [six[0]!, leaky] }));
    expect(screen.queryByRole("tab", { name: "Leaky" })).toBeNull();
    expect(errors).toHaveBeenCalledTimes(1);
    expect(String(errors.mock.calls[0]![0])).not.toContain(REST);
    errors.mockClear();
  });

  it("V14 OSR-03 [unit][axe]: data-secret, autocomplete off, spellcheck false, readonly, not a password input", async () => {
    const { container } = renderWithProviders(step());
    const box = document.querySelector("[data-slot=secret-reveal-secret]")!;
    expect(box).toHaveAttribute("data-secret");
    const field = input();
    expect(field).toHaveAttribute("autocomplete", "off");
    expect(field).toHaveAttribute("spellcheck", "false");
    expect(field).toHaveAttribute("readonly");
    expect(field.type).toBe("text");
    expect(container.querySelector('input[type="password"]')).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V15 OSR-08 [visual]: the one-time notice is an InlineAlert with icon and text, not a Toast; prefix, scope, expiry and tenant show", () => {
    renderWithProviders(step());
    const alert = screen
      .getByText("This token is shown once.")
      .closest("[data-slot=inline-alert]")!;
    expect(alert).toHaveAttribute("data-tone", "warning");
    expect(alert.querySelector("svg")).not.toBeNull();
    expect(alert).not.toHaveAttribute("role");
    expect(document.querySelector("[data-slot=toast-item]")).toBeNull();
    expect(screen.getByText("kur_9f2c")).toBeInTheDocument();
    expect(screen.getByText("packages:read")).toBeInTheDocument();
    expect(screen.getByText("Expires in 90 days")).toBeInTheDocument();
    expect(screen.getByText("ci-platform")).toBeInTheDocument();
    expect(screen.getByText("Tenant platform-team")).toBeInTheDocument();
  });

  it("V16 OSR-09 [axe][unit]: no accessible name, title or live region ever holds the value", async () => {
    const { user } = renderWithProviders(step());
    await user.click(reveal());
    await user.click(copy());
    const named = Array.from(
      document.querySelectorAll("[aria-label],[title],[aria-labelledby]"),
    );
    for (const el of named) {
      expect(el.getAttribute("aria-label") ?? "").not.toContain(REST);
      expect(el.getAttribute("title") ?? "").not.toContain(REST);
    }
    for (const live of document.querySelectorAll(
      "[role=status],[role=alert],[aria-live]",
    )) {
      expect(live.textContent).not.toContain(REST);
    }
    expect(input().getAttribute("aria-label")).toBe("Token");
    await user.click(reveal());
    expect(input().getAttribute("aria-label")).toBe("Token, masked");
  });

  it("V17 CC-45 [axe]: masked, revealed, warned and acknowledged have no violations", async () => {
    const guard = makeGuard();
    const { container, user } = renderWithProviders(step({}, guard));
    expect(await axe(container)).toHaveNoViolations();
    await user.click(reveal());
    expect(await axe(container)).toHaveNoViolations();
    act(() => {
      guard.ask();
    });
    expect(await axe(container)).toHaveNoViolations();
    await user.click(checkbox());
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V18 OSR-02 [unit]: the clipboard reminder renders once under the field for a token and a signing key, is absent without a secret, holds no value and is overridable", () => {
    const line =
      "A copied secret stays on your clipboard until you copy something else.";
    const token = renderWithProviders(step());
    expect(screen.getAllByText(line)).toHaveLength(1);
    expect(line).not.toContain(REST);
    token.unmount();
    const key = renderWithProviders(
      step({ kind: "signing-key", onDownload: () => {}, snippets: undefined }),
    );
    expect(screen.getAllByText(line)).toHaveLength(1);
    key.unmount();
    const upstream = renderWithProviders(
      step({
        kind: "upstream-credential",
        secret: SECRET,
        snippets: undefined,
      }),
    );
    expect(screen.getAllByText(line)).toHaveLength(1);
    upstream.unmount();
    const none = renderWithProviders(
      step({
        kind: "upstream-credential",
        secret: undefined,
        snippets: undefined,
      }),
    );
    expect(screen.queryByText(line)).toBeNull();
    none.unmount();
    renderWithProviders(
      step({ messages: { clipboardReminder: "Custom reminder." } }),
    );
    expect(screen.getAllByText("Custom reminder.")).toHaveLength(1);
    expect(screen.queryByText(line)).toBeNull();
  });

  it("OSR-02 [unit]: the reminder sits after the field and before the meta line", () => {
    renderWithProviders(step());
    const reminder = screen.getByText(/stays on your clipboard/);
    const field = document.querySelector("[data-slot=secret-reveal-secret]")!;
    const meta = screen.getByText("ci-platform");
    expect(
      field.compareDocumentPosition(reminder) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      reminder.compareDocumentPosition(meta) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("OSR-01 [unit]: upstream credential without a secret has no field, no gate, Done enabled and the stored confirmation", async () => {
    const onDone = vi.fn();
    const { user } = renderWithProviders(
      step({
        kind: "upstream-credential",
        secret: undefined,
        snippets: undefined,
        onDone,
      }),
    );
    expect(
      document.querySelector("[data-slot=secret-reveal-secret]"),
    ).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(
      screen.getByText(
        "Kurra stored the upstream credential. It can't be shown again. To change it, replace it.",
      ),
    ).toBeInTheDocument();
    expect(done()).not.toHaveAttribute("aria-disabled");
    await user.click(done());
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("OSR-01 [unit]: an upstream credential with a secret follows the token anatomy with the gate", () => {
    renderWithProviders(
      step({
        kind: "upstream-credential",
        secret: SECRET,
        snippets: undefined,
      }),
    );
    expect(
      screen.getByRole("checkbox", { name: /credential/ }),
    ).toBeInTheDocument();
    expect(done()).toHaveAttribute("aria-disabled", "true");
    expect(screen.queryByRole("tablist")).toBeNull();
  });

  it("OSR-06 [unit]: a signing key downloads once, then Download is unavailable with its reason; a rejection reaches onError", async () => {
    const onDownload = vi.fn(async () => {});
    const first = renderWithProviders(
      step({ kind: "signing-key", onDownload, snippets: undefined }),
    );
    const { user } = first;
    await user.click(screen.getByRole("button", { name: "Download" }));
    expect(onDownload).toHaveBeenCalledTimes(1);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Download" })).toHaveAttribute(
        "aria-disabled",
        "true",
      ),
    );
    await user.click(screen.getByRole("button", { name: "Download" }));
    expect(onDownload).toHaveBeenCalledTimes(1);

    first.unmount();
    const boom = new Error("boom");
    const onError = vi.fn();
    const failing = renderWithProviders(
      step({
        kind: "signing-key",
        onDownload: () => Promise.reject(boom),
        onError,
        snippets: undefined,
      }),
    );
    const buttons = within(failing.container).getAllByRole("button", {
      name: "Download",
    });
    await user.click(buttons[0]!);
    await waitFor(() => expect(onError).toHaveBeenCalledWith(boom));
  });

  it("OSR-07 [unit]: onCleared fires when the secret changes", () => {
    const onCleared = vi.fn();
    const view = renderWithProviders(step({ onCleared }));
    view.rerender(
      step({ onCleared, secret: "kur_9f2cOtherValueOtherValueOtherValue" }),
    );
    expect(onCleared).toHaveBeenCalledTimes(1);
  });

  it("G-53 [unit]: Copy is the first focus when the step opens in a dialog", async () => {
    renderWithProviders(
      <SecretRevealDialog
        defaultOpen
        onDone={() => {}}
        onCleared={() => {}}
        kind="token"
        title="Token created"
        secret={SECRET}
        prefix="kur_9f2c"
        tenant="Tenant platform-team"
        meta={{
          name: "ci-platform",
          scope: "packages:read",
          expiry: "Expires in 90 days",
        }}
        snippets={six}
      />,
    );
    await screen.findByRole("dialog", { name: "Token created" });
    await waitFor(() => expect(copy()).toHaveFocus());
  });

  it("CC-45 [unit]: no console.error across a reveal, copy, acknowledge and Done flow", async () => {
    const { user } = renderWithProviders(step());
    await user.click(reveal());
    await user.click(copy());
    await user.click(checkbox());
    await user.click(done());
    expect(errors).not.toHaveBeenCalled();
  });

  it("P10 OSR-02 [lint]: the component source never sends the secret to a toast, console, title, history, storage or analytics sink", () => {
    const dir = `${process.cwd()}/src/components/secret-reveal/`;
    const sources = readdirSync(dir)
      .filter((f) => /\.(ts|tsx)$/.test(f) && !/\.(test|states)\./.test(f))
      .map((f) => readFileSync(dir + f, "utf8"));
    for (const src of sources) {
      expect(src).not.toMatch(/toast\(|toast\./);
      expect(src).not.toMatch(
        /document\.title|history\.|localStorage|sessionStorage|sendBeacon|analytics/,
      );
      const consoles = src.match(/console\.\w+/g) ?? [];
      // The one intended line: the omitted-snippet error, which carries no value.
      expect(consoles.every((c) => c === "console.error")).toBe(true);
      expect(consoles.length).toBeLessThanOrEqual(1);
    }
    expect(errors).not.toHaveBeenCalled();
  });

  it("additive: metaLabels draws a labelled summary, hideClipboardReminder drops the reminder line", () => {
    renderWithProviders(
      step({
        metaLabels: { name: "Name", scope: "Permissions", expiry: "Expires" },
        hideClipboardReminder: true,
      }),
    );
    const terms = Array.from(document.querySelectorAll("dt")).map(
      (d) => d.textContent,
    );
    expect(terms).toEqual(["Name", "Permissions", "Expires"]);
    expect(screen.queryByText(/stays on your clipboard/)).toBeNull();
  });

  it("additive: without them the chips and the reminder stay as the contract draws them", () => {
    renderWithProviders(step());
    expect(document.querySelectorAll("dt")).toHaveLength(0);
    expect(screen.getByText(/stays on your clipboard/)).toBeInTheDocument();
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container } = render(step(), { locale: "en-XA" });
    await screen.findByRole("group");
    expect(
      untranslatedText(container, {
        // Fixture data, and words that belong to the copy control, dialog header and alert (each localized by its own owner).
        allow: [
          "Close",
          "Warning:",
          "Token created",
          "Tenant platform-team",
          "ci-platform",
          "packages:read",
          "Expires in 90 days",
          "kur_9f2c",
          "Copy",
          "Copied",
          /^(npm|PyPI|Go|Cargo|OCI \(Docker\)|Terraform)$/,
          /^# /,
          /KURRA_TOKEN/,
        ],
      }),
    ).toEqual([]);
  });
});
