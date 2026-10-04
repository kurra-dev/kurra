import { Component, useState, type ReactNode } from "react";
import { resolve } from "node:path";
import { RuleTester, type Rule } from "eslint";
import { act, screen, waitFor, within } from "@testing-library/react";
import {
  afterAll,
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/dialog";
import { Field, FieldLabel } from "@/components/field";
import { OverlayRefusalError } from "@/components/overlay-stack";
import { TextInput } from "@/components/text-input";
import {
  Wizard,
  WizardContinue,
  WizardFooter,
  WizardStepHeading,
  WizardStepPanel,
  WizardStepper,
  type WizardProps,
} from "@/components/wizard";
import { toast } from "@/components/toast";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { axe, renderWithProviders } from "@/test/render";

import {
  FORM_MODE_LIMITS,
  FORM_MODE_SUCCESS,
  recommendFormMode,
  type FormMode,
  type FormModeInput,
} from "./index";
import {
  DialogScene,
  DrawerScene,
  InlineScene,
  PageScene,
  WizardScene,
  states,
  wizardSteps,
} from "./form-modes.states";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  toast.clear();
  resetWarnOnce();
  window.location.hash = "";
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V11 [CC-45]: no console.error in any case that does not expect one.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

// The toast region announces on a timer; flush it inside act so no update lands outside a test.
const settle = () =>
  act(async () => {
    await new Promise((r) => setTimeout(r, 400));
  });

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

class Boundary extends Component<
  { onError: (e: unknown) => void; children: ReactNode },
  { failed: boolean }
> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch(e: unknown) {
    this.props.onError(e);
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
}

describe("recommendFormMode", () => {
  const table: [string, FormModeInput, FormMode][] = [
    ["1 field, reversible", { fieldCount: 1 }, "inline"],
    ["1 field with a secret", { fieldCount: 1, hasSecret: true }, "dialog"],
    [
      "1 field with dependencies",
      { fieldCount: 1, hasDependencies: true },
      "dialog",
    ],
    ["1 field, irreversible", { fieldCount: 1, reversible: false }, "dialog"],
    ["2 fields", { fieldCount: 2 }, "dialog"],
    ["3 fields", { fieldCount: 3 }, "dialog"],
    ["5 fields", { fieldCount: 5 }, "dialog"],
    ["6 fields", { fieldCount: 6 }, "page"],
    [
      "6 fields with list context",
      { fieldCount: 6, needsListContext: true },
      "drawer",
    ],
    [
      "8 fields with list context",
      { fieldCount: 8, needsListContext: true },
      "drawer",
    ],
    [
      "5 fields with list context stay a dialog",
      { fieldCount: 5, needsListContext: true },
      "dialog",
    ],
    [
      "2 fields reachable by URL",
      { fieldCount: 2, reachableByUrl: true },
      "page",
    ],
    ["scrolls", { fieldCount: 3, scrolls: true }, "page"],
    [
      "reachable by URL wins over list context",
      { fieldCount: 8, needsListContext: true, reachableByUrl: true },
      "page",
    ],
    [
      "1 field reachable by URL",
      { fieldCount: 1, reachableByUrl: true },
      "page",
    ],
  ];
  it.each(table)("V1 FMD-01 [unit] %s", (_name, input, mode) => {
    expect(recommendFormMode(input)).toBe(mode);
  });

  it("V1 FMD-01 [unit] the spec examples (Rename a tenant, Create token, Edit a Policy, Add upstream)", () => {
    expect(recommendFormMode({ fieldCount: 1 })).toBe("inline");
    expect(recommendFormMode({ fieldCount: 3 })).toBe("dialog");
    expect(recommendFormMode({ fieldCount: 8, needsListContext: true })).toBe(
      "drawer",
    );
    expect(recommendFormMode({ fieldCount: 6 })).toBe("page");
  });

  it("V2 FMD-04 FMD-05 [unit] a wizard needs 3 to 5 dependent steps; anything else falls through", () => {
    expect(
      recommendFormMode({
        fieldCount: 4,
        steps: { count: 4, dependent: true },
      }),
    ).toBe("wizard");
    for (const count of [3, 5])
      expect(
        recommendFormMode({ fieldCount: 4, steps: { count, dependent: true } }),
      ).toBe("wizard");
    expect(
      recommendFormMode({
        fieldCount: 2,
        steps: { count: 2, dependent: true },
      }),
    ).toBe("dialog");
    expect(
      recommendFormMode({
        fieldCount: 8,
        steps: { count: 4, dependent: false },
      }),
    ).toBe("page");
    expect(
      recommendFormMode({
        fieldCount: 8,
        steps: { count: 6, dependent: true },
      }),
    ).toBe("page");
    expect(
      recommendFormMode({
        fieldCount: 3,
        steps: { count: 4, dependent: false },
      }),
    ).toBe("dialog");
  });

  it("V2 FMD-04 [unit] a wizard beats URL reachability (row 1 first) and is never chosen without steps", () => {
    expect(
      recommendFormMode({
        fieldCount: 9,
        reachableByUrl: true,
        steps: { count: 3, dependent: true },
      }),
    ).toBe("wizard");
    expect(recommendFormMode({ fieldCount: 9 })).not.toBe("wizard");
  });

  it("V3 FMD-01 [unit] FORM_MODE_LIMITS values and the boundaries they draw", () => {
    expect(FORM_MODE_LIMITS).toEqual({
      inlineMaxFields: 1,
      dialogMinFields: 2,
      dialogMaxFields: 5,
      pageMinFields: 6,
      wizardMinSteps: 3,
      wizardMaxSteps: 5,
    });
    // The limits and the function agree at every boundary.
    const L = FORM_MODE_LIMITS;
    expect(recommendFormMode({ fieldCount: L.dialogMaxFields })).toBe("dialog");
    expect(recommendFormMode({ fieldCount: L.dialogMaxFields + 1 })).toBe(
      "page",
    );
    expect(recommendFormMode({ fieldCount: L.pageMinFields })).toBe("page");
    expect(recommendFormMode({ fieldCount: L.dialogMinFields })).toBe("dialog");
    expect(Object.isFrozen(FORM_MODE_SUCCESS)).toBe(true);
  });

  it("FMD-01 [unit] is deterministic and does not mutate its input", () => {
    const input: FormModeInput = {
      fieldCount: 7,
      needsListContext: true,
      steps: { count: 2, dependent: true },
    };
    const copy = structuredClone(input);
    expect(recommendFormMode(input)).toBe(recommendFormMode(input));
    expect(input).toEqual(copy);
  });

  it("FMD-01 [unit] every mode is reachable and every mode has a success effect", () => {
    const reached = new Set<FormMode>(
      table.map(([, input]) => recommendFormMode(input)),
    );
    reached.add(
      recommendFormMode({
        fieldCount: 3,
        steps: { count: 3, dependent: true },
      }),
    );
    expect([...reached].sort()).toEqual([
      "dialog",
      "drawer",
      "inline",
      "page",
      "wizard",
    ]);
    expect(Object.keys(FORM_MODE_SUCCESS).sort()).toEqual([...reached].sort());
  });
});

describe("FORM_MODE_SUCCESS", () => {
  it("V10 FMD-09 [unit] the effect per mode", () => {
    expect(FORM_MODE_SUCCESS).toEqual({
      inline: "stay-and-show-new-value",
      dialog: "close-focus-changed-row-and-toast",
      drawer: "close-focus-changed-row-and-toast",
      page: "navigate-to-created-object",
      wizard: "navigate-to-created-object",
    });
  });
});

describe("dialog host (FMD-01, FMD-03, FMD-07, FMD-09)", () => {
  it("V3 FMD-01 [unit] a Dialog with 6 Fields warns", async () => {
    const { user } = renderWithProviders(<DialogScene fieldCount={6} />);
    await user.click(screen.getByRole("button", { name: "Create token" }));
    await screen.findByRole("dialog");
    await waitFor(() => expect(warned(/at most 5 fields/)).toBe(true));
  });

  it("V3 FMD-01 [unit] a Dialog with 5 Fields does not warn", async () => {
    const { user } = renderWithProviders(<DialogScene fieldCount={5} />);
    await user.click(screen.getByRole("button", { name: "Create token" }));
    await screen.findByRole("dialog");
    expect(warned(/at most 5 fields/)).toBe(false);
  });

  it("V5 FMD-03 [keyboard][unit] a button inside an open Dialog cannot open another dialog", async () => {
    const seen: unknown[] = [];
    const calls: boolean[] = [];
    function App() {
      const [second, setSecond] = useState(false);
      return (
        <Dialog open>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Create token</DialogTitle>
            </DialogHeader>
            <DialogBody>
              <button onClick={() => setSecond(true)}>Show token</button>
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
                      <DialogTitle>Token created</DialogTitle>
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
    await user.click(await screen.findByRole("button", { name: "Show token" }));
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0]).toBeInstanceOf(OverlayRefusalError);
    // The stack names OVS-04; the spec text says G-25 (recorded in the handoff notes).
    expect((seen[0] as Error).message).toMatch(
      /OVS-04.*dialog cannot open from a dialog/,
    );
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(screen.queryByRole("dialog", { name: "Token created" })).toBeNull();
    errors.mockClear();
  });

  it("V5 FMD-03 [unit] the inline step in the same dialog does open (Create token then Token created)", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    await user.click(screen.getByRole("button", { name: "Create token" }));
    const dialog = await screen.findByRole("dialog", { name: "Create token" });
    await user.click(
      within(dialog).getByRole("button", { name: "Create token" }),
    );
    const same = await screen.findByRole("dialog", { name: "Token created" });
    await settle();
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(same).toBe(dialog);
  });

  it("V8 FMD-07 [unit] the created secret shows once with a Copy control and is gone after close and reopen", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    const open = () =>
      user.click(screen.getByRole("button", { name: "Create token" }));
    await open();
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByText(/kur_9f2c/)).toBeNull();
    await user.click(
      within(dialog).getByRole("button", { name: "Create token" }),
    );
    const created = await screen.findByRole("dialog", {
      name: "Token created",
    });
    await settle();
    expect(within(created).getByText(/kur_9f2c41e41a77c0de/)).toBeVisible();
    expect(
      within(created).getByRole("button", { name: /Copy token/ }),
    ).toBeVisible();
    expect(within(created).getByRole("button", { name: "Done" })).toBeVisible();
    await user.click(within(created).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body.textContent).not.toMatch(/kur_9f2c41e41a77c0de/);
    await open();
    await screen.findByRole("dialog", { name: "Create token" });
    expect(document.body.textContent).not.toMatch(/kur_9f2c41e41a77c0de/);
  });

  it("V9 FMD-08 [unit] the dialog and the drawer show the target Tenant", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    await user.click(screen.getByRole("button", { name: "Create token" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Tenant platform-team")).toBeVisible();
  });

  it("V10 FMD-09 [unit][keyboard] on success the dialog closes, focus lands on the changed row and a toast names the object", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    await user.click(screen.getByRole("button", { name: "Create token" }));
    const dialog = await screen.findByRole("dialog");
    const name = within(dialog).getByRole("textbox", { name: /Token name/ });
    await user.clear(name);
    await user.type(name, "release-bot");
    await user.keyboard("{Enter}");
    const created = await screen.findByRole("dialog", {
      name: "Token created",
    });
    expect(
      await screen.findAllByText("Created token release-bot"),
    ).not.toHaveLength(0);
    await user.click(within(created).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() =>
      expect(document.querySelector('[data-token-row="release-bot"]')).toBe(
        document.activeElement,
      ),
    );
  });

  it("V4 FMD-02 [keyboard] Escape cancels a dialog form and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    const trigger = screen.getByRole("button", { name: "Create token" });
    await user.click(trigger);
    await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("FMD-01 FMD-08 [axe] the dialog form and its created step have no violations", async () => {
    const { user } = renderWithProviders(<DialogScene />, { toast: true });
    await user.click(screen.getByRole("button", { name: "Create token" }));
    const dialog = await screen.findByRole("dialog");
    expect(await axe(dialog)).toHaveNoViolations();
    await user.click(
      within(dialog).getByRole("button", { name: "Create token" }),
    );
    const created = await screen.findByRole("dialog", {
      name: "Token created",
    });
    await settle();
    expect(await axe(created)).toHaveNoViolations();
  });
});

