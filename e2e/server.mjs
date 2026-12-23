// Runs a freshly built Procyon for the browser tests: state in a temporary
// folder, a fake docker first on PATH and a fake Ollama, so nothing on this
// machine is used or changed.
import { spawn, execFileSync } from "node:child_process";
import { createServer } from "node:http";
import { mkdtempSync, mkdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { PASSWORD } from "./helpers.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const port = process.env.E2E_PORT;
const base = `http://127.0.0.1:${port}/api`;
const tmp = mkdtempSync(join(tmpdir(), "procyon-e2e-"));
const at = (...p) => join(tmp, ...p);
for (const d of ["data", "appdata", "docker", "home", "etc", "mnt"]) mkdirSync(at(d));

// The fake model asks to stop an app when told to ("stop demo"), to run a
// command as well with "stop demo twice", and otherwise just answers.
const ollama = createServer((req, res) => {
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", () => {
    const last = (JSON.parse(body || "{}").messages || []).at(-1) || {};
    const stop = last.role === "user" && /^stop (\S+)/.exec(last.content);
    const calls = stop && [{ function: { name: "app_action", arguments: { name: stop[1], action: "stop" } } }];
    if (stop && /twice$/.test(last.content)) calls.unshift({ function: { name: "terminal_run", arguments: { command: "echo hello" } } });
    const message = stop
      ? { role: "assistant", content: "", tool_calls: calls }
      : { role: "assistant", content: last.role === "tool" ? "Done." : "Fake reply." };
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ message, models: [] }));
  });
});
await new Promise((ok) => ollama.listen(0, "127.0.0.1", ok));

execFileSync("go", ["build", "-ldflags", "-X main.version=v0.0.0-e2e", "-o", at("procyon"), "./cmd/procyon"], { cwd: join(here, ".."), stdio: "inherit" });

let child;
const cleanup = () => { child?.kill("SIGKILL"); rmSync(tmp, { recursive: true, force: true }); };
process.on("exit", cleanup);
for (const s of ["SIGTERM", "SIGINT"]) process.on(s, () => process.exit(0));

const post = async (method, path, body, cookie = "") => {
  const r = await fetch(base + path, { method, body: JSON.stringify(body), headers: { "content-type": "application/json", "X-Procyon": "1", cookie } });
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${await r.text()}`);
  return r;
};

child = spawn(at("procyon"), ["serve"], {
  cwd: tmp, stdio: ["ignore", "ignore", "inherit"],
  env: {
    PATH: `${join(here, "fake")}:${process.env.PATH}`, HOME: at("home"), FAKE_DOCKER_STATE: at("docker"),
    PROCYON_LISTEN: `127.0.0.1:${port}`, PROCYON_DATA: at("data"), PROCYON_APPDATA: at("appdata"), PROCYON_ENV_FILE: at("etc", "procyon.env"),
    PROCYON_SMB_CONF: at("etc", "smb.conf"), PROCYON_SMB_INCLUDE: at("etc", "procyon.conf"), PROCYON_FSTAB: at("etc", "fstab"),
    PROCYON_SNAPRAID_CONF: at("etc", "snapraid.conf"), PROCYON_MOUNT_ROOT: at("mnt", "disks"), PROCYON_DISK_ROOT: at("mnt"),
    PROCYON_POOL_PATH: at("mnt", "user"), PROCYON_ARRAY_PATH: at("mnt", "user0"), PROCYON_NUT_DIR: at("etc", "nut"), PROCYON_VM_ETC: at("etc"),
    PROCYON_ISSUE_FILE: at("etc", "setup.issue"),
  },
});
child.on("exit", (code) => { console.error("procyon ended with", code); process.exit(1); });

for (let i = 0; ; i++) {
  try { if ((await fetch(base + "/status")).ok) break; } catch { if (i > 100) throw new Error("procyon didn't start"); }
  await new Promise((ok) => setTimeout(ok, 100));
}
const setupCode = execFileSync(at("procyon"), ["setup-code", "-data", at("data")]).toString().trim();
const cookie = (await post("POST", "/setup", { password: PASSWORD, setupCode })).headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
await post("POST", "/firstrun/done", {}, cookie);
await post("PUT", "/ai/settings", { provider: "ollama", ollamaUrl: `http://127.0.0.1:${ollama.address().port}`, ollamaModel: "fake" }, cookie);
await post("POST", "/apps", { name: "demo", title: "Demo", image: "example/demo:1" }, cookie);
console.log("ready");
