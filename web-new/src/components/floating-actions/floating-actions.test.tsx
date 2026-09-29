/* eslint-disable kurra/no-vh -- rule-tester fixtures contain the forbidden shapes */
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { RuleTester, type Rule } from "eslint";
import { screen, within } from "@testing-library/react";
import { afterAll, afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import {
  FIXED_BOTTOM_BAR_LIMIT,
  FIXED_SURFACES,
  FIXED_SURFACE_MECHANISM,
  STICKY_BUDGET_PERCENT,
} from "./index";
import { states } from "./floating-actions.states";

const root = resolve(__dirname, "../../..");
const pluginPath = resolve(root, "eslint-rules/index.js");
const plugin = (await import(/* @vite-ignore */ pluginPath)).default as {
  rules: Record<string, Rule.RuleModule>;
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

afterEach(() => vi.restoreAllMocks());

const allowed = states.find((s) => s.id === "allowed")!;

describe("floating-actions: constants", () => {
  it("V1 FAB-04 [unit] the three permitted surfaces, their mechanism and the budget equal the token", () => {
    expect(FIXED_SURFACES).toEqual(["bulk-bar", "form-footer", "toast-region"]);
    expect(FIXED_SURFACE_MECHANISM["toast-region"]).toBe("fixed");
    expect(FIXED_SURFACE_MECHANISM["bulk-bar"]).toBe("sticky");
    expect(FIXED_SURFACE_MECHANISM["form-footer"]).toBe("sticky");
    expect(FIXED_BOTTOM_BAR_LIMIT).toBe(1);
    const tokens = readFileSync(resolve(root, "src/styles/tokens.css"), "utf8");
    const cap = /--sticky-cap:\s*(\d+)/.exec(tokens);
    expect(cap).not.toBeNull();
    expect(STICKY_BUDGET_PERCENT).toBe(Number(cap![1]));
  });

  it("V1 FAB-04 [unit] every fixed surface has exactly one mechanism", () => {
    expect(Object.keys(FIXED_SURFACE_MECHANISM).sort()).toEqual(
      [...FIXED_SURFACES].sort(),
    );
  });
});

// The contract names `kurra/no-fixed-position`, `kurra/no-100vh`, `kurra/primary-in-header`. The repository ships
// `sticky-allowlist` and `no-vh` (same jobs); `primary-in-header` does not exist yet (the handoff notes).
tester.run(
  "FAB-01 V2 V3 no fixed position (sticky-allowlist)",
  plugin.rules["sticky-allowlist"]!,
  {
    valid: [
      {
        code: `const c = "sticky top-0";`,
        filename: "/repo/src/components/sticky-regions/sticky-regions.tsx",
      },
      {
        code: `const c = "fixed inset-0";`,
        filename: "/repo/src/components/dialog/dialog.tsx",
      },
      {
        code: `const c = "absolute right-4 bottom-4";`,
        filename: "/repo/src/components/card/card.states.tsx",
      },
    ],
    invalid: [
      {
        code: `const c = "fixed bottom-4 right-4 rounded-pill";`,
        filename: "/repo/src/components/card/card.tsx",
        errors: 1,
      },
      {
        code: `const c = "size-14 rounded-pill fixed";`,
        filename: "/repo/src/components/card/card.tsx",
        errors: 1,
      },
      {
        code: `const s = { css: "position: fixed; bottom: 16px" };`,
        filename: "/repo/src/components/card/card.tsx",
        errors: 1,
      },
      {
        code: `const c = "sticky bottom-0";`,
        filename: "/repo/src/screens/upstreams.tsx",
        errors: 1,
      },
    ],
  },
);

tester.run("FAB-05 V2 no 100vh (no-vh)", plugin.rules["no-vh"]!, {
  valid: [`const c = "h-[100dvh] max-h-[40svh] pb-safe";`],
  invalid: [
    { code: `const c = "h-[100vh]";`, errors: 1 },
    { code: `const c = "h-screen";`, errors: 1 },
    { code: `const c = "min-h-screen";`, errors: 1 },
  ],
});

describe("floating-actions: the allowed scene", () => {
  it("V3 FAB-01 FAB-02 [unit] the scene has no floating launcher: no fixed element, no help, chat, feedback or back-to-top control", () => {
    const { container } = renderWithProviders(<>{allowed.render()}</>);
    for (const el of container.querySelectorAll("*")) {
      expect(el.className.toString()).not.toMatch(/(^|\s)fixed(\s|$)/);
    }
    expect(
      screen.queryByRole("button", { name: /help|chat|feedback|top/i }),
    ).toBeNull();
  });

  it("FAB-03 [unit] the primary action is in the header, before the rows, not in the bar", () => {
    renderWithProviders(<>{allowed.render()}</>);
    const bar = screen.getByRole("region", { name: "Bulk actions" });
    const primary = screen.getByRole("button", { name: "Add upstream" });
    expect(bar.contains(primary)).toBe(false);
    expect(
      primary.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("FAB-06 [unit] the last row keeps a gap for the bar (DOM order: rows then the bar)", () => {
    renderWithProviders(<>{allowed.render()}</>);
    const bar = screen.getByRole("region", { name: "Bulk actions" });
    const last = screen.getByText("serde 1.0.210").parentElement!;
    expect(last.className).toMatch(/mb-12/);
    expect(
      last.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("G-31 [keyboard] Tab reaches the bar after the header primary and rows, in DOM order", async () => {
    const { user } = renderWithProviders(<>{allowed.render()}</>);
    await user.tab();
    expect(screen.getByRole("button", { name: "Add upstream" })).toHaveFocus();
    await user.tab();
    const bar = screen.getByRole("region", { name: "Bulk actions" });
    expect(
      within(bar).getByRole("button", { name: "Approve versions" }),
    ).toHaveFocus();
  });

  it("V4 CC-45 [unit] no console.error and no axe violations", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const { container } = renderWithProviders(<>{allowed.render()}</>);
    expect(await axe(container)).toHaveNoViolations();
    expect(error).not.toHaveBeenCalled();
  });
});
