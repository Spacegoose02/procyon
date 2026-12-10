"use strict";
// vms module: KVM virtual machines (libvirt), a noVNC console in the browser,
// the ISO library, and System Devices for GPU/PCI passthrough (IOMMU groups,
// vfio-pci at boot, CPU pinning). Backend: internal/vms. See docs/VMS.md.
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.vm-tabs{display:flex;gap:6px;margin-bottom:16px;flex-wrap:wrap}
.vm-tabs a{color:var(--muted);text-decoration:none;padding:6px 14px;border:1px solid var(--line);border-radius:99px;font-size:13px}
.vm-tabs a:hover{color:var(--text);border-color:var(--line-hi)}.vm-tabs a.on{color:var(--text);border-color:var(--indigo);background:var(--sel)}
.vm-banner{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:12px;display:flex;gap:12px;align-items:center;justify-content:space-between;flex-wrap:wrap}
.vm-banner.ok{border-color:var(--ok-line);background:var(--ok-bg);color:var(--green)}
.vm-list{display:grid;gap:10px;margin-bottom:24px}
.vm-card{background:var(--panel);border:1px solid var(--line);border-radius:14px;padding:14px 16px;display:grid;grid-template-columns:auto 1fr auto;gap:14px;align-items:center}
.vm-ico{width:46px;height:46px;border-radius:12px;background:var(--panel2);border:1px solid var(--line);display:grid;place-items:center;font-size:11px;font-weight:700;letter-spacing:.06em;color:var(--muted);position:relative}
.vm-ico i{position:absolute;right:-3px;bottom:-3px;width:12px;height:12px;border-radius:50%;border:2px solid var(--panel);background:var(--muted)}
.vm-ico i.running{background:var(--green)}.vm-ico i.paused{background:var(--amber)}
.vm-card .t{font-size:16px;font-weight:600;display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.vm-meta{display:flex;flex-wrap:wrap;gap:6px;margin-top:6px}
.vm-chip{font-size:12px;padding:2px 9px;border-radius:99px;border:1px solid var(--line);color:var(--muted)}
.vm-chip.gpu{color:var(--mint);border-color:var(--mint-line)}.vm-chip.run{color:var(--green);border-color:var(--ok-line)}.vm-chip.warn{color:var(--amber);border-color:var(--warn-line)}
.vm-acts{display:flex;gap:6px;flex-wrap:wrap;justify-content:flex-end;position:relative}
.vm-menu{position:absolute;right:0;top:calc(100% + 4px);z-index:5;background:var(--panel2);border:1px solid var(--line);border-radius:10px;padding:5px;display:grid;min-width:180px;box-shadow:0 10px 30px #0008}
.vm-menu button{background:none;border:0;color:var(--text);text-align:left;padding:8px 10px;border-radius:6px;cursor:pointer;font:inherit}
.vm-menu button:hover{background:var(--sel)}.vm-menu button.danger{color:var(--red)}
.vm-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden;margin-bottom:20px}
.vm-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:9px 12px;border-bottom:1px solid var(--line)}
.vm-table td{padding:8px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.vm-table tr:last-child td{border-bottom:0}.vm-table td.act{text-align:right;white-space:nowrap}
.vm-table tr.grp td{background:var(--panel2);font-size:12px;color:var(--muted);padding:6px 12px}
.vm-table .mono{font-family:ui-monospace,monospace;font-size:12px}
.vm-table input[type=checkbox]{width:auto}
.pill.vfio{color:var(--green);border-color:var(--ok-line)}
.vm-dlg{border:1px solid var(--line);border-radius:14px;background:var(--panel);color:var(--text);padding:0;width:min(860px,96vw);max-height:92vh}
.vm-dlg::backdrop{background:#000a}.vm-dlg form{padding:18px;display:grid;gap:14px}.vm-dlg h3{margin:0}
.vm-dlg fieldset{border:1px solid var(--line);border-radius:10px;padding:12px;display:grid;gap:10px;margin:0;min-width:0}
.vm-dlg legend{color:var(--muted);font-size:12px;text-transform:uppercase;letter-spacing:.06em;padding:0 6px}
.vm-row{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:10px}
.vm-line{display:grid;grid-template-columns:1fr 110px 110px auto;gap:8px;align-items:end}
.vm-line.net{grid-template-columns:150px 1fr 1fr auto}
.vm-presets{display:flex;gap:6px;flex-wrap:wrap}
.vm-chk{display:flex;gap:8px;align-items:center}.vm-chk input{width:auto;margin:0}
.vm-pins{display:flex;flex-wrap:wrap;gap:6px}
.vm-core{border:1px solid var(--line);border-radius:8px;padding:4px;display:flex;gap:4px}
.vm-core button{min-width:34px;background:var(--panel2);border:1px solid var(--line);color:var(--muted);border-radius:6px;padding:4px 6px;cursor:pointer;font:12px ui-monospace,monospace}
.vm-core button.on{background:var(--sel);border-color:var(--indigo);color:var(--text)}
.vm-core button.used{border-style:dashed}
.vm-devs{display:grid;gap:4px;max-height:220px;overflow:auto}
.vm-devs label{display:flex;gap:8px;align-items:flex-start;padding:6px 8px;border-radius:8px;background:var(--panel2);font-size:13px}
.vm-devs input{width:auto;margin-top:2px}.vm-devs small{color:var(--muted);display:block}
.vm-con{position:fixed;inset:0;z-index:50;background:#000;display:flex;flex-direction:column}
.vm-con-bar{position:relative;z-index:1;display:flex;gap:8px;align-items:center;padding:6px 10px;background:var(--panel);border-bottom:1px solid var(--line);flex-wrap:wrap}
.vm-con-bar .st{color:var(--muted);font-size:12px;margin-right:auto}
.vm-con-screen{flex:1;min-height:0;overflow:hidden;position:relative}
.vm-dl{display:grid;grid-template-columns:1fr 1fr auto;gap:8px;align-items:end}
.vm-prog{height:6px;background:var(--panel2);border-radius:3px;overflow:hidden;min-width:120px}.vm-prog i{display:block;height:100%;background:var(--grad)}
.vm-cpus{display:flex;flex-wrap:wrap;gap:6px}
.vm-cpus span{font:12px ui-monospace,monospace;border:1px solid var(--line);border-radius:6px;padding:3px 7px;color:var(--muted)}
.vm-cpus span b{color:var(--mint);font-weight:500}
@media(max-width:760px){.vm-card{grid-template-columns:auto 1fr}.vm-acts{grid-column:1/-1;justify-content:flex-start}
 .vm-line,.vm-line.net,.vm-dl{grid-template-columns:1fr 1fr}.vm-table .hide-sm{display:none}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const enc = encodeURIComponent;
  // replaceChildren without the null/false placeholders that h() would skip.
  const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  const OS = { linux: "Linux", windows: "Windows", other: "Other" };
  const KIND = { gpu: "GPU", audio: "Audio", usb: "USB controller", network: "Network", storage: "Storage", bridge: "Bridge", other: "Other" };
  const gib = (mib) => (mib >= 1024 ? +(mib / 1024).toFixed(1) + " GiB" : mib + " MiB");

  function dialog(title, build, onSubmit, submitLabel = "Save", cls = "") {
    const h = P.h;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, submitLabel);
    const dlg = h("dialog", { class: "vm-dlg " + cls, onclose: () => dlg.remove() });
    dlg.append(h("form", { method: "dialog", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = ""; btn.disabled = true;
        try { await onSubmit(); dlg.close(); } catch (ex) { err.textContent = ex.message; }
        btn.disabled = false;
      } },
      h("h3", {}, title), ...build(), err,
      h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"), btn)));
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }
  const field = (label, input, hint) => P.h("label", { class: "hint" }, label, input, hint ? P.h("div", { class: "hint", style: "margin-top:4px" }, hint) : null);
  const select = (value, options, onchange) => P.h("select", { onchange: (e) => onchange(e.target.value) },
    options.map(([v, label]) => P.h("option", { value: v, selected: v === value ? "" : null }, label)));

  // ---------- console (noVNC) ----------
  let RFB = null;
  async function openConsole(name) {
    const h = P.h;
    if (!RFB) RFB = (await import("./vendor/novnc/core/rfb.js")).default;
    const status = h("span", { class: "st" }, "Connecting to " + name + "…");
    const screen = h("div", { class: "vm-con-screen" });
    let rfb;
    const close = () => { try { rfb && rfb.disconnect(); } catch { /* already closed */ } wrap.remove(); document.removeEventListener("keydown", esc); };
    const esc = (e) => { if (e.key === "Escape" && e.ctrlKey) close(); };
    const scaleBtn = h("button", { class: "btn sm", onclick: () => { rfb.scaleViewport = !rfb.scaleViewport; scaleBtn.textContent = rfb.scaleViewport ? "Actual size" : "Fit to window"; } }, "Actual size");
    const wrap = h("div", { class: "vm-con" },
      h("div", { class: "vm-con-bar" }, h("b", {}, name), status,
        h("button", { class: "btn sm", title: "Send Ctrl+Alt+Del", onclick: () => rfb.sendCtrlAltDel() }, "Ctrl+Alt+Del"),
        scaleBtn,
        h("button", { class: "btn sm", onclick: () => (document.fullscreenElement ? document.exitFullscreen() : wrap.requestFullscreen()) }, "Full screen"),
        h("button", { class: "btn sm", onclick: close }, "Close")),
      screen);
    document.body.append(wrap);
    document.addEventListener("keydown", esc);
    const url = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/api/vms/console/" + enc(name);
    rfb = new RFB(screen, url, { wsProtocols: ["binary"] });
    rfb.scaleViewport = true;
    rfb.resizeSession = false;
    rfb.background = "#000";
    rfb.addEventListener("connect", () => { status.textContent = "Connected. Click the screen to type. Ctrl+Esc closes."; rfb.focus(); });
    rfb.addEventListener("disconnect", (e) => { status.textContent = e.detail.clean ? "Disconnected." : "Connection lost. Is the VM running?"; });
    rfb.addEventListener("desktopname", (e) => { status.title = e.detail.name; });
  }

  // ---------- create / edit ----------
  async function vmDialog(st, existing, reload) {
    const h = P.h;
    const [isoRes, devs] = await Promise.all([P.api("GET", "/vms/isos"), P.api("GET", "/vms/devices").catch(() => null)]);
    const isos = isoRes.isos;
    const v = existing ? structuredClone(existing) : {
      name: "", description: "", os: "linux", cpus: 2, memoryMiB: 4096, firmware: "uefi", tpm: false,
      iso: "", driversIso: "", disks: [{ path: "", sizeGiB: 32, bus: "" }],
      networks: [{ type: "network", source: (st.networks || []).includes("default") ? "default" : (st.networks || [])[0] || "default" }],
      hostDevices: [], usbDevices: [], cpuPins: [], vnc: true, autostart: false,
    };
    for (const k of ["disks", "networks", "hostDevices", "usbDevices", "cpuPins"]) v[k] ||= [];

    const cpus = h("input", { type: "number", min: 1, max: 256, value: v.cpus, oninput: (e) => { v.cpus = +e.target.value; if (v.cpuPins.length && v.cpuPins.length !== v.cpus) { v.cpuPins = []; drawPins(); } } });
    const mem = h("input", { type: "number", min: 0.25, step: 0.25, value: v.memoryMiB / 1024, oninput: (e) => (v.memoryMiB = Math.round(+e.target.value * 1024)) });
    const fw = select(v.firmware, [["uefi", "UEFI (OVMF)"], ["uefi-secure", "UEFI with Secure Boot"], ["bios", "BIOS (SeaBIOS)"]], (x) => (v.firmware = x));
    const tpm = h("input", { type: "checkbox", checked: v.tpm, onchange: (e) => (v.tpm = e.target.checked) });
    const isoOpts = [["", "None"], ...isos.map((i) => [i.path, i.name])];
    const isoSel = h("span", {}), drvSel = h("span", {});
    const drawIsos = () => {
      fill(isoSel, select(v.iso, isoOpts, (x) => (v.iso = x)));
      fill(drvSel, select(v.driversIso, isoOpts, (x) => (v.driversIso = x)));
    };
    drawIsos();

    const preset = (os, n, memG, diskG, firmware, tpmOn) => {
      v.os = os; v.cpus = n; v.memoryMiB = memG * 1024; v.firmware = firmware; v.tpm = tpmOn;
      if (!existing && v.disks.length === 1 && !v.disks[0].path) v.disks[0].sizeGiB = diskG;
      if (os === "windows" && !v.driversIso) { const w = isos.find((i) => /virtio-win/i.test(i.name)); if (w) v.driversIso = w.path; }
      if (os === "windows" && !v.iso) { const w = isos.find((i) => /win/i.test(i.name) && !/virtio/i.test(i.name)); if (w) v.iso = w.path; }
      cpus.value = n; mem.value = memG; fw.value = firmware; tpm.checked = tpmOn; osSel.value = os;
      v.cpuPins = []; drawPins(); drawDisks(); drawIsos();
    };
    const osSel = select(v.os, Object.entries(OS), (x) => (v.os = x));

    // disks
    const disks = h("div", { style: "display:grid;gap:8px" });
    const drawDisks = () => fill(disks, ...v.disks.map((d, i) => h("div", { class: "vm-line" },
      field(`Disk ${i + 1}`, h("input", { value: d.path, placeholder: existing ? "" : `Automatic: ${st.settings.diskDir}/<name>/vdisk${i + 1}.qcow2`, disabled: !!(existing && existing.disks[i] && existing.disks[i].path === d.path && d.path),
        oninput: (e) => (d.path = e.target.value.trim()) })),
      field("Size (GiB)", h("input", { type: "number", min: 1, value: d.sizeGiB || "", placeholder: "existing", oninput: (e) => (d.sizeGiB = +e.target.value || 0) })),
      field("Bus", select(d.bus || "", [["", "Auto"], ["virtio", "VirtIO"], ["sata", "SATA"], ["scsi", "SCSI"]], (x) => (d.bus = x))),
      h("button", { class: "btn sm", type: "button", title: "Detach this disk (the file is kept)", onclick: () => { v.disks.splice(i, 1); drawDisks(); } }, "✕"))),
      v.disks.length < 8 ? h("div", {}, h("button", { class: "btn sm", type: "button", onclick: () => { v.disks.push({ path: "", sizeGiB: 32, bus: "" }); drawDisks(); } }, "Add disk")) : null);
    drawDisks();

    // networks
    const nets = h("div", { style: "display:grid;gap:8px" });
    const sources = (type) => (type === "network" ? st.networks || [] : type === "bridge" ? st.bridges || [] : st.ifaces || []);
    const drawNets = () => fill(nets, ...v.networks.map((n, i) => {
      const src = sources(n.type);
      const srcSel = src.length ? select(n.source, src.map((s) => [s, s]), (x) => (n.source = x)) : h("input", { value: n.source, placeholder: n.type === "bridge" ? "br0" : n.type === "direct" ? "eth0" : "default", oninput: (e) => (n.source = e.target.value.trim()) });
      if (src.length && !src.includes(n.source)) n.source = src[0];
      return h("div", { class: "vm-line net" },
        field("Type", select(n.type, [["network", "NAT (libvirt)"], ["bridge", "Bridge"], ["direct", "Direct (macvtap)"]], (x) => { n.type = x; n.source = ""; drawNets(); })),
        field(n.type === "network" ? "Network" : n.type === "bridge" ? "Bridge" : "Host interface", srcSel),
        field("MAC", h("input", { value: n.mac || "", placeholder: "Generated", oninput: (e) => (n.mac = e.target.value.trim()) })),
        h("button", { class: "btn sm", type: "button", onclick: () => { v.networks.splice(i, 1); drawNets(); } }, "✕"));
    }), v.networks.length < 4 ? h("div", {}, h("button", { class: "btn sm", type: "button", onclick: () => { v.networks.push({ type: "network", source: "default" }); drawNets(); } }, "Add network card")) : null,
    h("div", { class: "hint" }, "NAT works everywhere. Bridge and Direct put the VM on your LAN with its own address. Direct is like Docker's macvlan: the VM can't reach this server itself."));
    drawNets();

    // CPU pinning
    const pins = h("div", {});
    const pinnedBy = {};
    for (const other of st.vmSpecs || []) if (!existing || other.name !== existing.name) for (const c of other.cpuPins || []) pinnedBy[c] = other.name;
    const drawPins = () => {
      if (!devs || !devs.cpus.length) { fill(pins, h("div", { class: "hint" }, "CPU layout unavailable.")); return; }
      fill(pins, h("div", { class: "vm-pins" }, devs.cpus.map((c) => h("div", { class: "vm-core", title: `Core ${c.core}` },
        c.threads.map((t) => h("button", { type: "button", class: (v.cpuPins.includes(t) ? "on" : "") + (pinnedBy[t] ? " used" : ""), title: pinnedBy[t] ? `Also pinned by ${pinnedBy[t]}` : `CPU ${t}`,
          onclick: () => {
            v.cpuPins = v.cpuPins.includes(t) ? v.cpuPins.filter((x) => x !== t) : [...v.cpuPins, t].sort((a, b) => a - b);
            if (v.cpuPins.length) { v.cpus = v.cpuPins.length; cpus.value = v.cpus; }
            drawPins();
          } }, String(t)))))),
      h("div", { class: "hint", style: "margin-top:6px" }, v.cpuPins.length ? `Pinned to CPUs ${v.cpuPins.join(", ")}, one per vCPU.` : "Not pinned: the VM's vCPUs float across all host CPUs. Click CPUs to pin. Pick both threads of a core together, and leave core 0 for the host."));
    };
    drawPins();

    // passthrough
    const pciBox = h("div", {});
    const drawPCI = () => {
      if (!devs) { fill(pciBox, h("div", { class: "hint" }, "Couldn't read PCI devices.")); return; }
      const cand = devs.pci.filter((d) => d.kind !== "bridge" && (["gpu", "audio", "usb", "network", "storage"].includes(d.kind) || v.hostDevices.includes(d.address)));
      if (!cand.length) { fill(pciBox, h("div", { class: "hint" }, "No PCI devices to pass through.")); return; }
      fill(pciBox, 
        devs.iommu ? null : h("div", { class: "vm-banner" }, "The IOMMU is off, so passthrough won't work yet. Turn it on from the System Devices tab."),
        h("div", { class: "vm-devs" }, cand.map((d) => h("label", {},
          h("input", { type: "checkbox", checked: v.hostDevices.includes(d.address), onchange: (e) => {
            const group = devs.iommu && d.group >= 0 ? devs.pci.filter((x) => x.group === d.group && x.kind !== "bridge").map((x) => x.address) : [d.address];
            v.hostDevices = e.target.checked ? [...new Set([...v.hostDevices, ...group])] : v.hostDevices.filter((x) => !group.includes(x));
            if (v.hostDevices.length === 0) v.vnc = true;
            drawPCI(); vncChk.checked = v.vnc;
          } }),
          h("span", {}, `${KIND[d.kind] || d.kind}: ${d.name || d.id}`, d.bootVga ? " (host's boot GPU)" : "",
            h("small", {}, `${d.address} · ${d.id} · group ${d.group < 0 ? "?" : d.group} · driver ${d.driver || "none"}${d.usedBy && (!existing || d.usedBy !== existing.name) ? " · used by " + d.usedBy : ""}`)))) ),
        h("div", { class: "hint" }, "Ticking a device also ticks the rest of its IOMMU group (a GPU's HDMI audio, for example), because they can only move together."));
    };
    drawPCI();
    const usbBox = h("div", { class: "vm-devs" }, devs && devs.usb.length ? devs.usb.map((u) => h("label", {},
      h("input", { type: "checkbox", checked: v.usbDevices.includes(u.id), onchange: (e) => { v.usbDevices = e.target.checked ? [...v.usbDevices, u.id] : v.usbDevices.filter((x) => x !== u.id); } }),
      h("span", {}, u.name, h("small", {}, `${u.id} · bus ${u.bus}`)))) : h("div", { class: "hint" }, "No USB devices found."));
    const vncChk = h("input", { type: "checkbox", checked: v.vnc, onchange: (e) => (v.vnc = e.target.checked) });

    dialog(existing ? "Edit VM " + existing.name : "Create VM", () => [
      existing ? h("div", { class: "hint" }, "Changes apply the next time the VM starts.") : h("div", { class: "vm-presets" },
        h("span", { class: "hint", style: "align-self:center" }, "Start from:"),
        h("button", { class: "btn sm", type: "button", onclick: () => preset("linux", 2, 4, 32, "uefi", false) }, "Linux"),
        h("button", { class: "btn sm", type: "button", onclick: () => preset("windows", 4, 8, 64, "uefi-secure", true) }, "Windows 11"),
        h("button", { class: "btn sm", type: "button", onclick: () => preset("windows", 4, 8, 64, "uefi", false) }, "Windows 10"),
        h("button", { class: "btn sm", type: "button", onclick: () => preset("other", 2, 2, 16, "bios", false) }, "Other")),
      h("fieldset", {}, h("legend", {}, "Basics"),
        h("div", { class: "vm-row" },
          field("Name", h("input", { required: true, value: v.name, disabled: !!existing, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]*", maxlength: 63, placeholder: "debian", oninput: (e) => (v.name = e.target.value) })),
          field("Operating system", osSel),
          field("vCPUs", cpus),
          field("Memory (GiB)", mem)),
        field("Description", h("input", { value: v.description || "", maxlength: 500, placeholder: "Optional", oninput: (e) => (v.description = e.target.value) })),
        h("div", { class: "vm-row" },
          field("Install ISO", isoSel, isos.length ? null : h("span", {}, "The ISO library is empty. ", h("a", { href: "#/vms/isos" }, "Add an ISO"), ".")),
          field("Drivers ISO", drvSel, "Optional. For Windows, virtio-win."))),
      h("fieldset", {}, h("legend", {}, "Disks"), disks),
      h("fieldset", {}, h("legend", {}, "Network"), nets),
      h("details", { open: !!(v.hostDevices.length || v.usbDevices.length) || null }, h("summary", { style: "cursor:pointer" }, "GPU, PCI and USB passthrough"),
        h("fieldset", { style: "margin-top:10px" }, h("legend", {}, "PCI devices"), pciBox,
          h("label", { class: "vm-chk hint" }, vncChk, "Browser console (VNC). Turn it off once a passed-through GPU drives a monitor.")),
        h("fieldset", { style: "margin-top:10px" }, h("legend", {}, "USB devices"), usbBox)),
      h("details", { open: !!v.cpuPins.length || null }, h("summary", { style: "cursor:pointer" }, "CPU pinning"), h("div", { style: "margin-top:10px" }, pins)),
      h("details", {}, h("summary", { style: "cursor:pointer" }, "Advanced"),
        h("div", { style: "display:grid;gap:10px;margin-top:10px" },
          h("div", { class: "vm-row" }, field("Firmware", fw)),
          h("label", { class: "vm-chk hint" }, tpm, "TPM 2.0 (Windows 11 needs it with Secure Boot)"),
          h("label", { class: "vm-chk hint" }, h("input", { type: "checkbox", checked: v.autostart, onchange: (e) => (v.autostart = e.target.checked) }), "Start this VM when the server boots"))),
    ], async () => {
      const body = structuredClone(v);
      body.disks = body.disks.map((d) => ({ path: d.path, sizeGiB: d.sizeGiB || 0, bus: d.bus || "" }));
      if (existing) await P.api("PUT", "/vms/vm/" + enc(existing.name), body);
      else await P.api("POST", "/vms/vm", body);
      P.toast(existing ? `VM ${v.name} saved` : `VM ${v.name} created`); reload();
    }, existing ? "Save" : "Create VM");
  }

  // ---------- VMs tab ----------
  async function vmsTab(view, res, reload) {
    const h = P.h;
    const st = res.status;
    st.vmSpecs = res.vms.filter((x) => x.spec).map((x) => x.spec);
    const act = async (btn, vm, action, msg) => {
      btn.disabled = true;
      try { await P.api("POST", `/vms/vm/${enc(vm.name)}/${action}`); P.toast(msg); } catch (ex) { P.toast(ex.message, true); }
      reload();
    };
    const card = (vm) => {
      const running = vm.state === "running", paused = vm.state === "paused";
      const spec = vm.spec;
      const menu = h("div", { class: "vm-menu hidden" });
      const item = (label, fn, cls) => h("button", { class: cls || "", onclick: (e) => { menu.classList.add("hidden"); fn(e.target); } }, label);
      menu.append(...[
        running ? item("Reboot", (b) => act(b, vm, "reboot", `Rebooting ${vm.name}`)) : null,
        running ? item("Pause", (b) => act(b, vm, "pause", `${vm.name} paused`)) : null,
        running || paused ? item("Force stop", (b) => { if (confirm(`Force ${vm.name} off? Like pulling the plug: unsaved work in the VM is lost.`)) act(b, vm, "stop", `${vm.name} stopped`); }, "danger") : null,
        spec ? item("Edit", () => vmDialog(st, spec, reload)) : null,
        spec ? item("Show libvirt XML", async () => { try { P.modal(vm.name + " domain XML", await P.api("GET", `/vms/vm/${enc(vm.name)}/xml`)); } catch (ex) { P.toast(ex.message, true); } }) : null,
        spec && !running && !paused ? item("Remove", async (b) => {
          if (!confirm(`Remove VM ${vm.name}? Its disk images are kept on disk.`)) return;
          try { const r = await P.api("DELETE", "/vms/vm/" + enc(vm.name)); P.toast(`VM ${vm.name} removed. Disks kept: ${(r.keptDisks || []).join(", ") || "none"}`); } catch (ex) { P.toast(ex.message, true); }
          reload();
        }, "danger") : null,
      ].filter(Boolean));
      const gpu = spec && spec.hostDevices && spec.hostDevices.length;
      const label = (spec && spec.os === "windows") ? "WIN" : (spec && spec.os === "linux") ? "LNX" : "VM";
      return h("div", { class: "vm-card" },
        h("div", { class: "vm-ico" }, label, h("i", { class: vm.state === "running" ? "running" : paused ? "paused" : "" })),
        h("div", {},
          h("div", { class: "t" }, vm.name, !vm.managed ? h("span", { class: "vm-chip", title: "Created outside Procyon. Start, stop and the console work; edit it with virsh." }, "not managed") : null),
          spec && spec.description ? h("div", { class: "hint" }, spec.description) : null,
          h("div", { class: "vm-meta" },
            h("span", { class: "vm-chip " + (running ? "run" : vm.state === "not defined" ? "warn" : "") }, vm.state || "unknown"),
            h("span", { class: "vm-chip" }, `${vm.cpus} vCPU${vm.cpus === 1 ? "" : "s"}${spec && spec.cpuPins && spec.cpuPins.length ? " (pinned)" : ""}`),
            h("span", { class: "vm-chip" }, gib(vm.memoryMiB)),
            gpu ? h("span", { class: "vm-chip gpu", title: spec.hostDevices.join(", ") }, `${spec.hostDevices.length} PCI passthrough`) : null,
            ...(vm.ips || []).map((ip) => h("span", { class: "vm-chip" }, ip)),
            vm.autostart ? h("span", { class: "vm-chip" }, "autostart") : null)),
        h("div", { class: "vm-acts" },
          running && (!spec || spec.vnc) ? h("button", { class: "btn sm", onclick: () => openConsole(vm.name).catch((e) => P.toast(e.message, true)) }, "Console") : null,
          running ? h("button", { class: "btn sm", title: "Ask the guest to shut down (ACPI power button)", onclick: (e) => act(e.target, vm, "shutdown", `Shutting down ${vm.name}`) }, "Shut down")
            : paused ? h("button", { class: "btn sm primary", onclick: (e) => act(e.target, vm, "resume", `${vm.name} resumed`) }, "Resume")
              : h("button", { class: "btn sm primary", disabled: !st.installed, onclick: (e) => act(e.target, vm, "start", `${vm.name} started`) }, "Start"),
          menu.children.length ? h("button", { class: "btn sm", title: "More", onclick: (e) => { e.stopPropagation(); document.querySelectorAll(".vm-menu").forEach((m) => m !== menu && m.classList.add("hidden")); menu.classList.toggle("hidden"); } }, "⋯") : null,
          menu));
    };
    document.addEventListener("click", () => document.querySelectorAll(".vm-menu").forEach((m) => m.classList.add("hidden")), { once: true });
    return [
      h("div", { class: "head" }, h("h2", {}, "Virtual machines"),
        h("div", {}, h("button", { class: "btn", onclick: reload }, "Refresh"), " ",
          h("button", { class: "btn primary", disabled: !st.installed, onclick: () => vmDialog(st, null, reload).catch((e) => P.toast(e.message, true)) }, "Create VM"))),
      res.vms.length ? h("div", { class: "vm-list" }, res.vms.map(card))
        : h("div", { class: "empty", style: "padding:24px" }, st.installed ? "No VMs yet. Add an install ISO in the ISO library, then create a VM." : "Install VM support to create virtual machines."),
    ];
  }

  // ---------- ISO library tab ----------
  async function isoTab(view, st, reload) {
    const h = P.h;
    const r = await P.api("GET", "/vms/isos");
    const dl = { url: "", name: "" };
    const active = r.downloads.filter((d) => !d.ended);
    if (active.length) setTimeout(() => { if (location.hash.startsWith("#/vms/isos") && document.body.contains(view.firstChild)) reload(); }, 2000);
    const start = async (url, name) => {
      try { await P.api("POST", "/vms/isos", { url, name }); P.toast("Download started"); } catch (ex) { P.toast(ex.message, true); }
      reload();
    };
    const rows = [
      ...r.downloads.filter((d) => !d.ended || d.error).map((d) => h("tr", {},
        h("td", {}, d.name, h("div", { class: "hint" }, d.error ? h("span", { class: "err" }, d.error) : "Downloading…")),
        h("td", { class: "hide-sm" }, d.total > 0 ? h("div", { class: "vm-prog" }, h("i", { style: `width:${(100 * d.done / d.total).toFixed(1)}%` })) : null),
        h("td", {}, P.fmtBytes(d.done) + (d.total > 0 ? " / " + P.fmtBytes(d.total) : "")), h("td", {}))),
      ...r.isos.map((i) => h("tr", {},
        h("td", {}, i.name, h("div", { class: "hint mono" }, i.path)),
        h("td", { class: "hide-sm" }, new Date(i.modified).toLocaleDateString()),
        h("td", {}, P.fmtBytes(i.size)),
        h("td", { class: "act" }, h("button", { class: "btn sm danger", onclick: async (e) => {
          if (!confirm(`Delete ${i.name} from the ISO library?`)) return;
          e.target.disabled = true;
          try { await P.api("DELETE", "/vms/isos/" + enc(i.name)); P.toast(`${i.name} deleted`); } catch (ex) { P.toast(ex.message, true); }
          reload();
        } }, "Delete")))),
    ];
    const hasVirtio = r.isos.some((i) => i.name === "virtio-win.iso") || r.downloads.some((d) => d.name === "virtio-win.iso" && !d.error);
    return [
      h("div", { class: "head" }, h("h2", {}, "ISO library"), h("button", { class: "btn", onclick: reload }, "Refresh")),
      h("p", { class: "muted" }, "Install media for VMs, kept in ", h("code", {}, r.dir), ". Download one below, or copy ISOs into that folder with ",
        h("a", { href: "#/files" }, "Files"), " or an SMB share."),
      rows.length ? h("table", { class: "vm-table" }, h("thead", {}, h("tr", {}, h("th", {}, "ISO"), h("th", { class: "hide-sm" }, "Added"), h("th", {}, "Size"), h("th", { class: "act" }))), h("tbody", {}, rows))
        : h("div", { class: "empty", style: "padding:24px;margin-bottom:20px" }, "No ISOs yet."),
      h("form", { class: "vm-dl", onsubmit: (e) => { e.preventDefault(); start(dl.url, dl.name); } },
        field("Download from URL", h("input", { type: "url", required: true, placeholder: "https://cdimage.debian.org/…/debian-13.2.0-amd64-netinst.iso", oninput: (e) => (dl.url = e.target.value.trim()) })),
        field("Save as", h("input", { placeholder: "From the URL", oninput: (e) => (dl.name = e.target.value.trim()) })),
        h("button", { class: "btn primary" }, "Download")),
      hasVirtio ? null : h("p", { class: "hint", style: "margin-top:14px" }, "Installing Windows? ",
        h("button", { class: "btn sm", onclick: () => start(r.virtioWin, "virtio-win.iso") }, "Get the virtio-win drivers ISO"),
        " so Windows can use VirtIO disks and network cards."),
      settingsBox(st, reload),
    ];
  }

  function settingsBox(st, reload) {
    const h = P.h;
    const s = { ...st.settings };
    return h("details", { style: "margin-top:24px" }, h("summary", { class: "muted", style: "cursor:pointer" }, "VM folders"),
      h("form", { style: "display:grid;gap:10px;margin-top:10px;max-width:560px", onsubmit: async (e) => {
          e.preventDefault();
          try { await P.api("PUT", "/vms/settings", s); P.toast("VM folders saved"); reload(); } catch (ex) { P.toast(ex.message, true); }
        } },
        field("New VM disks", h("input", { value: s.diskDir, oninput: (e) => (s.diskDir = e.target.value.trim()) }), "Each VM gets a folder here. On a pool, /mnt/user/domains is a good choice."),
        field("ISO library", h("input", { value: s.isoDir, oninput: (e) => (s.isoDir = e.target.value.trim()) })),
        h("div", {}, h("button", { class: "btn" }, "Save folders"))));
  }

  // ---------- System Devices tab ----------
  async function devicesTab(view, st, reload) {
    const h = P.h;
    const d = await P.api("GET", "/vms/devices");
    const boot = new Set(d.pci.filter((x) => x.bindBoot).map((x) => x.address));
    const saveBtn = h("button", { class: "btn primary", disabled: true, onclick: async (e) => {
      e.target.disabled = true;
      try { await P.api("PUT", "/vms/devices/boot", { devices: [...boot] }); P.toast("Saved. Reboot the server to apply."); } catch (ex) { P.toast(ex.message, true); e.target.disabled = false; return; }
      reload();
    } }, "Save boot binding");
    const groups = new Map();
    for (const x of d.pci) { if (!groups.has(x.group)) groups.set(x.group, []); groups.get(x.group).push(x); }
    const bindNow = async (btn, x, vfio) => {
      if (vfio && !confirm(`Hand ${x.name || x.address} (and the rest of IOMMU group ${x.group}) to vfio-pci now? The host stops using it until you release it or reboot.`)) return;
      btn.disabled = true;
      try { await P.api("POST", `/vms/devices/${enc(x.address)}/bind`, { vfio }); P.toast(vfio ? "Bound to vfio-pci" : "Released to the host"); } catch (ex) { P.toast(ex.message, true); }
      reload();
    };
    const rows = [];
    for (const [g, list] of groups) {
      rows.push(h("tr", { class: "grp" }, h("td", { colspan: 6 }, g < 0 ? "No IOMMU group" : `IOMMU group ${g}`, list.length > 1 && list.some((x) => x.kind !== "bridge") ? ` · ${list.length} devices, passed through together` : "")));
      for (const x of list) {
        const isVfio = x.driver === "vfio-pci";
        rows.push(h("tr", {},
          h("td", {}, h("input", { type: "checkbox", title: "Bind to vfio-pci at boot", disabled: x.kind === "bridge", checked: boot.has(x.address), onchange: (e) => { e.target.checked ? boot.add(x.address) : boot.delete(x.address); saveBtn.disabled = false; } })),
          h("td", {}, h("div", {}, x.name || KIND[x.kind] || "Device", x.bootVga ? h("span", { class: "muted" }, " (boot GPU)") : null),
            h("div", { class: "hint" }, [x.vendor, KIND[x.kind]].filter(Boolean).join(" · "))),
          h("td", { class: "mono hide-sm" }, x.address, h("div", { class: "hint" }, x.id)),
          h("td", {}, x.driver ? h("span", { class: "pill " + (isVfio ? "vfio" : "") }, x.driver) : h("span", { class: "muted" }, "none")),
          h("td", { class: "hide-sm" }, x.usedBy ? h("a", { href: "#/vms" }, x.usedBy) : ""),
          h("td", { class: "act" }, x.kind === "bridge" || !d.iommu ? null : isVfio
            ? h("button", { class: "btn sm", onclick: (e) => bindNow(e.target, x, false) }, "Release")
            : h("button", { class: "btn sm", onclick: (e) => bindNow(e.target, x, true) }, "Bind now"))));
      }
    }
    const cpuUse = {};
    for (const s of st.vmSpecs || []) for (const c of s.cpuPins || []) cpuUse[c] = s.name;
    return [
      h("div", { class: "head" }, h("h2", {}, "System devices"), h("div", {}, h("button", { class: "btn", onclick: reload }, "Refresh"), " ", saveBtn)),
      d.iommu ? h("div", { class: "vm-banner ok" }, "IOMMU is on. Devices can be passed through to VMs.")
        : h("div", { class: "vm-banner" }, h("span", {}, "IOMMU is off, so PCI passthrough won't work. Turn on VT-d (Intel) or AMD-Vi/IOMMU (AMD) in the BIOS, then add the kernel options ", h("code", {}, d.cmdline), "."),
          h("button", { class: "btn sm", onclick: async (e) => {
            if (!confirm(`Add "${d.cmdline}" to the kernel options with GRUB? Takes effect after a reboot.`)) return;
            e.target.disabled = true;
            try { const r = await P.api("POST", "/vms/iommu"); P.toast(r.message); } catch (ex) { P.toast(ex.message, true); }
            reload();
          } }, "Turn on IOMMU")),
      d.pending ? h("div", { class: "vm-banner" }, "Reboot the server to apply the IOMMU or vfio-pci changes.") : null,
      h("p", { class: "muted" }, "Tick devices the host should never use, such as a GPU for a VM, and save: vfio-pci claims them at the next boot. ",
        "Without that, libvirt detaches a device from its host driver when the VM starts, which works for most cards but not a GPU the host is using. ",
        "Everything in one IOMMU group goes to the same VM."),
      h("table", { class: "vm-table" }, h("thead", {}, h("tr", {}, h("th", { title: "Bind to vfio-pci at boot" }, "Boot"), h("th", {}, "Device"), h("th", { class: "hide-sm" }, "Address"), h("th", {}, "Driver"), h("th", { class: "hide-sm" }, "VM"), h("th", { class: "act" }))), h("tbody", {}, rows)),
      h("h3", {}, "CPU layout"),
      h("p", { class: "hint" }, "Threads of the same core are grouped. Pin a VM to whole cores from its CPU pinning settings."),
      h("div", { class: "vm-cpus", style: "margin-bottom:20px" }, d.cpus.map((c) => h("span", { title: `Package ${c.package}, core ${c.core}` },
        c.threads.flatMap((t, i) => [i ? " / " : "", cpuUse[t] ? h("b", { title: "Pinned by " + cpuUse[t] }, String(t)) : String(t)])))),
      h("h3", {}, "USB devices"),
      d.usb.length ? h("table", { class: "vm-table" }, h("tbody", {}, d.usb.map((u) => h("tr", {}, h("td", {}, u.name), h("td", { class: "mono" }, u.id), h("td", { class: "hide-sm muted" }, "bus " + u.bus)))))
        : h("div", { class: "hint" }, "No USB devices found."),
    ];
  }

  const TABS = [["", "Virtual machines"], ["isos", "ISO library"], ["devices", "System devices"]];
  async function page(view, arg) {
    const h = P.h;
    const tab = TABS.some(([id]) => id === (arg || "")) ? arg || "" : "";
    const reload = () => page(view, arg);
    const res = await P.api("GET", "/vms");
    const st = res.status;
    st.vmSpecs = res.vms.filter((x) => x.spec).map((x) => x.spec);
    const banners = (st.problems || []).map((p) => h("div", { class: "vm-banner" }, p));
    if (!st.installed && !st.container) banners.push(h("div", { class: "vm-banner" }, "Installs QEMU, libvirt and UEFI firmware from Debian (a few hundred MB).",
      h("button", { class: "btn sm primary", onclick: async (e) => {
        e.target.disabled = true; e.target.textContent = "Installing…";
        try { await P.api("POST", "/vms/install"); P.toast("VM support installed"); } catch (ex) { P.modal("Install failed", ex.message + "\n\n" + (ex.output || "")); }
        reload();
      } }, "Install VM support")));
    const body = tab === "isos" ? await isoTab(view, st, reload) : tab === "devices" ? await devicesTab(view, st, reload) : await vmsTab(view, res, reload);
    fill(view, 
      h("nav", { class: "vm-tabs" }, TABS.map(([id, label]) => h("a", { href: "#/vms" + (id ? "/" + id : ""), class: id === tab ? "on" : "" }, label))),
      ...banners, ...body);
  }

  P.pages.vms = page;
  P.nav.push({ page: "vms", label: "VMs", order: 22 });

  // Dashboard: a compact row of VMs, when there are any.
  P.dashboardSections.push(Object.assign(async () => {
    const h = P.h;
    let res;
    try { res = await P.api("GET", "/vms"); } catch { return null; }
    if (!res.vms.length) return null;
    return h("div", { style: "margin-bottom:24px" },
      h("div", { class: "head" }, h("h2", {}, "VMs"), h("a", { class: "btn", href: "#/vms" }, "Manage")),
      h("div", { class: "vm-meta" }, res.vms.map((vm) => h("a", { class: "vm-chip " + (vm.state === "running" ? "run" : ""), href: "#/vms", style: "text-decoration:none;font-size:13px;padding:5px 12px" },
        vm.name, " · ", vm.state))));
  }, { id: "vms", title: "VMs", w: 12, order: 40 }));
})();
