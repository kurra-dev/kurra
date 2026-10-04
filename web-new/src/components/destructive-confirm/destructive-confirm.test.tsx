import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { toast } from "@/components/toast";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Scene } from "./destructive-confirm.demo";
import source from "./destructive-confirm.tsx?raw";
import {
  DestructiveConfirm,
  DestructiveConfirmTrigger,
  matchesTypedName,
  requiresTypedName,
  type DestructiveConfirmProps,
  type DestructiveContext,
  type DestructiveOutcome,
  type EffectList,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(async () => {
  // Radix restores focus in a timeout after the previous test unmounted; let it fire first.
  await new Promise((resolve) => setTimeout(resolve, 20));
  resetWarnOnce();
  toast.clear();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V17 [CC-45]: no console.error in any case that does not expect one.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const okOutcome: DestructiveOutcome = { ok: true, activityHref: "#activity" };
const typedBase = {
  verb: "Delete",
  objectType: "upstream",
  objectName: "npmjs",
  scope: <Chip>Tenant platform-team</Chip>,
  description: "This can't be undone.",
  effects: [
    { id: "cache", text: "Removes 4,212 cached packages (18.4 GB)" },
    { id: "tokens", text: "3 tokens used this upstream in the last 24 hours" },
  ],
  impact: { tenants: 1, cachedItems: 4212, credentialUsedInLast24h: true },
  audit: {
    action: "upstream.deleted",
    tenant: "platform-team",
    counts: { cachedPackages: 4212, tokens: 3 },
  },
  doneMessage: "Deleted upstream npmjs from platform-team",
  onConfirm: () => Promise.resolve(okOutcome),
} satisfies DestructiveConfirmProps;
const clickBase = {
  ...typedBase,
  objectType: "credential",
  objectName: "old-ci",
  effects: [{ id: "used", text: "Not used in the last 24 hours" }],
  impact: { tenants: 1, cachedItems: 0, credentialUsedInLast24h: false },
  doneMessage: "Deleted credential old-ci from platform-team",
} satisfies DestructiveConfirmProps;

const dialog = () => screen.findByRole("alertdialog");
const confirmBtn = (name = "Delete upstream") =>
  screen.getByRole("button", { name });
const cancelBtn = () => screen.getByRole("button", { name: "Cancel" });
const field = () => screen.getByRole("textbox");
const alertIn = () =>
  within(screen.getByRole("alertdialog")).getByRole("alert");
const polite = () =>
  document.querySelector<HTMLElement>('[aria-live="polite"]')!;

function Page(props: Partial<DestructiveConfirmProps> & { label?: string }) {
  const { label = "Delete upstream", ...rest } = props;
  return (
    <DestructiveConfirm {...typedBase} {...rest}>
      <DestructiveConfirmTrigger>{label}</DestructiveConfirmTrigger>
    </DestructiveConfirm>
  );
}
const openIt = async (
  user: ReturnType<typeof renderWithProviders>["user"],
  name = "Delete upstream",
) => {
  await user.click(screen.getByRole("button", { name }));
  return dialog();
};

describe("anatomy and props", () => {
  it("V1 CC-12 to CC-14 CC-20 [unit]: the trigger takes ref, className and style; data-variant mirrors the mode", async () => {
    const ref = createRef<HTMLButtonElement>();
    const { user, unmount } = renderWithProviders(
      <DestructiveConfirm {...typedBase}>
        <DestructiveConfirmTrigger
          ref={ref}
          className="extra"
          style={{ marginLeft: 3 }}
        >
          Delete upstream
        </DestructiveConfirmTrigger>
      </DestructiveConfirm>,
    );
    const trigger = screen.getByRole("button", { name: "Delete upstream" });
    expect(ref.current).toBe(trigger);
    expect(trigger).toHaveClass("extra");
    expect(trigger.style.marginLeft).toBe("3px");
    expect(trigger).toHaveAttribute("aria-haspopup", "dialog");
    expect(trigger).toHaveAttribute("data-variant", "danger");
    await user.click(trigger);
    expect(await dialog()).toHaveAttribute("data-variant", "typed");
    unmount();

    renderWithProviders(<Page {...clickBase} label="Delete credential" />);
    await user.click(screen.getByRole("button", { name: "Delete credential" }));
    expect(await dialog()).toHaveAttribute("data-variant", "click");
  });

  it("V2 CC-22 [unit]: open parity, controlled and uncontrolled call the same callbacks", async () => {
    const seen: boolean[][] = [[], []];
    const { user, unmount } = renderWithProviders(
      <Page onOpenChange={(o) => seen[0]!.push(o)} />,
    );
    await openIt(user);
    await user.click(cancelBtn());
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
    unmount();

    function Controlled() {
      const [open, setOpen] = useState(false);
      return (
        <Page
          open={open}
          onOpenChange={(o) => {
            seen[1]!.push(o);
            setOpen(o);
          }}
        />
      );
    }
    renderWithProviders(<Controlled />);
    await openIt(user);
    await user.click(cancelBtn());
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
    expect(seen[0]).toEqual([true, false]);
    expect(seen[1]).toEqual(seen[0]);
  });

  it("V3 DCF-01 [unit]: the title is the verb, the object type, the name and a question mark", async () => {
    const { user } = renderWithProviders(<Page />);
    await openIt(user);
    expect(
      screen.getByRole("alertdialog", { name: "Delete upstream npmjs?" }),
    ).toBeInTheDocument();
  });

  it("V4 DCF-02 G-69 [unit]: five effects is a type error; the lines render whole", async () => {
    const long =
      "Clients using npmjs, including 3 CI runners and 12 developer machines, get errors from the next request";
    const { user } = renderWithProviders(
      <Page
        effects={[
          { id: "a", text: long },
          { id: "b", text: "4,212 cached packages" },
        ]}
      />,
    );
    await openIt(user);
    const list = within(await dialog()).getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(list).toHaveTextContent(long);
    expect(list.className).not.toMatch(/truncate|line-clamp/);

    // Type only: never called.
    const typeOnly = () => {
      const four: EffectList = [
        { id: "1", text: "a" },
        { id: "2", text: "b" },
        { id: "3", text: "c" },
        { id: "4", text: "d" },
      ];
      // @ts-expect-error 5 or more effect lines are refused (DCF-02)
      const five: EffectList = [...four, { id: "5", text: "e" }];
      return [four, five];
    };
    void typeOnly;
  });

  it("V5 G-49 [unit][axe]: an unavailable trigger is focusable, aria-disabled and never opens the dialog", async () => {
    const { user, container } = renderWithProviders(
      <Page unavailable={{ reason: "Requires upstreams:write" }} />,
    );
    const trigger = screen.getByRole("button", { name: "Delete upstream" });
    expect(trigger).toHaveAttribute("aria-disabled", "true");
    expect(trigger).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(trigger).toHaveFocus();
    await user.click(trigger);
    await user.keyboard("{Enter}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("mode, keyboard and focus", () => {
  it("V6 DCF-03 [unit]: the typed-name table and the exact-match rule", () => {
    const base = {
      tenants: 1,
      cachedItems: 100,
      credentialUsedInLast24h: false,
    };
    expect(requiresTypedName(base)).toBe(false);
    expect(requiresTypedName({ ...base, tenants: 2 })).toBe(true);
    expect(requiresTypedName({ ...base, cachedItems: 101 })).toBe(true);
    expect(requiresTypedName({ ...base, credentialUsedInLast24h: true })).toBe(
      true,
    );
    expect(requiresTypedName({ ...base, bulk: true })).toBe(true);
    expect(matchesTypedName("  npmjs ", "npmjs")).toBe(true);
    expect(matchesTypedName("NPMJS", "npmjs")).toBe(false);
    expect(matchesTypedName("npm", "npmjs")).toBe(false);
  });

  it("V6 DCF-03 [unit]: forceTyped tightens a one-click impact and never relaxes a typed one; paste is allowed", async () => {
    const { user, unmount } = renderWithProviders(
      <Page {...clickBase} forceTyped label="Delete credential" />,
    );
    await user.click(screen.getByRole("button", { name: "Delete credential" }));
    await dialog();
    expect(field()).toBeInTheDocument();
    unmount();

    const rendered = renderWithProviders(<Page forceTyped={false} />);
    await openIt(rendered.user);
    expect(field()).toBeInTheDocument();
    field().focus();
    await rendered.user.paste("npmjs");
    expect(confirmBtn()).not.toHaveAttribute("aria-disabled");
  });

  it("V6 DCF-03 [unit]: a bulk phrase is what the person types", async () => {
    const { user } = renderWithProviders(
      <Page
        objectType="tokens"
        objectName="12 tokens"
        confirmPhrase="delete 12 tokens"
        impact={{
          tenants: 1,
          cachedItems: 0,
          credentialUsedInLast24h: false,
          bulk: true,
        }}
        label="Delete tokens"
      />,
    );
    await openIt(user, "Delete tokens");
    expect(screen.getByText("Type delete 12 tokens to confirm")).toBeVisible();
    await user.type(field(), "delete 12 tokens");
    expect(confirmBtn("Delete tokens")).not.toHaveAttribute("aria-disabled");
  });

  it("V7 DCF-04 [keyboard]: Cancel has focus, comes before confirm, Enter in an unmatched field does nothing", async () => {
    const onConfirm = vi.fn(() => Promise.resolve(okOutcome));
    const { user } = renderWithProviders(<Page onConfirm={onConfirm} />);
    const panel = await openIt(user);
    await waitFor(() => expect(cancelBtn()).toHaveFocus());
    const buttons = within(panel).getAllByRole("button");
    expect(buttons.indexOf(cancelBtn())).toBeLessThan(
      buttons.indexOf(confirmBtn()),
    );
    expect(confirmBtn()).toHaveAttribute("aria-disabled", "true");
    await user.click(field());
    await user.type(field(), "npm{Enter}");
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    // Tab is trapped in the dialog.
    for (let i = 0; i < 8; i++) {
      await user.tab();
      expect(panel).toContainElement(document.activeElement as HTMLElement);
    }
    act(() => cancelBtn().focus());
    await user.keyboard("{Enter}");
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
  });

  it("V7 DCF-04 [keyboard]: Enter in the matched field submits", async () => {
    const onConfirm = vi.fn(() => Promise.resolve(okOutcome));
    const { user } = renderWithProviders(<Page onConfirm={onConfirm} />);
    await openIt(user);
    await user.type(field(), "npmjs{Enter}");
    await waitFor(() => expect(onConfirm).toHaveBeenCalledTimes(1));
  });

  it("V8 G-65 [unit]: Name matches is announced once, politely", async () => {
    const { user } = renderWithProviders(<Page />);
    await openIt(user);
    await user.type(field(), "npmj");
    expect(polite().textContent).toBe("");
    await user.type(field(), "s");
    expect(screen.getByText("Name matches")).toBeInTheDocument();
    await waitFor(() => expect(polite().textContent).toBe("Name matches"));
    // One announcer: the dialog adds no second live region for the match.
    expect(document.querySelectorAll('[aria-live="polite"]')).toHaveLength(1);
  });

  it("V9 DCF-04 [unit]: while submitting Cancel and close are disabled and Escape is ignored", async () => {
    const { user } = renderWithProviders(<Scene behavior="slow" />);
    await user.click(screen.getByRole("button", { name: "Delete upstream" }));
    await dialog();
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    await waitFor(() =>
      expect(confirmBtn()).toHaveAttribute("aria-busy", "true"),
    );
    expect(cancelBtn()).toBeDisabled();
    expect(screen.getByRole("button", { name: "Close" })).toBeDisabled();
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    await act(async () =>
      window.__dcfSettle!({ ok: true, activityHref: "#a" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
  });

  it("V10 DCF-08 [keyboard][unit]: a failure keeps the dialog and the typed value with an alert, and focus stays on confirm", async () => {
    const { user } = renderWithProviders(<Scene behavior="fail-once" />);
    await user.click(screen.getByRole("button", { name: "Delete upstream" }));
    await dialog();
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    await waitFor(() => expect(alertIn()).toBeInTheDocument());
    const alert = alertIn();
    expect(alert).toHaveTextContent(
      "Couldn't delete npmjs. 2 tokens still reference it.",
    );
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(field()).toHaveValue("npmjs");
    expect(confirmBtn()).toHaveFocus();
    expect(confirmBtn()).not.toHaveAttribute("aria-busy");
    // Retry succeeds.
    await user.click(confirmBtn());
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
  });

  it("V10 DCF-08 [unit]: a rejection calls onError and shows the generic alert", async () => {
    const boom = new Error("network");
    const onError = vi.fn();
    const { user } = renderWithProviders(
      <Page
        impact={{ tenants: 1, cachedItems: 0, credentialUsedInLast24h: false }}
        onConfirm={() => Promise.reject(boom)}
        onError={onError}
      />,
    );
    await openIt(user);
    await user.click(confirmBtn());
    await waitFor(() => expect(alertIn()).toBeInTheDocument());
    expect(alertIn()).toHaveTextContent(
      "Couldn’t complete this action. Try again.",
    );
    expect(onError).toHaveBeenCalledWith(boom);
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  });
});

describe("result, audit and focus return", () => {
  it("V11 DCF-08 DCF-09 [keyboard][unit]: success closes, restores focus to the trigger and toasts without Undo, with View in Activity; onConfirm gets a UTC audit draft", async () => {
    const seen: DestructiveContext[] = [];
    const onViewActivity = vi.fn();
    const { user } = renderWithProviders(
      <Page
        onViewActivity={onViewActivity}
        onConfirm={(ctx) => {
          seen.push(ctx);
          return Promise.resolve({ ok: true, activityHref: "/org/activity/9" });
        }}
      />,
      { toast: true },
    );
    await openIt(user);
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
    expect(seen).toHaveLength(1);
    expect(seen[0]!.mode).toBe("typed");
    expect(seen[0]!.audit).toMatchObject({
      action: "upstream.deleted",
      objectType: "upstream",
      objectName: "npmjs",
      tenant: "platform-team",
      counts: { cachedPackages: 4212, tokens: 3 },
    });
    expect(seen[0]!.audit.occurredAt).toMatch(
      /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$/,
    );
    const status = await screen.findByText(typedBase.doneMessage);
    const item = status.closest('[data-slot="toast-item"]') as HTMLElement;
    expect(within(item).queryByRole("button", { name: /undo/i })).toBeNull();
    await user.click(
      within(item).getByRole("button", { name: "View in Activity" }),
    );
    expect(onViewActivity).toHaveBeenCalledWith("/org/activity/9");
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Delete upstream" }),
      ).toHaveFocus(),
    );
  });

  it("V11 DCF-08 [keyboard]: with the trigger gone, focus goes to returnFocus (the list heading)", async () => {
    const { user } = renderWithProviders(<Scene where="row" />, {
      toast: true,
    });
    await user.click(
      screen.getByRole("button", { name: "Delete upstream..." }),
    );
    await dialog();
    await user.type(field(), "npmjs");
    await user.click(confirmBtn());
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(screen.getByRole("heading", { name: "Upstreams" })).toHaveFocus(),
    );
    expect(
      await screen.findByText(/Deleted upstream npmjs/),
    ).toBeInTheDocument();
  });

  it("V11 DCF-08 [unit]: the result toasts and is not announced a second time by the pattern", async () => {
    const { user } = renderWithProviders(<Scene mode="click" />, {
      toast: true,
    });
    await user.click(screen.getByRole("button", { name: "Delete credential" }));
    await dialog();
    await user.click(confirmBtn("Delete credential"));
    await screen.findByText("Deleted credential old-ci from platform-team");
    expect(polite().textContent).not.toMatch(/Deleted/);
  });
});

describe("pseudo-locale", () => {
  it("the typed and one-click dialogs have no untranslated text", async () => {
    const allow = [
      "Delete upstream",
      "Delete upstream npmjs?",
      "Delete credential old-ci?",
      "Tenant platform-team",
      "This can't be undone.",
      "Removes 4,212 cached packages (18.4 GB)",
      "3 tokens used this upstream in the last 24 hours",
      "Not used in the last 24 hours",
    ];
    const typed = renderWithProviders(<Page />, { locale: "en-XA" });
    await screen.findByRole("button", { name: "Delete upstream" });
    let panel = await openIt(typed.user);
    await waitFor(() => expect(untranslatedText(panel, { allow })).toEqual([]));
    await typed.user.type(field(), "npmjs");
    await waitFor(() =>
      expect(
        panel.querySelector('[data-slot="confirm-dialog-match"]'),
      ).not.toBeNull(),
    );
    expect(untranslatedText(panel, { allow })).toEqual([]);
    typed.unmount();

    const click = renderWithProviders(
      <Page {...clickBase} label="Delete credential" />,
      { locale: "en-XA" },
    );
    await screen.findByRole("button", { name: "Delete credential" });
    panel = await openIt(click.user, "Delete credential");
    await waitFor(() =>
      expect(
        untranslatedText(panel, { allow: [...allow, "Delete credential"] }),
      ).toEqual([]),
    );
  });
});

describe("guards, scope, alternative and copy", () => {
  it("V12 DCF-05 DCF-10 [unit]: the confirm label is derived, solid danger appears once, never Yes, OK or Confirm", async () => {
    const { user } = renderWithProviders(<Page />);
    const trigger = screen.getByRole("button", { name: "Delete upstream" });
    expect(trigger).toHaveAttribute("data-variant", "danger");
    await openIt(user);
    const solid = document.querySelectorAll('[data-variant="danger-solid"]');
    expect(solid).toHaveLength(1);
    expect(solid[0]).toHaveTextContent("Delete upstream");
    expect(
      screen.queryByRole("button", { name: /^(ok|yes|confirm)$/i }),
    ).toBeNull();
    // The pattern never writes the solid class itself; `confirm-dialog` owns the variant (DCF-05).
    expect(source).not.toMatch(/bg-danger-solid|text-on-danger/);
    // No prop can rename the confirm control or change the trigger variant.
    const typeOnly = () => {
      // @ts-expect-error a custom confirm label is refused (DCF-10)
      const a: DestructiveConfirmProps = { ...typedBase, label: "OK" };
      return a;
    };
    void typeOnly;
  });

  it("V13 DCF-06 [unit][keyboard]: click, hover, shortcut and drag never call onConfirm without the dialog", async () => {
    const onConfirm = vi.fn(() => Promise.resolve(okOutcome));
    const { user } = renderWithProviders(<Page onConfirm={onConfirm} />);
    const trigger = screen.getByRole("button", { name: "Delete upstream" });
    await user.hover(trigger);
    await user.keyboard("{Delete}{Backspace}{Control>}d{/Control}");
    await user.pointer([
      { keys: "[MouseLeft>]", target: trigger },
      { coords: { x: 60, y: 10 } },
      { keys: "[/MouseLeft]" },
    ]);
    expect(onConfirm).not.toHaveBeenCalled();
    await openIt(user);
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(screen.getAllByRole("alertdialog")).toHaveLength(1);
  });

  it("V13 DCF-06 [unit]: a row menu item can open the dialog with controlled open and no trigger part", async () => {
    const { user } = renderWithProviders(<Scene where="row" />);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Delete upstream..." }),
    );
    expect(await dialog()).toBeInTheDocument();
    expect(screen.getByText("calls: 0")).toBeInTheDocument();
  });

  it("V14 DCF-07 [unit]: the scope chip is in the dialog; a string scope becomes a chip", async () => {
    const { user } = renderWithProviders(<Page scope="Tenant platform-team" />);
    const panel = await openIt(user);
    expect(within(panel).getByText("Tenant platform-team")).toBeInTheDocument();
  });

  it("V15 DCF-11 [unit]: the safer alternative closes the dialog and then runs", async () => {
    const order: string[] = [];
    function Alt() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <output aria-label="state">{open ? "open" : "closed"}</output>
          <DestructiveConfirm
            {...typedBase}
            open={open}
            onOpenChange={(o) => {
              order.push(o ? "open" : "close");
              setOpen(o);
            }}
            safeAlternative={{
              label: "Disable this upstream instead",
              onSelect: () => order.push("select"),
            }}
          />
        </>
      );
    }
    const { user } = renderWithProviders(<Alt />);
    await dialog();
    const link = screen.getByRole("link", {
      name: "Disable this upstream instead",
    });
    await user.click(link);
    expect(order).toEqual(["close", "select"]);
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
  });

  it("V16 CC-36 [unit]: messages override the copy", async () => {
    const { user } = renderWithProviders(
      <Page
        messages={{
          title: (v, t, n) => `${v} ${t} ${n} for good?`,
          confirmLabel: () => "Remove it",
          cancelLabel: "Keep",
          typedLabel: (p) => `Enter ${p}`,
          typedHint: (p) => `Enter ${p} first`,
          nameMatches: "Matches",
        }}
      />,
    );
    await openIt(user);
    expect(
      screen.getByRole("alertdialog", {
        name: "Delete upstream npmjs for good?",
      }),
    ).toBeInTheDocument();
    expect(screen.getByText("Enter npmjs")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep" })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Remove it" }),
    ).toBeInTheDocument();
    await user.type(field(), "npmjs");
    expect(screen.getByText("Matches")).toBeInTheDocument();
  });

  it.each([
    ["typed, unmatched", "typed"],
    ["typed, matched", "matched"],
    ["one-click", "click"],
    ["failed", "failed"],
  ])("V17 [axe]: %s has no violations", async (_name, kind) => {
    const scene =
      kind === "click" ? (
        <Scene mode="click" />
      ) : kind === "failed" ? (
        <Scene behavior="fail-once" />
      ) : (
        <Scene />
      );
    const { user } = renderWithProviders(scene);
    await user.click(
      screen.getByRole("button", { name: /^Delete (upstream|credential)$/ }),
    );
    const panel = await dialog();
    if (kind === "matched" || kind === "failed") {
      await user.type(field(), "npmjs");
    }
    if (kind === "failed") {
      await user.click(confirmBtn());
      await waitFor(() => expect(alertIn()).toBeInTheDocument());
    }
    expect(await axe(panel)).toHaveNoViolations();
  });

  it("V17 CC-45 [unit]: unused Button import guard (the trigger is the real Button)", () => {
    expect(Button).toBeDefined();
    expect(source).toMatch(/from "@\/components\/button"/);
  });
});
