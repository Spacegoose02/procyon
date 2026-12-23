import { test, expect, go } from "./helpers.mjs";

const app = (name) => ({ name, title: name, image: `example/${name}:1` });

test("a slow install doesn't hold up another one", async ({ page }) => {
  let slowDone = false;
  const slow = page.request.post("/api/apps", { data: app("slow") }).then((r) => { slowDone = true; return r; });
  const quick = await page.request.post("/api/apps", { data: app("quick") });
  expect(quick.ok(), await quick.text()).toBeTruthy();
  expect(slowDone, "the quick install waited for the slow one").toBe(false);
  expect((await slow).ok()).toBeTruthy();
  for (const name of ["slow", "quick"]) expect((await page.request.delete(`/api/apps/${name}`)).ok()).toBeTruthy();
});

test("installing from the form puts the app on the dashboard", async ({ page }) => {
  await go(page, "#/new");
  await page.locator("#view input").first().fill("fromform");
  await page.getByPlaceholder("jellyfin/jellyfin:latest").fill("example/fromform:1");
  await page.getByRole("button", { name: "Install", exact: true }).click();
  await expect(page.locator("#view .grid")).toContainText("fromform");
  expect((await page.request.delete("/api/apps/fromform")).ok()).toBeTruthy();
});
