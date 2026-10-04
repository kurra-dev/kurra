import { Component, createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import { InlineAlert } from "@/components/inline-alert";
import { OverlayRefusalError } from "@/components/overlay-stack";
import source from "./confirm-dialog.tsx?raw";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  CONFIRM_THRESHOLDS,
  ConfirmDialog,
  ConfirmDialogTrigger,
  ConfirmName,
  expectedConfirmText,
  matchesConfirmText,
  requiresTypedName,
  resolveConfirmMode,
  type ConfirmDialogProps,
  type ConfirmImpact,
} from "./index";

const suppress = vi.hoisted(() => vi.fn());
vi.mock("@/components/tooltip", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/components/tooltip")>()),
  suppressTooltipFocus: suppress,
}));

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(async () => {
  // Radix restores focus in a timeout after the previous test unmounted; let it fire first.
  await new Promise((resolve) => setTimeout(resolve, 20));
  resetWarnOnce();
  suppress.mockClear();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V16 [CC-45]: no console.error in any case that does not expect one.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.unstubAllEnvs();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const NOW = Date.parse("2026-09-30T12:00:00Z");
const none: ConfirmImpact = {
  tenantCount: 1,
  cachedItemCount: 0,
  credentialLastUsedAt: null,
};
const heavy: ConfirmImpact = { ...none, cachedItemCount: 1204 };

const typedProps: ConfirmDialogProps = {
  defaultOpen: true,
  title: "Delete upstream npmjs",
  scope: <Chip>Tenant platform-team</Chip>,
  effect: (
    <>
      This removes 1,204 cached packages from <ConfirmName>npmjs</ConfirmName>.
    </>
  ),
  clientImpact: "Clients get 404 until a new upstream is added.",
  confirmLabel: "Delete upstream",
  target: { kind: "single", name: "npmjs" },
  impact: heavy,
  onConfirm: () => {},
  now: () => NOW,
};
const oneClickProps: ConfirmDialogProps = {
  ...typedProps,
  title: "Delete token ci-old",
  effect: "This removes ci-old. It was unused for 40 days.",
  clientImpact: undefined,
  confirmLabel: "Delete token",
  target: { kind: "single", name: "ci-old" },
  impact: none,
};

const dialog = () => screen.findByRole("alertdialog");
const confirmBtn = (name = "Delete upstream") =>
  screen.getByRole("button", { name });
const cancelBtn = () => screen.getByRole("button", { name: "Cancel" });
const field = () => screen.getByRole("textbox");
const scrim = () =>
  document.querySelector<HTMLElement>('[data-slot="overlay-stack-scrim"]')!;
const polite = () =>
  document.querySelector<HTMLElement>('[aria-live="polite"]')!;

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

describe("pure logic", () => {
  const at = (ms: number): ConfirmImpact => ({
    ...none,
    credentialLastUsedAt: new Date(NOW - ms).toISOString(),
  });

  it("V1 CFM-02 [unit]: requiresTypedName boundaries", () => {
    expect(CONFIRM_THRESHOLDS.tenants).toBe(1);
    expect(requiresTypedName({ ...none, tenantCount: 1 }, NOW)).toBe(false);
    expect(requiresTypedName({ ...none, tenantCount: 2 }, NOW)).toBe(true);
    expect(requiresTypedName({ ...none, cachedItemCount: 100 }, NOW)).toBe(
      false,
    );
    expect(requiresTypedName({ ...none, cachedItemCount: 101 }, NOW)).toBe(
      true,
    );
    expect(requiresTypedName(at(86_400_000), NOW)).toBe(true);
    expect(requiresTypedName(at(86_400_001), NOW)).toBe(false);
    expect(requiresTypedName(at(-5_000), NOW)).toBe(true);
    expect(requiresTypedName(none, NOW)).toBe(false);
    expect(
      requiresTypedName({ ...none, credentialLastUsedAt: "not a date" }, NOW),
    ).toBe(true);
  });

  it("V2 CFM-02 CFM-05 [unit]: resolveConfirmMode", () => {
    const one = { kind: "single", name: "a" } as const;
    const many = { kind: "many", count: 3, verb: "Revoke" } as const;
    expect(resolveConfirmMode(one, none, NOW)).toBe("one-click");
    expect(resolveConfirmMode(one, none, NOW, "always")).toBe("typed");
    expect(resolveConfirmMode(one, heavy, NOW, "auto")).toBe("typed");
    expect(resolveConfirmMode(many, none, NOW)).toBe("typed");
  });

  it("V3 CFM-05 [unit]: expectedConfirmText", () => {
    expect(expectedConfirmText({ kind: "single", name: "npmjs" })).toBe(
      "npmjs",
    );
    expect(
      expectedConfirmText({ kind: "many", count: 3, verb: " Revoke " }),
    ).toBe("revoke 3");
  });

  it("V4 CFM-02 CFM-07 [unit]: matchesConfirmText is case-sensitive and trims", () => {
    expect(matchesConfirmText("npmjs", " npmjs ")).toBe(true);
    expect(matchesConfirmText("npmjs", "NPMJS")).toBe(false);
    expect(matchesConfirmText("npmjs", "npm")).toBe(false);
    expect(matchesConfirmText("revoke 3", "revoke 3")).toBe(true);
  });
});

describe("anatomy and props", () => {
  it("V5 CC-12 CC-13 CC-14 CC-20 [unit]: ref, className last, style, data-size, data-*", async () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        ref={ref}
        className="extra-class"
        style={{ opacity: 0.9 }}
        data-probe="x"
      />,
    );
    const panel = await dialog();
    expect(ref.current).toBe(panel);
    expect(panel.className.split(" ").at(-1)).toBe("extra-class");
    expect(panel.style.opacity).toBe("0.9");
    expect(panel).toHaveAttribute("data-probe", "x");
    expect(panel).toHaveAttribute("data-slot", "confirm-dialog-content");
    expect(panel).toHaveAttribute("data-size", "sm");
  });

  it("V5 CC-20 [unit]: more than four consequences grows the width to md", async () => {
    renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        consequences={["a", "b", "c", "d", "e"]}
      />,
    );
    expect(await dialog()).toHaveAttribute("data-size", "md");
    expect(screen.getAllByRole("listitem")).toHaveLength(6);
  });

  it("V5 CC-22 [unit]: controlled and uncontrolled open agree", async () => {
    const onOpenChange = vi.fn();
    const { rerender, user } = renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        defaultOpen={undefined}
        open
        onOpenChange={onOpenChange}
      />,
    );
    await dialog();
    await user.click(cancelBtn());
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    rerender(
      <ConfirmDialog
        {...typedProps}
        defaultOpen={undefined}
        open={false}
        onOpenChange={onOpenChange}
      />,
    );
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("V5 [unit]: the trigger opens the dialog, asChild keeps the consumer's button", async () => {
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} defaultOpen={false}>
        <ConfirmDialogTrigger asChild>
          <Button variant="danger" aria-haspopup="dialog">
            Delete upstream npmjs
          </Button>
        </ConfirmDialogTrigger>
      </ConfirmDialog>,
    );
    const trigger = screen.getByRole("button", {
      name: "Delete upstream npmjs",
    });
    expect(trigger).toHaveAttribute("data-slot", "button");
    expect(trigger).toHaveAttribute("data-variant", "danger");
    await user.click(trigger);
    expect(await dialog()).toBeInTheDocument();
  });

  it("V5 [unit]: the plain trigger is a button with its own data-slot", () => {
    renderWithProviders(
      <ConfirmDialog {...typedProps} defaultOpen={false}>
        <ConfirmDialogTrigger>Open</ConfirmDialogTrigger>
      </ConfirmDialog>,
    );
    const trigger = screen.getByRole("button", { name: "Open" });
    expect(trigger).toHaveAttribute("data-slot", "confirm-dialog-trigger");
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
  });
});

