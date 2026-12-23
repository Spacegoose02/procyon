import { test, expect } from "./helpers.mjs";

// The test server is already set up, so the page is told that it isn't.
test("the first-run screen needs the setup code", async ({ page }) => {
  await page.route("**/api/status", async (r) => {
    const res = await r.fetch();
    await r.fulfill({ response: res, json: { ...(await res.json()), needsSetup: true, setupCode: true, loggedIn: false } });
  });
  const sent = [];
  await page.route("**/api/setup", (r) => {
    sent.push(r.request().postDataJSON());
    return r.fulfill({ status: 403, json: { error: "wrong setup code" } });
  });
  await page.route("**/api/configbackup/restore", (r) => {
    sent.push(r.request().headers()["x-procyon-setup-code"]);
    return r.fulfill({ status: 403, json: { error: "wrong setup code for the restore" } });
  });
  await page.reload();
  const code = page.getByLabel("Setup code");
  await expect(code).toBeVisible();

  await page.locator("#auth-pass").fill("new-password");
  await page.locator("#auth-pass2").fill("new-password");
  await page.locator("#auth-btn").click(); // the empty code stops the form
  expect(sent).toEqual([]);
  await page.locator("#auth-restore button").click();
  await expect(page.locator("#auth-restore")).toContainText("Enter the setup code first");

  await code.fill("ABCD-2345");
  await page.locator("#auth-btn").click();
  await expect(page.locator("#auth-err")).toHaveText("wrong setup code");
  await page.locator("#auth-restore input").setInputFiles({ name: "backup.tar.gz", mimeType: "application/gzip", buffer: Buffer.from("x") });
  await expect(page.locator("#auth-restore")).toContainText("wrong setup code for the restore");
  expect(sent).toEqual([{ password: "new-password", setupCode: "ABCD-2345" }, "ABCD-2345"]);
});