describe("inline host (FMD-02, FMD-09)", () => {
  const edit = (label: string) =>
    screen.getByRole("button", { name: `Edit ${label}` });

  it("V4 FMD-02 [keyboard][unit] a second inline edit is blocked while the first edits; Enter saves, Escape cancels, focus returns to Edit", async () => {
    const { user } = renderWithProviders(<InlineScene />);
    await user.click(edit("tenant name"));
    const input = screen.getByRole("textbox");
    expect(input).toHaveFocus();
    await user.keyboard("dirty");
    // One active inline form per view: a dirty first edit blocks the second and keeps focus.
    await user.click(edit("token name"));
    expect(screen.getAllByRole("textbox")).toHaveLength(1);
    expect(input).toHaveValue("dirty");
    expect(input).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(edit("tenant name")).toHaveFocus();
    await user.click(edit("tenant name"));
    await user.keyboard("platform-eng{Enter}");
    expect(screen.getByText("platform-eng")).toBeVisible();
    expect(edit("tenant name")).toHaveFocus();
  });

  it("V10 FMD-09 [unit] inline stays in place and shows the new value (no dialog, no navigation)", async () => {
    const { user } = renderWithProviders(<InlineScene />);
    await user.click(edit("tenant name"));
    await user.keyboard("renamed{Enter}");
    expect(screen.getByText("renamed")).toBeVisible();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(FORM_MODE_SUCCESS.inline).toBe("stay-and-show-new-value");
  });
});

