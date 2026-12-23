import { test, expect, go, heading } from "./helpers.mjs";

const box = (page) => page.locator(".ai-input textarea");
const card = (page) => page.locator(".ai-approve");
const say = async (page, text) => { await box(page).fill(text); await box(page).press("Enter"); };
const state = async (page) => (await (await page.request.get("/api/apps")).json()).find((a) => a.name === "demo").state;

test.beforeEach(async ({ page }) => {
  await page.request.post("/api/apps/demo/start");
  await go(page, "#/assistant");
  await expect(heading(page)).toHaveText("Assistant");
});

test("an approval survives other pages and a reload, then runs", async ({ page }) => {
  await say(page, "stop demo");
  await expect(card(page)).toContainText("app_action");
  await go(page, "#/files");
  await expect(heading(page)).toHaveText("Files");
  await go(page, "#/assistant");
  await expect(card(page)).toBeVisible();
  await page.reload();
  await expect(card(page)).toBeVisible();
  expect(await state(page)).toBe("running");
  await card(page).getByRole("button", { name: "Approve" }).click();
  await expect(page.locator(".ai-log")).toContainText("Done.");
  await expect(card(page)).toHaveCount(0);
  expect(await state(page)).not.toBe("running");
});

test("a message instead of an approval declines it", async ({ page }) => {
  await say(page, "stop demo");
  await expect(card(page)).toBeVisible();
  await say(page, "never mind");
  await expect(page.locator(".ai-log")).toContainText("Fake reply.");
  await expect(card(page)).toHaveCount(0);
  expect(await state(page)).toBe("running");
});

test("a reply that comes in after leaving shows up on return", async ({ page }) => {
  let release;
  const gate = new Promise((ok) => { release = ok; });
  await page.route("**/api/ai/chat", async (r) => { await gate; await r.continue(); });
  await say(page, "hello");
  await go(page, "#/files");
  await expect(heading(page)).toHaveText("Files");
  await go(page, "#/assistant");
  await expect(page.locator(".ai-log")).toContainText("Thinking…");
  release();
  await expect(page.locator(".ai-log")).toContainText("Fake reply.");
  await expect(page.locator(".ai-log")).not.toContainText("Thinking…");
});
