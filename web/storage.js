"use strict";
// storage module: disks with S.M.A.R.T. health and temperatures, format,
// mount/unmount, and the list of mounts. Backend: internal/storage.
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.st-tabs{display:flex;gap:6px;margin-bottom:16px;flex-wrap:wrap}
.st-tabs a{color:var(--muted);text-decoration:none;padding:6px 14px;border:1px solid var(--line);border-radius:99px;font-size:13px}
.st-tabs a:hover{color:var(--text);border-color:#34405a}.st-tabs a.on{color:var(--text);border-color:var(--indigo);background:#1c1f3d}
.st-banner{border:1px solid #5a4a1a;background:#2a2410;color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:16px}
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
.st-chip.good{color:var(--green);border-color:#1f5134}.st-chip.warn{color:var(--amber);border-color:#5a4a1a}.st-chip.bad{color:var(--red);border-color:#5a2424}.st-chip.sys{color:var(--indigo);border-color:#33357a}
.st-meta{display:grid;grid-template-columns:repeat(auto-fill,minmax(170px,1fr));gap:4px 16px;margin-top:12px;font-size:12px}
.st-meta div{color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.st-meta span{color:var(--text);font-family:ui-monospace,monospace}
.st-acts{display:grid;gap:6px;justify-items:stretch;min-width:120px}.st-acts button:disabled,.st-dlg button:disabled{cursor:not-allowed}
.st-parts{grid-column:2/4;display:grid;gap:6px}
.st-segs{display:flex;height:8px;border-radius:4px;overflow:hidden;background:var(--panel2);gap:2px}
.st-segs i{display:block;height:100%;background:#2b3550;position:relative;min-width:4px}.st-segs i b{position:absolute;inset:0 auto 0 0;background:var(--grad)}
.st-part{display:grid;grid-template-columns:minmax(90px,auto) 1fr auto;gap:12px;align-items:center;background:var(--panel2);border-radius:8px;padding:7px 10px;font-size:13px}
.st-part .mono{color:var(--muted)}.st-part .use{display:grid;gap:4px;min-width:0}.st-part .bar{margin:0;height:5px}
.st-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.st-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.st-table td{padding:9px 12px;border-bottom:1px solid var(--line);vertical-align:middle}.st-table tr:last-child td{border-bottom:0}
.st-table td.act{text-align:right;white-space:nowrap}.st-table .sub{font-size:12px;color:var(--muted);font-family:ui-monospace,monospace}
.st-table tr.watch td{background:#1a1d33}.st-table tr.bad td{background:#2a1515;color:var(--red)}
.st-dlg{border:1px solid var(--line);border-radius:14px;background:var(--panel);color:var(--text);padding:0;width:min(760px,95vw);max-height:90vh}
.st-dlg::backdrop{background:#000a}.st-dlg form{padding:20px;display:grid;gap:14px}.st-dlg h3{margin:0}
.st-danger{border:1px solid #5a2424;background:#2a1515;color:#fca5a5;border-radius:10px;padding:12px 14px;display:grid;gap:4px}
.st-danger b{color:var(--red)}
.st-chk{display:flex;gap:8px;align-items:center}.st-chk input{width:auto}
.st-kv{display:grid;grid-template-columns:repeat(auto-fill,minmax(150px,1fr));gap:10px}
.st-kv div{background:var(--panel2);border-radius:10px;padding:10px 12px}.st-kv .k{font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted)}.st-kv .v{font-size:17px;margin-top:2px}
.st-kv .bad .v{color:var(--red)}
.st-scroll{max-height:42vh;overflow:auto;border-radius:12px}
@media(max-width:760px){.st-disk{grid-template-columns:1fr}.st-parts{grid-column:1}.st-acts{grid-auto-flow:column}.st-table .hide-sm{display:none}}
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
      else if (!m && !p.holder && p.fstype && !["swap", "LVM2_member", "linux_raid_member", "crypto_LUKS", "zfs_member"].includes(p.fstype))
        act = h("button", { class: "btn sm", onclick: () => mountDialog(p, ov, reload) }, "Mount");
      return h("div", { class: "st-part" },
        h("div", {}, h("div", {}, p.label || p.name), h("div", { class: "mono" }, p.label ? p.name : "")),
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
        m.readOnly ? h("span", { class: "st-chip warn" }, "Read-only") : null].filter(Boolean);
      return h("tr", {},
        h("td", {}, h("div", {}, m.target), h("div", { class: "sub" }, m.source)),
        h("td", { class: "hide-sm" }, m.fstype),
        h("td", { style: "min-width:180px" }, u ? h("div", {}, h("div", { class: "hint" }, `${size(u.used)} of ${size(u.size)} · ${size(u.avail)} free`),
          h("div", { class: "bar" }, h("i", { style: `width:${pct.toFixed(1)}%` }))) : h("span", { class: "muted" }, "–")),
        h("td", {}, h("div", { class: "st-chips", style: "margin:0" }, flags)),
        h("td", { class: "act" }, m.unmountable ? h("button", { class: "btn sm", onclick: (e) => unmount(m.target, reload, e) }, "Unmount") : null));
    });
    body.replaceChildren(
      h("p", { class: "muted" }, "Filesystems mounted on this server: disks, pools and network shares. Mount new disks from the Disks tab."),
      rows.length ? h("table", { class: "st-table" }, h("thead", {}, h("tr", {}, ["Mountpoint", ["Type", "hide-sm"], "Space", "", ""].map((c) =>
        Array.isArray(c) ? h("th", { class: c[1] }, c[0]) : h("th", {}, c)))), h("tbody", {}, rows))
        : h("div", { class: "empty" }, "Nothing mounted."));
  }

  const TABS = [["disks", "Disks", disksTab], ["mounts", "Mounts", mountsTab]];

  async function page(view, arg) {
    const h = P.h;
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
