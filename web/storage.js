"use strict";
// storage module: disks with S.M.A.R.T. health and temperatures, format,
// mount/unmount, and the list of mounts. Backend: internal/storage.
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.st-tabs{display:flex;gap:6px;margin-bottom:16px;flex-wrap:wrap}
.st-tabs a{color:var(--muted);text-decoration:none;padding:6px 14px;border:1px solid var(--line);border-radius:99px;font-size:13px}
.st-tabs a:hover{color:var(--text);border-color:var(--line-hi)}.st-tabs a.on{color:var(--text);border-color:var(--indigo);background:var(--sel)}
.st-banner{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:16px}
.st-disks{display:grid;gap:12px}
.st-disk{background:var(--panel);border:1px solid var(--line);border-radius:14px;padding:16px 18px;display:grid;grid-template-columns:auto 1fr auto;gap:16px;align-items:start;position:relative;overflow:hidden}
.st-disk::before{content:"";position:absolute;left:0;top:0;bottom:0;width:4px;background:var(--line)}
.st-disk.ok::before{background:var(--green)}.st-disk.warning::before{background:var(--amber)}.st-disk.failing::before{background:var(--red)}
.st-ico{width:54px;height:54px;border-radius:12px;background:var(--panel2);border:1px solid var(--line);display:grid;place-items:center;font-size:11px;font-weight:700;letter-spacing:.06em;color:var(--muted);position:relative}
.st-ico i{position:absolute;inset:auto 10px 9px;height:3px;border-radius:2px;background:var(--grad);opacity:.8}
.st-title{display:flex;align-items:baseline;gap:8px;flex-wrap:wrap}.st-title b{font-size:16px}.st-title .muted{font-size:13px}
.st-size{font-size:20px;margin-top:2px}
.st-chips{display:flex;gap:6px;flex-wrap:wrap;margin-top:8px}
.st-chip{font-size:12px;padding:2px 9px;border-radius:99px;border:1px solid var(--line);color:var(--muted);display:inline-flex;align-items:center;gap:5px}
.st-chip.good{color:var(--green);border-color:var(--ok-line)}.st-chip.warn{color:var(--amber);border-color:var(--warn-line)}.st-chip.bad{color:var(--red);border-color:var(--bad-line)}.st-chip.sys{color:var(--indigo);border-color:var(--sel-line)}
.st-meta{display:grid;grid-template-columns:repeat(auto-fill,minmax(170px,1fr));gap:4px 16px;margin-top:12px;font-size:12px}
.st-meta div{color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.st-meta span{color:var(--text);font-family:ui-monospace,monospace}
.st-acts{display:grid;gap:6px;justify-items:stretch;min-width:120px}.st-acts button:disabled,.st-dlg button:disabled{cursor:not-allowed}
.st-parts{grid-column:2/4;display:grid;gap:6px}
.st-segs{display:flex;height:8px;border-radius:4px;overflow:hidden;background:var(--panel2);gap:2px}
.st-segs i{display:block;height:100%;background:var(--line);position:relative;min-width:4px}.st-segs i b{position:absolute;inset:0 auto 0 0;background:var(--grad)}
.st-part{display:grid;grid-template-columns:minmax(90px,auto) 1fr auto;gap:12px;align-items:center;background:var(--panel2);border-radius:8px;padding:7px 10px;font-size:13px}
.st-part .mono{color:var(--muted)}.st-part .use{display:grid;gap:4px;min-width:0}.st-part .bar{margin:0;height:5px}
.st-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.st-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.st-table td{padding:9px 12px;border-bottom:1px solid var(--line);vertical-align:middle}.st-table tr:last-child td{border-bottom:0}
.st-table td.act{text-align:right;white-space:nowrap}.st-table .sub{font-size:12px;color:var(--muted);font-family:ui-monospace,monospace}
.st-table tr.watch td{background:var(--sel)}.st-table tr.bad td{background:var(--bad-bg);color:var(--red)}
.st-dlg{border:1px solid var(--line);border-radius:14px;background:var(--panel);color:var(--text);padding:0;width:min(760px,95vw);max-height:90vh}
.st-dlg::backdrop{background:#000a}.st-dlg form{padding:20px;display:grid;gap:14px}.st-dlg h3{margin:0}
.st-danger{border:1px solid var(--bad-line);background:var(--bad-bg);color:var(--bad-text);border-radius:10px;padding:12px 14px;display:grid;gap:4px}
.st-danger b{color:var(--red)}
.st-chk{display:flex;gap:8px;align-items:center}.st-chk input{width:auto}
.st-kv{display:grid;grid-template-columns:repeat(auto-fill,minmax(150px,1fr));gap:10px}
.st-kv div{background:var(--panel2);border-radius:10px;padding:10px 12px}.st-kv .k{font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted)}.st-kv .v{font-size:17px;margin-top:2px}
.st-kv .bad .v{color:var(--red)}
.st-scroll{max-height:42vh;overflow:auto;border-radius:12px}
@media(max-width:760px){.st-disk{grid-template-columns:1fr}.st-parts{grid-column:1}.st-acts{grid-auto-flow:column}.st-table .hide-sm{display:none}
.st-pool,.st-pool tbody{display:block}.st-pool thead{display:none}.st-pool tr{display:flex;flex-wrap:wrap;gap:8px 14px;align-items:center;padding:12px;border-bottom:1px solid var(--line)}.st-pool tr:last-child{border-bottom:0}
.st-pool td{border:0;padding:0}.st-pool td:nth-child(3){flex:1}.st-pool td:nth-child(4){flex-basis:100%}.st-pool td.act{flex-basis:100%;text-align:left}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  // Drives are sold in decimal units, so show them that way (16 TB, not 14.6 TiB).
  const size = (n) => {
    if (!n) return "0 B";
    const u = ["B", "KB", "MB", "GB", "TB", "PB"];
    let i = 0;
    while (n >= 1000 && i < u.length - 1) { n /= 1000; i++; }
    return (n >= 100 || i === 0 ? Math.round(n) : n.toFixed(1).replace(/\.0$/, "")) + " " + u[i];
  };
  const KIND = { hdd: "HDD", ssd: "SSD", nvme: "NVMe", usb: "USB" };
  const HEALTH = {
    ok: ["Healthy", "good"], warning: ["Warning", "warn"], failing: ["Failing", "bad"],
    standby: ["Spun down", ""], unknown: ["No health data", ""],
  };
  const tempClass = (t, kind) => {
    const [warn, hot] = kind === "hdd" ? [45, 55] : [60, 70];
    return t >= hot ? "bad" : t >= warn ? "warn" : "good";
  };
  const hours = (n) => n >= 24 * 365 ? `${(n / 24 / 365).toFixed(1)} years` : n >= 48 ? `${Math.round(n / 24)} days` : `${n} h`;

  function dialog(title, build, onSubmit, submitLabel, opts = {}) {
    const h = P.h;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn " + (opts.danger ? "danger" : "primary"), type: "submit" }, submitLabel || "Save");
    const dlg = h("dialog", { class: "st-dlg", onclose: () => dlg.remove() });
    const form = h("form", { method: "dialog", onsubmit: async (e) => {
      e.preventDefault(); if (!onSubmit) return dlg.close();
      err.textContent = ""; btn.disabled = true; const label = btn.textContent;
      if (opts.busy) btn.textContent = opts.busy;
      try { await onSubmit(); dlg.close(); } catch (ex) { err.textContent = ex.message; }
      btn.disabled = false; btn.textContent = label;
    } });
    const foot = h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, onSubmit ? "Cancel" : "Close"));
    if (onSubmit) foot.append(btn);
    form.append(h("h3", {}, title), ...build(btn), err, foot);
    dlg.append(form);
    document.body.append(dlg);
    dlg.showModal();
    return { dlg, btn };
  }
  const field = (label, input, hint) => P.h("label", { class: "hint" }, label, input, hint ? P.h("div", { class: "hint", style: "margin-top:4px" }, hint) : null);

  // ---------- S.M.A.R.T. ----------
  async function smartDialog(d) {
    const h = P.h;
    const body = h("div", { style: "display:grid;gap:14px" }, h("p", { class: "muted" }, "Reading S.M.A.R.T. data…"));
    dialog(`Health · ${d.name}`, () => [h("div", { class: "hint" }, [d.model, size(d.size), d.serial && "serial " + d.serial].filter(Boolean).join(" · ")), body], null);
    let r;
    try { r = await P.api("GET", `/storage/disks/${encodeURIComponent(d.name)}/smart`); }
    catch (e) { body.replaceChildren(h("p", { class: "err" }, e.message)); return; }
    const [label] = HEALTH[r.status] || HEALTH.unknown;
    const kv = (k, v, bad) => h("div", { class: bad ? "bad" : "" }, h("div", { class: "k" }, k), h("div", { class: "v" }, v));
    const parts = [h("div", { class: "st-kv" },
      kv("Status", label, r.status === "failing"),
      r.temp ? kv("Temperature", r.temp + " °C", tempClass(r.temp, d.kind) === "bad") : null,
      r.powerOnHours ? kv("Powered on", hours(r.powerOnHours)) : null,
      r.powerCycles ? kv("Power cycles", String(r.powerCycles)) : null,
      r.firmware ? kv("Firmware", r.firmware) : null)];
    if (r.error) parts.push(h("p", { class: "muted" }, r.error));
    if (r.warnings && r.warnings.length) parts.push(h("div", { class: "st-banner" }, "Watch this disk: " + r.warnings.join(", ") + ". Make sure your data is backed up."));
    const test = (kind) => h("button", { class: "btn sm", type: "button", onclick: async (e) => {
      e.target.disabled = true;
      try { await P.api("POST", `/storage/disks/${encodeURIComponent(d.name)}/selftest`, { type: kind }); P.toast(`${kind === "short" ? "Short" : "Long"} self-test started on ${d.name}`); }
      catch (ex) { P.toast(ex.message, true); }
      e.target.disabled = false;
    } }, kind === "short" ? "Run short test (~2 min)" : "Run long test (hours)");
    if (r.status !== "unknown" || r.selfTests) {
      parts.push(h("div", { style: "display:flex;gap:8px;align-items:center;flex-wrap:wrap" },
        r.testRunning ? h("span", { class: "st-chip warn" }, `Self-test running, ${r.remaining}% left`) : null, test("short"), test("long")));
    }
    if (r.attributes && r.attributes.length) {
      parts.push(h("div", { class: "st-scroll" }, h("table", { class: "st-table" },
        h("thead", {}, h("tr", {}, ["ID", "Attribute", "Value", "Worst", "Threshold", "Raw"].map((c) => h("th", {}, c)))),
        h("tbody", {}, r.attributes.map((a) => h("tr", { class: a.whenFailed ? "bad" : a.watch ? "watch" : "", title: a.watch ? "Key health attribute: the raw value should stay at 0" : "" },
          h("td", { class: "sub" }, String(a.id)), h("td", {}, a.name), h("td", {}, String(a.value)), h("td", {}, String(a.worst)),
          h("td", {}, String(a.thresh)), h("td", { class: "sub" }, a.raw)))))));
      parts.push(h("div", { class: "hint" }, "Highlighted rows are the attributes that best predict failure. Their raw value should stay at 0."));
    }
    if (r.nvme && r.nvme.length) parts.push(h("div", { class: "st-kv" }, r.nvme.map((f) => kv(f.name, f.value, f.bad))));
    if (r.selfTests && r.selfTests.length) {
      parts.push(h("table", { class: "st-table" },
        h("thead", {}, h("tr", {}, ["Self-test", "Result", "Disk age"].map((c) => h("th", {}, c)))),
        h("tbody", {}, r.selfTests.map((t) => h("tr", { class: t.passed ? "" : "bad" }, h("td", {}, t.type), h("td", {}, t.status), h("td", { class: "sub" }, hours(t.hours)))))));
    }
    body.replaceChildren(...parts.filter(Boolean));
  }

  // ---------- format ----------
  function formatDialog(d, ov, reload) {
    const h = P.h;
    const fsOK = (fs) => ov.tools["mkfs." + fs];
    const req = { filesystem: fsOK("xfs") ? "xfs" : "ext4", label: "", confirm: "", serial: d.serial || "", mount: true };
    const MAX = { ext4: 16, xfs: 12, btrfs: 64 };
    const labelIn = h("input", { required: true, maxlength: MAX[req.filesystem], pattern: "[A-Za-z0-9][A-Za-z0-9_\\-]*", placeholder: "disk1", oninput: (e) => { req.label = e.target.value; where.textContent = mountPath(); } });
    const mountPath = () => `${ov.mountRoot}/${req.label || "<label>"}`;
    const where = h("code", {}, mountPath());
    const confirmIn = h("input", { autocomplete: "off", spellcheck: false, oninput: (e) => { req.confirm = e.target.value.trim(); sync(); } });
    let submit;
    const sync = () => { if (submit) submit.disabled = req.confirm !== d.name; };
    const fsSel = h("select", { onchange: (e) => { req.filesystem = e.target.value; labelIn.maxLength = MAX[req.filesystem]; } },
      [["xfs", "XFS (recommended for big data disks, like Unraid)"], ["ext4", "ext4 (works everywhere)"], ["btrfs", "Btrfs (checksums and snapshots)"]].map(([v, l]) =>
        h("option", { value: v, selected: v === req.filesystem, disabled: !fsOK(v) }, fsOK(v) ? l : `${l} (install ${v === "xfs" ? "xfsprogs" : v === "btrfs" ? "btrfs-progs" : "e2fsprogs"})`)));
    const parts = d.partitions.filter((p) => p.fstype).map((p) => `${p.name} (${p.fstype}${p.label ? ", " + p.label : ""})`);
    const { btn } = dialog(`Format ${d.name}`, () => [
      h("div", { class: "st-danger" },
        h("b", {}, "Everything on this disk will be erased. This can't be undone."),
        h("div", {}, `${d.model || "Disk"} · ${size(d.size)}${d.serial ? " · serial " + d.serial : ""}`),
        parts.length ? h("div", {}, "It currently holds: " + parts.join(", ")) : h("div", {}, "No filesystems found on it.")),
      field("Filesystem", fsSel),
      field("Label", labelIn, "Letters, digits, _ and -. Shows up as the disk's name."),
      h("label", { class: "st-chk hint" }, h("input", { type: "checkbox", checked: true, onchange: (e) => (req.mount = e.target.checked) }),
        "Mount it at ", where, " now and at every boot"),
      field(h("span", {}, "To confirm, type the disk name ", h("b", { style: "color:var(--text)" }, d.name)), confirmIn),
    ], async () => {
      if (req.confirm !== d.name) throw new Error(`Type ${d.name} to confirm`);
      const p = await P.api("POST", `/storage/disks/${encodeURIComponent(d.name)}/format`, req);
      P.toast(`${d.name} formatted as ${req.filesystem}${p.mounts && p.mounts.length ? ", mounted at " + p.mounts[0] : ""}`);
      reload();
    }, "Erase and format", { danger: true, busy: "Formatting…" });
    submit = btn; sync();
  }

  // ---------- mount ----------
  function mountDialog(p, ov, reload) {
    const h = P.h;
    const req = { device: p.name, name: (p.label || p.name).replace(/[^A-Za-z0-9_.-]/g, "_"), atBoot: true };
    const where = h("code", {}, `${ov.mountRoot}/${req.name}`);
    dialog(`Mount ${p.name}`, () => [
      h("div", { class: "hint" }, `${p.fstype}${p.label ? " · " + p.label : ""} · ${size(p.size)}`),
      field("Folder name", h("input", { required: true, value: req.name, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]*", maxlength: 64,
        oninput: (e) => { req.name = e.target.value; where.textContent = `${ov.mountRoot}/${req.name}`; } }), h("span", {}, "Mounted at ", where)),
      h("label", { class: "st-chk hint" }, h("input", { type: "checkbox", checked: true, onchange: (e) => (req.atBoot = e.target.checked) }),
        "Mount at every boot (if the disk is missing, the server still boots)"),
    ], async () => {
      const r = await P.api("POST", "/storage/mount", req);
      P.toast(`${p.name} mounted at ${r.mounts[0]}`); reload();
    }, "Mount");
  }

  async function unmount(target, reload, e) {
    if (!confirm(`Unmount ${target}? Apps and shares using it will lose access. Files on the disk are kept.`)) return;
    if (e) e.target.disabled = true;
    try { await P.api("POST", "/storage/unmount", { target }); P.toast(`Unmounted ${target}`); } catch (ex) { P.toast(ex.message, true); }
    reload();
  }

  // ---------- disks tab ----------
  function diskCard(d, ov, reload) {
    const h = P.h;
    const s = d.smart;
    const status = s ? s.status : "unknown";
    const chips = [];
    if (s && s.temp) chips.push(h("span", { class: "st-chip " + tempClass(s.temp, d.kind), title: "Temperature" }, `${s.temp} °C`));
    if (s) {
      const [label, cls] = HEALTH[status] || HEALTH.unknown;
      chips.push(h("span", { class: "st-chip " + cls, title: s.error || (s.warnings || []).join(", ") }, label));
    }
    if (d.system) chips.push(h("span", { class: "st-chip sys", title: "Debian runs from this disk. Procyon never formats it." }, "System"));
    if (d.removable) chips.push(h("span", { class: "st-chip" }, "Removable"));
    if (s && s.powerOnHours) chips.push(h("span", { class: "st-chip", title: "Power-on time" }, "On " + hours(s.powerOnHours)));
    const meta = [["Serial", d.serial], ["WWN", d.wwn], ["Vendor", d.vendor], ["Firmware", d.rev], ["Interface", d.tran && d.tran.toUpperCase()]]
      .filter(([, v]) => v).map(([k, v]) => h("div", { title: v }, k + " ", h("span", {}, v)));

    const parts = d.partitions.map((p) => {
      const m = p.mounts[0];
      const pct = p.usage ? (p.usage.used / p.usage.size) * 100 : 0;
      let act = null;
      if (m && ov.unmountable.has(m)) act = h("button", { class: "btn sm", onclick: (e) => unmount(m, reload, e) }, "Unmount");
      else if (!m && !p.pool && !p.holder && p.fstype && !["swap", "LVM2_member", "linux_raid_member", "crypto_LUKS", "zfs_member"].includes(p.fstype))
        act = h("button", { class: "btn sm", onclick: () => mountDialog(p, ov, reload) }, "Mount");
      return h("div", { class: "st-part" },
        h("div", {}, h("div", {}, p.label || p.name, p.pool ? h("span", { class: "st-chip sys", style: "margin-left:6px", title: "Part of the pool" }, p.pool) : null),
          h("div", { class: "mono" }, p.label ? p.name : "")),
        h("div", { class: "use" },
          h("div", { class: "hint" }, [p.fstype || "no filesystem", size(p.size), m ? "mounted at " + p.mounts.join(", ") : p.holder ? "used by " + p.holder : "not mounted"].join(" · ")),
          p.usage ? h("div", { class: "bar", title: `${size(p.usage.used)} used of ${size(p.usage.size)}` }, h("i", { style: `width:${pct.toFixed(1)}%` })) : null),
        h("div", {}, p.usage ? h("span", { class: "hint" }, `${size(p.usage.avail)} free `) : null, act));
    });
    const segs = d.partitions.length > 1 ? h("div", { class: "st-segs" }, d.partitions.map((p) => {
      const pct = p.usage ? (p.usage.used / p.usage.size) * 100 : 0;
      return h("i", { style: `flex:${Math.max(p.size / d.size, 0.01)}`, title: `${p.name} · ${size(p.size)}` }, h("b", { style: `width:${pct}%` }));
    })) : null;

    return h("div", { class: "st-disk " + status },
      h("div", { class: "st-ico" }, KIND[d.kind] || "DISK", h("i")),
      h("div", {},
        h("div", { class: "st-title" }, h("b", {}, d.name), h("span", { class: "muted" }, d.model || "")),
        h("div", { class: "st-size" }, size(d.size)),
        h("div", { class: "st-chips" }, chips),
        h("div", { class: "st-meta" }, meta)),
      h("div", { class: "st-acts" },
        h("button", { class: "btn sm", disabled: !ov.smartctl, title: ov.smartctl ? "" : "Install smartmontools first", onclick: () => smartDialog(d) }, "Health"),
        d.system ? null : h("button", { class: "btn sm danger", disabled: !!d.busy, title: d.busy || "Erase this disk and create a new filesystem", onclick: () => formatDialog(d, ov, reload) }, "Format")),
      d.partitions.length ? h("div", { class: "st-parts" }, segs, ...parts)
        : h("div", { class: "st-parts" }, h("div", { class: "hint" }, "Blank disk. Format it to start using it.")));
  }

  async function disksTab(body, reload) {
    const h = P.h;
    const [ov, mounts] = await Promise.all([P.api("GET", "/storage/disks"), P.api("GET", "/storage/mounts")]);
    ov.unmountable = new Set(mounts.filter((m) => m.unmountable).map((m) => m.target));
    const total = ov.disks.reduce((a, d) => a + d.size, 0);
    const temps = ov.disks.map((d) => d.smart && d.smart.temp).filter(Boolean);
    const bad = ov.disks.filter((d) => d.smart && (d.smart.status === "warning" || d.smart.status === "failing"));
    const stat = (k, v, sub) => h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v" }, v), sub ? h("div", { class: "hint" }, sub) : null);
    body.replaceChildren(
      ...(ov.smartctl ? [] : [h("div", { class: "st-banner" }, "Install smartmontools to see disk health and temperatures: ", h("code", {}, "sudo apt install smartmontools"))]),
      h("div", { class: "stats" },
        stat("Disks", String(ov.disks.length), `${size(total)} raw capacity`),
        stat("Health", ov.smartctl ? (bad.length ? `${bad.length} need attention` : "All good") : "Unknown", bad.map((d) => d.name).join(", ")),
        stat("Hottest", temps.length ? Math.max(...temps) + " °C" : "–", temps.length ? `coolest ${Math.min(...temps)} °C` : "spun-down disks aren't woken")),
      ov.disks.length ? h("div", { class: "st-disks" }, ov.disks.map((d) => diskCard(d, ov, reload)))
        : h("div", { class: "empty" }, "No disks found."));
  }

  // ---------- mounts tab ----------
  async function mountsTab(body, reload) {
    const h = P.h;
    const mounts = await P.api("GET", "/storage/mounts");
    const rows = mounts.map((m) => {
      const u = m.usage;
      const pct = u ? (u.used / u.size) * 100 : 0;
      const flags = [m.system ? h("span", { class: "st-chip sys" }, "System") : null, m.atBoot ? h("span", { class: "st-chip good" }, "At boot") : null,
        m.readOnly ? h("span", { class: "st-chip warn" }, "Read-only") : null,
        m.pool ? h("span", { class: "st-chip sys" }, m.pool === "the merged pool" ? "Pool" : m.pool) : null].filter(Boolean);
      return h("tr", {},
        h("td", {}, h("div", {}, m.target), h("div", { class: "sub" }, m.source)),
        h("td", { class: "hide-sm" }, m.fstype),
        h("td", { style: "min-width:180px" }, u ? h("div", {}, h("div", { class: "hint" }, `${size(u.used)} of ${size(u.size)} · ${size(u.avail)} free`),
          h("div", { class: "bar" }, h("i", { style: `width:${pct.toFixed(1)}%` }))) : h("span", { class: "muted" }, "–")),
        h("td", {}, h("div", { class: "st-chips", style: "margin:0" }, flags)),
        h("td", { class: "act" }, m.unmountable ? h("button", { class: "btn sm", onclick: (e) => unmount(m.target, reload, e) }, "Unmount") : null));
    });
    body.replaceChildren(
      h("p", { class: "muted" }, "Filesystems mounted on this server: disks, pools and network shares. Mount new disks from the Disks tab, and shares from other computers from ", h("a", { href: "#/storage/network" }, "Network shares"), "."),
      rows.length ? h("table", { class: "st-table" }, h("thead", {}, h("tr", {}, ["Mountpoint", ["Type", "hide-sm"], "Space", "", ""].map((c) =>
        Array.isArray(c) ? h("th", { class: c[1] }, c[0]) : h("th", {}, c)))), h("tbody", {}, rows))
        : h("div", { class: "empty" }, "Nothing mounted."));
  }

  // ---------- pool tab ----------
  const DAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  const ago = (t) => {
    const s = (Date.now() - new Date(t)) / 1000;
    return s < 90 ? "just now" : s < 5400 ? `${Math.round(s / 60)} min ago` : s < 129600 ? `${Math.round(s / 3600)} h ago` : `${Math.round(s / 86400)} days ago`;
  };
  const runText = (r) => !r ? "Never" : r.skipped ? "Skipped" : !r.finished ? "Running" : r.ok ? "OK" : "Failed";
  const runClass = (r) => !r ? "" : r.skipped ? "warn" : r.ok ? "good" : "bad";

  function systemDialog(pool, reload) {
    const h = P.h;
    const sd = pool.system;
    let reserve = sd.reserveGB || 50;
    const free = sd.usage ? sd.usage.avail : 0;
    const left = h("span", {});
    const drawLeft = () => left.textContent = free ? `About ${size(Math.max(free - reserve * 1e9, 0))} of today's ${size(free)} free becomes pool space.` : "";
    drawLeft();
    dialog(sd.inPool ? "System disk in the pool" : "Use the system disk in the pool", () => [
      h("p", { style: "margin:0" }, sd.inPool
        ? `The free space on ${sd.name} is part of ${pool.path} as disk0 (${sd.path}).`
        : `Adds a folder on ${sd.name} (${sd.path}) to ${pool.path}, so its free space holds pool files. Good for a one-disk server, or while you add more disks.`),
      field("Keep free for Debian, Docker and app data (GB)", h("input", { type: "number", min: 20, value: reserve, oninput: (e) => { reserve = Number(e.target.value); drawLeft(); } }),
        "New pool files stop going to the system disk once its free space drops to this. Existing files aren't moved."),
      h("div", { class: "hint" }, left),
      pool.parity.length ? null : h("div", { class: "st-banner", style: "margin:0" }, "Files here aren't protected until you add a parity disk at least as big as this disk. Back up anything important."),
      sd.inPool ? h("div", { class: "hint" }, "Taking it out keeps its files in ", h("code", {}, sd.path), "; they just leave ", h("code", {}, pool.path), ".") : null,
    ], async () => {
      await P.api("PUT", "/storage/pool/system", { inPool: true, reserveGB: reserve });
      P.toast(sd.inPool ? "Reserve saved" : `${sd.name}'s free space is now in the pool`); reload();
    }, sd.inPool ? "Save" : "Add to pool");
  }

  // nextSteps explains what to do when there is nothing to add yet.
  function nextSteps(pool) {
    const h = P.h;
    const sys = pool.system ? `${pool.system.name}, the system disk,` : "The system disk";
    const items = [h("li", {}, pool.system && !pool.system.inPool
      ? [`${sys} isn't offered as a disk because Debian runs from it, but its free space can still hold pool files: `,
        h("a", { href: "#/storage/pool", onclick: (e) => { e.preventDefault(); document.querySelectorAll("dialog").forEach((d) => d.close()); systemDialog(pool, () => P.route()); } }, "use the system disk in the pool"), "."]
      : `${sys} already lends its free space to the pool.`)];
    if (pool.unformatted.length) items.push(h("li", {}, `${pool.unformatted.join(", ")} ${pool.unformatted.length > 1 ? "have" : "has"} no filesystem yet. `,
      h("a", { href: "#/storage/disks" }, "Format it on the Disks tab"), ", then come back."));
    for (const b of pool.busy) items.push(h("li", {}, b));
    if (!pool.unformatted.length && !pool.busy.length) items.push(h("li", {}, "No other disks were found. Connect another drive (any size) to start a pool. Once it shows up on the ",
      h("a", { href: "#/storage/disks" }, "Disks tab"), ", format it, then add it here."));
    return h("ul", { class: "hint", style: "margin:0;padding-left:18px;display:grid;gap:6px" }, items);
  }

  function addDiskDialog(pool, reload) {
    const h = P.h;
    if (!pool.candidates.length) {
      dialog("Add a disk to the pool", () => [h("p", { style: "margin:0" }, "There's no disk ready to add yet."), nextSteps(pool)], null);
      return;
    }
    const req = { partition: pool.candidates[0] ? pool.candidates[0].name : "", role: "data" };
    const hint = h("div", { class: "hint" });
    const drawHint = () => hint.replaceChildren(req.role === "data"
      ? `Mounted at /mnt/diskN and joined into ${pool.path}. Files already on it stay and show up in the pool.`
      : "Holds the SnapRAID parity file. It must be empty and at least as big as your biggest data disk. Format it first if it isn't.");
    drawHint();
    dialog("Add a disk to the pool", () => [
      field("Partition", h("select", { onchange: (e) => (req.partition = e.target.value) }, pool.candidates.map((c) =>
        h("option", { value: c.name }, `${c.name} · ${c.label || "no label"} · ${c.fstype} · ${size(c.size)}${c.mounts.length ? " · now at " + c.mounts[0] : ""}`)))),
      field("Role", h("select", { onchange: (e) => { req.role = e.target.value; drawHint(); } },
        h("option", { value: "data" }, "Data disk"), h("option", { value: "parity", disabled: pool.parity.length >= 2 }, "Parity disk"))),
      hint,
    ], async () => {
      if (!req.partition) throw new Error("Pick a partition");
      const mb = await P.api("POST", "/storage/pool/disks", req);
      P.toast(`${req.partition} added as ${mb.role === "parity" ? "parity" + mb.index : "disk" + mb.index}`); reload();
    }, "Add to pool");
  }

  // ---------- rebuild a failed disk ----------
  const when = (t) => new Date(t).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });

  // needsRebuild: the disk is gone, or it's about to be.
  const needsRebuild = (pool, ms) => pool.parity.length && !(pool.rebuild && pool.rebuild.disk !== ms.name)
    && (ms.missing || !ms.mounted || (ms.health && ms.health.status === "failing"));

  // misfit says why a partition can't replace the disk (the server checks too).
  function misfit(pool, ms, c) {
    if (ms.role === "parity") return pool.data.some((d) => d.size > c.size) ? "too small" : "";
    if (c.size < ms.size * 0.99) return "too small";
    return pool.parity.some((p) => c.size > p.size) ? "bigger than the parity disk" : "";
  }

  function rebuildDialog(pool, ms, reload) {
    const h = P.h;
    const parity = ms.role === "parity";
    const fits = pool.candidates.filter((c) => !misfit(pool, ms, c));
    if (!fits.length) {
      const want = parity ? "at least as big as the biggest data disk" : `at least ${size(ms.size)}, and no bigger than the parity disk`;
      dialog(`Rebuild ${ms.name}`, () => [
        h("p", { style: "margin:0" }, `Connect a replacement disk (${want}), format it on the `, h("a", { href: "#/storage/disks" }, "Disks tab"), ", then come back here."),
        pool.unformatted.length ? h("div", { class: "hint" }, `Not formatted yet: ${pool.unformatted.join(", ")}.`) : null,
        pool.candidates.length ? h("div", { class: "hint" }, "Can't be used: " + pool.candidates.map((c) => `${c.name} (${size(c.size)}, ${misfit(pool, ms, c)})`).join(", ") + ".") : null,
      ].filter(Boolean), null);
      return;
    }
    const req = { disk: ms.name, partition: fits[0].name, readOnly: !parity };
    const synced = pool.syncedAt ? when(pool.syncedAt) : "";
    const hoursLeft = Math.max(1, Math.round(ms.size / 150e6 / 3600));
    dialog(`Rebuild ${ms.name}`, () => [
      h("p", { style: "margin:0" }, parity
        ? "Computes parity again from every data disk onto a new disk. Your files aren't touched, but they aren't protected until it finishes."
        : `Computes the files of ${ms.name} again from parity and the other disks, and writes them to a new disk that takes its place.`),
      parity ? null : h("div", { class: "st-banner", style: "margin:0" }, synced
        ? `${ms.name} comes back as it was at the last parity sync, ${synced}. Files added or changed on it since then are not in parity.`
        : "Parity has no finished sync on record, so there may be nothing to rebuild from."),
      !ms.missing && !ms.mounted ? h("div", { class: "hint" }, `${ms.name} is connected but not mounted. Try restarting the server first: if it comes back, you don't need this.`) : null,
      ms.missing ? h("div", { class: "hint" }, "If the disk might only be unplugged, check its cables first. Reconnecting it is quicker and loses nothing.") : null,
      !ms.missing ? h("div", { class: "hint" }, `The current ${ms.name} (${ms.device}) is taken out of the pool and not erased.`) : null,
      !parity && pool.forceEmpty ? h("div", { class: "st-danger" }, "Another disk was removed and parity hasn't been synced since. Files that shared parity with it may not be recoverable.") : null,
      field("Replacement disk", h("select", { onchange: (e) => (req.partition = e.target.value) }, pool.candidates.map((c) => {
        const why = misfit(pool, ms, c);
        return h("option", { value: c.name, disabled: !!why, selected: c.name === req.partition }, `${c.name} · ${c.label || "no label"} · ${c.fstype} · ${size(c.size)}${why ? " · " + why : ""}`);
      })), "It must be empty. Format it on the Disks tab first if it isn't."),
      parity ? null : h("label", { class: "st-chk hint", style: "align-items:flex-start" }, h("input", { type: "checkbox", checked: true, onchange: (e) => (req.readOnly = e.target.checked) }),
        h("span", {}, "Protect the other data disks while it runs (recommended). ",
          pool.cache ? "New files go to the cache only, and files on the data disks can't be deleted or renamed." : `Apps can read ${pool.path} but can't add, delete or rename files in it.`,
          " Files deleted during a rebuild can make others unrecoverable.")),
      h("div", { class: "hint" }, `Takes roughly ${hoursLeft} hour${hoursLeft > 1 ? "s" : ""} for a full disk of this size, in the background. If the server restarts, you can resume it here.`),
    ].filter(Boolean), async () => {
      await P.api("POST", "/storage/rebuild", req);
      P.toast(`Rebuilding ${ms.name} onto ${req.partition}`); reload();
    }, "Start rebuild", { busy: "Preparing…" });
  }

  // rebuildBox shows a rebuild that runs, stopped or needs a decision.
  function rebuildBox(pool, reload) {
    const h = P.h;
    const r = pool.rebuild;
    const post = (path, msg, ask) => async (e) => {
      if (ask && !confirm(ask)) return;
      e.target.disabled = true;
      try { await P.api("POST", "/storage/rebuild/" + path); P.toast(msg); } catch (ex) { P.toast(ex.message, true); }
      reload();
    };
    const job = pool.job && pool.job.kind === "rebuild" ? pool.job : null;
    if (job) {
      const pct = job.percent || 0;
      return h("div", { class: "stat", style: "margin-bottom:16px" },
        h("div", { class: "k" }, `Rebuilding ${r.disk}`),
        h("div", { class: "v" }, `${pct}%`),
        h("div", { class: "bar" }, h("i", { style: `width:${pct}%` })),
        h("div", { class: "hint", style: "margin-top:8px" }, [`Started ${ago(job.started)}`, job.eta ? `about ${job.eta} (hours:minutes) left` : "", r.role === "parity" ? "" : `${r.disk} joins the pool when it's done`].filter(Boolean).join(" · ")),
        r.readOnly ? h("div", { class: "hint" }, "Files on the other data disks can't be deleted or renamed until then.") : null);
    }
    const last = r.last;
    const lost = last && last.lost;
    return h("div", { class: "st-danger", style: "margin-bottom:16px;gap:8px" },
      h("b", {}, lost ? `${r.disk} is only partly rebuilt` : last ? `The rebuild of ${r.disk} failed` : `The rebuild of ${r.disk} was interrupted`),
      h("div", {}, last ? last.summary : "The server or Procyon restarted before it finished. What was already rebuilt is kept."),
      h("div", {}, `Until this is settled, ${r.disk} is not in the pool and parity syncs wait, so nothing more is lost.`),
      last && last.output ? h("details", {}, h("summary", { style: "cursor:pointer" }, "Details"), h("pre", { class: "mono", style: "white-space:pre-wrap;overflow-wrap:anywhere;max-height:300px;overflow:auto;margin:8px 0 0" }, last.output)) : null,
      h("div", { style: "display:flex;gap:8px;flex-wrap:wrap" },
        h("button", { class: "btn sm primary", disabled: !!pool.job, onclick: post("resume", "The rebuild continues") }, lost || last ? "Try again" : "Resume"),
        lost && r.role !== "parity" ? h("button", { class: "btn sm danger", disabled: !!pool.job, onclick: post("accept", `${r.disk} is in the pool`,
          `Put ${r.disk} in the pool without the ${last.lost} file${last.lost > 1 ? "s" : ""} that couldn't be recovered? After the next parity sync they can't be recovered any more.`) }, "Keep what was recovered") : null));
  }

  function settingsBox(pool, reload) {
    const h = P.h;
    const s = { ...pool.settings };
    const num = (k, min, max) => h("input", { type: "number", min, max, value: s[k], oninput: (e) => (s[k] = Number(e.target.value)) });
    const sel = (k, opts) => h("select", { onchange: (e) => (s[k] = isNaN(e.target.value) ? e.target.value : Number(e.target.value)) },
      opts.map(([v, l]) => h("option", { value: v, selected: s[k] === v }, l)));
    return h("div", { class: "stat", style: "display:grid;gap:12px" },
      h("div", { class: "k" }, "Settings"),
      h("div", { class: "st-kv", style: "grid-template-columns:repeat(auto-fill,minmax(220px,1fr))" },
        field("New files go to", sel("createPolicy", Object.entries(pool.policies))),
        field("Keep free on each disk (GB)", num("minFreeGB", 0, 10000)),
        field("Daily parity sync", sel("syncHour", [[-1, "Off"], ...Array.from({ length: 24 }, (_, i) => [i, `${String(i).padStart(2, "0")}:00`])])),
        field("Scrub after the sync on", sel("scrubDay", [[-1, "Never"], ...DAYS.map((d, i) => [i, d])])),
        field("Scrub checks (% of data)", num("scrubPercent", 1, 100)),
        field("Skip sync if more files deleted than", num("deleteThreshold", 0, 1e9))),
      pool.cache ? h("div", { class: "k", style: "margin-top:4px" }, "Cache and mover") : null,
      pool.cache ? h("div", { class: "st-kv", style: "grid-template-columns:repeat(auto-fill,minmax(220px,1fr))" },
        field("Daily mover run", sel("moverHour", [[-1, "Off"], ...Array.from({ length: 24 }, (_, i) => [i, `${String(i).padStart(2, "0")}:00`])])),
        field("Only when the cache is at least (% full)", num("moverThreshold", 0, 100)),
        field("Only move files older than (hours)", num("moverMinAgeHours", 0, 8760)),
        field("Keep free on the cache (GB)", num("cacheReserveGB", 1, 100000)),
        field("Folders that stay on the cache", h("input", { value: (s.keepOnCache || []).join(", "), placeholder: "appdata, system",
          oninput: (e) => (s.keepOnCache = e.target.value.split(",").map((x) => x.trim()).filter(Boolean)) }),
          "Top-level folders in the pool. The mover never touches them, so apps stay fast.")) : null,
      h("div", { class: "foot" }, h("button", { class: "btn primary", onclick: async (e) => {
        e.target.disabled = true;
        try { await P.api("PUT", "/storage/pool/settings", s); P.toast("Pool settings saved"); reload(); } catch (ex) { P.toast(ex.message, true); }
        e.target.disabled = false;
      } }, "Save settings")));
  }

  function cacheDialog(pool, reload) {
    const h = P.h;
    const sd = pool.system;
    const opts = pool.candidates.map((c) => [c.name, `${c.name} · ${c.label || "no label"} · ${c.fstype} · ${size(c.size)}`]);
    if (sd && !sd.inPool) opts.push(["system", `Free space on ${sd.name}, the system disk${sd.usage ? " · " + size(sd.usage.avail) + " free" : ""}`]);
    if (!opts.length) {
      dialog("Add a cache", () => [h("p", { style: "margin:0" }, "There's no disk ready to be the cache. Format a fast disk (an SSD is best) on the ",
        h("a", { href: "#/storage/disks" }, "Disks tab"), ", then come back.")], null);
      return;
    }
    const req = { partition: opts[0][0] };
    dialog("Add a cache", () => [
      h("p", { style: "margin:0" }, `New files written to ${pool.path} land on the cache first, so writes run at SSD speed and the data disks can sleep. The mover takes them to the data disks on the schedule in Settings.`),
      field("Cache", h("select", { onchange: (e) => (req.partition = e.target.value) }, opts.map(([v, l]) => h("option", { value: v }, l))),
        "It must be empty. A partition is mounted at /mnt/cache."),
      h("div", { class: "st-banner", style: "margin:0" }, "Files on the cache aren't covered by parity until the mover takes them to the data disks."),
    ], async () => {
      await P.api("PUT", "/storage/pool/cache", req);
      P.toast("Cache added"); reload();
    }, "Add cache");
  }

  function cacheSection(pool, reload, parts) {
    const h = P.h;
    const c = pool.cache;
    const canAdd = pool.mergerfs && pool.data.length + (pool.system && pool.system.inPool ? 1 : 0) > 0;
    const moving = pool.job && pool.job.kind === "move";
    parts.push(h("div", { class: "head" }, h("h3", { style: "margin:0" }, "Cache"),
      c ? h("button", { class: "btn sm", disabled: !!pool.job || !pool.rsync, onclick: async (e) => {
        e.target.disabled = true;
        try { await P.api("POST", "/storage/mover"); P.toast("Mover started"); } catch (ex) { P.toast(ex.message, true); }
        reload();
      } }, moving ? "Moving…" : "Move now")
        : h("button", { class: "btn", disabled: !canAdd, title: canAdd ? "" : "Add a data disk first", onclick: () => cacheDialog(pool, reload) }, "Add cache")));
    if (!c) {
      parts.push(h("div", { class: "empty", style: "padding:16px;margin-bottom:20px;text-align:left" },
        "No cache. Add a fast disk, or the system disk's free space, and new files land there first. A mover takes them to the data disks every night."));
      return;
    }
    const cu = c.usage, hl = c.health;
    const lm = pool.lastMove;
    parts.push(h("table", { class: "st-table st-pool", style: "margin-bottom:20px" }, h("tbody", {}, h("tr", {},
      h("td", {}, h("b", {}, "cache"), h("div", { class: "sub" }, c.path)),
      h("td", { class: "hide-sm" }, c.system ? h("div", {}, `Folder on ${pool.system ? pool.system.name : "the system disk"}`) : c.missing ? h("span", { class: "muted" }, "UUID " + c.uuid) : h("div", {}, `${c.device || ""} · ${c.model || c.label || ""}`),
        h("div", { class: "hint" }, moving ? "Mover running…" : lm ? `Mover ${lm.ok ? "ran" : lm.skipped ? "skipped" : "failed"} ${ago(lm.started)}${lm.summary ? " · " + lm.summary : ""}` : "Mover hasn't run yet")),
      h("td", { style: "min-width:170px" }, cu ? h("div", {}, h("div", { class: "hint" }, `${size(cu.used)} of ${size(cu.size)}`),
        h("div", { class: "bar" }, h("i", { style: `width:${(cu.used / cu.size * 100).toFixed(1)}%` }))) : null),
      h("td", {}, h("div", { class: "st-chips", style: "margin:0" },
        c.missing ? h("span", { class: "st-chip bad" }, "Missing") : !c.mounted ? h("span", { class: "st-chip warn" }, "Not mounted") : h("span", { class: "st-chip good" }, "Writes land here"),
        hl && hl.temp ? h("span", { class: "st-chip " + tempClass(hl.temp, "ssd") }, `${hl.temp} °C`) : null,
        hl ? h("span", { class: "st-chip " + (HEALTH[hl.status] || HEALTH.unknown)[1] }, (HEALTH[hl.status] || HEALTH.unknown)[0]) : null)),
      h("td", { class: "act" }, h("button", { class: "btn sm danger", disabled: !!pool.job, onclick: async (e) => {
        if (!confirm("Remove the cache? It must be empty: run the mover first. New files then go straight to the data disks.")) return;
        e.target.disabled = true;
        try { await P.api("DELETE", "/storage/pool/cache"); P.toast("Cache removed"); } catch (ex) { P.toast(ex.message, true); }
        reload();
      } }, "Remove"))))));
  }

  async function poolTab(body, reload) {
    const h = P.h;
    const pool = await P.api("GET", "/storage/pool");
    const parts = [];
    if (!pool.mergerfs || !pool.snapraid || (pool.cache && !pool.rsync)) {
      const missing = [!pool.mergerfs && "mergerfs", !pool.snapraid && "SnapRAID", pool.cache && !pool.rsync && "rsync"].filter(Boolean).join(" and ");
      parts.push(h("div", { class: "st-banner", style: "display:flex;gap:12px;align-items:center;justify-content:space-between" },
        h("span", {}, `The pool needs ${missing}, which aren't installed.`),
        h("button", { class: "btn sm", onclick: async (e) => {
          e.target.disabled = true; e.target.textContent = "Installing…";
          try { await P.api("POST", "/storage/tools/install"); P.toast("Pool tools installed"); } catch (ex) { P.toast(ex.message, true); }
          reload();
        } }, "Install them")));
    }
    const u = pool.usage;
    const prot = pool.parity.length ? `${pool.parity.length} parity disk${pool.parity.length > 1 ? "s" : ""}` : "None";
    const stat = (k, v, sub, cls) => h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v " + (cls || "") }, v), sub ? h("div", { class: "hint" }, sub) : null);
    const ls = pool.lastSync;
    const syncing = pool.job && (pool.job.kind === "sync" || pool.job.kind === "scrub");
    parts.push(h("div", { class: "stats" },
      h("div", { class: "stat" }, h("div", { class: "k" }, "Pool"),
        h("div", { class: "v" }, u ? `${size(u.avail)} free` : pool.data.length || (pool.system && pool.system.inPool) ? "Not mounted" : "Empty"),
        h("div", { class: "hint" }, u ? `${size(u.used)} used of ${size(u.size)} · ` : "", h("code", {}, pool.path)),
        u ? h("div", { class: "bar" }, h("i", { style: `width:${(u.used / u.size * 100).toFixed(1)}%` })) : null),
      stat("Protection", prot, pool.parity.length ? "SnapRAID: one disk per parity can fail and be rebuilt" : "Add a parity disk to survive a disk failure"),
      stat("Last parity sync", syncing ? `${pool.job.kind === "sync" ? "Syncing" : "Scrubbing"}…` : ls ? runText(ls) : "Never",
        syncing ? "started " + ago(pool.job.started) : ls ? `${ago(ls.started)}${ls.summary ? " · " + ls.summary : ""}` : (pool.parity.length ? "Runs on the schedule below" : ""))));
    if (pool.rebuild) parts.push(rebuildBox(pool, reload));
    else {
      const gone = [...pool.data, ...pool.parity].filter((ms) => ms.missing || !ms.mounted);
      if (gone.length) parts.push(h("div", { class: "st-danger", style: "margin-bottom:16px" },
        h("b", {}, `${gone.map((ms) => ms.name).join(" and ")} ${gone.length > 1 ? "are" : "is"} ${gone.every((ms) => ms.missing) ? "missing" : "not mounted"}`),
        h("div", {}, pool.parity.length
          ? "Check the cables and restart the server first. If the disk is dead, connect a new one and press Rebuild next to it. Parity syncs wait until then, so the way back stays open."
          : "Check the cables and restart the server first. The pool has no parity disk, so if the disk is dead its files can only come from a backup.")));
    }
    if (pool.forceEmpty) parts.push(h("div", { class: "st-banner" }, "A data disk was removed, so the next sync rebuilds parity for it. Run Sync now to get protected again sooner."));

    const memberRow = (ms) => {
      const health = ms.health;
      const rebuilding = pool.rebuild && pool.rebuild.disk === ms.name;
      const chips = [rebuilding ? h("span", { class: "st-chip warn" }, pool.job ? "Rebuilding" : "Not rebuilt yet") : null, ms.missing ? h("span", { class: "st-chip bad" }, "Missing") : !ms.mounted ? h("span", { class: "st-chip warn" }, "Not mounted") : null,
        health && health.temp ? h("span", { class: "st-chip " + tempClass(health.temp, "hdd") }, `${health.temp} °C`) : null,
        health ? h("span", { class: "st-chip " + (HEALTH[health.status] || HEALTH.unknown)[1] }, (HEALTH[health.status] || HEALTH.unknown)[0]) : null].filter(Boolean);
      const us = ms.usage;
      return h("tr", {},
        h("td", {}, h("b", {}, ms.name), h("div", { class: "sub" }, ms.path)),
        h("td", { class: "hide-sm" }, ms.missing ? h("span", { class: "muted" }, "UUID " + ms.uuid) : h("div", {}, `${ms.device} · ${ms.model || ""}`, h("div", { class: "sub" }, ms.serial || ""))),
        h("td", { style: "min-width:170px" }, us ? h("div", {}, h("div", { class: "hint" }, `${size(us.used)} of ${size(us.size)}`),
          h("div", { class: "bar" }, h("i", { style: `width:${(us.used / us.size * 100).toFixed(1)}%` }))) : h("span", { class: "hint" }, size(ms.size))),
        h("td", {}, h("div", { class: "st-chips", style: "margin:0" }, chips)),
        h("td", { class: "act" }, needsRebuild(pool, ms) && !(rebuilding && !ms.missing) ? [h("button", { class: "btn sm primary", disabled: !!pool.job || !pool.snapraid, onclick: () => rebuildDialog(pool, ms, reload) }, "Rebuild"), " "] : null,
          h("button", { class: "btn sm danger", disabled: rebuilding && !!pool.job, onclick: async (e) => {
          const msg = rebuilding && ms.role === "data"
            ? `Give up on rebuilding ${ms.name}? What was recovered stays on the new disk, but the rest can't be recovered after the next parity sync.`
            : ms.role === "parity"
            ? `Remove ${ms.name}? The pool loses ${pool.parity.length > 1 ? "one level of" : "its"} parity protection.`
            : `Remove ${ms.name} from the pool? Its files stay on the disk but disappear from ${pool.path}.${pool.parity.length ? " Parity is rebuilt at the next sync." : ""}`;
          if (!confirm(msg)) return;
          e.target.disabled = true;
          try { await P.api("DELETE", "/storage/pool/disks/" + encodeURIComponent(ms.name)); P.toast(`${ms.name} removed from the pool`); } catch (ex) { P.toast(ex.message, true); }
          reload();
        } }, "Remove")));
    };
    const table = (rows, empty) => rows.length ? h("table", { class: "st-table st-pool", style: "margin-bottom:20px" },
      h("thead", {}, h("tr", {}, [["Disk"], ["Device", "hide-sm"], ["Space"], [""], ["", "act"]].map(([c, cls]) => h("th", { class: cls || "" }, c)))), h("tbody", {}, rows))
      : h("div", { class: "empty", style: "padding:20px;margin-bottom:20px" }, empty);

    if (pool.system) {
      const sd = pool.system, su = sd.usage, hl = sd.health;
      parts.push(h("div", { class: "head" }, h("h3", { style: "margin:0" }, "System disk")));
      parts.push(h("table", { class: "st-table st-pool", style: "margin-bottom:20px" }, h("tbody", {}, h("tr", {},
        h("td", {}, h("b", {}, sd.name), h("div", { class: "sub" }, "/")),
        h("td", { class: "hide-sm" }, h("div", {}, sd.model || size(sd.size)),
          h("div", { class: "hint" }, [["Docker", sd.docker], ["App data", sd.appBytes], sd.inPool ? ["Pool files", sd.poolBytes] : null].filter((x) => x && x[1] >= 0)
            .map(([k, v]) => `${k} ${size(v)}`).join(" · ") || "Debian, Docker and app data")),
        h("td", { style: "min-width:170px" }, su ? h("div", {}, h("div", { class: "hint" }, `${size(su.used)} of ${size(su.size)} · ${size(su.avail)} free`),
          h("div", { class: "bar" }, h("i", { style: `width:${(su.used / su.size * 100).toFixed(1)}%` }))) : null),
        h("td", {}, h("div", { class: "st-chips", style: "margin:0" }, sd.inPool
          ? h("span", { class: "st-chip good", title: `New pool files go here while it has more than ${sd.reserveGB} GB free` }, `disk0 · keeps ${sd.reserveGB} GB free`)
          : h("span", { class: "st-chip sys" }, "Not in pool"),
          hl && hl.temp ? h("span", { class: "st-chip " + tempClass(hl.temp, "ssd") }, `${hl.temp} °C`) : null,
          hl ? h("span", { class: "st-chip " + (HEALTH[hl.status] || HEALTH.unknown)[1] }, (HEALTH[hl.status] || HEALTH.unknown)[0]) : null)),
        h("td", { class: "act" }, sd.inPool
          ? [h("button", { class: "btn sm", onclick: () => systemDialog(pool, reload) }, "Reserve"), " ",
            h("button", { class: "btn sm danger", onclick: async (e) => {
              if (!confirm(`Take ${sd.name} out of the pool? Its files stay in ${sd.path} but leave ${pool.path}.`)) return;
              e.target.disabled = true;
              try { await P.api("PUT", "/storage/pool/system", { inPool: false, reserveGB: sd.reserveGB }); P.toast(`${sd.name} left the pool`); } catch (ex) { P.toast(ex.message, true); }
              reload();
            } }, "Remove")]
          : h("button", { class: "btn sm", disabled: !pool.mergerfs, onclick: () => systemDialog(pool, reload) }, "Use in pool"))))));
    }
    parts.push(h("div", { class: "head" }, h("h3", { style: "margin:0" }, "Data disks"),
      h("button", { class: "btn primary", disabled: !pool.mergerfs || !!pool.rebuild, onclick: () => addDiskDialog(pool, reload) }, "Add disk")));
    parts.push(pool.data.length || (pool.system && pool.system.inPool) ? (pool.data.length ? table(pool.data.map(memberRow), "") : h("div", { class: "empty", style: "padding:16px;margin-bottom:20px;text-align:left" },
        `The pool is the system disk's free space for now. Add more disks any time; they join ${pool.path} and their files show up there.`))
      : h("div", { class: "empty", style: "padding:20px;margin-bottom:20px;text-align:left;display:grid;gap:10px" },
        h("div", { style: "color:var(--text)" }, "No data disks yet. Add disks of any size and they join into one folder, ", h("code", {}, pool.path), "."),
        pool.candidates.length ? h("div", {}, `${pool.candidates.length} partition${pool.candidates.length > 1 ? "s are" : " is"} ready: press Add disk.`) : nextSteps(pool)));

    cacheSection(pool, reload, parts);

    const job = (kind, label) => h("button", { class: "btn sm", disabled: !!pool.job || !!pool.rebuild || !pool.snapraid || !pool.parity.length || !(pool.data.length || (pool.system && pool.system.inPool)), onclick: async (e) => {
      e.target.disabled = true;
      try { await P.api("POST", "/storage/parity/" + kind); P.toast(`Parity ${kind} started`); } catch (ex) { P.toast(ex.message, true); }
      reload();
    } }, label);
    parts.push(h("div", { class: "head" }, h("h3", { style: "margin:0" }, "Parity"),
      h("div", { style: "display:flex;gap:6px;flex-wrap:wrap" }, job("sync", "Sync now"), job("scrub", "Scrub now"),
        h("button", { class: "btn sm", disabled: !pool.snapraid || !pool.parity.length, onclick: async (e) => {
          e.target.disabled = true;
          try { const r = await P.api("GET", "/storage/parity/status"); P.modal("SnapRAID status", r.output); } catch (ex) { P.toast(ex.message, true); }
          e.target.disabled = false;
        } }, "Status report"))));
    parts.push(table(pool.parity.map(memberRow), "No parity disk. Without one, a failed disk loses the files on it (the other disks are fine)."));

    const runs = [["Last sync", pool.lastSync], ["Last scrub", pool.lastScrub], ["Last move", pool.lastMove], ["Last rebuild", pool.rebuild ? null : pool.lastRebuild]].filter(([, r]) => r);
    if (runs.length) parts.push(h("div", { style: "display:grid;gap:8px;margin-bottom:20px" }, runs.map(([k, r]) => h("details", { class: "stat" },
      h("summary", { style: "cursor:pointer;display:flex;gap:8px;align-items:center;flex-wrap:wrap" }, h("b", {}, k), h("span", { class: "st-chip " + runClass(r) }, runText(r)),
        h("span", { class: "hint" }, `${new Date(r.started).toLocaleString()}${r.auto ? " · scheduled" : ""}${r.summary ? " · " + r.summary : ""}`)),
      r.output ? h("pre", { class: "mono", style: "white-space:pre-wrap;max-height:300px;overflow:auto;margin:10px 0 0" }, r.output) : null))));
    parts.push(settingsBox(pool, reload));
    body.replaceChildren(...parts);
    if (pool.job) setTimeout(() => { if (body.isConnected && location.hash.startsWith("#/storage/pool")) reload(); }, pool.job.kind === "rebuild" ? 5000 : 10000);
  }

  // Other modules add tabs with P.storageTabs.push([id, label, fn(body, reload)]) (netmounts.js).
  const BASE_TABS = [["disks", "Disks", disksTab], ["pool", "Pool", poolTab], ["mounts", "Mounts", mountsTab]];

  async function page(view, arg) {
    const h = P.h;
    const TABS = [...BASE_TABS, ...(P.storageTabs || [])];
    const tab = TABS.find((t) => t[0] === arg) || TABS[0];
    const body = h("div", {}, h("p", { class: "muted" }, "Loading…"));
    const reload = () => page(view, tab[0]);
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Storage"), h("button", { class: "btn", onclick: reload }, "Refresh")),
      h("nav", { class: "st-tabs" }, ...TABS.map(([id, label]) => h("a", { href: "#/storage/" + id, class: id === tab[0] ? "on" : "" }, label)),
        h("a", { href: "#/shares", title: "SMB shares live on their own page" }, "Shares ↗")),
      body);
    try { await tab[2](body, reload); } catch (e) { body.replaceChildren(h("p", { class: "err" }, e.message)); }
  }

  P.pages.storage = page;
  P.nav.push({ page: "storage", label: "Storage", order: 25 });

  // Dashboard: only speaks up when a disk needs attention.
  P.dashboardSections.push(async () => {
    let ov;
    try { ov = await P.api("GET", "/storage/disks"); } catch { return null; }
    const bad = ov.disks.filter((d) => d.smart && (d.smart.status === "warning" || d.smart.status === "failing"));
    if (!bad.length) return null;
    const h = P.h;
    return h("div", { class: "st-banner", style: "margin-bottom:24px" }, `Disk health: ${bad.map((d) => `${d.name} (${d.smart.status === "failing" ? "failing" : (d.smart.warnings || []).join(", ")})`).join("; ")}. `,
      h("a", { href: "#/storage" }, "Open Storage"));
  });
})();
