"use strict";
// Fun touches: Pip, Procyon's raccoon mascot, plus celebrations and badges.
// Pip's mood follows Doctor (happy, worried, alarmed; sleepy before the first
// report). Pip shows on the dashboard, in the sidebar, on empty pages, on
// error pages and in the welcome wizard. Confetti marks a finished backup or
// parity check, and the dashboard shows the crash-free streak and badges.
// Backend: internal/fun. Every part can be turned off in Settings → Fun
// touches, and nothing moves when the device asks for reduced motion.
//
// Pip is drawn from the shapes below with createElementNS (no innerHTML) and
// colored with CSS variables, so a theme can recolor Pip:
//   --pip-a (indigo facets), --pip-b (mint facets), --pip-light (brows,
//   muzzle, ear rims), --pip-dark (mask, nose), --pip-accent (hat, alarm marks).
(() => {
  const P = window.Procyon;
  const NS = "http://www.w3.org/2000/svg";

  const css = `
:root{--pip-a:var(--indigo,#6366f1);--pip-b:var(--mint,#5eead4);--pip-light:#f1f5f9;--pip-dark:#0b0f17;--pip-accent:var(--amber,#fbbf24);--pip-alarm:var(--red,#f87171)}
.pip{display:inline-block;flex:none;overflow:visible}
.pip .a{fill:var(--pip-a)}.pip .b{fill:var(--pip-b)}.pip .l{fill:var(--pip-light)}.pip .d{fill:var(--pip-dark)}
.pip .acc{fill:var(--pip-accent)}.pip .alarm{fill:var(--pip-alarm)}.pip .sd{fill:#000;fill-opacity:.2}.pip .sl{fill:#fff;fill-opacity:.16}
.pip .ln{fill:none;stroke:var(--pip-light);stroke-width:3.2;stroke-linecap:round;stroke-linejoin:round}
.pip .lnd{fill:none;stroke:var(--pip-dark);stroke-width:2.4;stroke-linecap:round;stroke-linejoin:round}
.pip .lna{fill:none;stroke:var(--pip-alarm);stroke-width:3;stroke-linecap:round}
.pip .lnb{fill:none;stroke:var(--pip-b);stroke-width:2.2;stroke-linecap:round}
.pip .head,.pip .drop,.pip .zz,.pip .blink,.pip .bang{transform-box:fill-box;transform-origin:center}
body.pip-off .pip-deco{display:none!important}
@media (prefers-reduced-motion:no-preference){
  .pip.m-happy .head,.pip.m-wave .head{animation:pip-bob 3.2s ease-in-out infinite}
  .pip.m-party .head{animation:pip-hop 1.1s ease-in-out infinite}
  .pip.m-alarmed .head{animation:pip-shake .5s ease-in-out infinite}
  .pip.m-worried .drop{animation:pip-drip 2.4s ease-in infinite}
  .pip.m-sleepy .zz{animation:pip-float 3s ease-in-out infinite}
  .pip .blink{animation:pip-blink 5s infinite}
  .pip.m-wave .paw{transform-box:fill-box;transform-origin:30% 100%;animation:pip-wave 1.4s ease-in-out infinite}
  .pip.m-alarmed .bang{animation:pip-flash 1s steps(2,end) infinite}
}
@keyframes pip-bob{0%,100%{transform:translateY(0)}50%{transform:translateY(-2.5px)}}
@keyframes pip-hop{0%,100%{transform:translateY(0) rotate(-2deg)}50%{transform:translateY(-6px) rotate(2deg)}}
@keyframes pip-shake{0%,100%{transform:translateX(0)}25%{transform:translateX(-1.6px)}75%{transform:translateX(1.6px)}}
@keyframes pip-drip{0%{transform:translateY(-3px);opacity:0}30%{opacity:1}100%{transform:translateY(5px);opacity:0}}
@keyframes pip-float{0%,100%{transform:translate(0,0);opacity:.5}50%{transform:translate(2px,-4px);opacity:1}}
@keyframes pip-blink{0%,94%,100%{transform:scaleY(1)}96%{transform:scaleY(.1)}}
@keyframes pip-wave{0%,100%{transform:rotate(0)}50%{transform:rotate(-22deg)}}
@keyframes pip-flash{50%{opacity:.25}}

.pip-card{display:flex;gap:16px;align-items:center;background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 18px;margin-bottom:16px;min-width:0}
.pip-card .pip-btn{background:none;border:0;padding:0;cursor:pointer;line-height:0;border-radius:50%}
.pip-card .pip-btn:focus-visible{outline:2px solid var(--pip-b);outline-offset:4px}
.pip-card .say{flex:1;min-width:0;display:grid;gap:8px}
.pip-bubble{position:relative;background:var(--panel2);border:1px solid var(--line);border-radius:12px;padding:9px 13px;font-size:14px;line-height:1.4;justify-self:start;max-width:100%;overflow-wrap:anywhere}
.pip-bubble::before{content:"";position:absolute;left:-7px;top:14px;width:12px;height:12px;background:inherit;border-left:1px solid var(--line);border-bottom:1px solid var(--line);transform:rotate(45deg)}
.pip-bubble.worried{border-color:#5a4a1a}.pip-bubble.alarmed{border-color:#5a2424}
.pip-bubble a{margin-left:6px;white-space:nowrap}
.pip-streak{font-size:13px;color:var(--muted)}.pip-streak b{color:var(--text);font-size:15px}
.pip-badges{display:flex;flex-wrap:wrap;gap:6px}
.pip-badge{display:inline-flex;align-items:center;gap:6px;font-size:12px;padding:3px 10px 3px 4px;border-radius:99px;border:1px solid var(--line);background:var(--panel2);max-width:100%}
.pip-badge i{width:18px;height:18px;flex:none;clip-path:polygon(50% 0,93% 25%,93% 75%,50% 100%,7% 75%,7% 25%);background:linear-gradient(135deg,var(--pip-a),var(--pip-b))}
.pip-badge.next{color:var(--muted);border-style:dashed}.pip-badge.next i{background:var(--line)}
.pip-badge .prog{width:46px;height:4px;border-radius:2px;background:var(--line);overflow:hidden}.pip-badge .prog u{display:block;height:100%;background:var(--pip-b)}
.pip-side{display:flex;align-items:center;gap:8px;color:var(--muted);text-decoration:none;font-size:12px;padding:2px 0}
.pip-side:hover{color:var(--text)}
.pip-empty{display:block;margin:0 auto 10px}
.pip-error{display:flex;gap:16px;align-items:center;flex-wrap:wrap}.pip-error .err{margin:0}
.pip-cheer{position:fixed;left:50%;bottom:24px;transform:translateX(-50%);z-index:30;display:flex;gap:12px;align-items:center;background:var(--panel);border:1px solid var(--pip-b);border-radius:14px;padding:10px 16px 10px 10px;box-shadow:0 10px 40px #0008;max-width:min(520px,92vw)}
.pip-cheer b{display:block}.pip-cheer span{font-size:13px;color:var(--muted);overflow-wrap:anywhere}
.pip-cheer .x{background:none;border:0;color:var(--muted);font-size:18px;cursor:pointer;margin-left:4px}
.pip-confetti{position:fixed;inset:0;pointer-events:none;z-index:29;overflow:hidden}
.pip-confetti i{position:absolute;top:-16px;width:8px;height:12px;border-radius:2px;animation:pip-fall var(--d) cubic-bezier(.3,.6,.6,1) var(--w) forwards}
@keyframes pip-fall{to{transform:translate(var(--x),110vh) rotate(var(--r))}}
.wiz-hello{display:flex;gap:14px;align-items:center}.wiz-hello h2{margin:0 0 4px}
.fun-switches{display:grid;gap:10px}.fun-switches label{display:flex;gap:10px;align-items:flex-start;cursor:pointer}
.fun-switches input{width:auto;margin-top:3px}.fun-switches b{display:block;font-weight:600}
.fun-preview{display:flex;gap:14px;align-items:center;flex-wrap:wrap;margin-top:12px}
@media(max-width:600px){.pip-card{flex-direction:column;align-items:flex-start;padding:12px 14px}.pip-card .pip-btn{align-self:center}.pip-bubble::before{display:none}.pip-cheer{bottom:12px}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  // ---------- Pip ----------
  // Shapes are [tag, class, attributes]. x mirrors a left-side point list to
  // the right side of the 120×120 face.
  const mirror = (pts) => pts.trim().split(/\s+/).map((p) => { const [x, y] = p.split(","); return `${120 - +x},${y}`; }).join(" ");
  const poly = (cls, pts) => ["polygon", cls, { points: pts }];
  const pair = (clsL, clsR, pts) => [poly(clsL, pts), poly(clsR, mirror(pts))];

  // The face, low-poly like the Procyon logo: indigo and mint facets, a
  // white muzzle and brows, and the dark raccoon mask.
  const EAR = "15,10 10,52 44,32";
  const EAR_IN = "19,21 16,46 37,33";
  const face = (worried) => [
    // head base and facets
    poly("a", "42,28 60,20 78,28 106,58 98,80 74,98 60,106 46,98 22,80 14,58"),
    poly("b", "42,28 56,22 57,50 38,46"), poly("sd", "56,22 60,20 64,22 63,50 60,58 57,50"),
    poly("sl", "64,22 78,28 82,46 63,50"), poly("b", "78,28 106,58 82,46"),
    poly("b", "14,58 38,46 26,58"), poly("b", "106,58 82,46 94,58"), poly("sd", "106,58 82,46 94,58"),
    poly("sd", "14,58 24,70 22,80"), poly("b", "106,58 96,70 98,80"),
    // lower cheeks, chin and chest
    poly("b", "22,80 36,76 48,84"), poly("sl", "98,80 84,76 72,84"),
    poly("sd", "22,80 46,98 48,84"), poly("b", "98,80 74,98 72,84"), poly("sd", "98,80 74,98 72,84"),
    poly("b", "60,92 74,98 60,106"), poly("sd", "46,98 60,92 60,106"),
    // brows (white) and mask (dark)
    ...(worried ? pair("l", "l", "20,59 40,54 53,47 46,55") : pair("l", "l", "20,58 42,48 54,56 40,54")),
    ...pair("d", "d", "16,62 40,55 55,62 52,72 36,76 22,70"),
    poly("d", "52,62 60,58 68,62 66,68 54,68"),
    // muzzle, shaded on the right, and nose
    poly("l", "47,70 60,63 73,70 71,84 60,93 49,84"), poly("sd", "60,63 73,70 71,84 60,93"),
    poly("d", "54,72 66,72 60,79"),
  ];
  const ears = (cls = "") => ["g", "ears " + cls, {}, [
    ["g", "ear-l", {}, [poly("l", EAR), poly("a", EAR_IN), poly("sd", "19,21 16,46 26,38")]],
    ["g", "ear-r", {}, [poly("l", mirror(EAR)), poly("a", mirror(EAR_IN)), poly("sd", mirror("19,21 16,46 26,38"))]],
  ]];

  // Eyes sit on the mask: left around (37,64), right around (83,64).
  const eyes = {
    open: () => [["g", "blink", {}, [
      poly("l", "30,64 38,60 45,63 39,67"), poly("l", mirror("30,64 38,60 45,63 39,67")),
      ["circle", "d", { cx: 39, cy: 63.6, r: 1.9 }], ["circle", "d", { cx: 81, cy: 63.6, r: 1.9 }]]]],
    look: () => [["g", "blink", {}, [
      poly("l", "30,64 38,60 45,63 39,67"), poly("l", mirror("30,64 38,60 45,63 39,67")),
      ["circle", "d", { cx: 41.5, cy: 62.6, r: 1.9 }], ["circle", "d", { cx: 85.5, cy: 62.6, r: 1.9 }]]]],
    happy: () => [["path", "ln", { d: "M31 66 Q37.5 58 44 65" }], ["path", "ln", { d: "M76 65 Q82.5 58 89 66" }]],
    closed: () => [["path", "ln", { d: "M31 64 Q37.5 68.5 44 64.5" }], ["path", "ln", { d: "M76 64.5 Q82.5 68.5 89 64" }]],
    wide: () => [["circle", "l", { cx: 37.5, cy: 64, r: 5.6 }], ["circle", "l", { cx: 82.5, cy: 64, r: 5.6 }],
      ["circle", "d", { cx: 37.5, cy: 64.5, r: 2 }], ["circle", "d", { cx: 82.5, cy: 64.5, r: 2 }]],
    dizzy: () => [["path", "ln", { d: "M33 60.5 L42 67.5 M42 60.5 L33 67.5" }], ["path", "ln", { d: "M78 60.5 L87 67.5 M87 60.5 L78 67.5" }]],
  };
  const mouths = {
    smile: ["path", "lnd", { d: "M60 79 V82.5 M54.5 83 Q60 88.5 65.5 83" }],
    open: ["g", "", {}, [["path", "d", { d: "M53.5 82 Q60 81 66.5 82 Q65 91 60 91 Q55 91 53.5 82 Z" }], ["path", "a", { d: "M56.5 87.5 Q60 85 63.5 87.5 Q62.5 90.4 60 90.4 Q57.5 90.4 56.5 87.5 Z" }]]],
    flat: ["path", "lnd", { d: "M60 79 V82.5 M55.5 85.5 Q60 83.5 64.5 85.5" }],
    wavy: ["path", "lnd", { d: "M60 79 V82 M54 85.5 Q56.5 83 59 85.5 Q61.5 88 64 85.5 Q65.5 84 66.5 85" }],
    o: ["ellipse", "d", { cx: 60, cy: 86, rx: 3.2, ry: 4 }],
  };

  const extras = {
    drop: () => ["path", "b drop", { d: "M102 36 Q97 44 99.5 47 Q102 50 104.5 47 Q107 44 102 36 Z" }],
    zz: () => ["g", "zz", {}, [["path", "lnb", { d: "M92 30 H100 L92 38 H100" }], ["path", "lnb", { d: "M103 18 H108 L103 23 H108" }]]],
    bang: () => ["g", "bang", {}, [["path", "lna", { d: "M8 30 L11 42" }], ["circle", "alarm", { cx: 12.4, cy: 47.5, r: 1.8 }],
      ["path", "lna", { d: "M112 30 L109 42" }], ["circle", "alarm", { cx: 107.6, cy: 47.5, r: 1.8 }]]],
    hat: () => ["g", "hat", {}, [["polygon", "acc", { points: "66,4 52,30 80,30" }], ["polygon", "a", { points: "59.5,16 72.5,16 75.5,22 56.5,22" }],
      ["polygon", "sd", { points: "66,4 80,30 69,30" }], ["circle", "b", { cx: 66, cy: 4, r: 3.4 }]]],
    bits: () => ["g", "bits", {}, [["rect", "acc", { x: 6, y: 22, width: 4, height: 6, transform: "rotate(25 8 25)" }],
      ["rect", "b", { x: 106, y: 40, width: 4, height: 6, transform: "rotate(-30 108 43)" }], ["rect", "a", { x: 100, y: 14, width: 4, height: 6, transform: "rotate(50 102 17)" }],
      ["circle", "alarm", { cx: 14, cy: 40, r: 2 }]]],
    paw: () => ["g", "paw", {}, [["polygon", "a", { points: "90,118 98,92 110,92 106,118" }], ["polygon", "sd", { points: "104,92 110,92 106,118 100,118" }],
      ["ellipse", "a", { cx: 104, cy: 86, rx: 9, ry: 8 }], ["ellipse", "l", { cx: 104, cy: 88, rx: 4.6, ry: 3.8 }],
      ["circle", "l", { cx: 98.5, cy: 81.5, r: 2 }], ["circle", "l", { cx: 104, cy: 79.5, r: 2 }], ["circle", "l", { cx: 109.5, cy: 81.5, r: 2 }]]],
    bandage: () => ["g", "", {}, [["rect", "l", { x: 66, y: 27, width: 15, height: 6, rx: 2, transform: "rotate(-25 73.5 30)" }],
      ["path", "lnd", { d: "M71 30 L72.5 30 M75 29 L76.5 29", transform: "rotate(-25 73.5 30)", "stroke-width": 1.2 }]]],
  };

  // Each mood picks eyes, a mouth and extras. Unknown moods are "idle".
  const MOODS = {
    idle: { eyes: "open", mouth: "smile" },
    happy: { eyes: "happy", mouth: "smile" },
    worried: { eyes: "open", mouth: "wavy", brows: true, extras: ["drop"] },
    alarmed: { eyes: "wide", mouth: "o", earsBack: true, extras: ["bang"] },
    sleepy: { eyes: "closed", mouth: "flat", extras: ["zz"] },
    party: { eyes: "happy", mouth: "open", extras: ["hat", "bits"] },
    wave: { eyes: "happy", mouth: "open", extras: ["paw"] },
    curious: { eyes: "look", mouth: "flat", tilt: -7 },
    oops: { eyes: "dizzy", mouth: "wavy", extras: ["bandage"], tilt: 6 },
  };
  const LABELS = { idle: "Pip the raccoon", happy: "Pip is happy", worried: "Pip is worried", alarmed: "Pip is alarmed",
    sleepy: "Pip is sleepy", party: "Pip is celebrating", wave: "Pip waves hello", curious: "Pip looks around", oops: "Pip is dizzy" };

  function build(node) {
    const [tag, cls, attrs, kids] = node;
    const el = document.createElementNS(NS, tag);
    if (cls) el.setAttribute("class", cls);
    for (const [k, v] of Object.entries(attrs || {})) el.setAttribute(k, v);
    for (const k of kids || []) el.append(build(k));
    return el;
  }

  // pip(mood, {size, label}) returns an <svg>. Pass label "" for a purely
  // decorative Pip next to text that says the same thing.
  function pip(mood = "idle", opts = {}) {
    const m = MOODS[mood] ? mood : "idle";
    const d = MOODS[m];
    const size = opts.size || 96;
    const head = [ears(d.earsBack ? "back" : ""), ...face(d.brows)];
    head.push(...eyes[d.eyes](), mouths[d.mouth]);
    const ex = (d.extras || []).map((x) => extras[x]());
    const svg = build(["svg", "pip m-" + m + " " + (opts.class || ""), { viewBox: "-4 -4 128 124", width: size, height: size * 124 / 128 }, [
      ["g", "head", d.tilt ? { transform: `rotate(${d.tilt} 60 64)` } : {}, head.concat(ex.filter((x) => x[1] !== "paw" && x[1] !== "bits"))],
      ...ex.filter((x) => x[1] === "paw" || x[1] === "bits"),
    ]]);
    if (d.earsBack) {
      svg.querySelector(".ear-l").setAttribute("transform", "rotate(-14 30 40)");
      svg.querySelector(".ear-r").setAttribute("transform", "rotate(14 90 40)");
    }
    const label = opts.label ?? LABELS[m];
    if (label) { svg.setAttribute("role", "img"); svg.setAttribute("aria-label", label); svg.append(build(["title", "", {}, []])); svg.lastChild.textContent = label; }
    else svg.setAttribute("aria-hidden", "true");
    return svg;
  }
  P.pip = pip;
  P.pipMoods = Object.keys(MOODS);

  // ---------- state ----------
  // The latest GET /api/fun. Settings default to on until it loads.
  let fun = null;
  const on = (k) => !fun || fun.settings[k];
  const reduced = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
  // P.pipFor(mood, opts) is pip() when the mascot is on, else null. Other
  // modules (the welcome wizard) use it so the setting applies to them too.
  P.pipFor = (mood, opts = {}) => (on("mascot") ? pip(mood, { ...opts, class: "pip-deco " + (opts.class || "") }) : null);

  const plural = (n, w) => `${n} ${w}${n === 1 ? "" : "s"}`;
  function say(st) {
    const f = st.health.fail, w = st.health.warn;
    switch (st.mood) {
      case "alarmed": return [`Uh oh! Doctor found ${plural(f, "problem")}${w ? ` and ${plural(w, "warning")}` : ""}. Let's fix ${f === 1 ? "it" : "them"}.`, true];
      case "worried": return [`Hmm, Doctor found ${plural(w, "warning")}. Worth a look when you have a minute.`, true];
      case "sleepy": return ["Doctor hasn't checked the server yet. I'll keep an eye out.", false];
      default: return ["All good here! Doctor checked everything and found nothing wrong.", false];
    }
  }

  // ---------- dashboard ----------
  function badgeRow(st) {
    const { h } = P;
    const earned = st.badges.filter((b) => b.earned);
    const next = st.badges.filter((b) => !b.earned);
    // The newest four earned, then what is next in each track.
    return h("div", { class: "pip-badges" },
      earned.slice(-4).map((b) => h("span", { class: "pip-badge", title: b.desc }, h("i"), b.label)),
      next.slice(0, 3).map((b) => h("span", { class: "pip-badge next", title: `${b.desc} (${b.have} of ${b.goal})` }, h("i"), b.label,
        h("span", { class: "prog", "aria-hidden": "true" }, h("u", { style: `width:${Math.min(100, (b.have / b.goal) * 100).toFixed(0)}%` })))));
  }
  function streakLine(st) {
    const { h } = P;
    const s = st.streak;
    const best = s.best > s.days ? ` Best: ${plural(s.best, "day")}.` : "";
    return h("div", { class: "pip-streak" }, h("b", {}, plural(s.days, "day")), " without an app crash.", best,
      st.uptimeDays ? ` Up for ${plural(st.uptimeDays, "day")}.` : "");
  }
  P.dashboardSections.unshift(async () => {
    const { h } = P;
    const st = await load();
    if (!st.settings.mascot && !st.settings.badges) return null;
    const [text, link] = say(st);
    return h("div", { class: "pip-card" },
      st.settings.mascot ? h("button", { class: "pip-btn", type: "button", title: "Open Doctor", onclick: () => (location.hash = "#/doctor") }, pip(st.mood, { size: 84 })) : null,
      h("div", { class: "say" },
        st.settings.mascot ? h("div", { class: "pip-bubble " + st.mood }, text, link ? h("a", { href: "#/doctor" }, "Open Doctor →") : null)
          : h("div", {}, text, link ? h("a", { href: "#/doctor", style: "margin-left:6px" }, "Open Doctor →") : null),
        st.settings.badges ? streakLine(st) : null,
        st.settings.badges ? badgeRow(st) : null));
  });

  // ---------- sidebar ----------
  function sidebar() {
    const foot = document.querySelector(".side-foot");
    if (!foot) return;
    let el = document.getElementById("pip-side");
    if (!fun || !fun.settings.mascot) { if (el) el.remove(); return; }
    const words = { happy: "All good", worried: "A few warnings", alarmed: "Needs attention", sleepy: "Not checked yet" };
    const node = P.h("a", { id: "pip-side", class: "pip-side", href: "#/doctor", title: "Pip: " + words[fun.mood] + ". Open Doctor." },
      pip(fun.mood, { size: 30, label: "" }), words[fun.mood] || "");
    if (el) el.replaceWith(node); else foot.prepend(node);
  }

  // ---------- empty pages and errors ----------
  // Any .empty block on a page gets Pip looking around (or happy, for "no
  // problems" style messages). App.js marks a page that failed to load with
  // .page-error, which gets a dizzy Pip.
  function decorate(root) {
    if (!on("mascot")) return;
    for (const el of root.querySelectorAll ? root.querySelectorAll(".empty:not([data-pip]), .page-error:not([data-pip])") : []) {
      el.dataset.pip = "1";
      if (el.classList.contains("page-error")) { el.classList.add("pip-error"); el.prepend(pip("oops", { size: 88, class: "pip-deco" })); continue; }
      const happy = /^\s*✓/.test(el.textContent);
      el.prepend(pip(happy ? "happy" : "curious", { size: 64, label: "", class: "pip-deco pip-empty" }));
    }
  }
  const view = document.getElementById("view");
  if (view) new MutationObserver((ms) => { for (const m of ms) for (const n of m.addedNodes) if (n.nodeType === 1) { if (n.matches(".empty, .page-error")) decorate(n.parentNode); else decorate(n); } })
    .observe(view, { childList: true, subtree: true });

  // ---------- celebrations ----------
  const SEEN = "procyon.pip.seen";
  function confetti() {
    if (reduced()) return;
    const box = P.h("div", { class: "pip-confetti", "aria-hidden": "true" });
    const colors = ["var(--pip-a)", "var(--pip-b)", "var(--pip-accent)", "var(--pip-light)", "var(--pip-alarm)"];
    for (let i = 0; i < 90; i++) {
      const r = Math.random;
      box.append(P.h("i", { style: `left:${(r() * 100).toFixed(1)}%;background:${colors[i % colors.length]};--x:${((r() - .5) * 240).toFixed(0)}px;` +
        `--r:${(r() * 900 - 450).toFixed(0)}deg;--d:${(2.2 + r() * 1.8).toFixed(2)}s;--w:${(r() * .6).toFixed(2)}s` }));
    }
    document.body.append(box);
    setTimeout(() => box.remove(), 5000);
  }
  // celebrate shows confetti and a note from Pip. P.celebrate(title, text) is
  // public so other modules can cheer too; it respects the setting.
  function celebrate(title, text) {
    if (!on("celebrations")) return;
    const { h } = P;
    document.querySelectorAll(".pip-cheer").forEach((x) => x.remove());
    confetti();
    const note = h("div", { class: "pip-cheer", role: "status" },
      on("mascot") ? pip("party", { size: 56, label: "" }) : null,
      h("div", {}, h("b", {}, title), text ? h("span", {}, text) : null),
      h("button", { class: "x", type: "button", title: "Close", onclick: () => note.remove() }, "×"));
    document.body.append(note);
    setTimeout(() => note.remove(), 8000);
  }
  P.celebrate = celebrate;

  function checkCelebrations(st) {
    const list = st.celebrations || [];
    const top = list.reduce((m, c) => Math.max(m, c.id), 0);
    const seen = localStorage.getItem(SEEN);
    // A browser's first visit starts from now: no confetti for old news.
    if (seen === null) { localStorage.setItem(SEEN, String(top)); return; }
    const fresh = list.filter((c) => c.id > +seen);
    if (!fresh.length) return;
    localStorage.setItem(SEEN, String(top));
    const last = fresh[fresh.length - 1];
    const what = last.kind === "parity" ? "Parity check done!" : "Backup done!";
    celebrate(what, last.text + (fresh.length > 1 ? ` (and ${fresh.length - 1} more)` : ""));
  }

  // ---------- loading ----------
  function apply(st) {
    fun = st;
    document.body.classList.toggle("pip-off", !st.settings.mascot);
    sidebar();
    checkCelebrations(st);
  }
  async function load() {
    const st = await P.api("GET", "/fun");
    apply(st);
    return st;
  }
  P.onLogin.push(async () => {
    await load().catch(() => {});
    // Check again every minute while the page is open, for Pip's mood and
    // finished backups.
    setInterval(() => { if (!document.hidden && !document.getElementById("shell").classList.contains("hidden")) load().catch(() => {}); }, 60000);
  });

  // ---------- settings ----------
  P.settingsSections.push(() => {
    const { h, api, toast } = P;
    const box = h("div", { class: "fun-switches" }, h("p", { class: "muted" }, "Loading…"));
    const preview = h("div", { class: "fun-preview" });
    const draw = (s) => {
      const sw = (key, label, hint) => h("label", {},
        h("input", { type: "checkbox", checked: s[key], onchange: async (e) => {
          const next = { ...s, [key]: e.target.checked };
          try { s = await api("PUT", "/fun/settings", next); fun = { ...(fun || {}), settings: s }; await load(); draw(s); toast("Saved"); }
          catch (ex) { e.target.checked = !e.target.checked; toast(ex.message, true); }
        } }),
        h("div", {}, h("b", {}, label), h("div", { class: "hint" }, hint)));
      box.replaceChildren(
        sw("mascot", "Pip the raccoon", "Pip shows on the dashboard, in the menu, on empty pages and errors, and in the welcome wizard. Pip's mood follows Doctor."),
        sw("celebrations", "Celebrations", "Confetti and a note when a backup or parity check finishes."),
        sw("badges", "Streak and badges", "Days without an app crash, uptime and backup milestones on the dashboard."));
      preview.replaceChildren(
        s.mascot ? h("div", { style: "display:flex;gap:6px;flex-wrap:wrap" }, ["happy", "worried", "alarmed", "sleepy"].map((m) => pip(m, { size: 48 }))) : null,
        h("button", { class: "btn", type: "button", disabled: !s.celebrations, onclick: () => celebrate("Backup done!", "This is what a finished backup looks like.") }, "Preview a celebration"),
        h("span", { class: "hint" }, "Animations stay still when your device asks for reduced motion."));
    };
    api("GET", "/fun").then((st) => draw(st.settings)).catch((e) => box.replaceChildren(e.message));
    return h("div", { class: "section", id: "fun" }, h("h3", {}, "Fun touches"), box, preview);
  });
})();
