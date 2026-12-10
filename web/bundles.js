"use strict";
// bundles module: one-click app bundles, such as a media server with
// Jellyfin, Sonarr, Radarr, Prowlarr and qBittorrent, wired up together
// (shared data folder, a Docker network, an SMB share).
// Backend: internal/bundles. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;
  const css = `
.bd-card .apps{display:flex;flex-wrap:wrap;gap:6px}
.bd-members{display:grid;gap:8px}
.bd-member{display:grid;grid-template-columns:auto 40px 1fr 110px;gap:10px;align-items:center;border:1px solid var(--line);border-radius:10px;padding:8px 10px}
.bd-member:has(input[type=checkbox]:checked){border-color:var(--indigo);background:var(--sel)}
.bd-member input[type=checkbox]{width:auto;margin:0}.bd-member .icon{width:36px;height:36px}
.bd-member .t{font-weight:600}.bd-member .r{font-size:12px;color:var(--muted)}
.bd-steps{list-style:none;padding:0;margin:0;display:grid;gap:6px}
.bd-steps li{display:grid;grid-template-columns:22px 1fr;gap:8px;align-items:start}
.bd-steps .dot{width:12px;height:12px;border-radius:50%;margin-top:4px;background:var(--line)}
.bd-steps .done .dot{background:var(--green)}.bd-steps .failed .dot{background:var(--red)}
.bd-steps .running .dot{background:var(--indigo);animation:bd-pulse 1.4s infinite}.bd-steps .skipped{opacity:.5}
@keyframes bd-pulse{50%{opacity:.35}}
.bd-steps pre{margin:4px 0 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:12px;color:var(--muted);max-height:160px;overflow:auto}
.bd-plan{display:grid;gap:10px}.bd-plan ul{margin:4px 0 0;padding-left:18px}.bd-plan li{overflow-wrap:anywhere}
.bd-warn{color:var(--amber)}
.bd-card .pill.community{border-color:var(--amber);color:var(--amber)}
.bd-notes{margin:0;padding-left:20px;display:grid;gap:6px}
@media(max-width:760px){.bd-member{grid-template-columns:auto 36px 1fr}.bd-member .port{grid-column:3}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));
  const { h, api, toast } = P;
  const enc = encodeURIComponent;
  let timer = null;

  P.nav.push({ page: "bundles", label: "App Bundles", order: 5 });

  P.pages.bundles = async (view, id) => {
    clearTimeout(timer);
    if (id) return setupPage(view, id);
    const r = await api("GET", "/bundles");
    const jobBox = h("div");
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "App Bundles"), h("a", { class: "btn", href: "#/store" }, "App Store")),
      h("p", { class: "muted" }, "Install a set of apps that work together in one step. Procyon creates the folders, puts every app on the same network so they find each other by name, mounts the same data folder in each app, and shares the library over SMB."),
      jobBox,
      h("div", { class: "grid" }, r.bundles.map(card)),
      h("p", { class: "hint", style: "margin-top:14px" }, "Bundles marked Community come from your App Store sources (Settings → App Store sources). Anyone can publish one; see docs/BUNDLES.md."),
      r.problems && r.problems.length ? h("details", { class: "hint" }, h("summary", { style: "cursor:pointer" }, `${r.problems.length} community bundles were skipped`),
        h("ul", {}, r.problems.map((p) => h("li", {}, p)))) : "");
    showJob(jobBox, r.job);
  };

  function card(b) {
    const installed = b.installed || [];
    const n = b.apps.length;
    return h("div", { class: "card bd-card" },
      h("div", { class: "card-top" }, P.icon(b.icon), h("div", {}, h("h3", {}, b.title),
        h("div", { class: "sub" }, `${b.category || "Bundle"} · ${n} ${n === 1 ? "app" : "apps"}`),
        b.source ? h("span", { class: "pill community", title: "From the App Store source " + b.source }, "Community · " + b.source) : null)),
      h("p", {}, b.description || ""),
      h("div", { class: "apps" }, b.apps.map((a) => h("span", { class: "pill" + (installed.includes(a.name) ? " running" : "") }, a.title || a.name))),
      installed.length && b.notes && b.notes.length ? h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Finishing steps"),
        h("ol", { class: "bd-notes", style: "margin-top:8px" }, b.notes.map((n) => h("li", { class: "hint" }, n)))) : null,
      h("div", { class: "actions" },
        b.missing ? null : h("a", { class: "btn sm primary", href: "#/bundles/" + enc(b.id) }, installed.length ? "Add apps" : "Set up"),
        installed.length ? h("span", { class: "pill running" }, `${installed.length} installed`) : null,
        installed.length ? h("button", { class: "btn sm danger", onclick: (e) => remove(e.target, b, installed) }, "Remove apps") : null));
  }

  async function remove(btn, b, installed) {
    if (!confirm(`Remove ${installed.join(", ")}? The containers are deleted; their data, the ${b.title} folders and the share are kept.`)) return;
    btn.disabled = true; btn.textContent = "Removing…";
    try { const r = await api("DELETE", "/bundles/" + enc(b.id)); toast(`Removed ${r.removed.join(", ")}`); }
    catch (e) { toast(e.message, true); }
    P.route();
  }

  // showJob draws an install's progress and polls until it ends.
  function showJob(box, job) {
    clearTimeout(timer);
    if (!job) return box.replaceChildren();
    const done = !job.running;
    const head = job.running ? `Installing ${job.title}…` : job.error ? `${job.title}: the install stopped` : `${job.title} is installed`;
    box.replaceChildren(h("div", { class: "section", style: "margin-bottom:18px" },
      h("h3", {}, head),
      h("ol", { class: "bd-steps" }, job.steps.map((s) => h("li", { class: s.state },
        h("span", { class: "dot", title: s.state }),
        h("div", {}, s.label, s.state === "failed" || (s.output && s.state === "done" && s.label === "Create folders")
          ? h("pre", {}, s.output || "") : null)))),
      done && job.error ? h("p", { class: "hint" }, "Apps that installed are kept. Fix the problem and set the bundle up again: installed apps are skipped.") : null,
      done && job.notes && job.notes.length ? h("div", {}, h("p", {}, h("b", {}, "Finish setting up")),
        h("ol", { class: "bd-notes" }, job.notes.map((n) => h("li", {}, n)))) : null,
      done ? h("div", { class: "foot" }, h("a", { class: "btn primary", href: "#/" }, "Go to the dashboard")) : null));
    if (job.running) timer = setTimeout(async () => {
      if (!box.isConnected) return;
      try { const r = await api("GET", "/bundles/job"); showJob(box, r.job); if (r.job && !r.job.running) P.route(); }
      catch (e) { box.append(h("p", { class: "err" }, e.message)); }
    }, 2000);
  }

  async function setupPage(view, id) {
    const [r, sys] = await Promise.all([api("GET", "/bundles"), P.state.system ? P.state.system : api("GET", "/system")]);
    P.state.system = sys;
    const b = r.bundles.find((x) => x.id === id);
    if (!b) throw new Error("Bundle not found");
    const installed = b.installed || [];
    const req = { apps: b.apps.filter((a) => a.default && !installed.includes(a.name)).map((a) => a.name), paths: { ...(b.install ? b.install.paths : b.defaults) },
      puid: b.install ? b.install.puid : 1000, pgid: b.install ? b.install.pgid : 1000, gpu: "", ports: {}, noShares: false };
    const field = (label, input, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, input, hint ? h("div", { class: "hint" }, hint) : null));
    const planBox = h("div");
    const err = h("p", { class: "err" });

    const members = h("div", { class: "bd-members" }, b.apps.map((a) => {
      const have = installed.includes(a.name);
      // Multi-container apps and host networking keep the ports they come with.
      const fixed = !!a.compose || a.network === "host";
      const port = h("input", { type: "number", min: 1, max: 65535, class: "port", value: a.webuiPort || "", disabled: have || !a.webuiPort || fixed,
        title: fixed ? "This app's port is fixed" : "Web UI port",
        oninput: (e) => { if (+e.target.value && +e.target.value !== a.webuiPort) req.ports[a.name] = +e.target.value; else delete req.ports[a.name]; reset(); } });
      return h("label", { class: "bd-member" },
        h("input", { type: "checkbox", checked: req.apps.includes(a.name), disabled: have, onchange: (e) => {
          req.apps = e.target.checked ? [...req.apps, a.name] : req.apps.filter((n) => n !== a.name);
          if (!e.target.checked) delete req.ports[a.name];
          reset(); } }),
        P.icon(a.icon),
        h("div", {}, h("div", { class: "t" }, a.title || a.name, have ? " (installed)" : ""), h("div", { class: "r" }, a.role || a.description || "")),
        port);
    }));

    const g = sys.gpu || {};
    const gpuOpt = (val, label, ok) => h("label", { class: ok ? "" : "off" },
      h("input", { type: "radio", name: "bd-gpu", value: val, checked: req.gpu === val, disabled: !ok, onchange: () => { req.gpu = val; reset(); } }), label);
    const hw = b.apps.filter((a) => a.hwaccel).map((a) => a.title || a.name);

    const install = h("button", { class: "btn primary hidden", type: "button", onclick: async () => {
      install.disabled = true; install.textContent = "Starting…";
      try { await api("POST", `/bundles/${enc(id)}/install`, body()); location.hash = "#/bundles"; window.scrollTo(0, 0); }
      catch (e) { err.textContent = e.message; install.disabled = false; install.textContent = "Install"; }
    } }, "Install");
    const reset = () => { planBox.replaceChildren(); review.classList.remove("hidden"); install.classList.add("hidden"); err.textContent = ""; };
    const body = () => ({ ...req, apps: req.apps });

    const review = h("button", { class: "btn primary", type: "button", onclick: async () => {
      err.textContent = "";
      if (!req.apps.length) { err.textContent = "Choose at least one app to install."; return; }
      review.disabled = true;
      try { const p = await api("POST", `/bundles/${enc(id)}/plan`, body()); drawPlan(p); review.classList.add("hidden"); install.classList.remove("hidden"); }
      catch (e) { err.textContent = e.message; }
      review.disabled = false;
    } }, "Review");

    const drawPlan = (p) => {
      const newFolders = p.folders.filter((f) => !f.exists);
      planBox.replaceChildren(h("div", { class: "section bd-plan" }, h("h3", {}, "What will happen"),
        h("div", {}, h("b", {}, `Install ${p.apps.length} ${p.apps.length === 1 ? "app" : "apps"}`), h("ul", {}, p.apps.map((a) => h("li", {}, `${a.title || a.name}: `,
          a.compose ? `multi-container app${a.webuiPort ? `, web UI on port ${a.webuiPort}` : ""}`
            : a.network === "host" ? `host network${a.webuiPort ? `, web UI on port ${a.webuiPort}` : ""}`
              : (a.ports || []).filter((x) => x.host).map((x) => `${x.host}/${x.protocol}`).join(", ") || "no ports",
          a.gpu ? ` · GPU ${a.gpu}` : "", (a.volumes || []).length ? " · " + a.volumes.map((v) => `${v.host} → ${v.container}`).join(", ") : "")))),
        p.skipped && p.skipped.length ? h("div", { class: "hint" }, `Already installed, skipped: ${p.skipped.join(", ")}`) : null,
        p.network ? h("div", {}, h("b", {}, "Network: "), p.network + (p.networkExists ? " (already there)" : " (new bridge network)"),
          h("div", { class: "hint" }, `The apps reach each other by name, for example http://${(p.apps[1] || p.apps[0] || {}).name || "app"}:port.`)) : null,
        h("div", {}, h("b", {}, newFolders.length ? `Create ${newFolders.length} folders owned by ${p.puid}:${p.pgid}` : "All folders exist already"),
          newFolders.length ? h("ul", {}, newFolders.map((f) => h("li", { class: "mono" }, f.path))) : null),
        p.shares && p.shares.length ? h("div", {}, h("b", {}, "SMB share: "), p.shares.map((s) => `${s.name} (${s.path}), private until you give users access`).join("; ")) : null,
        p.sharesExisting && p.sharesExisting.length ? h("div", { class: "hint" }, `Share ${p.sharesExisting.join(", ")} already exists and is left alone.`) : null,
        ...(p.warnings || []).map((w) => h("p", { class: "bd-warn" }, w))));
    };

    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Set up " + b.title), h("a", { class: "btn", href: "#/bundles" }, "Back")),
      h("div", { class: "form" },
        h("p", { class: "muted" }, b.description || ""),
        b.source ? h("p", { class: "bd-warn" }, `This is a community bundle from ${b.source}, not made by Procyon. Procyon checks that it stays inside the folders you pick, but review the apps before you install them.`) : null,
        h("div", { class: "section" }, h("h3", {}, "Apps"), h("p", { class: "hint" }, "Untick what you don't need. The number is the port each web UI opens on; change it if another app already uses it."), members),
        h("div", { class: "section" }, h("h3", {}, "Folders"), h("div", { class: "multi" },
          ...(b.paths || []).map((pv) => field(pv.label, h("input", { value: req.paths[pv.key] || "", oninput: (e) => { req.paths[pv.key] = e.target.value; reset(); } }), pv.desc)),
          field("User ID", h("input", { type: "number", min: 1, max: 65534, value: req.puid, oninput: (e) => { req.puid = +e.target.value; reset(); } }), "The apps run as this user, and new folders belong to it. 1000 is the first user account on Debian and Ubuntu."),
          field("Group ID", h("input", { type: "number", min: 1, max: 65534, value: req.pgid, oninput: (e) => { req.pgid = +e.target.value; reset(); } })))),
        hw.length ? h("div", { class: "section" }, h("h3", {}, "Hardware transcoding"),
          h("div", { class: "gpu-opts" }, gpuOpt("", "None", true), gpuOpt("nvidia", "NVIDIA", g.nvidia && g.nvidiaRuntime),
            gpuOpt("intel", "Intel QuickSync", g.dri), gpuOpt("amd", "AMD", g.dri)),
          h("div", { class: "hint", style: "margin-top:6px" }, `Passes the GPU to ${hw.join(", ")}.`)) : null,
        (b.shares || []).length ? h("div", { class: "section" }, h("h3", {}, "Sharing"),
          h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: true, onchange: (e) => { req.noShares = !e.target.checked; reset(); } }),
            ` Share ${b.shares.map((s) => s.name).join(", ")} over SMB so you can add files from other computers (private until you give users access).`)) : null,
        planBox, err, h("div", { class: "foot" }, h("a", { class: "btn", href: "#/bundles" }, "Cancel"), review, install)));
  }
})();