describe("focus and keyboard", () => {
  it("V6 CFM-03 [keyboard]: initial focus is Cancel, Tab cycles through the four stops, Esc cancels", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} onOpenChange={onOpenChange} />,
    );
    await dialog();
    await waitFor(() => expect(cancelBtn()).toHaveFocus());
    expect(field()).not.toHaveFocus();
    expect(confirmBtn()).not.toHaveFocus();
    const seen: Element[] = [document.activeElement!];
    for (let i = 0; i < 4; i += 1) {
      await user.tab();
      seen.push(document.activeElement!);
    }
    expect(seen).toEqual([
      cancelBtn(),
      confirmBtn(),
      screen.getByRole("button", { name: "Close" }),
      field(),
      cancelBtn(),
    ]);
    await user.keyboard("{Escape}");
    expect(onOpenChange).toHaveBeenCalledWith(false);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("V6 CFM-03 [keyboard]: a one-click dialog also focuses Cancel and has no field", async () => {
    renderWithProviders(<ConfirmDialog {...oneClickProps} />);
    await dialog();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus(),
    );
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(confirmBtn("Delete token")).not.toHaveAttribute("aria-disabled");
  });

  it("V7 CFM-07 CFM-09 [axe][keyboard]: unmatched confirm is aria-disabled, focusable, inert; Enter in the field does nothing", async () => {
    const onConfirm = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} onConfirm={onConfirm} />,
    );
    await dialog();
    const confirm = confirmBtn();
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    expect(confirm).not.toBeDisabled();
    const help = document.getElementById(
      confirm.getAttribute("aria-describedby")!.split(" ")[0]!,
    );
    expect(help).toHaveTextContent("Enter the name exactly as shown: npmjs.");
    confirm.focus();
    expect(confirm).toHaveFocus();
    await user.click(confirm);
    await user.keyboard("{Enter}");
    await user.type(field(), "npm{Enter}");
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  });

  it("V7 CFM-09 [keyboard]: Enter in the field submits once matched", async () => {
    const onConfirm = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} onConfirm={onConfirm} />,
    );
    await dialog();
    await user.type(field(), "npmjs{Enter}");
    expect(onConfirm).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("V7 [unit]: Enter on Cancel cancels", async () => {
    const onConfirm = vi.fn();
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        onConfirm={onConfirm}
        onOpenChange={onOpenChange}
      />,
    );
    await dialog();
    await waitFor(() => expect(cancelBtn()).toHaveFocus());
    await user.keyboard("{Enter}");
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(onConfirm).not.toHaveBeenCalled();
  });
});