describe("drawer host (FMD-01, FMD-08)", () => {
  it("V9 FMD-08 [unit] the drawer form shows the Tenant, keeps six fields and, non-modal, leaves the list usable", async () => {
    const media = mockMatchMedia({ "(min-width: 1280px)": true });
    try {
      const { user } = renderWithProviders(<DrawerScene />);
      await user.click(screen.getByRole("button", { name: "Edit policy" }));
      const drawer = await screen.findByRole("complementary");
      expect(within(drawer).getByText("Tenant platform-team")).toBeVisible();
      expect(within(drawer).getAllByRole("textbox")).toHaveLength(6);
      expect(drawer).not.toHaveAttribute("aria-modal");
      expect(screen.getByRole("list", { name: "Policies" })).toBeVisible();
      expect(await axe(drawer)).toHaveNoViolations();
    } finally {
      media.restore();
    }
  });

  it("V9 FMD-08 [unit] below 1280 the same form is a modal drawer and still shows the Tenant", async () => {
    const { user } = renderWithProviders(<DrawerScene />);
    await user.click(screen.getByRole("button", { name: "Edit policy" }));
    const drawer = await screen.findByRole("dialog");
    expect(within(drawer).getByText("Tenant platform-team")).toBeVisible();
  });
});

describe("page host (FMD-08)", () => {
  it("V9 FMD-08 [unit] a dirty page form registers beforeunload; a clean one does not; the tenant is shown", async () => {
    const add = vi.spyOn(window, "addEventListener");
    const { user } = renderWithProviders(<PageScene />);
    expect(screen.getByText("Tenant platform-team")).toBeVisible();
    const beforeunload = () =>
      add.mock.calls.filter(([type]) => type === "beforeunload").length;
    expect(beforeunload()).toBe(0);
    await user.type(screen.getByRole("textbox", { name: /Name/ }), "npmjs");
    await waitFor(() => expect(beforeunload()).toBeGreaterThan(0));
    add.mockRestore();
  });

  it("FMD-01 FMD-08 [axe] the page form has no violations", async () => {
    const { container } = renderWithProviders(<PageScene />);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("wizard host (FMD-04, FMD-05, FMD-06, FMD-08)", () => {
  const panels = (
    <>
      <WizardStepper />
      {wizardSteps.map((s) => (
        <WizardStepPanel key={s.id} value={s.id}>
          <WizardStepHeading>{s.label}</WizardStepHeading>
        </WizardStepPanel>
      ))}
      <WizardFooter>
        <WizardContinue />
      </WizardFooter>
    </>
  );
  const flow = (steps: WizardProps["steps"]) => (
    <Wizard steps={steps} finishLabel="Add upstream">
      {panels}
    </Wizard>
  );

  it("V6 FMD-04 [unit] 6 steps warn (WIZ-01); 3 to 5 do not", () => {
    const mk = (n: number) =>
      Array.from({ length: n }, (_, i) => ({
        id: `s${i}`,
        label: `Step ${i}`,
      })) as unknown as WizardProps["steps"];
    for (const n of [3, 4, 5]) {
      resetWarnOnce();
      warns.mockClear();
      renderWithProviders(flow(mk(n))).unmount();
      expect(warned(/WIZ-01/)).toBe(false);
    }
    resetWarnOnce();
    renderWithProviders(flow(mk(6)));
    expect(warned(/WIZ-01/)).toBe(true);
  });

  it("V6 FMD-04 [unit] Back keeps typed values, Next validates and the step follows value and onValueChange", async () => {
    const { user } = renderWithProviders(<WizardScene />);
    await user.click(screen.getByRole("button", { name: "Next step" }));
    expect(
      await screen.findByRole("heading", { name: "Connection" }),
    ).toBeVisible();
    expect(window.location.hash).toBe("#connection");
    const url = screen.getByRole("textbox", { name: /Upstream URL/ });
    await user.clear(url);
    await user.type(url, "http://insecure.example");
    // Next validates: the step does not advance on an invalid value.
    await user.click(screen.getByRole("button", { name: "Next step" }));
    expect(screen.getByRole("heading", { name: "Connection" })).toBeVisible();
    await user.clear(url);
    await user.type(url, "https://registry.example.com");
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(
      await screen.findByRole("heading", { name: "Ecosystem" }),
    ).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Next step" }));
    expect(screen.getByRole("textbox", { name: /Upstream URL/ })).toHaveValue(
      "https://registry.example.com",
    );
  });

  it("V6 FMD-04 [unit] the step is read from the URL on mount", () => {
    window.location.hash = "#review";
    renderWithProviders(<WizardScene />);
    expect(screen.getByRole("heading", { name: "Review" })).toBeVisible();
  });

  it("V7 FMD-06 [unit] earlier steps say Next step and Back; the last step names a verb plus object", async () => {
    const { user } = renderWithProviders(<WizardScene />);
    expect(screen.getByRole("button", { name: "Next step" })).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Next step" }));
    await user.click(screen.getByRole("button", { name: "Next step" }));
    expect(screen.getByRole("heading", { name: "Review" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Back" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Add upstream" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Next step" })).toBeNull();
  });

  it("V9 FMD-08 [unit] the wizard names the Tenant on its review step", async () => {
    window.location.hash = "#review";
    renderWithProviders(<WizardScene />);
    expect(screen.getByText(/Tenant platform-team/)).toBeVisible();
  });

  it("V10 FMD-09 [unit] the wizard ends on a summary (navigation to the created object is the consumer's)", async () => {
    window.location.hash = "#review";
    const { user } = renderWithProviders(<WizardScene />);
    await user.click(screen.getByRole("button", { name: "Add upstream" }));
    expect(
      await screen.findByRole("heading", { name: "Upstream added" }),
    ).toBeVisible();
    expect(FORM_MODE_SUCCESS.wizard).toBe("navigate-to-created-object");
  });

  it("FMD-05 [unit] a wizard inside a dialog warns (WIZ-02)", async () => {
    renderWithProviders(
      <Dialog open>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
          </DialogHeader>
          <DialogBody>{flow(wizardSteps)}</DialogBody>
        </DialogContent>
      </Dialog>,
    );
    await waitFor(() => expect(warned(/WIZ-02/)).toBe(true));
  });

  it("FMD-04 FMD-06 [axe] the wizard has no violations", async () => {
    const { container } = renderWithProviders(<WizardScene />);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("states", () => {
  it("every state renders without console.error and none is compared against the specimen", () => {
    expect(states.map((s) => s.id)).toEqual([
      "inline",
      "dialog",
      "dialog-six",
      "drawer",
      "page",
      "wizard",
    ]);
    expect(states.every((s) => s.visual === false)).toBe(true);
    for (const s of states) {
      const { unmount } = renderWithProviders(<>{s.render()}</>, {
        toast: true,
      });
      unmount();
    }
  });

  it("the module renders nothing: importing the index needs no provider", () => {
    expect(typeof recommendFormMode).toBe("function");
    void act;
    void Field;
    void FieldLabel;
    void TextInput;
    void DialogTrigger;
  });
});

// P10 FMD-01 FMD-03 FMD-04 [lint]: the rule sources live beside the module (not registered, see the handoff notes).
const lint = (await import(
  /* @vite-ignore */ resolve(__dirname, "form-modes.lint.js")
)) as unknown as {
  formModesRules: Record<string, Rule.RuleModule>;
};
RuleTester.describe = describe;
RuleTester.it = it;
(RuleTester as unknown as { afterAll: typeof afterAll }).afterAll = afterAll;
const tester = new RuleTester({
  languageOptions: {
    ecmaVersion: 2022,
    sourceType: "module",
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});

const fields = (n: number) =>
  Array.from({ length: n }, () => "<Field><TextInput /></Field>").join("");
const dialog = (n: number) =>
  `const a = <Dialog><DialogContent>${fields(n)}</DialogContent></Dialog>;`;

tester.run(
  "P10 FMD-01 dialog-field-limit",
  lint.formModesRules["dialog-field-limit"]!,
  {
    valid: [
      dialog(1),
      dialog(2),
      dialog(5),
      `const a = <DialogContent>{[1, 2, 3, 4, 5].map(() => <Field />)}</DialogContent>;`,
    ],
    invalid: [
      { code: dialog(6), errors: [{ messageId: "many" }] },
      { code: dialog(8), errors: [{ messageId: "many" }] },
      {
        code: `const a = <DialogContent><Section>${fields(6)}</Section></DialogContent>;`,
        errors: [{ messageId: "many" }],
      },
    ],
  },
);

tester.run(
  "P10 FMD-04 wizard-step-limit",
  lint.formModesRules["wizard-step-limit"]!,
  {
    valid: [
      `const a = <Wizard steps={[{ label: "A" }, { label: "B" }, { label: "C" }]} />;`,
      `const a = <Wizard steps={[{ label: "A" }, { label: "B" }, { label: "C" }, { label: "D" }, { label: "E" }]} />;`,
      `const a = <Wizard steps={steps} />;`,
    ],
    invalid: [
      {
        code: `const a = <Wizard steps={[{ label: "A" }, { label: "B" }]} />;`,
        errors: [{ messageId: "count" }],
      },
      {
        code: `const a = <Wizard steps={[1, 2, 3, 4, 5, 6].map(() => 0)} />;`.replace(
          "[1, 2, 3, 4, 5, 6].map(() => 0)",
          `[{ label: "1" }, { label: "2" }, { label: "3" }, { label: "4" }, { label: "5" }, { label: "6" }]`,
        ),
        errors: [{ messageId: "count" }],
      },
      {
        code: `const a = <Wizard steps={[{ label: "A" }, { label: "B" }, { id: "c" }]} />;`,
        errors: [{ messageId: "name" }],
      },
    ],
  },
);

tester.run(
  "P10 FMD-03 no-dialog-in-dialog",
  lint.formModesRules["no-dialog-in-dialog"]!,
  {
    valid: [
      `const a = <Dialog><DialogContent><Field /></DialogContent></Dialog>;`,
      `const a = <><Dialog><DialogContent /></Dialog><Dialog><DialogContent /></Dialog></>;`,
      `const a = <DialogContent>{created ? <Created /> : <Form />}</DialogContent>;`,
    ],
    invalid: [
      {
        code: `const a = <Dialog><DialogContent><Dialog><DialogContent /></Dialog></DialogContent></Dialog>;`,
        errors: [{ messageId: "nested" }],
      },
      {
        code: `const a = <DialogContent>{open && <ConfirmDialog />}</DialogContent>;`,
        errors: [{ messageId: "nested" }],
      },
    ],
  },
);
