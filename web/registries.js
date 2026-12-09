// Registry logins: sign in to private container registries (ghcr.io, a
// self-hosted registry, Docker Hub) so apps and CasaOS migrations can pull
// images that need a login. Lives in Settings; the password goes straight to
// `docker login` and is never shown again.
(() => {
  const P = window.Procyon;

  function section() {
    const { h, api, toast } = P;
    const list = h("div", { class: "multi", style: "margin-bottom:14px" }, h("p", { class: "muted" }, "Loading…"));
    const server = h("input", { placeholder: "ghcr.io (empty for Docker Hub)", autocomplete: "off", "aria-label": "Registry" });
    const user = h("input", { placeholder: "User name", autocomplete: "off", "aria-label": "User name" });
    const pass = h("input", { type: "password", placeholder: "Password or access token", autocomplete: "new-password", "aria-label": "Password or access token" });
    const row = (l, el) => h("div", { class: "row" }, h("label", {}, l), el);

    const load = async () => {
      try {
        const res = await api("GET", "/registries");
        list.replaceChildren(...(res.logins.length ? res.logins.map((l) => h("div", { class: "multi-row", style: "grid-template-columns:minmax(0,1fr) auto" },
          h("div", { style: "min-width:0;overflow-wrap:anywhere" }, h("b", {}, l.label), " ",
            h("span", { class: "muted" }, l.username ? "as " + l.username : (l.helper ? "saved by a credential helper" : ""))),
          h("button", { class: "btn sm", type: "button", onclick: async () => {
            if (!confirm(`Sign out of ${l.label}? Apps that need it can't download new images until you sign in again.`)) return;
            try { await api("DELETE", "/registries?server=" + encodeURIComponent(l.server)); toast("Signed out of " + l.label); load(); } catch (e) { toast(e.message, true); }
          } }, "Remove")))
          : [h("p", { class: "muted", style: "margin:0" }, "No registry logins yet. Public images need none.")]));
      } catch (e) { list.replaceChildren(h("p", { class: "err" }, e.message)); }
    };

    const add = h("button", { class: "btn primary", type: "button", onclick: async () => {
      add.disabled = true; add.textContent = "Checking…";
      try {
        await api("POST", "/registries", { server: server.value, username: user.value, password: pass.value });
        toast("Signed in to " + (server.value.trim() || "Docker Hub"));
        server.value = ""; user.value = ""; pass.value = "";
        load();
      } catch (e) { toast(e.message, true); }
      finally { add.disabled = false; add.textContent = "Sign in"; pass.value = ""; }
    } }, "Sign in");

    load();
    return h("div", { class: "section", id: "registries" }, h("h3", {}, "Registry logins"),
      h("p", { class: "hint" }, "Sign in to a private container registry so apps can download its images. The registry checks the login before it is saved. ",
        "For GitHub (ghcr.io) use a personal access token with read:packages. Docker keeps the login on this server for root."),
      list,
      h("div", { class: "multi" }, row("Registry", server), row("User name", user), row("Password or token", pass),
        h("div", { class: "foot" }, add)));
  }

  P.settingsSections.push(section);
})();
