import { readFileSync } from "node:fs";
import { createRef, useState, type ReactNode } from "react";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext, type Announce } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Wizard,
  WizardBack,
  WizardCancel,
  WizardContinue,
  WizardFooter,
  WizardSkip,
  WizardStepHeading,
  WizardStepPanel,
  WizardStepper,
  WizardSummary,
  WIZARD_SUMMARY,
  useWizard,
  type WizardContinueResult,
  type WizardProps,
  type WizardStepData,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V17
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const typeOnly = (fn: () => unknown): void => void fn;
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const three: readonly [WizardStepData, WizardStepData, WizardStepData] = [
  { id: "upstream", label: "Add upstream", href: "#upstream" },
  { id: "token", label: "Create token" },
  { id: "client", label: "Point your client" },
];

const panels = (
  <>
    <WizardStepPanel value="upstream">
      <WizardStepHeading>Add upstream</WizardStepHeading>
      <input aria-label="Upstream name" defaultValue="npmjs" />
    </WizardStepPanel>
    <WizardStepPanel value="token">
      <WizardStepHeading>Create token</WizardStepHeading>
      <input aria-label="Token name" defaultValue="ci-token" />
    </WizardStepPanel>
    <WizardStepPanel value="client">
      <WizardStepHeading>Point your client</WizardStepHeading>
    </WizardStepPanel>
  </>
);

type Over = Partial<Omit<WizardProps, "steps" | "finishLabel">> & {
  steps?: WizardProps["steps"];
  finishLabel?: string;
  children?: ReactNode;
  cancel?: boolean;
  skip?: boolean;
};

function Flow({
  children,
  steps = three,
  finishLabel = "Finish setup",
  cancel,
  skip,
  ...rest
}: Over) {
  return (
    <Wizard steps={steps} finishLabel={finishLabel} {...rest}>
      <WizardStepper />
      {children ?? panels}
      <WizardSummary>
        <WizardStepHeading>Setup complete</WizardStepHeading>
      </WizardSummary>
      <WizardFooter>
        {cancel ? <WizardCancel /> : null}
        <WizardBack />
        {skip ? <WizardSkip /> : null}
        <WizardContinue />
      </WizardFooter>
    </Wizard>
  );
}

/** A controlled flow with a spy on every announcement. */
function setup(over: Over = {}) {
  const announce = vi.fn() as unknown as Announce & ReturnType<typeof vi.fn>;
  function Host() {
    const [value, setValue] = useState(over.value ?? "upstream");
    return (
      <AnnounceContext.Provider value={announce}>
        <Flow
          {...over}
          value={value}
          onValueChange={(v) => {
            over.onValueChange?.(v);
            setValue(v);
          }}
        />
      </AnnounceContext.Provider>
    );
  }
  return { announce, ...renderWithProviders(<Host />) };
}

const cont = () =>
  screen.getByRole("button", { name: /^(Next step|Finish setup)$/ });
const items = () =>
  screen
    .getAllByRole("listitem")
    .filter((li) => li.dataset.slot === "wizard-step");
const current = () =>
  items().find((li) => li.getAttribute("aria-current") === "step");

