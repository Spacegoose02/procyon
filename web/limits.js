// CPU and memory limits in the install/edit form (docs/LIMITS.md). They are
// part of app.json: app.limits for one container, app.serviceLimits[service]
// for a multi-container app.
"use strict";
(() => {
  const P = window.Procyon, { h, api } = P;
  const css = `.lim-row{display:grid;grid-template-columns:1fr 1fr 80px;gap:8px;align-items:end}
.lim-row label{display:grid;gap:4px;min-width:0}
@media(max-width:760px){.lim-row{grid-template-columns:100px minmax(0,1fr) 80px}}
.lim-svc{display:grid;gap:6px;padding-bottom:10px;border-bottom:1px solid var(--line)}.lim-svc:last-child{border-bottom:0;padding-bottom:0}
.lim-svc b{font-weight:600}.lim-svc .hint{margin-left:8px}`;
  document.head.append(h("style", {}, css));

  const mem = (mib) => mib >= 1024 ? `${+(mib / 1024).toFixed(1)} GB` : `${Math.round(mib)} MB`;

  // One CPU box, one memory box and its unit. get() is the current value;
  // set(limits) stores the new one. yaml holds limits the compose file has.
  function inputs(label, get, set, sys, yaml = {}) {
    const cur = { ...(get() || {}) };
    let unit = cur.memoryMiB && cur.memoryMiB % 1024 ? "MB" : "GB";
    const save = () => set({ cpus: cur.cpus || 0, memoryMiB: cur.memoryMiB || 0 });
    const cpu = h("input", { type: "number", min: 0, max: sys.cpus || 1024, step: "any", value: cur.cpus || "", "aria-label": `${label} CPU limit`,
      placeholder: yaml.cpus ? `${yaml.cpus} (compose)` : "No limit", oninput: (e) => { cur.cpus = +e.target.value; save(); } });
    const show = () => cur.memoryMiB ? +(cur.memoryMiB / (unit === "GB" ? 1024 : 1)).toFixed(3) : "";
    const m = h("input", { type: "number", min: 0, step: "any", value: show(), "aria-label": `${label} memory limit`,
      placeholder: yaml.memoryMiB ? `${mem(yaml.memoryMiB)} (compose)` : "No limit",
      oninput: (e) => { cur.memoryMiB = Math.round(+e.target.value * (unit === "GB" ? 1024 : 1)); save(); } });
    // Changing the unit changes what the typed number means.
    const u = h("select", { "aria-label": `${label} memory unit`, onchange: (e) => { unit = e.target.value; m.dispatchEvent(new Event("input")); } },
      ["MB", "GB"].map((x) => h("option", { value: x, selected: x === unit }, x)));
    return h("div", { class: "lim-row" }, h("label", {}, h("span", { class: "hint", style: "margin:0" }, "CPUs"), cpu), h("label", {}, h("span", { class: "hint", style: "margin:0" }, "Memory"), m), u);
  }

  const serverHint = (sys) => `Leave empty for no limit. This server has ${sys.cpus} CPUs and ${mem((sys.memory.total || 0) / 1048576)} of memory. ` +
    "A CPU limit slows the app down; an app that goes over its memory limit is killed (and started again if Restart allows it).";

  const usage = (names) => api("GET", "/monitor/now").then((r) => {
    const c = ((r.sample || r).c) || {};
    const n = names.find((x) => c[x]);
    return n ? `Using now: ${(c[n].cpu / 100).toFixed(2)} CPUs, ${mem(c[n].mem / 1048576)}.` : "";
  }).catch(() => "");

  P.appFormSections.push((app, sys) => {
    const now = h("div", { class: "hint" });
    if (app.name) usage([app.name]).then((t) => { now.textContent = t; });
    return h("div", { class: "section" }, h("h3", {}, "Resource limits"),
      h("div", { class: "multi" }, inputs("Container", () => app.limits, (l) => (app.limits = l), sys), h("div", { class: "hint" }, serverHint(sys)), now));
  });

  // The services come from the compose text, read by the server; the list
  // follows the text while it's edited.
  P.stackFormSections.push((app, sys, composeBox) => {
    const box = h("div", { class: "multi" });
    let last = null, timer;
    const load = async () => {
      const text = composeBox.value;
      if (text === last) return;
      last = text;
      if (!text.trim()) { box.replaceChildren(h("div", { class: "hint" }, "Paste a compose file above to limit its services.")); return; }
      try {
        const list = await api("POST", "/compose/services", { compose: text });
        if (text !== last) return; // edited again meanwhile
        box.replaceChildren(...list.map((s) => h("div", { class: "lim-svc" }, h("div", {}, h("b", {}, s.name), h("span", { class: "hint" }, s.image)),
          inputs(s.name, () => (app.serviceLimits || {})[s.name], (l) => { (app.serviceLimits ||= {})[s.name] = l; }, sys, s.limits))));
      } catch (e) { if (text === last) box.replaceChildren(h("div", { class: "hint" }, e.message)); }
    };
    composeBox.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(load, 500); });
    load();
    return h("div", { class: "section" }, h("h3", {}, "Resource limits"), box,
      h("div", { class: "hint", style: "margin-top:8px" }, serverHint(sys) + " A limit here replaces the one in the compose file."));
  });
})();
