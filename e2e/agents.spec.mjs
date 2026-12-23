import { test, expect, go } from "./helpers.mjs";

test("an access token connects an agent until it is revoked", async ({ page }) => {
  await go(page, "#/settings");
  const box = page.locator("#agents");
  await expect(box).toContainText("No access tokens yet");
  await box.getByLabel("Name").fill("e2e agent");
  await box.getByRole("button", { name: "Create token" }).click();
  const secret = await box.locator(".mcp-new pre").first().textContent();
  expect(secret).toMatch(/^procyon_[0-9a-f]{64}$/);

  const call = (method, params) => page.request.post("/api/mcp", {
    headers: { Authorization: "Bearer " + secret }, data: { jsonrpc: "2.0", id: 1, method, params } });
  const { result } = await (await call("tools/list")).json();
  expect(result.tools.map((t) => t.name)).toContain("list_apps");
  expect(result.tools.map((t) => t.name)).not.toContain("remove_app");
  const denied = await (await call("tools/call", { name: "remove_app", arguments: { name: "x" } })).json();
  expect(denied.result.isError).toBe(true);
  expect(denied.result.content[0].text).toContain("read-only");

  await expect(box.locator(".mcp-row")).toContainText("read-only");
  page.once("dialog", (d) => d.accept());
  await box.getByRole("button", { name: "Revoke e2e agent" }).click();
  await expect(box).toContainText("No access tokens yet");
  expect((await call("tools/list")).status()).toBe(401);
});
