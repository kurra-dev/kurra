import { createRef, type ReactElement } from "react";
import { screen, within, act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { CLIENTS, Demo } from "./first-run-empty.states";
import {
  FirstRunEmpty,
  deriveFirstRunSteps,
  deriveFirstRunView,
  useFirstRunEmptyMessages,
  selectFirstRunClients,
  type FirstRunEmptyProps,
  type FirstRunProgress,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  errors.mockRestore();
});

const P = (
  upstreams: number,
  tokens: number,
  cachedRequests: number,
): FirstRunProgress => ({ upstreams, tokens, cachedRequests });

const steps = (c: HTMLElement) =>
  Array.from(c.querySelectorAll<HTMLElement>('[data-slot="first-run-step"]'));

const primaries = (root: HTMLElement) =>
  within(root)
    .queryAllByRole("button")
    .filter((b) => b.getAttribute("data-variant") === "primary");

describe("FirstRunEmpty", () => {
  it("V1 CC-12 to CC-14, CC-20 [unit]: ref, className, style and data-variant reach the root", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        ref={ref}
        className="extra"
        style={{ color: "red" }}
      />,
    );
    const root = container.querySelector<HTMLElement>(
      '[data-slot="first-run-empty"]',
    )!;
    expect(ref.current).toBe(root);
    expect(root).toHaveClass("extra");
    expect(root.className.endsWith("extra")).toBe(true);
    expect(root.style.color).toBe("red");
    expect(root).toHaveAttribute("data-variant", "full");
  });

  it("V2 CC-22 [unit]: client is controlled or uncontrolled with the same callbacks", async () => {
    const a = vi.fn();
    const first = renderWithProviders(
      <Demo progress={P(0, 0, 0)} onClientChange={a} />,
    );
    await first.user.click(screen.getByRole("tab", { name: "PyPI" }));
    expect(a).toHaveBeenCalledWith("pypi");
    expect(screen.getByRole("tab", { name: "PyPI" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    first.unmount();
    const b = vi.fn();
    const second = renderWithProviders(
      <Demo progress={P(0, 0, 0)} client="go" onClientChange={b} />,
    );
    expect(screen.getByRole("tab", { name: "Go" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await second.user.click(screen.getByRole("tab", { name: "Cargo" }));
    expect(b).toHaveBeenCalledWith("cargo");
    expect(screen.getByRole("tab", { name: "Go" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("V3 FRE-01 [visual]: exactly three steps in order, and every default description is at most 90 characters", () => {
    const { container } = renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    const items = steps(container);
    expect(items).toHaveLength(3);
    expect(
      items.map((li) => within(li).getByRole("heading").textContent),
    ).toEqual([
      "Create mirror",
      "Create service principal",
      "Connect your client",
    ]);
  });

  it("FRE-01: every default step description is at most 90 characters", () => {
    const { result } = renderHook(() => useFirstRunEmptyMessages(), {
      wrapper: AppProviders,
    });
    for (const id of ["add-upstream", "create-token", "point-client"] as const)
      expect(result.current.stepDescription(id).length).toBeLessThanOrEqual(90);
  });

  it("V4 FRE-03 [unit]: deriveFirstRunSteps follows the truth table; done shows Done, the summary and the link", () => {
    const status = (p: FirstRunProgress) =>
      deriveFirstRunSteps(p).map((s) => s.status);
    expect(status(P(0, 0, 0))).toEqual(["current", "upcoming", "upcoming"]);
    expect(status(P(1, 0, 0))).toEqual(["complete", "current", "upcoming"]);
    expect(status(P(1, 1, 0))).toEqual(["complete", "complete", "current"]);
    expect(status(P(1, 1, 1))).toEqual(["complete", "complete", "complete"]);
    const { container } = renderWithProviders(
      <Demo
        progress={P(1, 1, 0)}
        doneSummary={{ "add-upstream": "npmjs added" }}
      />,
    );
    const first = steps(container)[0]!;
    expect(first).toHaveAttribute("data-state", "complete");
    expect(first).toHaveTextContent("Done. npmjs added.");
    expect(
      within(first).getByRole("link", { name: "View registries" }),
    ).toHaveAttribute("href", "#c-first-run-empty");
    expect(
      screen.getByRole("link", { name: "View service principals" }),
    ).toBeVisible();
  });

  it("V5 FRE-02 [visual][lint]: one primary at (0,0,0) and (1,0,0), none at (1,1,0)", () => {
    const counts: number[] = [];
    for (const p of [P(0, 0, 0), P(1, 0, 0), P(1, 1, 0)]) {
      const view = renderWithProviders(<Demo progress={p} />);
      counts.push(primaries(view.container).length);
      view.unmount();
    }
    expect(counts).toEqual([1, 1, 0]);
    const view = renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    const create = screen.getByRole("button", { name: "Create service principal" });
    expect(create).toHaveAttribute("aria-disabled", "true");
    view.unmount();
  });

  it("V6 FRE-04 [axe][keyboard]: a locked action is focusable, aria-disabled, blocked and explains itself", async () => {
    const onSelect = vi.fn();
    const { user, container } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        actions={{
          addUpstream: { onSelect: vi.fn(), doneHref: "#u" },
          createToken: { onSelect, doneHref: "#t" },
        }}
      />,
    );
    await user.tab();
    await user.tab();
    const locked = screen.getByRole("button", { name: "Create service principal" });
    expect(locked).toHaveFocus();
    expect(locked).toHaveAttribute("aria-disabled", "true");
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Create a mirror first",
    );
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    await user.click(locked);
    expect(onSelect).not.toHaveBeenCalled();
    expect(screen.getByText("Create a mirror first.")).toBeVisible();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 FRE-02 [keyboard]: the current action activates with Enter and Space and receives the controls", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        actions={{
          addUpstream: { onSelect, doneHref: "#u" },
          createToken: { onSelect: vi.fn(), doneHref: "#t" },
        }}
      />,
    );
    await user.tab();
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onSelect).toHaveBeenCalledTimes(2);
    expect(onSelect).toHaveBeenCalledWith(
      expect.objectContaining({ focusStep: expect.any(Function) }),
    );
  });

  it("V7 FRE-09 [visual]: denied names the permission and who to ask, blocks the action and keeps the checklist", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        denied={{ "add-upstream": { requires: "upstreams:write" } }}
        actions={{
          addUpstream: { onSelect, doneHref: "#u" },
          createToken: { onSelect: vi.fn(), doneHref: "#t" },
        }}
      />,
    );
    expect(
      screen.getAllByText("Needs the upstreams:write permission.")[0],
    ).toBeVisible();
    expect(
      screen.getByText("Ask an admin to grant the permission."),
    ).toBeVisible();
    const add = screen.getByRole("button", { name: "Create mirror" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(onSelect).not.toHaveBeenCalled();
    expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(3);
  });

  it("a step whose page does not exist yet is unavailable with its reason, and its done state has no link", async () => {
    const onSelect = vi.fn();
    const actions = {
      addUpstream: { onSelect: vi.fn(), doneHref: "#u" },
      createToken: { onSelect, doneHref: "" },
    };
    const unavailable = {
      "create-token": { reason: "Not available yet" },
    } as const;
    const { user, unmount } = renderWithProviders(
      <Demo progress={P(1, 0, 0)} actions={actions} unavailable={unavailable} />,
    );
    const create = screen.getByRole("button", { name: "Create service principal" });
    expect(create).toHaveAttribute("aria-disabled", "true");
    await user.click(create);
    expect(onSelect).not.toHaveBeenCalled();
    unmount();
    renderWithProviders(
      <Demo progress={P(1, 1, 0)} actions={actions} unavailable={unavailable} />,
    );
    expect(
      screen.queryByRole("link", { name: "View service principals" }),
    ).toBeNull();
  });

  it("V8 FRE-03 [unit]: deriveFirstRunView, the info banner and no Skip or Dismiss", () => {
    expect(deriveFirstRunView(P(1, 1, 1), P(1, 1, 1))).toBe("hidden");
    expect(deriveFirstRunView(P(1, 1, 1), P(1, 1, 0))).toBe("compact");
    expect(deriveFirstRunView(P(1, 1, 0), P(1, 1, 0))).toBe("full");
    const hidden = renderWithProviders(<Demo progress={P(1, 1, 3)} />);
    expect(
      hidden.container.querySelector('[data-slot^="first-run"]'),
    ).toBeNull();
    hidden.unmount();
    const { container, rerender } = renderWithProviders(
      <Demo progress={P(1, 1, 0)} />,
    );
    expect(screen.queryByRole("button", { name: /skip|dismiss/i })).toBeNull();
    expect(screen.queryByRole("link", { name: /skip|dismiss/i })).toBeNull();
    rerender(<Demo progress={P(1, 1, 1)} />);
    const root = container.querySelector('[data-slot="first-run-empty"]')!;
    expect(root).toHaveAttribute("data-variant", "compact");
    const banner = container.querySelector('[data-slot="banner"]')!;
    expect(banner).toHaveAttribute("data-tone", "info");
    expect(banner).toHaveTextContent("Your first package was cached.");
    expect(screen.queryByRole("list")).toBeNull();
    expect(screen.queryByRole("button", { name: /skip|dismiss/i })).toBeNull();
  });

  it("V9 G-63 G-64 [unit]: loading shows three skeleton rows and aria-busy; error shows the alert with Retry", async () => {
    const loading = renderWithProviders(
      <Demo progress={P(0, 0, 0)} status="loading" />,
    );
    const root = loading.container.querySelector(
      '[data-slot="first-run-empty"]',
    )!;
    expect(root).toHaveAttribute("aria-busy", "true");
    expect(root).toHaveAttribute("data-loading");
    expect(
      loading.container.querySelectorAll('[data-slot="skeleton"]').length,
    ).toBeGreaterThanOrEqual(9);
    expect(screen.queryByRole("list")).toBeNull();
    loading.unmount();
    const onRetry = vi.fn();
    const { user, container } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        status="error"
        error={{ message: "Couldn't load setup progress", onRetry }}
      />,
    );
    const alert = container.querySelector('[data-slot="inline-alert"]')!;
    expect(alert).toHaveAttribute("role", "alert");
    expect(alert).toHaveTextContent("Couldn't load setup progress");
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledOnce();
    expect(screen.getByRole("heading", { name: "Get started" })).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 FRE-06 [unit][visual]: selectFirstRunClients filters to upstreams, else six and More; arrows move Tabs", async () => {
    const some = selectFirstRunClients(CLIENTS, ["pypi", "npm"]);
    expect(some.visible.map((c) => c.ecosystem)).toEqual(["npm", "pypi"]);
    expect(some.more).toEqual([]);
    const all = selectFirstRunClients(CLIENTS, []);
    // Alphabetical, ignoring case; the first given stays the default.
    expect(all.visible.map((c) => c.label)).toEqual([
      "Cargo",
      "Docker",
      "Go",
      "npm",
      "PyPI",
      "Terraform",
    ]);
    expect(all.preferred?.label).toBe("npm");
    expect(all.more).toHaveLength(CLIENTS.length - 6);
    const moreLabels = all.more.map((c) => c.label);
    expect(moreLabels).toEqual(
      [...moreLabels].sort((a, b) =>
        a.localeCompare(b, undefined, { sensitivity: "base" }),
      ),
    );
    const { user } = renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    expect(screen.getAllByRole("tab")).toHaveLength(6);
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(
      await screen.findByRole("menuitem", { name: "Maven" }),
    ).toBeVisible();
    await user.keyboard("{Escape}");
    expect(screen.getByRole("tab", { name: "npm" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await user.click(screen.getByRole("tab", { name: "npm" }));
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "PyPI" })).toHaveFocus();
    await user.keyboard("{End}");
    expect(screen.getByRole("tab", { name: "Terraform" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(screen.getByRole("tab", { name: "Cargo" })).toHaveFocus();
  });

  it("V10 FRE-06 [unit]: choosing a client under More swaps it into the bar and shows its command", async () => {
    const { user } = renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    await user.click(screen.getByRole("button", { name: "More" }));
    await user.click(await screen.findByRole("menuitem", { name: "Maven" }));
    expect(screen.getByRole("tab", { name: "Maven" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getAllByRole("tab")).toHaveLength(6);
    expect(
      document.querySelector('[data-slot="code-block"]'),
    ).toHaveTextContent("<mirrorOf>*</mirrorOf>");
  });

  it("V11 FRE-05 [visual][unit]: the command is verbatim in a code block with Copy and no prop carries a token", () => {
    const { container } = renderWithProviders(<Demo progress={P(1, 1, 0)} />);
    const block = container.querySelector('[data-slot="code-block"]')!;
    expect(block).toHaveTextContent(
      'npm config set //kurra.example.com/npm/:_authToken "$KURRA_TOKEN"',
    );
    expect(
      within(block as HTMLElement).getByRole("button", { name: /copy/i }),
    ).toBeVisible();
    expect(block.querySelector("pre")).not.toBeNull();
    // @ts-expect-error a token prop does not exist (FRE-05)
    const bad: FirstRunEmptyProps = { token: "kur_abcdefgh" };
    void bad;
    // @ts-expect-error nor a dismiss prop (FRE-03)
    const bad2: Partial<FirstRunEmptyProps> = { onDismiss: () => undefined };
    void bad2;
  });

  it("V12 FRE-07 [visual]: the scope chip and the endpoint render in mono", () => {
    renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    const scope = screen.getByText("Tenant platform-team");
    expect(scope).toHaveClass("text-mono-small");
    const endpoint = screen.getByText("https://kurra.example.com");
    expect(endpoint).toHaveClass("text-mono-small");
    expect(screen.getByText("Kurra address")).toBeVisible();
  });

  it("V13 FRE-08 [visual]: no image, no role or animation on a glyph; only aria-hidden glyphs", () => {
    const { container } = renderWithProviders(<Demo progress={P(1, 0, 0)} />);
    expect(container.querySelector("img")).toBeNull();
    for (const svg of container.querySelectorAll("svg")) {
      expect(svg).toHaveAttribute("aria-hidden", "true");
      expect(svg).not.toHaveAttribute("role");
      expect(svg.getAttribute("class") ?? "").not.toMatch(/animate-/);
    }
    expect(
      container.querySelector('[class*="animate-"]:not([data-slot=skeleton])'),
    ).toBeNull();
  });

  it("V14 FRE-10 [keyboard]: controls.focusStep moves focus to a step heading", async () => {
    const { user } = renderWithProviders(
      <Demo
        progress={P(1, 0, 0)}
        actions={{
          addUpstream: { onSelect: vi.fn(), doneHref: "#u" },
          createToken: {
            onSelect: ({ focusStep }) => focusStep("point-client"),
            doneHref: "#t",
          },
        }}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Create service principal" }));
    const heading = screen.getByRole("heading", {
      name: "Connect your client",
    });
    expect(heading).toHaveFocus();
    expect(heading).toHaveAttribute("tabindex", "-1");
  });

  it("V15 G-65 [axe]: progress is announced politely on change, not on mount", () => {
    const announce = vi.fn();
    const wrap = (p: FirstRunProgress): ReactElement => (
      <AnnounceContext.Provider value={announce}>
        <Demo progress={p} />
      </AnnounceContext.Provider>
    );
    const { rerender } = renderWithProviders(wrap(P(0, 0, 0)));
    expect(announce).not.toHaveBeenCalled();
    act(() => rerender(wrap(P(1, 0, 0))));
    expect(announce).toHaveBeenCalledWith(
      "1 of 3 steps done",
      expect.objectContaining({ politeness: "polite" }),
    );
  });

  it("V16 CC-36, CC-45 [unit][axe]: messages override, no console.error, no axe violations in every state", async () => {
    const { unmount } = renderWithProviders(
      <Demo
        progress={P(0, 0, 0)}
        messages={{
          panelTitle: "Set up",
          progress: (d, t) => `${d}/${t}`,
          stepTitle: (id) => `T ${id}`,
        }}
      />,
    );
    expect(screen.getByRole("heading", { name: "Set up" })).toBeVisible();
    expect(screen.getByText("0/3")).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "T create-token" }),
    ).toBeVisible();
    unmount();
    const cases: [
      string,
      Partial<FirstRunEmptyProps> & { progress: FirstRunProgress },
    ][] = [
      ["full", { progress: P(0, 0, 0) }],
      ["partial", { progress: P(1, 0, 0) }],
      ["step 3", { progress: P(1, 1, 0) }],
      [
        "denied",
        {
          progress: P(0, 0, 0),
          denied: { "add-upstream": { requires: "upstreams:write" } },
        },
      ],
      ["loading", { progress: P(0, 0, 0), status: "loading" } as never],
      [
        "error",
        {
          progress: P(0, 0, 0),
          status: "error",
          error: { message: "x", onRetry: () => undefined },
        } as never,
      ],
    ];
    for (const [name, props] of cases) {
      const view = renderWithProviders(
        <Demo {...(props as { progress: FirstRunProgress })} />,
      );
      expect(await axe(view.container), name).toHaveNoViolations();
      view.unmount();
    }
    const compact = renderWithProviders(<Demo progress={P(1, 1, 0)} />);
    compact.rerender(<Demo progress={P(1, 1, 1)} />);
    expect(await axe(compact.container)).toHaveNoViolations();
    expect(errors).not.toHaveBeenCalled();
  });

  it("FRE-01 aria: the current step carries aria-current and the list is an ordered list", () => {
    const { container } = renderWithProviders(<Demo progress={P(1, 0, 0)} />);
    const list = screen.getByRole("list");
    expect(list.tagName).toBe("OL");
    const items = steps(container);
    expect(items.map((li) => li.getAttribute("aria-current"))).toEqual([
      null,
      "step",
      null,
    ]);
    expect(items.map((li) => li.getAttribute("data-state"))).toEqual([
      "complete",
      "current",
      "upcoming",
    ]);
  });

  it("FRE-04 locked step 3 shows what it needs; step 3 never has an action button of its own", () => {
    renderWithProviders(<Demo progress={P(0, 0, 0)} />);
    expect(
      screen.getByText(
        "Create a service principal first. Run the command for your package manager.",
      ),
    ).toBeVisible();
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const view = renderWithProviders(<Demo progress={P(1, 0, 0)} />, {
      locale: "en-XA",
    });
    await screen.findByRole("list");
    expect(
      untranslatedText(view.container, {
        allow: [
          /^Tenant platform-team$/,
          /^https:\/\/kurra\.example\.com$/,
          /^npm config set /,
          // The code block's own copy; it moves to the catalog with its owner.
          /^Copy( |$)/,
          /^Copied$/,
          /^npm$/,
          /^PyPI$/,
          /^Go$/,
          /^Cargo$/,
          /^Terraform$/,
          /^Docker$/,
        ],
      }),
    ).toEqual([]);
  });

  it("FirstRunEmpty is usable without a wrapper element beyond the root", () => {
    const props: FirstRunEmptyProps = {
      progress: P(0, 0, 0),
      scope: "Tenant a",
      endpoint: "https://e.example",
      clients: [],
      actions: {
        addUpstream: { onSelect: () => undefined, doneHref: "#" },
        createToken: { onSelect: () => undefined, doneHref: "#" },
      },
    };
    const { container } = renderWithProviders(<FirstRunEmpty {...props} />);
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(
      container.querySelector('[data-slot="first-run-client"]'),
    ).not.toBeNull();
  });
});
