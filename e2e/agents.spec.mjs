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

test("a start and stop token gets only those actions", async ({ page }) => {
  await go(page, "#/settings");
  const box = page.locator("#agents");
  await box.getByLabel("Name").fill("e2e controller");
  await box.getByLabel("Access").selectOption("control");
  await expect(box).toContainText("start, stop and restart apps and VMs");
  await box.getByRole("button", { name: "Create token" }).click();
  const secret = await box.locator(".mcp-new pre").first().textContent();
  await expect(box.locator(".mcp-row")).toContainText("start and stop");

  const call = async (method, params) => (await (await page.request.post("/api/mcp", {
    headers: { Authorization: "Bearer " + secret }, data: { jsonrpc: "2.0", id: 1, method, params } })).json()).result;
  const { tools } = await call("tools/list");
  expect(tools.find((t) => t.name === "app_action").inputSchema.properties.action.enum).toEqual(["start", "stop", "restart"]);
  expect(tools.filter((t) => !t.annotations.readOnlyHint).map((t) => t.name).sort()).toEqual(["app_action", "vms_action"]);
  const act = async (name, args) => (await call("tools/call", { name, arguments: args })).content[0].text;
  expect(await act("app_action", { name: "no-such-app", action: "update" })).toContain("only use app_action with these actions");
  expect(await act("remove_app", { name: "no-such-app" })).toContain("can only start, stop and restart");

  page.once("dialog", (d) => d.accept());
  await box.getByRole("button", { name: "Revoke e2e controller" }).click();
  await expect(box).toContainText("No access tokens yet");
});