describe("Wizard", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the root div, className goes last, style and data-* pass through", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <Wizard
        ref={ref}
        steps={three}
        finishLabel="Finish setup"
        className="extra p-0"
        style={{ width: 400 }}
        data-x="1"
        id="w"
      >
        <WizardStepper />
      </Wizard>,
    );
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    const root = container.querySelector('[data-slot="wizard"]') as HTMLElement;
    expect(root).toBe(ref.current);
    expect(root.className.endsWith("extra p-0")).toBe(true);
    expect(root.style.width).toBe("400px");
    expect(root.dataset.x).toBe("1");
    expect(root.id).toBe("w");
    expect(root.dataset.density).toBe("comfortable");
  });

  it("V2 WIZ-01 [axe][unit] an ol named Step progress with one aria-current step; more than 5 steps warn", async () => {
    const view = setup();
    const { container } = view;
    const list = screen.getByRole("list", { name: "Step progress" });
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    expect(container.querySelectorAll('[aria-current="step"]')).toHaveLength(1);
    expect(current()).toHaveAttribute(
      "aria-label",
      "Step 1, Add upstream, current",
    );
    expect(await axe(container)).toHaveNoViolations();
    expect(warns).not.toHaveBeenCalled();
    const six = Array.from({ length: 6 }, (_, i) => ({
      id: `s${i}`,
      label: `S${i}`,
    }));
    view.unmount();
    renderWithProviders(
      <Wizard
        steps={six as unknown as WizardProps["steps"]}
        finishLabel="Finish setup"
      >
        <WizardStepper />
      </Wizard>,
    );
    expect(warned(/2 to 5 steps/)).toBe(true);
  });

  it("V2 WIZ-01 [unit] fewer than 2 steps is a type error, and no forbidden prop exists", () => {
    typeOnly(() => (
      // @ts-expect-error a wizard has at least two steps
      <Wizard steps={[{ id: "a", label: "A" }]} finishLabel="Finish setup" />
    ));
    typeOnly(() => (
      // @ts-expect-error linear only (WIZ-04)
      <Wizard steps={three} finishLabel="Finish setup" linear={false} />
    ));
    typeOnly(() => (
      // @ts-expect-error never in a dialog (WIZ-02)
      <Wizard steps={three} finishLabel="Finish setup" dialog />
    ));
    typeOnly(() => (
      // @ts-expect-error no variant (container states)
      <Wizard steps={three} finishLabel="Finish setup" variant="compact" />
    ));
  });

  it("V3 WIZ-03 [axe] each state exposes text in the item name: complete, current, upcoming", async () => {
    const { container } = setup({ value: "token" });
    expect(
      screen.getByRole("listitem", { name: "Step 1, Add upstream, complete" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("listitem", { name: "Step 2, Create token, current" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("listitem", {
        name: "Step 3, Point your client, not started",
      }),
    ).toBeInTheDocument();
    expect(
      container.querySelectorAll('[data-slot="wizard-step-node"] svg'),
    ).toHaveLength(1);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 WIZ-03 [axe] error, skipped and locked carry a glyph and text in the name", async () => {
    const steps: WizardProps["steps"] = [
      { id: "a", label: "Add upstream", outcome: "locked", href: "#a" },
      { id: "b", label: "Create token", invalid: true, errorCount: 1 },
      {
        id: "c",
        label: "Point your client",
        optional: true,
        outcome: "skipped",
        href: "#c",
      },
    ];
    const { container } = renderWithProviders(
      <Flow steps={steps} defaultValue="b" />,
    );
    expect(
      screen.getByRole("listitem", {
        name: "Step 1, Add upstream, complete, read only",
      }),
    ).toBeInTheDocument();
    const error = screen.getByRole("listitem", {
      name: "Step 2, Create token, has errors",
    });
    expect(error).toHaveAttribute("data-invalid");
    expect(error).toHaveAttribute("aria-current", "step");
    expect(
      screen.getByRole("listitem", {
        name: "Step 3, Point your client, skipped",
      }),
    ).toBeInTheDocument();
    const nodes = [
      ...container.querySelectorAll('[data-slot="wizard-step-node"]'),
    ];
    expect(nodes.every((n) => n.querySelector("svg") !== null)).toBe(true);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 WIZ-04 [keyboard][unit] only completed steps are links, Tab reaches them, activating one calls onValueChange", async () => {
    const onValueChange = vi.fn();
    const { user } = setup({ value: "token", onValueChange });
    const links = screen.getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAccessibleName("Step 1, Add upstream, complete");
    expect(screen.queryByRole("link", { name: /Create token/ })).toBeNull();
    expect(
      screen.queryByRole("button", { name: /Point your client/ }),
    ).toBeNull();
    await user.tab();
    expect(links[0]).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onValueChange).toHaveBeenCalledWith("upstream");
  });

  it("V4 WIZ-04 [unit] a completed step without href is a button and renderLink draws links", async () => {
    const steps: WizardProps["steps"] = [
      { id: "upstream", label: "Add upstream", outcome: "complete" },
      { id: "token", label: "Create token" },
    ];
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Flow steps={steps} defaultValue="token" onValueChange={onValueChange} />,
    );
    await user.click(
      screen.getByRole("button", { name: "Step 1, Add upstream, complete" }),
    );
    expect(onValueChange).toHaveBeenCalledWith("upstream");
  });

  it("V4 WIZ-04 [unit] renderLink draws the router link for a completed step with an href", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Flow
        steps={three}
        defaultValue="token"
        onValueChange={onValueChange}
        renderLink={({ href, ...rest }) => (
          <a data-router="1" href={`/app${href}`} {...rest} />
        )}
      />,
    );
    const link = screen.getByRole("link", { name: /Add upstream/ });
    expect(link).toHaveAttribute("data-router", "1");
    expect(link).toHaveAttribute("href", "/app#upstream");
    link.addEventListener("click", (e) => e.preventDefault());
    await user.click(link);
    expect(onValueChange).toHaveBeenCalledWith("upstream");
  });

  it("V5 WIZ-05 [unit] Back is secondary, Continue is the only primary and the last one reads finishLabel", async () => {
    const { user } = setup({ value: "token" });
    expect(screen.getByRole("button", { name: "Back" })).toHaveAttribute(
      "data-variant",
      "secondary",
    );
    expect(cont()).toHaveTextContent("Next step");
    expect(cont()).toHaveAttribute("data-variant", "primary");
    expect(document.querySelectorAll('[data-variant="primary"]')).toHaveLength(
      1,
    );
    await user.click(cont());
    expect(cont()).toHaveTextContent("Finish setup");
    expect(document.querySelectorAll('[data-variant="primary"]')).toHaveLength(
      1,
    );
  });

  it("V5 WIZ-05 [lint][unit] Next or Done as finishLabel warns", () => {
    renderWithProviders(<Flow finishLabel="Done" />);
    expect(warned(/never "Next" or "Done"/)).toBe(true);
  });

  it("V6 WIZ-06 [unit][keyboard] Continue refused keeps the step, the values and stays silent; Back and typing never validate", async () => {
    const onContinue = vi.fn((): WizardContinueResult => ({ ok: false }));
    const { user, announce } = setup({ value: "token", onContinue });
    const input = screen.getByRole("textbox", { name: "Token name" });
    await user.clear(input);
    await user.type(input, "release");
    expect(onContinue).not.toHaveBeenCalled();
    await user.click(cont());
    expect(onContinue).toHaveBeenCalledWith("token");
    expect(current()).toHaveAttribute(
      "aria-label",
      "Step 2, Create token, current",
    );
    expect(screen.getByRole("textbox", { name: "Token name" })).toHaveValue(
      "release",
    );
    expect(announce).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(onContinue).toHaveBeenCalledTimes(1);
  });

  it("V6 WIZ-06 [unit] a rejected commit is rethrown to the nearest error boundary", async () => {
    const boom = new Error("boom");
    const onContinue = vi.fn(() => Promise.reject(boom));
    class Boundary extends (await import("react")).Component<
      { children: ReactNode },
      { e: Error | null }
    > {
      state = { e: null as Error | null };
      static getDerivedStateFromError(e: Error) {
        return { e };
      }
      render() {
        return this.state.e ? (
          <p>caught {this.state.e.message}</p>
        ) : (
          this.props.children
        );
      }
    }
    const { user } = renderWithProviders(
      <Boundary>
        <Flow onContinue={onContinue} />
      </Boundary>,
    );
    errors.mockClear();
    await user.click(cont());
    expect(await screen.findByText("caught boom")).toBeInTheDocument();
    errors.mockClear();
  });

  it("V7 CC-42 G-62 [unit] a pending commit marks Continue busy, deactivates Back and the step links, then advances", async () => {
    vi.useFakeTimers();
    let resolve: (r: WizardContinueResult) => void = () => {};
    const onContinue = vi.fn(
      () => new Promise<WizardContinueResult>((r) => (resolve = r)),
    );
    setup({ value: "token", onContinue });
    fireEvent.click(cont());
    expect(cont()).toHaveAttribute("aria-busy", "true");
    expect(cont()).toHaveAttribute("data-loading");
    expect(screen.getByRole("button", { name: "Back" })).toBeDisabled();
    expect(screen.getByRole("link", { name: /Add upstream/ })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(
      screen.getByRole("list", { name: "Step progress" }),
    ).toBeInTheDocument();
    act(() => void vi.advanceTimersByTime(300));
    expect(cont()).toHaveAttribute("aria-busy", "true");
    await act(async () => {
      resolve({ ok: true });
      await Promise.resolve();
    });
    act(() => void vi.advanceTimersByTime(600));
    expect(current()).toHaveAttribute(
      "aria-label",
      "Step 3, Point your client, current",
    );
    expect(cont()).not.toHaveAttribute("aria-busy");
  });

  it("V8 WIZ-07 [unit] a successful commit advances and announces the commit before the step", async () => {
    const onContinue = vi.fn((): WizardContinueResult => ({
      ok: true,
      announcement: "Upstream npmjs added",
    }));
    const { user, announce } = setup({ onContinue });
    await user.click(cont());
    expect(announce.mock.calls.map((c) => c[0])).toEqual([
      "Upstream npmjs added",
      "Step 2 of 3, Create token",
    ]);
    // Back to a committed step shows it again (the consumer draws it read only).
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(
      screen.getByRole("heading", { name: "Add upstream" }),
    ).toBeInTheDocument();
  });

  it("V9 WIZ-09 [keyboard][axe] a step change focuses the new h2 and announces once; mount does not move focus; Back keeps input values", async () => {
    const { user, announce, container } = setup();
    expect(document.body).toHaveFocus();
    expect(announce).not.toHaveBeenCalled();
    await user.click(cont());
    const heading = screen.getByRole("heading", { name: "Create token" });
    expect(heading.tagName).toBe("H2");
    expect(heading).toHaveAttribute("tabindex", "-1");
    expect(heading).toHaveFocus();
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith(
      "Step 2 of 3, Create token",
      expect.anything(),
    );
    const input = screen.getByRole("textbox", { name: "Token name" });
    await user.clear(input);
    await user.type(input, "release");
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(screen.getByRole("heading", { name: "Add upstream" })).toHaveFocus();
    await user.click(cont());
    expect(screen.getByRole("textbox", { name: "Token name" })).toHaveValue(
      "release",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 WIZ-08 [unit] keepMounted false unmounts a secret panel on leaving and never re-renders it going Back", async () => {
    const secret = vi.fn();
    function Secret() {
      secret();
      return <p>token value</p>;
    }
    const { user } = setup({
      value: "token",
      children: (
        <>
          <WizardStepPanel value="upstream">
            <WizardStepHeading>Add upstream</WizardStepHeading>
          </WizardStepPanel>
          <WizardStepPanel value="token" keepMounted={false}>
            <WizardStepHeading>Create token</WizardStepHeading>
            <Secret />
          </WizardStepPanel>
          <WizardStepPanel value="client">
            <WizardStepHeading>Point your client</WizardStepHeading>
          </WizardStepPanel>
        </>
      ),
    });
    expect(screen.getByText("token value")).toBeInTheDocument();
    await user.click(cont());
    expect(screen.queryByText("token value")).toBeNull();
    expect(
      document.querySelectorAll('[data-slot="wizard-step-panel"]'),
    ).toHaveLength(2);
    const calls = secret.mock.calls.length;
    await user.click(screen.getByRole("link", { name: /Add upstream/ }));
    expect(secret.mock.calls.length).toBe(calls);
    expect(screen.queryByText("token value")).toBeNull();
  });

  it("V11 WIZ-10 [unit] Skip renders only on an optional step; elsewhere it renders nothing and warns", async () => {
    const steps: WizardProps["steps"] = [
      { id: "upstream", label: "Add upstream" },
      { id: "client", label: "Point your client", optional: true },
    ];
    const { user } = setup({
      steps,
      skip: true,
      children: (
        <>
          <WizardStepPanel value="upstream">
            <WizardStepHeading>Add upstream</WizardStepHeading>
          </WizardStepPanel>
          <WizardStepPanel value="client">
            <WizardStepHeading>Point your client</WizardStepHeading>
          </WizardStepPanel>
        </>
      ),
    });
    expect(screen.queryByRole("button", { name: "Skip step" })).toBeNull();
    expect(warned(/optional step/)).toBe(true);
    expect(screen.getByText("Optional")).toBeInTheDocument();
    await user.click(cont());
    const skip = screen.getByRole("button", { name: "Skip step" });
    expect(skip).toHaveAttribute("data-variant", "ghost");
    await user.click(skip);
    expect(
      screen.getByRole("heading", { name: "Setup complete" }),
    ).toBeInTheDocument();
  });

  it("V12 WIZ-11 [unit] Cancel calls onCancel with no confirmation of its own", async () => {
    const onCancel = vi.fn();
    const { user } = setup({ cancel: true, onCancel });
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("V13 WIZ-02 [unit] a dialog, a tab panel or a second Wizard warns; value mirrors to onValueChange", async () => {
    const view = renderWithProviders(
      <div role="dialog" aria-label="Setup">
        <Flow />
      </div>,
    );
    expect(warned(/never in a dialog/)).toBe(true);
    view.unmount();
    resetWarnOnce();
    warns.mockClear();
    const tab = renderWithProviders(
      <div role="tabpanel" aria-label="Panel">
        <Flow />
      </div>,
    );
    expect(warned(/never in a dialog/)).toBe(true);
    tab.unmount();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <Wizard steps={three} finishLabel="Finish setup">
        <Wizard steps={three} finishLabel="Finish setup">
          <WizardStepper />
        </Wizard>
      </Wizard>,
    );
    expect(warned(/never in a dialog/)).toBe(true);
  });

  it("V13 WIZ-02 [unit] Continue, Back and a completed step all report through onValueChange (the ?step= mirror)", async () => {
    const seen: string[] = [];
    const { user } = setup({ onValueChange: (v) => seen.push(v) });
    await user.click(cont());
    await user.click(cont());
    await user.click(cont());
    expect(seen).toEqual(["token", "client", WIZARD_SUMMARY]);
    expect(
      screen.getByRole("heading", { name: "Setup complete" }),
    ).toHaveFocus();
    expect(
      screen.queryByRole("button", { name: /Back|Next step|Finish/ }),
    ).toBeNull();
  });

  it("V14 CC-22 [unit] controlled and uncontrolled behave the same; an unknown value falls back with a warning", async () => {
    const seen: string[] = [];
    const one = renderWithProviders(
      <Flow defaultValue="upstream" onValueChange={(v) => seen.push(v)} />,
    );
    await one.user.click(cont());
    expect(seen).toEqual(["token"]);
    expect(current()).toHaveAttribute(
      "aria-label",
      "Step 2, Create token, current",
    );
    one.unmount();
    const two = setup();
    await two.user.click(cont());
    expect(two.announce).toHaveBeenCalledWith(
      "Step 2 of 3, Create token",
      expect.anything(),
    );
    two.unmount();
    renderWithProviders(<Flow value="nope" />);
    expect(warned(/unknown value "nope"/)).toBe(true);
    expect(
      screen.getAllByRole("heading", { name: "Add upstream" }).length,
    ).toBeGreaterThan(0);
  });

  it("V15 WIZ-01 [unit] the compact tier is a progressbar with steps reached, the max and the label as valuetext", () => {
    setup({ value: "token" });
    const bar = screen.getByRole("progressbar", {
      name: "Step 2 of 3: Create token",
    });
    expect(bar).toHaveAttribute("aria-valuenow", "2");
    expect(bar).toHaveAttribute("aria-valuemax", "3");
    expect(bar).toHaveAttribute("aria-valuetext", "Step 2 of 3: Create token");
    expect(screen.getByText("Step 2 of 3: Create token")).toBeVisible();
  });

  it("V16 CC-36 [unit] messages override every name and label", async () => {
    renderWithProviders(
      <Flow
        defaultValue="token"
        messages={{
          progressLabel: "Avance",
          stepName: (i, l, s) => `Paso ${i}: ${l} (${s})`,
          backLabel: "Atras",
          continueLabel: "Seguir",
          compactLabel: (i, t, l) => `Paso ${i} de ${t}: ${l}`,
        }}
      />,
    );
    expect(screen.getByRole("list", { name: "Avance" })).toBeInTheDocument();
    expect(
      screen.getByRole("listitem", { name: "Paso 2: Create token (current)" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Atras" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Seguir" })).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toHaveAttribute(
      "aria-valuetext",
      "Paso 2 de 3: Create token",
    );
  });

  it("pseudo-locale: the stepper, footer buttons and compact progress have no untranslated text", async () => {
    const { container } = renderWithProviders(
      <Flow
        value="token"
        skip
        cancel
        steps={[
          { id: "upstream", label: "Add upstream", outcome: "complete" },
          { id: "token", label: "Create token", optional: true },
          { id: "client", label: "Point your client" },
        ]}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("list");
    expect(
      untranslatedText(container, {
        allow: [
          "Add upstream",
          "Create token",
          "Point your client",
          "Upstream name",
          "Token name",
          "Setup complete",
          "Finish setup",
        ],
      }),
    ).toEqual([]);
  });

  it("V17 CC-45 [axe] every part renders without console.error and passes axe on each step", async () => {
    const { container, user } = setup({ cancel: true });
    for (let i = 0; i < 3; i++) {
      expect(await axe(container)).toHaveNoViolations();
      await user.click(cont());
    }
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-15 [unit] the heading takes a level and asChild renders the consumer element", () => {
    renderWithProviders(
      <Flow defaultValue="upstream">
        <WizardStepPanel value="upstream">
          <WizardStepHeading level={3} className="mine">
            Add upstream
          </WizardStepHeading>
          <WizardStepHeading asChild>
            <h4>Custom</h4>
          </WizardStepHeading>
        </WizardStepPanel>
      </Flow>,
    );
    const h3 = screen.getByRole("heading", { level: 3, name: "Add upstream" });
    expect(h3.className.endsWith("mine")).toBe(true);
    expect(
      screen.getByRole("heading", { level: 4, name: "Custom" }),
    ).toHaveAttribute("data-slot", "wizard-step-heading");
  });

  it("CC-10 [unit] useWizard reads the state and throws outside a Wizard", () => {
    function Read() {
      const w = useWizard();
      return (
        <p>
          {w.current} {w.index} {w.total} {w.state("upstream")}{" "}
          {w.state("token")}
        </p>
      );
    }
    renderWithProviders(
      <Wizard steps={three} defaultValue="token" finishLabel="Finish setup">
        <Read />
      </Wizard>,
    );
    expect(screen.getByText("token 1 3 complete current")).toBeInTheDocument();
    expect(() => renderWithProviders(<Read />)).toThrow(/inside <Wizard>/);
    errors.mockClear();
  });

  it("WIZ-01 [unit] a panel whose value matches no step warns", () => {
    renderWithProviders(
      <Wizard steps={three} finishLabel="Finish setup">
        <WizardStepPanel value="ghost">
          <WizardStepHeading>Ghost</WizardStepHeading>
        </WizardStepPanel>
      </Wizard>,
    );
    expect(warned(/matches no step/)).toBe(true);
  });

  it("CC-48 [unit] the fade is armed by a step change only, and the css drops it under reduced motion", async () => {
    const { user, container } = setup();
    const root = container.querySelector('[data-slot="wizard"]')!;
    expect(root).not.toHaveAttribute("data-changed");
    await user.click(cont());
    expect(root).toHaveAttribute("data-changed");
    const css = readFileSync("src/components/wizard/wizard.css", "utf8");
    expect(css).toMatch(/@keyframes wizard-heading-fade/);
    expect(css).toMatch(/prefers-reduced-motion: reduce[\s\S]*animation: none/);
  });
});