describe("dismissal", () => {
  it("V8 CFM-09 [unit]: a scrim press never closes it, typed or not", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} onOpenChange={onOpenChange} />,
    );
    await dialog();
    fireEvent.pointerDown(scrim());
    fireEvent.click(scrim());
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    await user.type(field(), "np");
    fireEvent.pointerDown(scrim());
    fireEvent.click(scrim());
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(field()).toHaveValue("np");
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V8 CFM-09 [unit]: a scrim press never closes a one-click dialog either", async () => {
    const onOpenChange = vi.fn();
    renderWithProviders(
      <ConfirmDialog {...oneClickProps} onOpenChange={onOpenChange} />,
    );
    await dialog();
    fireEvent.pointerDown(scrim());
    fireEvent.click(scrim());
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("V8 [unit]: the header Close acts as Cancel", async () => {
    const onOpenChange = vi.fn();
    const onConfirm = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        onConfirm={onConfirm}
        onOpenChange={onOpenChange}
      />,
    );
    await dialog();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("V8 [unit]: closing calls onCloseAutoFocus first and suppresses the tooltip", async () => {
    const onCloseAutoFocus = vi.fn((event: Event) => event.preventDefault());
    const { user } = renderWithProviders(
      <ConfirmDialog {...typedProps} onCloseAutoFocus={onCloseAutoFocus} />,
    );
    await dialog();
    await user.click(cancelBtn());
    await waitFor(() => expect(onCloseAutoFocus).toHaveBeenCalledTimes(1));
    expect(suppress).toHaveBeenCalled();
  });
});

