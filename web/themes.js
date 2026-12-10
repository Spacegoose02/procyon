// Themes: Settings → Appearance. Pick a built-in theme (Procyon, Light,
// Modern, and the retro pack), make your own from any of them, export a theme
// as a file to share, import one, or use community themes published by App
// Store sources. See docs/THEMES.md. Applying a theme is app.js's applyTheme,
// which only sets known CSS variables and classes.
(() => {
  const P = window.Procyon;
  const COLORS = [["bg", "Background"], ["panel", "Panels"], ["panel2", "Buttons"], ["line", "Borders"], ["text", "Text"],
    ["muted", "Quiet text"], ["accent", "Accent"], ["accent2", "Links, accent 2"], ["onAccent", "Text on accent"],
    ["red", "Red"], ["amber", "Amber"], ["green", "Green"]];
  const FONTS = [["system", "System"], ["mono", "Monospace"], ["rounded", "Rounded"], ["serif", "Serif"], ["condensed", "Condensed"]];
  const EFFECTS = [["scanlines", "CRT scanlines"], ["glow", "Glow"], ["pixel", "8-bit pixels"], ["square", "Square corners"],
    ["grain", "Film grain"], ["caps", "Capitals"], ["hazard", "Hazard stripes"]];
  let active = null; // the server's active theme

  // Pick up the server's theme (also on the login page; this call is public).
  if (!P.themeOverride) {
    fetch("/api/themes/active").then((r) => (r.ok ? r.json() : null)).then((t) => { if (t && t.id) { active = t; P.applyTheme(t); } }).catch(() => {});
  }

  // A small picture of the theme, drawn with its own colors.
  function themePreview(t) {
    const { h } = P, c = t.colors;
    const st = (e, styles) => { for (const [k, v] of Object.entries(styles)) e.style.setProperty(k, v); return e; };
    const side = st(h("div", { class: "s" }), { background: c.panel });
    side.append(st(h("i"), { background: c.accent }), st(h("i"), { background: c.muted }), st(h("i"), { background: c.muted }));
    const card = st(h("div", { class: "c" }), { background: c.panel, border: "1px solid " + c.line });
    card.append(st(h("b"), { background: c.text }), st(h("b"), { background: c.green, width: "14%" }));
    const btn = st(h("div", { class: "p" }), { background: `linear-gradient(135deg,${c.accent},${c.accent2})` });
    const main = h("div", { class: "m" }, card, btn);
    return st(h("div", { class: "th-prev" }, side, main), { background: c.bg });
  }

  function slug(s) { return s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40) || "my-theme"; }
  // <input type=color> only takes #rrggbb.
  function six(v) {
    if (/^#[0-9a-f]{3}$/i.test(v)) return "#" + [...v.slice(1)].map((x) => x + x).join("");
    return /^#[0-9a-f]{6}/i.test(v) ? v.slice(0, 7) : "#000000";
  }

  function section() {
    const { h, api, toast } = P;
    const body = h("div", { class: "multi" }, h("p", { class: "muted" }, "Loading themes…"));
    const editor = h("div", { class: "multi hidden" });
    let ov = null;

    const load = async () => {
      try { ov = await api("GET", "/themes"); render(); } catch (e) { body.replaceChildren(h("p", { class: "err" }, e.message)); }
    };

    const use = async (t) => {
      P.applyTheme(t);
      try { active = await api("PUT", "/themes/active", { id: t.id }); ov.active = t.id; toast(t.name + " theme applied"); render(); }
      catch (e) { toast(e.message, true); if (active) P.applyTheme(active); }
    };

    function card(t) {
      const on = ov.active === t.id;
      return h("button", { type: "button", class: "th-card" + (on ? " on" : ""), "aria-pressed": on ? "true" : "false", onclick: () => use(t) },
        themePreview(t),
        h("div", { class: "th-name" }, h("b", {}, t.name), h("span", { class: "pill" }, on ? "In use" : t.base === "light" ? "Light" : "Dark")),
        t.description ? h("div", { class: "hint" }, t.description) : null,
        t.source !== "Built-in" ? h("div", { class: "hint" }, (t.source === "Custom" ? "Your theme" : "From " + t.source) + (t.author ? " · by " + t.author : "")) : null);
    }

    function render() {
      const groups = new Map();
      for (const t of ov.themes) {
        const g = t.source === "Built-in" ? "Built-in" : t.source === "Custom" ? "Your themes" : "Community: " + t.source;
        if (!groups.has(g)) groups.set(g, []);
        groups.get(g).push(t);
      }
      const cur = ov.themes.find((t) => t.id === ov.active) || ov.themes[0];
      const fileIn = h("input", { type: "file", accept: ".json,application/json", class: "hidden", onchange: async (e) => {
        const f = e.target.files[0]; e.target.value = "";
        if (!f) return;
        if (f.size > 32 << 10) return toast("That file is too big to be a theme.", true);
        let obj;
        try { obj = JSON.parse(await f.text()); } catch { return toast("That file isn't a theme (it isn't JSON).", true); }
        try { const t = await api("POST", "/themes?apply=1", obj); active = t; P.applyTheme(t); toast(`Imported ${t.name}`); load(); }
        catch (err) { toast(err.message, true); }
      } });
      const tools = h("div", { class: "th-tools" },
        h("a", { class: "btn sm", href: `/api/themes/${encodeURIComponent(cur.id)}/export`, download: cur.id + ".procyon-theme.json" }, `Export ${cur.name}`),
        h("button", { class: "btn sm", type: "button", onclick: () => edit(cur, cur.source !== "Custom") }, cur.source === "Custom" ? `Edit ${cur.name}` : `Customize ${cur.name}`),
        h("button", { class: "btn sm", type: "button", onclick: () => fileIn.click() }, "Import a theme file"),
        cur.source === "Custom" ? h("button", { class: "btn sm danger", type: "button", onclick: async () => {
          if (!confirm(`Delete your theme ${cur.name}? Procyon goes back to the default theme.`)) return;
          try { await api("DELETE", "/themes/" + encodeURIComponent(cur.id)); active = null; toast(cur.name + " deleted"); load(); refreshActive(); }
          catch (e) { toast(e.message, true); }
        } }, "Delete") : null, fileIn);
      body.replaceChildren(...[
        P.themeOverride ? h("p", { class: "hint" }, "This page was opened with ?theme=default, so the saved theme is skipped until you reload without it.") : null,
        tools,
        ...[...groups].flatMap(([g, list]) => [h("div", { class: "hint", style: "margin-top:6px" }, g), h("div", { class: "th-grid" }, list.map(card))]),
        (ov.problems || []).length ? h("details", { class: "hint" }, h("summary", {}, `${ov.problems.length} community theme(s) skipped`),
          h("ul", {}, ov.problems.map((p) => h("li", {}, p)))) : null].filter(Boolean));
    }

    async function refreshActive() {
      try { active = await (await fetch("/api/themes/active")).json(); P.applyTheme(active); } catch { /* ignore */ }
    }

    // The editor works on a copy and previews on the whole page as you go.
    function edit(base, asCopy) {
      const t = JSON.parse(JSON.stringify(base));
      delete t.source;
      if (asCopy) { t.name = (base.name + " (mine)").slice(0, 40); t.id = slug(t.name); t.author = ""; }
      const live = () => P.applyTheme(t, false);
      const name = h("input", { value: t.name, maxlength: 40, oninput: (e) => { t.name = e.target.value; if (asCopy) t.id = slug(t.name); } });
      const desc = h("input", { value: t.description || "", maxlength: 200, oninput: (e) => { t.description = e.target.value; } });
      const author = h("input", { value: t.author || "", maxlength: 60, placeholder: "Your name, for people you share it with", oninput: (e) => { t.author = e.target.value; } });
      const baseSel = h("select", { onchange: (e) => { t.base = e.target.value; live(); } },
        h("option", { value: "dark" }, "Dark"), h("option", { value: "light" }, "Light"));
      baseSel.value = t.base;
      const font = h("select", { onchange: (e) => { t.font = e.target.value; live(); } }, FONTS.map(([v, l]) => h("option", { value: v }, l)));
      font.value = t.font || "system";
      const colors = h("div", { class: "th-edit" }, COLORS.map(([k, l]) => h("label", {},
        h("input", { type: "color", value: six(t.colors[k]), "aria-label": l, oninput: (e) => { t.colors[k] = e.target.value; live(); } }), l)));
      const fx = h("div", { class: "th-fx" }, EFFECTS.map(([k, l]) => h("label", {},
        h("input", { type: "checkbox", checked: (t.effects || []).includes(k), onchange: (e) => {
          t.effects = (t.effects || []).filter((x) => x !== k); if (e.target.checked) t.effects.push(k); live();
        } }), l)));
      const row = (l, el) => h("div", { class: "row" }, h("label", {}, l), el);
      const close = () => { editor.classList.add("hidden"); body.classList.remove("hidden"); if (active) P.applyTheme(active); };
      editor.replaceChildren(
        h("p", { class: "hint" }, asCopy ? `A copy of ${base.name}. Changes show on this page as you make them; Save keeps them as your own theme.` :
          "Changes show on this page as you make them."),
        row("Name", name), row("Description", desc), row("Author", author), row("Style", baseSel), row("Font", font),
        h("div", {}, h("div", { class: "hint", style: "margin-bottom:6px" }, "Colors"), colors),
        h("div", {}, h("div", { class: "hint", style: "margin-bottom:6px" }, "Effects"), fx),
        h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: close }, "Cancel"),
          h("button", { class: "btn primary", type: "button", onclick: async () => {
            try { const saved = await api("POST", "/themes?apply=1", t); active = saved; editor.classList.add("hidden"); body.classList.remove("hidden");
              P.applyTheme(saved); toast(`Saved ${saved.name}`); load(); }
            catch (e) { toast(e.message, true); }
          } }, "Save and use")));
      body.classList.add("hidden"); editor.classList.remove("hidden");
      live();
      name.focus();
    }

    load();
    return h("div", { class: "section", id: "appearance" }, h("h3", {}, "Appearance"),
      h("p", { class: "hint" }, "Pick a theme for Procyon. It applies to every browser, including the login page. Export a theme to share it as a file, ",
        "or publish it in an App Store source so others see it here (", h("a", { href: "https://github.com/Spacegoose02/procyon/blob/main/docs/THEMES.md", target: "_blank", rel: "noopener noreferrer" }, "how"), ")."),
      body, editor);
  }

  // Appearance goes first in Settings.
  P.settingsSections.unshift(section);
})();
