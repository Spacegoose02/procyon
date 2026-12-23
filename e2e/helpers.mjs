import { test as base, expect } from "playwright/test";

export const PASSWORD = "e2e-test-password";
export { expect };

// Every test gets a signed-in page, and fails on an uncaught JavaScript error.
export const test = base.extend({
  page: async ({ page }, use) => {
    const errors = [];
    page.on("pageerror", (e) => errors.push(`${page.url()}: ${e.message}`));
    const r = await page.request.post("/api/login", { data: { username: "root", password: PASSWORD } });
    expect(r.ok(), await r.text()).toBeTruthy();
    // Third-party files (screenshots, widgets) aren't part of these tests.
    await page.route((u) => u.hostname !== "127.0.0.1", (r) => r.abort());
    await page.goto("/");
    await expect(page.locator("#view h2").first()).toBeVisible();
    await use(page);
    expect(errors, "JavaScript errors").toEqual([]);
  },
});

// go opens a page by its hash, like clicking a menu entry.
export const go = (page, hash) => page.evaluate((h) => { location.hash = h; }, hash);
export const heading = (page) => page.locator("#view h2").first();
