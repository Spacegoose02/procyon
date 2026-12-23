import { test, expect, go } from "./helpers.mjs";

// The disks are made up: the pool's API answers are stubbed, and no request
// to change it reaches the server.
const TB = 1e12;
const member = (role, index, device, size) => ({
  uuid: `uuid-${role}${index}`, role, index, name: (role === "data" ? "disk" : "parity") + index, path: `/mnt/${role === "data" ? "disk" : "parity"}${index}`,
  device, disk: device.slice(0, 3), size, missing: !device, mounted: !!device, usage: device ? { size, used: size / 2, avail: size / 2 } : undefined,
});
const pool = () => ({
  path: "/mnt/user", arrayPath: "/mnt/user0", mounted: true, mergerfs: true, snapraid: true, rsync: true,
  data: [member("data", 1, "sdb1", 8 * TB), member("data", 2, "", 8 * TB)], parity: [member("parity", 1, "sdd1", 10 * TB)],
  policies: { pfrd: "Spread out" }, settings: { createPolicy: "pfrd", minFreeGB: 20, syncHour: 3, scrubDay: 0, scrubPercent: 8, deleteThreshold: 500 },
  candidates: [{ name: "sdf1", size: 4 * TB, fstype: "xfs", mounts: [] }, { name: "sde1", size: 8 * TB, fstype: "xfs", mounts: [] }],
  unformatted: [], busy: [], syncedAt: "2026-01-02T03:00:00Z",
});

async function stub(page, state) {
  const sent = [];
  await page.route("**/api/storage/pool", (r) => r.fulfill({ json: state.pool }));
  await page.route("**/api/storage/rebuild**", async (r) => {
    sent.push([new URL(r.request().url()).pathname, r.request().postDataJSON()]);
    if (state.after) state.pool = state.after;
    await r.fulfill({ json: { ok: true } });
  });
  return sent;
}

test("a missing disk is rebuilt onto one that fits", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 }); // the buttons were cut off on phones
  const running = pool();
  running.data[1] = member("data", 2, "sde1", 8 * TB);
  running.rebuild = { disk: "disk2", role: "data", started: new Date().toISOString(), readOnly: true };
  running.job = { kind: "rebuild", disk: "disk2", started: new Date().toISOString(), percent: 42, eta: "3:12" };
  const sent = await stub(page, { pool: pool(), after: running });
  await go(page, "#/storage/pool");
  await expect(page.locator("#view")).toContainText("disk2 is missing");
  const button = page.getByRole("button", { name: "Rebuild" });
  await button.scrollIntoViewIfNeeded();
  await expect(button).toBeInViewport({ ratio: 1 });
  await button.click();
  await expect(page.locator("dialog option[value=sdf1]")).toHaveAttribute("disabled", ""); // too small
  await page.getByRole("button", { name: "Start rebuild" }).click();
  await expect(page.locator("#view")).toContainText("42%");
  expect(sent).toEqual([["/api/storage/rebuild", { disk: "disk2", partition: "sde1", readOnly: true }]]);
  await expect(page.getByRole("button", { name: "Sync now" })).toBeDisabled();
});

test("a partial rebuild is only accepted after a confirmation", async ({ page }) => {
  const partial = pool();
  partial.data[1] = member("data", 2, "sde1", 8 * TB);
  partial.rebuild = { disk: "disk2", role: "data", started: "2026-01-02T04:00:00Z", last: { kind: "rebuild", ok: false, lost: 1, summary: "9 recovered, 1 couldn't be.", output: "a.mkv" } };
  const sent = await stub(page, { pool: partial });
  await go(page, "#/storage/pool");
  const keep = page.getByRole("button", { name: "Keep what was recovered" });
  page.once("dialog", (d) => d.dismiss());
  await keep.click();
  expect(sent).toEqual([]);
  page.once("dialog", (d) => d.accept());
  await keep.click();
  await expect.poll(() => sent.map((s) => s[0])).toEqual(["/api/storage/rebuild/accept"]);
});
