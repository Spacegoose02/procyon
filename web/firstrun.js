// Welcome wizard: shown once on a new server, right after the admin password
// is set. Steps: about this server (name, timezone), network check, storage,
// AI assistant, starter apps. Every step can be skipped, and so can the whole
// wizard. Settings has a button to run it again.
(() => {
  const P = window.Procyon;
  const STEPS = ["Server", "Network", "Storage", "Assistant", "Apps", "Done"];

  // Open the wizard after login while it is pending. replaceState doesn't fire
  // hashchange, so the shell routes once, straight to the wizard.
  P.onLogin.push(async () => {
    const info = await P.api("GET", "/firstrun");
    if (info.pending && !location.hash.startsWith("#/welcome")) history.replaceState(null, "", "#/welcome");
  });

  // The wizard hides the sidebar; leaving it brings the sidebar back.
  window.addEventListener("hashchange", () => {
    if (!location.hash.startsWith("#/welcome")) document.body.classList.remove("wizard-mode");
  });

  const timezones = () => {
    try { return Intl.supportedValuesOf("timeZone"); } catch (_) { return []; }
  };
  const browserTZ = () => {
    try { const z = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; return z === "UTC" ? "Etc/UTC" : z; } catch (_) { return ""; }
  };

  P.pages.welcome = async (view) => {
    const { h, api, toast, fmtBytes } = P;
    document.body.classList.add("wizard-mode");
    const info = await api("GET", "/firstrun");
    const has = (mod) => (P.state.status.modules || []).includes(mod + ".js");

    // Everything the user picks, applied as they go.
    const pick = { hostname: info.hostname, timezone: info.timezone, appDataRoot: info.appDataRoot, openStorage: false, apps: new Set() };
    let step = 0;

    const body = h("div", { class: "wiz-body" });
    const dots = h("ol", { class: "wiz-steps" });
    const err = h("p", { class: "err" });
    const back = h("button", { class: "btn", type: "button", onclick: () => go(step - 1) }, "Back");
    const next = h("button", { class: "btn primary", type: "button" }, "Next");
    const skipAll = h("button", { class: "link", type: "button", onclick: async () => {
      if (!confirm("Skip the welcome wizard? You can run it again from Settings.")) return;
      await finish(true);
    } }, "Skip setup");

    const row = (label, el, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, el, hint ? h("div", { class: "hint" }, hint) : null));
    const choice = (name, val, label, desc, checked, onchange) => h("label", { class: "wiz-choice" },
      h("input", { type: "radio", name, value: val, checked, onchange }), h("div", {}, h("b", {}, label), desc ? h("div", { class: "hint" }, desc) : null));

    // ---- steps: each returns { node, save } where save() applies the step ----
    const steps = [
      // 1. About this server
      () => {
        const name = h("input", { value: pick.hostname, autocapitalize: "off", spellcheck: "false", maxlength: 63, oninput: (e) => (pick.hostname = e.target.value.trim()) });
        const list = timezones();
        const guess = browserTZ();
        if (pick.timezone && !list.includes(pick.timezone)) list.unshift(pick.timezone);
        const tz = list.length
          ? h("select", { onchange: (e) => (pick.timezone = e.target.value) }, list.map((z) => h("option", { value: z, selected: z === pick.timezone }, z.replaceAll("_", " "))))
          : h("input", { value: pick.timezone, placeholder: "Europe/London", oninput: (e) => (pick.timezone = e.target.value.trim()) });
        const useGuess = guess && guess !== pick.timezone
          ? h("button", { class: "link", type: "button", style: "justify-self:start", onclick: () => { pick.timezone = tz.value = guess; useGuess.remove(); } }, `Use this device's timezone (${guess.replaceAll("_", " ")})`) : null;
        return {
          node: h("div", { class: "multi" },
            h("div", { class: "wiz-hello" }, P.pipFor ? P.pipFor("wave", { size: 76 }) : null, h("div", {},
              h("h2", {}, "Welcome to Procyon"),
              P.pipFor && P.pipFor("wave") ? h("p", { class: "hint", style: "margin:0" }, `I'm ${P.mascotName()}, the raccoon who keeps an eye on this server. Let's set it up together.`) : null)),
            h("p", { class: "muted" }, "A few quick choices and your server is ready. Every step is optional, and you can change all of it later in Settings."),
            row("Server name", name, "How the server shows up on your network, for example tower or nas. Letters, digits and hyphens."),
            row("Timezone", h("div", { class: "multi" }, tz, useGuess), "Used for the server's clock, schedules, and as TZ for new apps.")),
          save: async () => {
            const r = await api("PUT", "/firstrun/system", { hostname: pick.hostname, timezone: pick.timezone });
            P.state.status.hostname = r.hostname; document.getElementById("host").textContent = r.hostname;
          },
        };
      },
      // 2. Network check
      () => {
        const box = h("div", { class: "multi" }, h("p", { class: "muted" }, "Checking the network…"));
        const run = async () => {
          box.replaceChildren(h("p", { class: "muted" }, "Checking the network…"));
          try {
            const n = await api("GET", "/firstrun/network");
            const dhcp = n.interfaces.some((i) => i.method === "dhcp");
            box.replaceChildren(...[
              n.interfaces.length ? h("div", { class: "wiz-list" }, n.interfaces.map((i) => h("div", { class: "wiz-item" },
                h("div", {}, h("b", {}, i.addresses.map((a) => a.split("/")[0]).join(", ")), h("div", { class: "hint" }, [i.name, i.mac].filter(Boolean).join(" · "))),
                h("span", { class: "pill" }, i.method === "dhcp" ? "DHCP" : i.method === "static" ? "Static" : "Address"))))
                : h("p", { class: "err" }, "No network address found. Check the cable or Wi-Fi."),
              n.gateway ? h("p", { class: "hint" }, "Router (gateway): " + n.gateway) : h("p", { class: "err" }, "No default route: the server can't reach the internet."),
              h("div", { class: "wiz-list" }, n.checks.map((c) => h("div", { class: "wiz-item" },
                h("div", {}, h("b", {}, c.name), c.error ? h("div", { class: "hint" }, c.error) : null),
                h("span", { class: "pill " + (c.ok ? "running" : "exited") }, c.ok ? "OK" : "Failed")))),
              dhcp ? h("p", { class: "hint" }, "This address comes from your router (DHCP) and can change. Reserve it in your router's DHCP settings so bookmarks and apps keep working.") : null,
              h("p", { class: "hint" }, "Open Procyon from any device on your network at ", h("b", {}, `${location.protocol}//${location.host}`), "."),
              h("div", { class: "foot", style: "justify-content:flex-start" }, h("button", { class: "btn sm", type: "button", onclick: run }, "Check again"))].filter(Boolean));
          } catch (e) { box.replaceChildren(h("p", { class: "err" }, e.message)); }
        };
        run();
        return { node: h("div", { class: "multi" }, h("h2", {}, "Network"), box), save: async () => {} };
      },
      // 3. Storage
      () => {
        const disks = h("div", { class: "wiz-list" }, h("p", { class: "muted" }, "Looking for disks…"));
        const folder = h("input", { value: pick.appDataRoot, oninput: (e) => (pick.appDataRoot = e.target.value.trim()) });
        const poolOpt = h("div", { class: "hidden" });
        const opts = h("div", { class: "multi" },
          choice("wiz-storage", "system", "Use the system disk for now",
            "Apps keep their data on the disk Debian is installed on. You can add disks and build a pool later.", !pick.openStorage, () => (pick.openStorage = false)),
          poolOpt,
          has("storage") ? choice("wiz-storage", "disks", "Set up my data disks next",
            "After this wizard, open Storage to format disks, pool them and add parity, Unraid style.", pick.openStorage, () => (pick.openStorage = true)) : null);
        if (has("storage")) {
          api("GET", "/storage/disks").then((ov) => {
            const list = ov.disks || [];
            disks.replaceChildren(...(list.length ? list.map((d) => h("div", { class: "wiz-item" },
              h("div", {}, h("b", {}, [d.model || d.name, fmtBytes(d.size)].join(" · ")), h("div", { class: "hint" }, [d.path, (d.kind || "").toUpperCase(), d.busy].filter(Boolean).join(" · "))),
              h("span", { class: "pill" + (d.system ? " running" : "") }, d.system ? "System disk" : (d.partitions || []).some((p) => p.pool) ? "In pool" : "Data disk")))
              : [h("p", { class: "muted" }, "No disks found.")]));
          }).catch((e) => disks.replaceChildren(h("p", { class: "hint" }, "Couldn't list disks: " + e.message)));
          api("GET", "/storage/pool").then((p) => {
            if (!p.mounted || !p.path) return;
            const dir = p.path.replace(/\/$/, "") + "/appdata";
            poolOpt.replaceWith(choice("wiz-storage", "pool", "Keep app data on the pool", `Use ${dir} on your merged pool of disks.`, false,
              () => { pick.openStorage = false; pick.appDataRoot = folder.value = dir; }));
          }).catch(() => {});
        } else disks.replaceChildren();
        return {
          node: h("div", { class: "multi" }, h("h2", {}, "Storage"),
            h("p", { class: "muted" }, "Where your apps keep their settings and data."),
            disks, opts, row("App data folder", folder, "New apps get a folder here, such as " + (pick.appDataRoot || "/srv/appdata") + "/jellyfin.")),
          save: async () => { await api("PUT", "/firstrun/system", { appDataRoot: pick.appDataRoot }); P.state.templates = null; },
        };
      },
      // 4. AI assistant
      () => {
        if (!has("ai")) return { node: h("div", {}, h("h2", {}, "Assistant"), h("p", { class: "muted" }, "The assistant isn't part of this build.")), save: async () => {} };
        const s = { provider: "", ollamaUrl: "", anthropicKey: "" };
        const url = h("input", { placeholder: "http://127.0.0.1:11434", oninput: (e) => (s.ollamaUrl = e.target.value.trim()) });
        const key = h("input", { type: "password", autocomplete: "off", placeholder: "sk-ant-…", oninput: (e) => (s.anthropicKey = e.target.value.trim()) });
        const result = h("div", { class: "hint" });
        const ollamaBox = h("div", { class: "multi hidden" }, row("Ollama URL", url, "Install Ollama from the App Store later if it isn't running yet. Pick a model in Settings once it is."));
        const claudeBox = h("div", { class: "multi hidden" }, row("API key", key,
          h("span", {}, "Create one at ", h("a", { href: "https://console.anthropic.com/settings/keys", target: "_blank", rel: "noopener" }, "console.anthropic.com"), ". Chats are sent to Anthropic.")));
        const show = () => { ollamaBox.classList.toggle("hidden", s.provider !== "ollama"); claudeBox.classList.toggle("hidden", s.provider !== "anthropic"); result.textContent = ""; };
        api("GET", "/ai/settings").then((cur) => {
          s.provider = cur.provider || ""; s.ollamaUrl = cur.ollamaUrl || ""; s.ollamaModel = cur.ollamaModel || ""; s.anthropicModel = cur.anthropicModel || ""; s.ollamaContext = cur.ollamaContext || 0;
          url.value = s.ollamaUrl; if (cur.hasKey) key.placeholder = "Saved. Leave blank to keep it.";
          body.querySelectorAll('input[name="wiz-ai"]').forEach((r) => (r.checked = r.value === s.provider));
          show();
        }).catch(() => {});
        const test = h("button", { class: "btn sm", type: "button", onclick: async () => {
          result.className = "hint"; result.textContent = "Testing…";
          try { const r = await api("POST", "/ai/test", s); result.textContent = `Connected in ${r.seconds}s: “${r.reply}”`; }
          catch (e) { result.className = "err"; result.textContent = e.message; }
        } }, "Test connection");
        return {
          node: h("div", { class: "multi" }, h("h2", {}, "AI assistant"),
            h("p", { class: "muted" }, "The assistant can install apps, read logs and explain problems for you. Every change it makes asks you first."),
            choice("wiz-ai", "", "Not now", "Turn it on later in Settings.", true, () => { s.provider = ""; show(); }),
            choice("wiz-ai", "ollama", "Local model (Ollama)", "Runs privately on this server. Needs a decent CPU or a GPU.", false, () => { s.provider = "ollama"; if (!s.ollamaUrl) s.ollamaUrl = url.value = "http://127.0.0.1:11434"; show(); }),
            choice("wiz-ai", "anthropic", "Claude", "Uses your Anthropic API key. Works on any hardware.", false, () => { s.provider = "anthropic"; show(); }),
            ollamaBox, claudeBox, h("div", { class: "foot", style: "justify-content:flex-start" }, test), result),
          save: async () => { if (s.provider || s.anthropicKey) await api("PUT", "/ai/settings", s); },
        };
      },
      // 5. Starter apps
      () => {
        const grid = h("div", { class: "wiz-apps" }, h("p", { class: "muted" }, "Loading the app store…"));
        const count = h("span", { class: "muted" });
        const upd = () => (count.textContent = pick.apps.size ? `${pick.apps.size} selected` : "");
        api("GET", "/templates").then((r) => {
          P.state.templates = r.templates; P.state.sources = r.sources;
          let list = r.templates.filter((t) => t.source === "Procyon Community");
          if (!list.length) list = r.templates.filter((t) => t.featured).slice(0, 24);
          grid.replaceChildren(...(list.length ? list.map((t) => h("label", { class: "wiz-app" },
            h("input", { type: "checkbox", checked: pick.apps.has(t.id), onchange: (e) => { e.target.checked ? pick.apps.add(t.id) : pick.apps.delete(t.id); upd(); } }),
            P.icon(t.icon), h("div", {}, h("b", {}, t.title || t.name), h("div", { class: "hint clamp" }, t.description || t.category || ""))))
            : [h("p", { class: "muted" }, "The App Store couldn't be loaded. You can install apps from it later.")]));
          upd();
        }).catch((e) => grid.replaceChildren(h("p", { class: "err" }, e.message)));
        return {
          node: h("div", { class: "multi" }, h("h2", {}, "Starter apps"),
            h("p", { class: "muted" }, "Pick a few apps to install with their default settings. You can change them afterwards, and the App Store has hundreds more."),
            count, grid),
          save: async () => {},
        };
      },
      // 6. Done: install the picked apps, then finish.
      () => {
        const log = h("div", { class: "wiz-list" });
        const picked = [...pick.apps].map((id) => (P.state.templates || []).find((t) => t.id === id)).filter(Boolean);
        const lead = h("p", { class: "muted" }, picked.length ? "Installing your apps. This can take a few minutes while images download." : "Your server is ready.");
        const node = h("div", { class: "multi" }, h("div", { class: "wiz-hello" }, P.pipFor ? P.pipFor("party", { size: 76 }) : null, h("h2", {}, "All set")), lead, log,
          pick.openStorage ? h("p", { class: "hint" }, "Next you'll go to Storage to set up your disks.") : null);
        const rows = picked.map((t) => {
          const pill = h("span", { class: "pill" }, "Waiting");
          const name = h("div", {}, h("b", {}, t.title || t.name));
          log.append(h("div", { class: "wiz-item" }, name, pill));
          return { t, pill, name };
        });
        const cheer = () => P.celebrate && P.celebrate("Your server is ready!", `${P.mascotName ? P.mascotName() : "Baxter"} will keep an eye on it from the dashboard.`);
        (async () => {
          if (!rows.length) { next.disabled = false; return cheer(); } // nothing to install
          next.disabled = back.disabled = true;
          let failed = 0;
          for (const { t, pill, name } of rows) {
            pill.className = "pill created"; pill.textContent = "Installing…";
            try {
              await api("POST", "/apps", installBody(t));
              pill.className = "pill running"; pill.textContent = "Installed";
            } catch (e) {
              failed++;
              pill.className = "pill exited"; pill.textContent = "Failed"; pill.title = e.message;
              name.append(h("div", { class: "hint err" }, e.message.length > 240 ? e.message.slice(0, 240) + "…" : e.message));
            }
          }
          lead.textContent = failed ? `${failed} of ${rows.length} app(s) couldn't be installed. Try them again from the App Store, where you can change their settings first.`
            : "Your apps are installed and running.";
          next.disabled = back.disabled = false;
          if (!failed) cheer();
        })();
        return { node, save: async () => {} };
      },
    ];

    // A template becomes an app the same way the install form sends it.
    function installBody(t) {
      const b = structuredClone(t);
      for (const k of ["source", "id", "category", "project", "featured", "license", "state", "status", "containers"]) delete b[k];
      if (!b.compose) {
        b.ports = (b.ports || []).filter((p) => p.container);
        b.volumes = (b.volumes || []).filter((v) => v.host && v.container);
        b.env = (b.env || []).filter((e) => e.key);
        b.devices = (b.devices || []).filter(Boolean);
      }
      return b;
    }

    async function finish(skipped) {
      await api("POST", "/firstrun/done", { skipped });
      document.body.classList.remove("wizard-mode");
      location.hash = !skipped && pick.openStorage ? "#/storage" : "#/";
    }

    let cur;
    function go(i) {
      err.textContent = "";
      step = Math.max(0, Math.min(STEPS.length - 1, i));
      dots.replaceChildren(...STEPS.map((s, j) => h("li", { class: j === step ? "on" : j < step ? "done" : "" }, h("span", {}, s))));
      cur = steps[step]();
      body.replaceChildren(cur.node);
      back.classList.toggle("hidden", step === 0 || step === STEPS.length - 1);
      skipAll.classList.toggle("hidden", step === STEPS.length - 1);
      next.textContent = step === STEPS.length - 1 ? "Go to dashboard" : step === STEPS.length - 2 && pick.apps.size ? "Install and finish" : "Next";
      window.scrollTo(0, 0);
    }
    next.onclick = async () => {
      err.textContent = ""; next.disabled = true;
      try {
        await cur.save();
        if (step === STEPS.length - 1) return finish(false);
        go(step + 1);
      } catch (e) { err.textContent = e.message; }
      finally { if (step !== STEPS.length - 1) next.disabled = false; }
    };
    // The apps step's button label follows the selection.
    body.addEventListener("change", () => { if (step === STEPS.length - 2) next.textContent = pick.apps.size ? "Install and finish" : "Next"; });

    go(0);
    view.replaceChildren(h("div", { class: "wizard" },
      h("div", { class: "wiz-head" }, h("img", { src: "logo.png", alt: "" }), h("div", {}, h("b", {}, "SGIU"), h("span", {}, "Procyon")), skipAll),
      dots, h("div", { class: "form wiz-card" }, body, err, h("div", { class: "foot" }, back, next))));
  };

  // Settings: run the wizard again.
  P.settingsSections.push(() => P.h("div", { class: "section", id: "firstrun" }, P.h("h3", {}, "Welcome wizard"),
    P.h("div", { class: "foot", style: "justify-content:space-between;align-items:center" },
      P.h("p", { class: "hint", style: "margin:0" }, "Walk through server name, timezone, network, storage, the assistant and starter apps again."),
      P.h("button", { class: "btn", type: "button", onclick: async () => { await P.api("POST", "/firstrun/reopen"); location.hash = "#/welcome"; } }, "Run the wizard"))));
})();
