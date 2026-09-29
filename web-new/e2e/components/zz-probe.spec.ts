import { test } from "@playwright/test";
import { openState } from "../support/visual";
test("probe", async ({ page }) => {
  await openState(page, { slug: "secret-input", stateId: "permission-locked-replace" });
  const r = await page.evaluate(() => {
    const root = document.querySelector("[data-slot=secret-input]")!;
    const out: unknown[] = [];
    const walk = (el: Element, d: number) => {
      const b = el.getBoundingClientRect();
      out.push(`${" ".repeat(d)}${el.tagName} ${el.getAttribute("data-slot") ?? ""} ${Math.round(b.x)},${Math.round(b.y)} ${Math.round(b.width)}x${Math.round(b.height)} ${getComputedStyle(el).display}`);
      for (const c of el.children) walk(c, d + 1);
    };
    walk(root.parentElement!, 0);
    return out;
  });
  console.log(r.join("\n"));
});
