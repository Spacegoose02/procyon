"use strict";
// Dashboard layouts: drag-and-drop widgets that can be resized and hidden, a
// density (compact, comfy or TV) and a sidebar or top-bar menu. The layout is
// saved on the server per user (GET/PUT/DELETE /api/layout). app.js builds the
// dashboard's blocks and hands them to Procyon.layout.arrange. See docs/LAYOUT.md.
(() => {
  const P = window.Procyon;
  const h = (...a) => P.h(...a);
  const COLS = 12, ROW = 40, MAX_ROWS = 24;
  const DENSITIES = [["compact", "Compact"], ["comfy", "Comfy"], ["tv", "TV mode"]];
  const NAVS = [["side", "Sidebar"], ["top", "Top bar"]];
  const phone = matchMedia("(max-width:760px)");

  const css = `
.lw-grid{display:grid;grid-template-columns:repeat(12,minmax(0,1fr));gap:var(--lw-gap,12px);align-items:stretch;margin-bottom:24px}
.lw{position:relative;min-width:0;height:var(--lw-h,auto);display:flex;flex-direction:column;container-type:inline-size}
.lw[hidden]{display:none}
.lw-body{flex:1;min-height:0;display:flex;flex-direction:column}
.lw-body>*{margin-top:0!important;margin-bottom:0!important;flex:1 0 auto}
.lw.lw-fixed .lw-body{overflow:auto}.lw.lw-fixed .lw-body>*{flex:1 0 auto}
.lw-body>.stats{grid-template-columns:repeat(auto-fit,minmax(170px,1fr))}
.stat .disk-row+.disk-row{margin-top:8px}.stat .disk-row .v{font-size:15px;display:flex;justify-content:space-between;gap:8px;flex-wrap:wrap}
.lw-bar,.lw-corner,.lw-panel{display:none}
.lw-editing .lw-panel{display:block;background:var(--panel);border:1px solid var(--indigo);border-radius:12px;padding:12px 14px;margin-bottom:16px}
.lw-panel .hint{margin:8px 0}
.lw-row{display:flex;flex-wrap:wrap;align-items:center;gap:10px 18px}.lw-spacer{flex:1}
.lw-field{display:flex;align-items:center;gap:8px}
.lw-seg{display:inline-flex;border:1px solid var(--line);border-radius:9px;overflow:hidden}
.lw-seg .btn{border:0;border-radius:0}.lw-seg .btn+.btn{border-left:1px solid var(--line)}
.lw-seg .btn.on{background:var(--indigo);color:#fff}
.lw-tray{display:flex;flex-wrap:wrap;gap:6px;align-items:center}
.lw-editing .lw{outline:1px dashed var(--line);outline-offset:4px;border-radius:12px}
.lw-editing .lw-bar{display:flex;align-items:center;gap:8px;margin-bottom:6px;min-width:0}
.lw-bar b{white-space:nowrap;overflow:hidden;text-overflow:ellipsis;font-size:13px;min-width:0}
@container (max-width:380px){.lw-size{display:none}.lw-resizing .lw-size{display:inline;position:absolute;right:8px;bottom:8px;background:var(--panel2);padding:2px 6px;border-radius:6px}}
.lw-size{color:var(--muted);font-size:11px;white-space:nowrap}.lw-btns{margin-left:auto;display:flex;gap:4px;flex:none}
.lw-handle{cursor:grab;touch-action:none;background:var(--panel2);border:1px solid var(--line);color:var(--text);border-radius:6px;
  width:30px;height:28px;padding:0;font-size:16px;line-height:1;flex:none}
.lw-handle:focus-visible{outline:2px solid var(--indigo)}
.lw-editing .lw-body{pointer-events:none;user-select:none}
.lw-dragging{opacity:.55;outline:2px solid var(--indigo)!important}.lw-dragging .lw-handle{cursor:grabbing}
.lw-editing .lw-corner{display:block;position:absolute;right:-6px;bottom:-6px;width:20px;height:20px;cursor:nwse-resize;touch-action:none;
  border-right:3px solid var(--indigo);border-bottom:3px solid var(--indigo);border-radius:0 0 6px 0;z-index:2}
.lw-resizing{outline:2px solid var(--mint)!important}.lw-resizing .lw-size{color:var(--mint)}
.lw-empty{margin-bottom:24px}
.head-tools{display:flex;gap:8px}
/* density */
body.density-compact{font-size:13px;--lw-gap:8px}
.density-compact .head{margin-bottom:10px}.density-compact h2{font-size:18px}
.density-compact .stat{padding:9px 12px;border-radius:10px}.density-compact .stat .v{font-size:16px;margin-top:2px}
.density-compact .card{padding:10px;gap:7px}.density-compact .grid,.density-compact .wg-grid,.density-compact .stats{gap:8px}
.density-compact .grid{grid-template-columns:repeat(auto-fill,minmax(230px,1fr))}
.density-compact .icon{width:34px;height:34px}.density-compact .side a{padding:6px 12px}.density-compact .lw-grid{margin-bottom:16px}
body.density-tv{font-size:18px;--lw-gap:20px}
.density-tv main{max-width:none}.density-tv h2{font-size:30px}.density-tv .head{margin-bottom:22px}
.density-tv .stat{padding:20px 24px;border-radius:16px}.density-tv .stat .k{font-size:15px}.density-tv .stat .v{font-size:34px;margin-top:6px}
.density-tv .stat .disk-row .v{font-size:22px}.density-tv .bar{height:10px;border-radius:5px}
.density-tv .card{padding:20px;gap:14px;border-radius:16px}.density-tv .card h3{font-size:20px}.density-tv .card .sub{font-size:14px}
.density-tv .grid{grid-template-columns:repeat(auto-fill,minmax(340px,1fr));gap:18px}.density-tv .icon{width:60px;height:60px;border-radius:14px}
.density-tv .pill{font-size:14px;padding:3px 12px}.density-tv .btn{padding:10px 18px}.density-tv .btn.sm{padding:6px 14px;font-size:15px}
.density-tv .side a{padding:12px 14px;font-size:17px}.density-tv .lw-size{font-size:13px}
/* top-bar menu (wide screens only; phones keep the drawer) */
@media(min-width:761px){
  .density-compact main{padding:16px 20px}.density-tv main{padding:32px 44px}
  body.nav-top .shell{grid-template-columns:minmax(0,1fr);grid-template-rows:auto 1fr}
  body.nav-top .side{flex-direction:row;flex-wrap:wrap;align-items:center;gap:2px 4px;padding:8px 18px;border-right:0;border-bottom:1px solid var(--line);
    position:sticky;top:0;z-index:8}
  body.nav-top .brand{padding:0 14px 0 0}.nav-top .brand img{width:34px}
  body.nav-top .side a{padding:7px 10px;white-space:nowrap}
  body.nav-top .side a.active{box-shadow:inset 0 -3px 0 var(--indigo)}
  body.nav-top .side-foot{margin:0 0 0 auto;display:flex;align-items:center;gap:12px;padding:4px 0}
  body.nav-top main{margin:0 auto}
}
@media(max-width:760px){
  .lw-grid{grid-template-columns:minmax(0,1fr)}
  .lw{grid-column:auto!important;height:auto!important}.lw.lw-fixed .lw-body{overflow:visible}
  .lw-editing .lw-corner,.lw-size,.lw-navpick{display:none!important}
  .lw-editing .lw-bar .btn.sm{min-height:34px;min-width:34px}.lw-handle{width:38px;height:34px}
  .head-tools{flex-wrap:wrap}
}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  let cur = { density: "comfy", nav: "side", widgets: [] };
  let editing = false;
  const entry = (id) => cur.widgets.find((w) => w.id === id);
  const ensure = (id) => entry(id) || (cur.widgets.push({ id }), entry(id));

  function applyChrome() {
    const b = document.body.classList;
    for (const [d] of DENSITIES) b.toggle("density-" + d, cur.density === d);
    b.toggle("nav-top", cur.nav === "top");
  }

  // Saves are debounced so a drag or a resize writes once.
  let saveTimer = null, saving = Promise.resolve();
  const put = () => (saving = P.api("PUT", "/layout", cur).catch((e) => P.toast("The layout wasn't saved: " + e.message, true)));
  function save() { clearTimeout(saveTimer); saveTimer = setTimeout(() => { saveTimer = null; put(); }, 400); }
  async function flush() { if (saveTimer) { clearTimeout(saveTimer); saveTimer = null; put(); } await saving; }

  async function load() {
    await flush();
    try { cur = await P.api("GET", "/layout"); } catch (e) { console.error(e); }
    cur.widgets ||= [];
    applyChrome();
  }
  P.onLogin.push(load);

  // weave keeps `main`'s order and puts each id of `seq` that `main` lacks
  // right after the nearest id before it in `seq` (or first).
  function weave(main, seq) {
    const out = [...main];
    seq.forEach((id, i) => {
      if (out.includes(id)) return;
      let at = 0;
      for (let j = i - 1; j >= 0; j--) { const k = out.indexOf(seq[j]); if (k >= 0) { at = k + 1; break; } }
      out.splice(at, 0, id);
    });
    return out;
  }

  const seg = (opts, value, onpick) => h("div", { class: "lw-seg", role: "group" },
    opts.map(([v, label]) => h("button", { type: "button", class: "btn sm" + (v === value ? " on" : ""), "aria-pressed": String(v === value),
      onclick: (e) => { e.currentTarget.parentNode.querySelectorAll("button").forEach((b) => { b.classList.toggle("on", b === e.currentTarget); b.setAttribute("aria-pressed", String(b === e.currentTarget)); }); onpick(v); } }, label)));

  function setDensity(v) { cur.density = v; applyChrome(); save(); }
  function setNav(v) { cur.nav = v; applyChrome(); save(); }
  async function reset() {
    if (!confirm("Reset the dashboard to the default layout? Hidden widgets come back, and the density and menu go back to Comfy and Sidebar.")) return;
    clearTimeout(saveTimer); saveTimer = null; await saving;
    try { cur = await P.api("DELETE", "/layout"); } catch (e) { return P.toast(e.message, true); }
    applyChrome(); P.toast("Dashboard layout reset");
    if (!location.hash.replace(/^#\/?/, "")) P.route(); else location.hash = "#/";
  }

  // ---------- the dashboard ----------
  async function arrange(view, { head, tools, notices, blocks }) {
    await load();
    const known = new Map(blocks.map((b) => [b.id, b]));
    const ids = weave(cur.widgets.map((w) => w.id).filter((id) => known.has(id)), blocks.map((b) => b.id));
    const grid = h("div", { class: "lw-grid" });
    const empty = h("div", { class: "empty lw-empty" }, "Every widget is hidden. Press Customize to show some again.");
    const tray = h("div", { class: "lw-tray" });
    const sizeOf = (b) => { const e = entry(b.id) || {}; return { w: e.w || b.w || COLS, h: e.h || 0 }; };

    const commit = () => {
      const order = weave([...grid.children].map((el) => el.dataset.id), cur.widgets.map((w) => w.id));
      cur.widgets = order.map((id) => entry(id) || { id });
      save();
    };
    const refreshEmpty = () => {
      const visible = [...grid.children].some((el) => !el.hidden);
      empty.classList.toggle("hidden", visible);
      const hidden = blocks.filter((b) => entry(b.id)?.hidden);
      tray.replaceChildren(h("span", { class: "muted" }, hidden.length ? "Hidden:" : "No hidden widgets."),
        ...hidden.map((b) => h("button", { class: "btn sm", type: "button", title: "Show " + b.title, onclick: async () => {
          ensure(b.id).hidden = false; save(); await flush(); P.route();
        } }, "+ " + b.title)));
    };

    const cells = ids.map((id) => {
      const b = known.get(id);
      const hidden = !!entry(id)?.hidden || !b.node;
      const el = h("section", { class: "lw", "data-id": id, "aria-label": b.title, hidden });
      if (hidden) return el; // a placeholder that keeps the widget's place
      const label = h("span", { class: "lw-size" });
      const size = ({ w, h: rows }) => {
        el.style.gridColumn = `span ${w}`;
        el.style.setProperty("--lw-h", rows ? rows * ROW + "px" : "auto");
        el.classList.toggle("lw-fixed", !!rows);
        label.textContent = `${w}/${COLS} wide · ${rows ? rows + " rows" : "fit"}`;
      };
      size(sizeOf(b));
      const move = (dir) => {
        const sib = dir < 0 ? el.previousElementSibling : el.nextElementSibling;
        if (!sib) return;
        if (dir < 0) sib.before(el); else sib.after(el);
        commit(); el.querySelector(".lw-handle").focus();
      };
      const handle = h("button", { class: "lw-handle", type: "button", title: "Drag to move. Arrow keys move it too.", "aria-label": "Move " + b.title,
        onkeydown: (e) => {
          if (e.key === "ArrowUp" || e.key === "ArrowLeft") { e.preventDefault(); move(-1); }
          if (e.key === "ArrowDown" || e.key === "ArrowRight") { e.preventDefault(); move(1); }
        } }, "⠿");
      handle.addEventListener("pointerdown", (e) => drag(e, el, grid, commit));
      const corner = h("div", { class: "lw-corner", title: "Drag to resize. Double-click to fit the height.", "aria-hidden": "true",
        ondblclick: () => { const s = ensure(id); s.h = 0; size(sizeOf(b)); save(); } });
      corner.addEventListener("pointerdown", (e) => resize(e, el, grid, (w, rows) => {
        const s = ensure(id); s.w = w; if (rows !== null) s.h = rows; size(sizeOf(b));
      }, save));
      el.append(
        h("div", { class: "lw-bar" }, handle, h("b", {}, b.title), label,
          h("span", { class: "lw-btns" },
            h("button", { class: "btn sm", type: "button", title: "Move earlier", "aria-label": "Move " + b.title + " earlier", onclick: () => move(-1) }, "↑"),
            h("button", { class: "btn sm", type: "button", title: "Move later", "aria-label": "Move " + b.title + " later", onclick: () => move(1) }, "↓"),
            h("button", { class: "btn sm", type: "button", onclick: () => { ensure(id).hidden = true; el.hidden = true; el.replaceChildren(); commit(); refreshEmpty(); } }, "Hide"))),
        h("div", { class: "lw-body" }, b.node), corner);
      return el;
    });
    grid.append(...cells);

    const panel = h("div", { class: "lw-panel" },
      h("div", { class: "lw-row" }, h("b", {}, "Customize dashboard"),
        h("div", { class: "lw-field" }, h("span", { class: "muted" }, "Density"), seg(DENSITIES, cur.density, setDensity)),
        h("div", { class: "lw-field lw-navpick" }, h("span", { class: "muted" }, "Menu"), seg(NAVS, cur.nav, setNav)),
        h("span", { class: "lw-spacer" }),
        h("button", { class: "btn sm", type: "button", onclick: reset }, "Reset to default")),
      h("p", { class: "hint" }, phone.matches
        ? "Drag ⠿ or use the arrows to move a widget. Widgets are one column on a phone; sizes set on a bigger screen are kept."
        : "Drag ⠿ to move a widget and drag its bottom-right corner to resize it. Double-click the corner to fit the height again."),
      tray);
    const toggle = h("button", { class: "btn", type: "button", "aria-pressed": String(editing), onclick: async () => {
      editing = !editing; setEditing();
      if (!editing) await flush();
    } });
    const setEditing = () => {
      view.classList.toggle("lw-editing", editing);
      toggle.textContent = editing ? "Done" : "Customize";
      toggle.classList.toggle("primary", editing);
      toggle.setAttribute("aria-pressed", String(editing));
    };
    tools.prepend(toggle);
    view.replaceChildren(head, panel, ...notices, grid, empty);
    setEditing(); refreshEmpty();
  }

  // Drag a widget by its handle; it moves among the others live.
  function drag(e, el, grid, done) {
    if (e.button !== 0) return;
    e.preventDefault();
    const handle = e.currentTarget;
    handle.setPointerCapture(e.pointerId);
    el.classList.add("lw-dragging");
    let scroll = 0, raf = 0, last = e;
    const step = () => { if (scroll) { window.scrollBy(0, scroll); over(last); } raf = scroll ? requestAnimationFrame(step) : 0; };
    const over = (ev) => {
      const t = document.elementFromPoint(ev.clientX, ev.clientY)?.closest(".lw");
      if (!t || t === el || t.parentNode !== grid) return;
      const r = t.getBoundingClientRect();
      const wide = r.width > grid.clientWidth * 0.7;
      const after = wide ? ev.clientY > r.top + r.height / 2 : ev.clientX > r.left + r.width / 2;
      if (after) { if (t.nextElementSibling !== el) t.after(el); } else if (t.previousElementSibling !== el) t.before(el);
    };
    const moveH = (ev) => {
      last = ev; over(ev);
      const edge = 60;
      scroll = ev.clientY < edge ? -12 : ev.clientY > innerHeight - edge ? 12 : 0;
      if (scroll && !raf) raf = requestAnimationFrame(step);
    };
    const up = () => {
      scroll = 0; cancelAnimationFrame(raf);
      el.classList.remove("lw-dragging");
      handle.removeEventListener("pointermove", moveH);
      handle.removeEventListener("pointerup", up);
      handle.removeEventListener("pointercancel", up);
      done();
    };
    handle.addEventListener("pointermove", moveH);
    handle.addEventListener("pointerup", up);
    handle.addEventListener("pointercancel", up);
  }

  // Resize from the bottom-right corner, snapping to columns and rows.
  function resize(e, el, grid, apply, done) {
    if (e.button !== 0) return;
    e.preventDefault();
    const corner = e.currentTarget;
    corner.setPointerCapture(e.pointerId);
    const gap = parseFloat(getComputedStyle(grid).columnGap) || 0;
    const col = (grid.clientWidth - gap * (COLS - 1)) / COLS;
    const r0 = el.getBoundingClientRect(), x0 = e.clientX, y0 = e.clientY;
    el.classList.add("lw-resizing");
    const moveH = (ev) => {
      const w = Math.max(2, Math.min(COLS, Math.round((r0.width + ev.clientX - x0 + gap) / (col + gap))));
      // Height stays as it was (often "fit") until the pointer clearly moves up or down.
      const dy = ev.clientY - y0;
      const rows = Math.abs(dy) < ROW / 2 ? null : Math.max(2, Math.min(MAX_ROWS, Math.round((r0.height + dy) / ROW)));
      apply(w, rows);
    };
    const up = () => {
      el.classList.remove("lw-resizing");
      corner.removeEventListener("pointermove", moveH);
      corner.removeEventListener("pointerup", up);
      corner.removeEventListener("pointercancel", up);
      done();
    };
    corner.addEventListener("pointermove", moveH);
    corner.addEventListener("pointerup", up);
    corner.addEventListener("pointercancel", up);
  }

  // ---------- Settings → Dashboard layout ----------
  P.settingsSections.push(() => {
    const box = h("div", { class: "lw-row" });
    const draw = () => box.replaceChildren(
      h("div", { class: "lw-field" }, h("span", { class: "muted" }, "Density"), seg(DENSITIES, cur.density, setDensity)),
      h("div", { class: "lw-field lw-navpick" }, h("span", { class: "muted" }, "Menu"), seg(NAVS, cur.nav, setNav)),
      h("a", { class: "btn sm", href: "#/", onclick: () => { editing = true; } }, "Arrange widgets"),
      h("button", { class: "btn sm", type: "button", onclick: reset }, "Reset to default"));
    load().then(draw);
    draw();
    return h("div", { class: "section", id: "layout" }, h("h3", {}, "Dashboard layout"),
      h("p", { class: "hint" }, "Compact fits more on the screen, TV mode makes everything bigger for a screen across the room. " +
        "The top bar menu is for wide screens; phones always use the menu button. Saved for your account on this server."), box);
  });

  P.layout = {
    arrange,
    hidden: (id) => !!entry(id)?.hidden,
    get: () => structuredClone(cur),
  };
})();
