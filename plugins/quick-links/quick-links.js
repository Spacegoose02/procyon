"use strict";
// Quick Links: an example Procyon plugin. It adds a dashboard section with
// your bookmarks and a page to edit them. It has no service: the links are
// kept with the plugin data API. See docs/PLUGINS.md.
(() => {
  const P = window.Procyon;
  const plugin = P.plugin(document.currentScript.dataset.plugin);
  const h = P.h;

  const load = async () => (await plugin.getData()) || { links: [] };
  const safeURL = (u) => /^https?:\/\//i.test(u) ? u : null; // no javascript: links

  // id and title make it a dashboard widget that users can move, resize and hide.
  P.dashboardSections.push(Object.assign(async () => {
    const [data, cfg] = await Promise.all([load(), plugin.settings()]);
    if (!data.links.length) return null;
    return h("div", {},
      h("div", { class: "head" }, h("h2", {}, cfg.title || "Quick links"), h("a", { class: "btn sm", href: "#/quick-links" }, "Edit")),
      h("div", { style: "display:flex;flex-wrap:wrap;gap:8px;margin-bottom:22px" },
        data.links.filter((l) => safeURL(l.url)).map((l) => h("a", { class: "btn", href: l.url, rel: "noopener",
          target: cfg.new_tab === "false" ? null : "_blank" }, l.title || l.url))));
  }, { id: "plugin-quick-links", title: "Quick links", w: 12, order: 50 }));

  P.pages["quick-links"] = async (view) => {
    const data = await load();
    const box = h("div", { class: "multi" });
    const draw = () => box.replaceChildren(...data.links.map((l, i) => h("div", { class: "multi-row", style: "grid-template-columns:1fr 2fr auto" },
      h("input", { value: l.title || "", placeholder: "Title", oninput: (e) => (l.title = e.target.value) }),
      h("input", { value: l.url || "", placeholder: "https://…", oninput: (e) => (l.url = e.target.value) }),
      h("button", { class: "x", type: "button", title: "Remove", onclick: () => { data.links.splice(i, 1); draw(); } }, "×"))));
    draw();
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Quick links"),
        h("div", {}, h("button", { class: "btn", onclick: () => { data.links.push({ title: "", url: "" }); draw(); } }, "+ Add link"), " ",
          h("button", { class: "btn primary", onclick: async () => {
            const bad = data.links.find((l) => l.url && !safeURL(l.url));
            if (bad) return P.toast(`${bad.url}: links must start with http:// or https://`, true);
            data.links = data.links.filter((l) => l.url);
            try { await plugin.setData(data); P.toast("Links saved"); draw(); } catch (e) { P.toast(e.message, true); }
          } }, "Save"))),
      h("p", { class: "hint" }, "These links show on the dashboard. Rename the section in Plugins → Quick Links → Settings."),
      box);
  };
  P.nav.push({ page: "quick-links", label: "Quick links", order: 90 });
})();
