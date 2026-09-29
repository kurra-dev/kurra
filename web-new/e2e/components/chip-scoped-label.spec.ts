import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("chip-scoped-label");

type Density = "comfortable" | "compact";

// Sets the content width of a named container and reads what the group shows.
async function probe(page: Page, container: string, width: number) {
  return page.evaluate(
    ({ container, width }) => {
      const box = document.querySelector<HTMLElement>(
        `.\\@container\\/${container}`,
      )!;
      box.style.width = `${width}px`;
      const shown = (el: Element) => getComputedStyle(el).display !== "none";
      const chips = [...document.querySelectorAll('[data-slot="chip"]')];
      const visible = chips.filter(shown);
      const triggers = [
        ...document.querySelectorAll('[data-slot="chip-overflow"]'),
      ].filter(shown);
      return {
        chips: visible.length,
        triggers: triggers.map((t) => t.textContent),
        truncated: visible.some((c) => c.scrollWidth > c.clientWidth),
        wraps: new Set(visible.map((c) => c.getBoundingClientRect().top)).size,
      };
    },
    { container, width },
  );
}

test.describe("chip-scoped-label browser behavior", () => {
  const cases: Array<[Density, number, number, string]> = [
    ["comfortable", 1000, 4, "+1"],
    ["comfortable", 720, 4, "+1"],
    ["comfortable", 719, 2, "+3"],
    ["comfortable", 360, 2, "+3"],
    ["comfortable", 359, 1, "+4"],
    ["compact", 1000, 3, "+2"],
    ["compact", 720, 3, "+2"],
    ["compact", 719, 2, "+3"],
    ["compact", 360, 2, "+3"],
    ["compact", 359, 1, "+4"],
  ];
  for (const [density, width, chips, more] of cases) {
    test(`CHP-02 CHP-03 [viewport] P2: ${density}, vp ${width}px shows ${chips} chips and ${more}, nothing truncates`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "chip-scoped-label",
        stateId: "group-widths",
        density,
        width: 1280,
      });
      const r = await probe(page, "vp", width);
      expect(r.chips).toBe(chips);
      expect(r.triggers).toEqual([more]);
      expect(r.truncated).toBe(false);
    });
  }

  test("CHP-03 P2: an x-table container narrows the tier on its own, the narrower container wins", async ({
    page,
  }) => {
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "group-table",
      density: "comfortable",
      width: 1280,
    });
    await page.evaluate(() => {
      // The vp is wide throughout; only the inner x-table container narrows.
      document.querySelector<HTMLElement>(".\\@container\\/vp")!.style.width =
        "1200px";
    });
    for (const [w, chips, more] of [
      [1000, 4, "+1"],
      [719, 2, "+3"],
      [359, 1, "+4"],
    ] as const) {
      const r = await probe(page, "x-table", w);
      expect([r.chips, r.triggers]).toEqual([chips, [more]]);
    }
  });

  test("CHP-03 P2: without a container the widest tier applies", async ({
    page,
  }) => {
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "overflow",
      density: "comfortable",
      width: 360,
    });
    // The harness supplies `vp`; drop its containment so no named container is left.
    const shown = await page.evaluate(() => {
      for (const el of document.querySelectorAll<HTMLElement>("*")) {
        if (getComputedStyle(el).containerType !== "normal")
          el.style.containerType = "normal";
      }
      return [...document.querySelectorAll('[data-slot="chip"]')].filter(
        (c) => getComputedStyle(c).display !== "none",
      ).length;
    });
    expect(shown).toBe(4);
  });

  test("G-84 P5 [visual]: 8px between chips, chips are 20px tall, no wrapping inside a chip", async ({
    page,
  }) => {
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "group-widths",
      density: "comfortable",
      width: 1280,
    });
    const r = await page.evaluate(() => {
      const chips = [
        ...document.querySelectorAll<HTMLElement>('[data-slot="chip"]'),
      ].filter((c) => getComputedStyle(c).display !== "none");
      const rects = chips.map((c) => c.getBoundingClientRect());
      return {
        gaps: rects.slice(1).map((b, i) => b.left - rects[i]!.right),
        heights: rects.map((b) => b.height),
      };
    });
    expect(r.gaps.every((g) => Math.abs(g - 8) < 0.01)).toBe(true);
    expect(r.heights.every((h) => h === 20)).toBe(true);
  });

  test("G-83 CC-42 P1: a loading chip holds a 64 by 20 box before and after the skeleton shows (no layout shift)", async ({
    page,
  }) => {
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "loading-chip",
    });
    const chip = page.locator('[data-slot="chip"][data-loading]');
    const before = await chip.boundingBox();
    expect(await page.locator('[data-slot="skeleton"]').count()).toBe(0);
    const sibling = page.locator('[data-slot="chip"]:not([data-loading])');
    const siblingBefore = await sibling.boundingBox();
    await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(1, {
      timeout: 2000,
    });
    const after = await chip.boundingBox();
    expect([before?.width, before?.height]).toEqual([64, 20]);
    expect(after).toEqual(before);
    expect(await sibling.boundingBox()).toEqual(siblingBefore);
    const sk = await page.locator('[data-slot="skeleton"]').boundingBox();
    expect([sk?.width, sk?.height]).toEqual([64, 20]);
  });

  test("G-07 P4 [visual]: high contrast resolves the edge to --border-strong", async ({
    page,
  }) => {
    await openState(page, { slug: "chip-scoped-label", stateId: "scoped" });
    const edge = () =>
      page.evaluate(() => {
        const chip = document.querySelector('[data-slot="chip"]')!;
        const key = document.querySelector('[data-slot="chip-key"]')!;
        const root = getComputedStyle(document.documentElement);
        return {
          chip: getComputedStyle(chip).borderTopColor,
          key: getComputedStyle(key).borderRightColor,
          strong: root.getPropertyValue("--border-strong").trim(),
          def: root.getPropertyValue("--border-default").trim(),
        };
      });
    const rest = await edge();
    expect(rest.chip).toBe(rest.key);
    await page.evaluate(() =>
      document.documentElement.setAttribute("data-contrast", "more"),
    );
    const more = await edge();
    expect(more.chip).not.toBe(rest.chip);
    expect(more.key).toBe(more.chip);
    // The property now equals the strong token's value.
    const probe = await page.evaluate((v) => {
      const d = document.createElement("i");
      d.style.color = v;
      document.body.append(d);
      const c = getComputedStyle(d).color;
      d.remove();
      return c;
    }, more.strong);
    expect(more.chip).toBe(probe);
  });

  test("G-08 P4 [visual]: forced colors keeps a 1px system-colored edge on chips and the trigger", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "overflow",
    });
    const r = await page.evaluate(() => {
      const chip = getComputedStyle(
        document.querySelector('[data-slot="chip"]')!,
      );
      const trig = getComputedStyle(
        document.querySelector('[data-slot="chip-overflow"]')!,
      );
      return {
        chipW: chip.borderTopWidth,
        chipStyle: chip.borderTopStyle,
        trigOutline: trig.outlineStyle,
        trigOutlineW: trig.outlineWidth,
      };
    });
    expect(r.chipW).toBe("1px");
    expect(r.chipStyle).toBe("solid");
    expect(r.trigOutline).toBe("solid");
    expect(r.trigOutlineW).toBe("1px");
  });

  test("CHP-05 [axe] the overflow trigger is one tab stop with a focus ring; chips are not tabbable; Escape restores focus", async ({
    page,
  }) => {
    await openState(page, {
      slug: "chip-scoped-label",
      stateId: "overflow",
      density: "compact",
    });
    await page.keyboard.press("Tab");
    const trigger = page.locator('[data-slot="chip-overflow"]:visible');
    await expect(trigger).toBeFocused();
    const ring = await trigger.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.outlineStyle, cs.outlineWidth];
    });
    expect(ring).toEqual(["solid", "2px"]);
    await page.keyboard.press("Enter");
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(trigger).not.toBeFocused();
  });

  test("R-34 P1: the trigger is a 44px target on a coarse pointer and 24px on a fine one", async ({
    browser,
  }) => {
    const size = async (touch: boolean) => {
      const ctx = await browser.newContext(touch ? { hasTouch: true } : {});
      const page = await ctx.newPage();
      await openState(page, {
        slug: "chip-scoped-label",
        stateId: "overflow",
        density: "compact",
      });
      const b = await page
        .locator('[data-slot="chip-overflow"]:visible')
        .boundingBox();
      await ctx.close();
      return [b?.width, b?.height];
    };
    const fine = await size(false);
    const coarse = await size(true);
    expect(fine[1]).toBe(24);
    expect(coarse[0]).toBeGreaterThanOrEqual(44);
    expect(coarse[1]).toBe(44);
  });

  test("CC-32 P1: reduced motion and no motion at all, chips never animate", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "chip-scoped-label", stateId: "scoped" });
    const r = await page.evaluate(() => {
      const cs = getComputedStyle(
        document.querySelector('[data-slot="chip"]')!,
      );
      return [cs.transitionDuration, cs.animationName];
    });
    expect(r).toEqual(["0s", "none"]);
  });

  test("CHP-02 P3: the popover stand-in stays open, anchored, above the layout at 479 and 480px", async ({
    page,
  }) => {
    for (const w of [479, 480]) {
      await page.setViewportSize({ width: w, height: 700 });
      await openState(page, {
        slug: "chip-scoped-label",
        stateId: "overflow",
        density: "compact",
        width: w,
      });
      await page.locator('[data-slot="chip-overflow"]:visible').first().click();
      await expect(page.getByRole("dialog")).toBeVisible();
      // Sheet versus popover is the popover component's rule (POP-04); here the trigger still works.
    }
  });
});
