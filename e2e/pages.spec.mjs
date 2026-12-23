import { test, expect, go } from "./helpers.mjs";

for (const [name, viewport] of [["desktop", { width: 1360, height: 860 }], ["phone", { width: 390, height: 844 }]]) {
  test.describe(name, () => {
    test.use({ viewport });
    test("every page loads and fits the screen", async ({ page }) => {
      test.setTimeout(120_000);
      const menu = await page.locator("[data-nav]").evaluateAll((l) => l.map((a) => a.getAttribute("href")));
      expect(menu.length).toBeGreaterThan(15);
      // All modules loaded: each page the server knows is in the menu.
      for (const hash of new Set([...menu, "#/new", "#/edit/demo", "#/ai-log"])) {
        await test.step(hash, async () => {
          await go(page, hash);
          await expect(page.locator("#view")).not.toHaveText("Loading…");
          await expect(page.locator("#view")).toHaveCount(1);
          await expect(page.locator("#view h2, #view .page-error").first()).toBeVisible();
          await page.waitForLoadState("networkidle").catch(() => {}); // logs and terminal keep a stream open
          await expect(page.locator("#view .page-error"), `${hash} failed to load`).toHaveCount(0);
          const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
          expect(wide, `${hash} scrolls sideways`).toBeLessThanOrEqual(0);
        });
      }
    });
  });
}
