import { test, expect, go, heading } from "./helpers.mjs";

test("a slow page doesn't draw over the page opened after it", async ({ page }) => {
  let release;
  const gate = new Promise((ok) => { release = ok; });
  await page.route("**/api/templates*", async (r) => { await gate; await r.continue(); });
  const asked = page.waitForRequest("**/api/templates*");
  await go(page, "#/store");
  await asked;
  await go(page, "#/settings");
  await expect(heading(page)).toHaveText("Settings");
  const answered = page.waitForResponse("**/api/templates*");
  release();
  await answered;
  await page.waitForTimeout(500); // time for the store to draw, if it still did
  await expect(heading(page)).toHaveText("Settings");
  await go(page, "#/store");
  await expect(heading(page)).toHaveText("App Store");
});

test("an unknown page says so", async ({ page }) => {
  await go(page, "#/nope");
  await expect(page.locator("#view .page-error")).toContainText("Not found");
});
