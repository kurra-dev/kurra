import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "./chromium";
import { readManifest, type ManifestState } from "./manifest";

export type Theme = "light" | "dark";
export type Interaction = "hover" | "focus" | "focus-visible" | "active";

/** Open the harness on one state and wait until fonts are loaded and it is painted. */
export async function openState(
  page: Page,
  {
    slug,
    stateId,
    theme = "light",
    width = 840,
    density = "comfortable",
    pointer = "fine",
  }: {
    slug: string;
    stateId: string;
    theme?: Theme;
    width?: number;
    density?: string;
    pointer?: string;
  },
) {
  await page.goto(
    `/?${new URLSearchParams({ c: slug, s: stateId, theme, w: String(width), density, pointer }).toString()}`,
  );
  await waitReady(page);
}

async function waitReady(page: Page) {
  await page.waitForFunction(() => window.__KURRA_READY__ === true, undefined, {
    timeout: 15_000,
  });
  await page.evaluate(async () => {
    await Promise.all(
      [...document.fonts].map((f) => f.load().catch(() => undefined)),
    );
    await document.fonts.ready;
  });
}

async function applyInteraction(page: Page, interaction: Interaction) {
  const target = page.locator("[data-visual-target]").first();
  await expect(
    target,
    "state declares an interaction but nothing has [data-visual-target]",
  ).toHaveCount(1);
  if (interaction === "hover") await target.hover();
  else if (interaction === "focus") await target.focus();
  else if (interaction === "focus-visible") {
    // Tab until the target is focused: only keyboard focus matches :focus-visible.
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 30; i++) {
      await page.keyboard.press("Tab");
      if (await target.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(target).toBeFocused();
  } else if (interaction === "active") {
    await target.hover();
    await page.mouse.down();
  }
}

/** axe in the real browser (contrast included), scoped to the state cell. Both themes run because every state does. */
export async function expectNoAxeViolations(
  page: Page,
  disableRules: string[] = [],
) {
  const results = await new AxeBuilder({ page })
    .include(".harness .state")
    .disableRules(disableRules)
    .analyze();
  const summary = results.violations
    .map(
      (v) =>
        `${v.id} (${v.impact}): ${v.help}\n    ${v.nodes.map((n) => n.target.join(" ")).join("\n    ")}`,
    )
    .join("\n");
  expect(results.violations, `axe violations:\n${summary}`).toEqual([]);
}

export type SuiteOptions = {
  /** Restrict to these state ids (debugging only). */
  states?: string[];
  /** Run axe on every state, both themes (default true). Turn a rule off only with a written reason. */
  axe?: boolean | { disableRules: string[] };
};

/**
 * The per-state suite of a component from its states file: every state x theme x width is rendered
 * (with its density, pointer and interaction) and scanned by axe.
 *
 *   import { visualSuite } from "../support/visual";
 *   visualSuite("button");
 */
export function visualSuite(slug: string, only: SuiteOptions = {}) {
  const states: ManifestState[] = (readManifest()[slug] ?? []).filter(
    (s) => s.visual && (!only?.states || only.states.includes(s.id)),
  );
  if (states.length === 0) {
    throw new Error(
      `No states for "${slug}" in .visual/manifest.json. Does src/components/${slug}/${slug}.states.tsx export \`states\`?`,
    );
  }
  test.describe(`${slug} visual`, () => {
    for (const state of states) {
      for (const theme of state.themes) {
        for (const width of state.widths) {
          const name = `${state.id} [${theme}, ${width}px]`;
          test(name, async ({ browser }, testInfo) => {
            const context = await browser.newContext({
              ...testInfo.project.use,
              ...(state.pointer === "coarse" ? COARSE_CONTEXT_OPTIONS : {}),
              viewport: { width: Math.max(width + 64, 480), height: 900 },
            });
            const page = await context.newPage();
            try {
              await openState(page, {
                slug,
                stateId: state.id,
                theme,
                width,
                density: state.density,
                pointer: state.pointer,
              });
              if (state.interaction)
                await applyInteraction(page, state.interaction);
              if (only.axe !== false) {
                await expectNoAxeViolations(page, [
                  ...(typeof only.axe === "object"
                    ? only.axe.disableRules
                    : []),
                  ...state.axeDisable,
                ]);
              }
              if (state.interaction === "active") await page.mouse.up();
            } finally {
              await context.close();
            }
          });
        }
      }
    }
  });
}