describe("matching, async and copy", () => {
  it("V9 CFM-07 [unit]: a match enables confirm and announces the status once", async () => {
    const { user } = renderWithProviders(<ConfirmDialog {...typedProps} />);
    await dialog();
    await user.type(field(), "npmj");
    expect(polite().textContent).toBe("");
    await user.type(field(), "s");
    expect(confirmBtn()).not.toHaveAttribute("aria-disabled");
    expect(screen.getByText("Name matches")).toBeInTheDocument();
    await waitFor(() => expect(polite().textContent).toBe("Name matches"));
    await user.type(field(), "x");
    await user.type(field(), "{Backspace}");
    await waitFor(() => expect(polite().textContent).toBe("Name matches"));
  });

  it("V10 CFM-09 CC-23(6) [unit]: a rejected confirm keeps the dialog open and the typed value, calls onError", async () => {
    const failure = new Error("nope");
    const onError = vi.fn();
    let reject: (e: unknown) => void = () => {};
    const onConfirm = vi.fn(() => new Promise<void>((_, r) => (reject = r)));
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        onConfirm={onConfirm}
        onError={onError}
        error={
          <InlineAlert tone="error" title="Delete failed">
            npmjs did not answer.
          </InlineAlert>
        }
      />,
    );
    const panel = await dialog();
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    expect(panel).toHaveAttribute("data-loading");
    expect(panel).toHaveAttribute("aria-busy", "true");
    expect(confirmBtn()).toHaveAttribute("data-loading");
    expect(confirmBtn().textContent).toContain("Delete upstream");
    expect(cancelBtn()).not.toHaveAttribute("aria-disabled");
    await user.click(confirmBtn());
    expect(onConfirm).toHaveBeenCalledTimes(1);
    reject(failure);
    await waitFor(() => expect(onError).toHaveBeenCalledWith(failure));
    await waitFor(() => expect(panel).not.toHaveAttribute("data-loading"));
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(field()).toHaveValue("npmjs");
    expect(screen.getByText("Delete failed")).toBeInTheDocument();
  });

  it("V10 [unit]: a rejection without onError reaches the nearest boundary", async () => {
    const seen: Error[] = [];
    const { user } = renderWithProviders(
      <Boundary onError={(e) => seen.push(e)}>
        <ConfirmDialog
          {...oneClickProps}
          onConfirm={() => Promise.reject(new Error("boom"))}
        />
      </Boundary>,
    );
    await dialog();
    await user.click(confirmBtn("Delete token"));
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]?.message).toBe("boom");
    errors.mockClear();
  });

  it("V11 CFM-01 [unit]: resolve closes and calls onOpenChange(false); the name renders in mono", async () => {
    const onOpenChange = vi.fn();
    const onConfirm = vi.fn(() => Promise.resolve());
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        onConfirm={onConfirm}
        onOpenChange={onOpenChange}
      />,
    );
    await dialog();
    const name = document.querySelector('[data-slot="confirm-dialog-name"]')!;
    expect(name).toHaveTextContent("npmjs");
    expect(name.className).toContain("font-mono");
    expect(name.className).toContain("wrap-anywhere");
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("V11 [unit]: one-click confirms straight away, a synchronous confirm closes", async () => {
    const onConfirm = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog {...oneClickProps} onConfirm={onConfirm} />,
    );
    await dialog();
    await user.click(confirmBtn("Delete token"));
    expect(onConfirm).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("V11 [unit]: a bulk target types the count phrase", async () => {
    const onConfirm = vi.fn();
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...oneClickProps}
        title="Revoke 3 tokens"
        effect="This revokes 3 tokens."
        confirmLabel="Revoke 3 tokens"
        target={{ kind: "many", count: 3, verb: "Revoke" }}
        onConfirm={onConfirm}
      />,
    );
    await dialog();
    expect(screen.getByText("Type revoke 3 to confirm")).toBeInTheDocument();
    await user.type(field(), "revoke 3");
    await user.click(confirmBtn("Revoke 3 tokens"));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("V11 [unit]: typed always forces the field on a one-click impact", async () => {
    renderWithProviders(<ConfirmDialog {...oneClickProps} typed="always" />);
    await dialog();
    expect(field()).toBeInTheDocument();
  });

  it("V16 CC-36 [unit]: messages override every string", async () => {
    renderWithProviders(
      <ConfirmDialog
        {...typedProps}
        messages={{
          closeLabel: "Dismiss",
          cancelLabel: "Keep it",
          typedLabel: (e) => `Enter ${e}`,
          mismatchHelper: (e) => `Match ${e} exactly.`,
          matchStatus: "Matches",
        }}
      />,
    );
    await dialog();
    expect(screen.getByRole("button", { name: "Dismiss" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep it" })).toBeInTheDocument();
    expect(
      screen.getByRole("textbox", { name: "Enter npmjs" }),
    ).toBeInTheDocument();
    expect(
      document.querySelector('[data-slot="confirm-dialog-help"]'),
    ).toHaveTextContent("Match npmjs exactly.");
  });

  it("pseudo-locale: the typed dialog has no untranslated text", async () => {
    const { user } = renderWithProviders(<ConfirmDialog {...typedProps} />, {
      locale: "en-XA",
    });
    const panel = await dialog();
    const allow = [
      "Delete upstream npmjs",
      "Tenant platform-team",
      "This removes 1,204 cached packages from",
      "Clients get 404 until a new upstream is added.",
      "Delete upstream",
      "Cancel",
    ];
    await waitFor(() => expect(untranslatedText(panel, { allow })).toEqual([]));
    await user.type(field(), "npmjs");
    await waitFor(() =>
      expect(
        panel.querySelector('[data-slot="confirm-dialog-match"]'),
      ).not.toBeNull(),
    );
    expect(untranslatedText(panel, { allow })).toEqual([]);
  });

  it("V16 [unit]: the typed field turns autocomplete and spellcheck off and is never invalid", async () => {
    const { user } = renderWithProviders(<ConfirmDialog {...typedProps} />);
    await dialog();
    expect(field()).toHaveAttribute("autocomplete", "off");
    expect(field()).toHaveAttribute("spellcheck", "false");
    await user.type(field(), "zz");
    expect(field()).not.toHaveAttribute("aria-invalid");
    expect(field()).not.toHaveAttribute("data-invalid");
  });
});

describe("dev warnings", () => {
  it.each(["Yes", "OK", "Confirm"])(
    "V12 CFM-06 [unit]: confirmLabel %s warns",
    async (label) => {
      renderWithProviders(
        <ConfirmDialog {...oneClickProps} confirmLabel={label} />,
      );
      await dialog();
      expect(warned(/never Yes, OK or Confirm/)).toBe(true);
    },
  );

  it("V12 CFM-06 [unit]: a verb and object label does not warn", async () => {
    renderWithProviders(<ConfirmDialog {...oneClickProps} />);
    await dialog();
    expect(warns).not.toHaveBeenCalled();
  });

  it("V12 CFM-05 [unit]: a bulk title without the count warns", async () => {
    renderWithProviders(
      <ConfirmDialog
        {...oneClickProps}
        title="Revoke tokens"
        target={{ kind: "many", count: 3, verb: "Revoke" }}
      />,
    );
    await dialog();
    expect(warned(/names the count/)).toBe(true);
  });

  it("V12 CFM-01 [unit]: an ungrouped number in the effect warns", async () => {
    renderWithProviders(
      <ConfirmDialog {...oneClickProps} effect="This removes 1204 packages." />,
    );
    await dialog();
    expect(warned(/thousands separators/)).toBe(true);
  });
});

describe("accessibility", () => {
  it("V13 CFM-08 [axe]: alertdialog, described by the effect, glyph hidden", async () => {
    renderWithProviders(<ConfirmDialog {...typedProps} />);
    const panel = await dialog();
    expect(panel).toHaveAttribute("aria-modal", "true");
    const label = document.getElementById(
      panel.getAttribute("aria-labelledby")!,
    )!;
    expect(label).toHaveTextContent("Delete upstream npmjs");
    const described = document.getElementById(
      panel.getAttribute("aria-describedby")!,
    )!;
    expect(described).toHaveTextContent("This removes 1,204 cached packages");
    expect(
      panel.querySelector("svg")!.closest("[aria-hidden=true]"),
    ).not.toBeNull();
    expect(panel).not.toHaveAttribute("role", "dialog");
  });

  const cases: [string, Partial<ConfirmDialogProps>, string?][] = [
    ["one-click", oneClickProps],
    ["typed unmatched", {}],
    ["typed matched", {}, "npmjs"],
    [
      "error",
      {
        error: (
          <InlineAlert tone="error" title="Delete failed">
            npmjs did not answer.
          </InlineAlert>
        ),
      },
    ],
  ];
  it.each(cases)(
    "V13 CFM-08 [axe]: %s has no violations",
    async (_n, extra, text) => {
      const { user } = renderWithProviders(
        <ConfirmDialog {...typedProps} {...extra} />,
      );
      const panel = await dialog();
      if (text) await user.type(field(), text);
      expect(await axe(panel)).toHaveNoViolations();
    },
  );

  it("V13 CFM-08 [axe]: busy has no violations", async () => {
    const { user } = renderWithProviders(
      <ConfirmDialog
        {...oneClickProps}
        onConfirm={() => new Promise<void>(() => {})}
      />,
    );
    const panel = await dialog();
    await user.click(confirmBtn("Delete token"));
    expect(panel).toHaveAttribute("data-loading");
    expect(await axe(panel)).toHaveNoViolations();
  });
});

describe("scope and stack", () => {
  it("V14 CFM-10 [unit]: the scope chip is present", async () => {
    renderWithProviders(<ConfirmDialog {...typedProps} />);
    await dialog();
    expect(screen.getByText("Tenant platform-team")).toBeInTheDocument();
  });

  it("V14 CFM-10 [unit]: a confirm opened from a dialog is refused (OVS-04)", async () => {
    const seen: Error[] = [];
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Edit upstream</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <button onClick={() => setSecond(true)}>Open confirm</button>
              <Boundary onError={(e) => seen.push(e)}>
                <ConfirmDialog
                  {...typedProps}
                  defaultOpen={undefined}
                  open={second}
                  onOpenChange={(o) => {
                    calls.push(o);
                    setSecond(o);
                  }}
                />
              </Boundary>
            </DialogBody>
          </DialogContent>
        </Dialog>
      );
    }
    const { user } = renderWithProviders(<App />);
    await user.click(
      await screen.findByRole("button", { name: "Open confirm" }),
    );
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]).toBeInstanceOf(OverlayRefusalError);
    expect(seen[0]?.message).toMatch(/OVS-04/);
    expect(calls).toEqual([false]);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    errors.mockClear();
  });
});

describe("solid danger ownership", () => {
  it("V15 CFM-04 [lint]: the confirm is the danger-solid button; no source here hard-codes bg-danger-solid", async () => {
    renderWithProviders(<ConfirmDialog {...typedProps} />);
    await dialog();
    expect(confirmBtn()).toHaveAttribute("data-variant", "danger-solid");
    expect(cancelBtn()).toHaveAttribute("data-variant", "secondary");
    expect(source).not.toContain("bg-danger-solid");
    expect(warned(/danger-solid/)).toBe(false);
  });

  it("V15 CFM-04 [lint]: the danger button on a page stays outlined", () => {
    renderWithProviders(
      <Button variant="danger" aria-haspopup="dialog">
        Delete upstream
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Delete upstream" });
    expect(b.className).not.toContain("bg-danger-solid");
    expect(b.className).toContain("border-verdict-block");
  });
});
