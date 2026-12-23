"use strict";
// Fun touches: Baxter, Procyon's raccoon mascot, plus celebrations and badges.
// Baxter's mood follows Doctor (happy, worried, alarmed; sleepy before the first
// report). Baxter shows on the dashboard, in the sidebar, on empty pages, on
// error pages and in the welcome wizard. Confetti marks a finished backup or
// parity check, and the dashboard shows the crash-free streak and badges.
// Backend: internal/fun. Every part can be turned off in Settings → Fun
// touches, and nothing moves when the device asks for reduced motion.
//
// Baxter is drawn from the shapes below with createElementNS (no innerHTML) and
// colored with CSS variables, so a theme can recolor Baxter:
//   --pip-a (fur undertone, collar, irises), --pip-b (collar tag, sweat drop,
//   sleepy Z, muzzle tint), --pip-light (brows, muzzle, eyes), --pip-dark
//   (mask, nose, pupils), --pip-accent (party hat), --pip-alarm (alarm marks).
(() => {
  const P = window.Procyon;
  const NS = "http://www.w3.org/2000/svg";

  const css = `
:root{--pip-a:var(--indigo,#6366f1);--pip-b:var(--mint,#5eead4);--pip-light:#f4f5f7;--pip-dark:#1d222b;--pip-accent:var(--amber,#fbbf24);--pip-alarm:var(--red,#f87171)}
.pip{display:inline-block;flex:none;overflow:visible}
.pip .fur-hi{stop-color:#b5bcc9;stop-color:color-mix(in srgb,var(--pip-a) 14%,#b5bcc9)}
.pip .fur-mid{stop-color:#8e96a6;stop-color:color-mix(in srgb,var(--pip-a) 22%,#8e96a6)}
.pip .fur-lo{stop-color:#666e7e;stop-color:color-mix(in srgb,var(--pip-a) 30%,#666e7e)}
.pip .fur-base{fill:#8e96a6;fill:color-mix(in srgb,var(--pip-a) 22%,#8e96a6)}
.pip .fur-stripe{fill:#596070;fill:color-mix(in srgb,var(--pip-a) 32%,#596070)}
.pip .ear-in{fill:#f2b5c4;fill:color-mix(in srgb,var(--pip-b) 18%,#f2b5c4)}
.pip .mask-hi{stop-color:#374151;stop-color:color-mix(in srgb,var(--pip-dark) 82%,#374151)}
.pip .mask-lo{stop-color:#0f172a;stop-color:color-mix(in srgb,var(--pip-dark) 94%,#0f172a)}
.pip .muz-hi{stop-color:var(--pip-light)}
.pip .muz-lo{stop-color:#dce1e8;stop-color:color-mix(in srgb,var(--pip-b) 12%,#dce1e8)}
.pip .blush-c{stop-color:#f48fb1;stop-opacity:.55}
.pip .blush-o{stop-color:#f48fb1;stop-opacity:0}
.pip .iris{fill:#241914;fill:color-mix(in srgb,var(--pip-a) 45%,#241914)}
.pip .tongue{fill:#f47296}
.pip .a{fill:var(--pip-a)}.pip .b{fill:var(--pip-b)}.pip .l{fill:var(--pip-light)}.pip .d{fill:var(--pip-dark)}
.pip .acc{fill:var(--pip-accent)}.pip .alarm{fill:var(--pip-alarm)}
.pip .ln{fill:none;stroke:var(--pip-light);stroke-width:3.3;stroke-linecap:round;stroke-linejoin:round}
.pip .lnd{fill:none;stroke:#241914;stroke-width:2.3;stroke-linecap:round;stroke-linejoin:round}
.pip .lna{fill:none;stroke:var(--pip-alarm);stroke-width:3.2;stroke-linecap:round}
.pip .lnb{fill:none;stroke:var(--pip-b);stroke-width:2.6;stroke-linecap:round;stroke-linejoin:round}
.pip .head,.pip .drop,.pip .zz,.pip .blink,.pip .bang,.pip .think circle{transform-box:fill-box;transform-origin:center}
body.pip-off .pip-deco{display:none!important}
@media (prefers-reduced-motion:no-preference){
  .pip.m-happy .head,.pip.m-wave .head{animation:pip-bob 3.2s ease-in-out infinite}
  .pip.m-party .head{animation:pip-hop 1.1s ease-in-out infinite}
  .pip.m-alarmed .head{animation:pip-shake .5s ease-in-out infinite}
  .pip.m-worried .drop{animation:pip-drip 2.4s ease-in infinite}
  .pip.m-sleepy .zz{animation:pip-float 3s ease-in-out infinite}
  .pip .blink{animation:pip-blink 5s infinite}
  .pip.m-wave .paw{transform-box:fill-box;transform-origin:15% 100%;animation:pip-wave 1.4s ease-in-out infinite}
  .pip.m-alarmed .bang{animation:pip-flash 1s steps(2,end) infinite}
  .pip.m-thinking .head{animation:pip-bob 2.4s ease-in-out infinite}
  .pip .think circle{animation:pip-dot 1.2s ease-in-out infinite}.pip .think circle:nth-child(2){animation-delay:.2s}.pip .think circle:nth-child(3){animation-delay:.4s}
}
@keyframes pip-bob{0%,100%{transform:translateY(0)}50%{transform:translateY(-2.5px)}}
@keyframes pip-hop{0%,100%{transform:translateY(0) rotate(-2deg)}50%{transform:translateY(-6px) rotate(2deg)}}
@keyframes pip-shake{0%,100%{transform:translateX(0)}25%{transform:translateX(-1.6px)}75%{transform:translateX(1.6px)}}
@keyframes pip-drip{0%{transform:translateY(-3px);opacity:0}30%{opacity:1}100%{transform:translateY(5px);opacity:0}}
@keyframes pip-float{0%,100%{transform:translate(0,0);opacity:.5}50%{transform:translate(2px,-4px);opacity:1}}
@keyframes pip-blink{0%,94%,100%{transform:scaleY(1)}96%{transform:scaleY(.1)}}
@keyframes pip-wave{0%,100%{transform:rotate(0)}50%{transform:rotate(-16deg)}}
@keyframes pip-flash{50%{opacity:.25}}
@keyframes pip-dot{0%,60%,100%{opacity:.3;transform:translateY(0)}30%{opacity:1;transform:translateY(-3px)}}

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
.fun-switches>.fun-rename{padding-left:23px}.fun-name{display:flex;margin:4px 0 2px;gap:8px;align-items:center;flex-wrap:wrap}.fun-name input{max-width:220px}
.fun-preview{display:flex;gap:14px;align-items:center;flex-wrap:wrap;margin-top:12px}
@media(max-width:600px){.pip-card{flex-direction:column;align-items:flex-start;padding:12px 14px}.pip-card .pip-btn{align-self:center}.pip-bubble::before{display:none}.pip-cheer{bottom:12px}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  // ---------- Baxter ----------
  // Shapes are [tag, class, attributes, children]. Each SVG gets unique gradient
  // IDs so multiple Baxters on a page (with different themes) never collide.
  let seq = 0;
  function build(node) {
    const [tag, cls, attrs, kids] = node;
    const el = document.createElementNS(NS, tag);
    if (cls) el.setAttribute("class", cls);
    for (const [k, v] of Object.entries(attrs || {})) el.setAttribute(k, v);
    for (const k of kids || []) el.append(build(k));
    return el;
  }

  function defs(id) {
    return ["defs", "", {}, [
      ["radialGradient", "", { id: id + "fur", cx: "0.42", cy: "0.28", r: "0.75" }, [
        ["stop", "fur-hi", { offset: "0%" }], ["stop", "fur-mid", { offset: "62%" }], ["stop", "fur-lo", { offset: "100%" }],
      ]],
      ["linearGradient", "", { id: id + "mask", x1: "0", y1: "0", x2: "0", y2: "1" }, [
        ["stop", "mask-hi", { offset: "0%" }], ["stop", "mask-lo", { offset: "100%" }],
      ]],
      ["radialGradient", "", { id: id + "muz", cx: "0.45", cy: "0.3", r: "0.75" }, [
        ["stop", "muz-hi", { offset: "0%" }], ["stop", "muz-lo", { offset: "100%" }],
      ]],
      ["radialGradient", "", { id: id + "blush" }, [
        ["stop", "blush-c", { offset: "0%" }], ["stop", "blush-o", { offset: "100%" }],
      ]],
    ]];
  }

  const body = (id) => ["g", "body", {}, [
    ["path", "", { d: "M24 114 C25 93, 42 86, 60 86 C78 86, 95 93, 96 114 Z", fill: `url(#${id}fur)` }],
    ["ellipse", "", { cx: 60, cy: 105, rx: 19, ry: 14, fill: `url(#${id}muz)` }],
    ["path", "a", { d: "M41 91 Q60 99 79 91 Q76 96 60 100 Q44 96 41 91 Z" }],
    ["circle", "b", { cx: 60, cy: 100, r: 3.4 }],
  ]];

  const ears = (id, back) => ["g", "ears", {}, [
    ["g", "ear-l", back ? { transform: "translate(-1 5) rotate(-14 32 38)" } : {}, [
      ["circle", "", { cx: 30, cy: 33, r: 14, fill: `url(#${id}fur)` }],
      ["circle", "ear-in", { cx: 31, cy: 34, r: 8.2 }],
    ]],
    ["g", "ear-r", back ? { transform: "translate(1 5) rotate(14 88 38)" } : {}, [
      ["circle", "", { cx: 90, cy: 33, r: 14, fill: `url(#${id}fur)` }],
      ["circle", "ear-in", { cx: 89, cy: 34, r: 8.2 }],
    ]],
  ]];

  const headBase = (id, worried) => [
    ["path", "", {
      d: "M60 25 C84 25, 102 41, 102 61 Q107 67 104 72 Q107 77 100 80 C93 92, 77 97, 60 97 C43 97, 27 92, 20 80 Q13 77 16 72 Q13 67 18 61 C18 41, 36 25, 60 25 Z",
      fill: `url(#${id}fur)`,
    }],
    ["path", "fur-stripe", { d: "M60 26 Q55 37 60 48 Q65 37 60 26 Z" }],
    ...(worried ? [
      ["path", "l", { d: "M27 51 Q37 45 48 41 Q47 45 38 48 Q31 51 27 51 Z" }],
      ["path", "l", { d: "M93 51 Q83 45 72 41 Q73 45 82 48 Q89 51 93 51 Z" }],
    ] : [
      ["path", "l", { d: "M26 49 Q37 39 50 45 Q47 48 39 46 Q31 47 26 49 Z" }],
      ["path", "l", { d: "M94 49 Q83 39 70 45 Q73 48 81 46 Q89 47 94 49 Z" }],
    ]),
    ["path", "", {
      d: "M18 63 C20 49, 38 46, 54 53 Q60 56 66 53 C82 46, 100 49, 102 63 C101 75, 86 78, 72 72 Q60 66 48 72 C34 78, 19 75, 18 63 Z",
      fill: `url(#${id}mask)`,
    }],
    ["ellipse", "", { cx: 60, cy: 79, rx: 25, ry: 16.5, fill: `url(#${id}muz)` }],
    ["circle", "", { cx: 36, cy: 77, r: 7.5, fill: `url(#${id}blush)` }],
    ["circle", "", { cx: 84, cy: 77, r: 7.5, fill: `url(#${id}blush)` }],
    ["path", "d", { d: "M53.5 72.5 Q60 69.5 66.5 72.5 Q66 78.5 60 79.8 Q54 78.5 53.5 72.5 Z" }],
    ["ellipse", "l", { cx: 58.2, cy: 73.3, rx: 2.6, ry: 1.2, opacity: "0.75" }],
  ];

  const eyePair = (lx, ly, rx, ry, r = 8.2, px = 0, py = 0, pr = 5.4) => [
    ["g", "blink", {}, [
      ["circle", "l", { cx: lx, cy: ly, r }], ["circle", "l", { cx: rx, cy: ry, r }],
      ["circle", "iris", { cx: lx + px, cy: ly + py, r: pr }], ["circle", "iris", { cx: rx + px, cy: ry + py, r: pr }],
      ["circle", "d", { cx: lx + px, cy: ly + py, r: pr * 0.65 }], ["circle", "d", { cx: rx + px, cy: ry + py, r: pr * 0.65 }],
      ["circle", "l", { cx: lx + px - pr * 0.32, cy: ly + py - pr * 0.34, r: pr * 0.34 }],
      ["circle", "l", { cx: rx + px - pr * 0.32, cy: ry + py - pr * 0.34, r: pr * 0.34 }],
      ["circle", "l", { cx: lx + px + pr * 0.34, cy: ly + py + pr * 0.34, r: pr * 0.16 }],
      ["circle", "l", { cx: rx + px + pr * 0.34, cy: ry + py + pr * 0.34, r: pr * 0.16 }],
    ]],
  ];

  const eyes = {
    open: () => eyePair(42, 60.5, 78, 60.5, 8.2, 0.5, 0.3, 5.4),
    look: () => eyePair(42, 60.5, 78, 60.5, 8.2, 2.2, -1.2, 5.1),
    worried: (id) => [
      ...eyePair(42, 61, 78, 61, 7.8, 1.0, 0.6, 4.9),
      ["path", "", { d: "M32 58 Q41 54.5 51 50 L51 55 Q42 56.5 32 58 Z", fill: `url(#${id}mask)` }],
      ["path", "", { d: "M88 58 Q79 54.5 69 50 L69 55 Q78 56.5 88 58 Z", fill: `url(#${id}mask)` }],
    ],
    happy: () => [["path", "ln", { d: "M34 62 Q42 53 50 61" }], ["path", "ln", { d: "M70 61 Q78 53 86 62" }]],
    closed: () => [["path", "ln", { d: "M34 59.5 Q42 66 50 60" }], ["path", "ln", { d: "M70 60 Q78 66 86 59.5" }]],
    wide: () => eyePair(42, 60.5, 78, 60.5, 9.0, 0, 0, 3.6),
    dizzy: () => [["path", "ln", { d: "M37 56 L47 65 M47 56 L37 65" }], ["path", "ln", { d: "M73 56 L83 65 M83 56 L73 65" }]],
  };
  const mouths = {
    smile: ["path", "lnd", { d: "M60 79.5 V82.5 M53.5 83 Q56.8 87 60 83 Q63.2 87 66.5 83" }],
    open: ["g", "", {}, [
      ["path", "lnd", { d: "M60 79.5 V82" }],
      ["path", "", { d: "M52.5 82.2 Q60 81.2 67.5 82.2 Q66.2 90.5 60 90.5 Q53.8 90.5 52.5 82.2 Z", fill: "#241914" }],
      ["path", "tongue", { d: "M56.2 87 Q60 84.5 63.8 87 Q62.5 89.8 60 89.8 Q57.5 89.8 56.2 87 Z" }],
    ]],
    flat: ["path", "lnd", { d: "M60 79.5 V82.5 M55.5 85 Q60 83.5 64.5 85" }],
    wavy: ["path", "lnd", { d: "M60 79.5 V82 M53.5 85 Q56.2 82.5 59 85 Q61.8 87.5 64.5 85 Q66 83.8 67 84.6" }],
    o: ["ellipse", "", { cx: 60, cy: 85.2, rx: 3.4, ry: 4.2, fill: "#241914" }],
  };

  const extras = {
    drop: () => ["g", "drop", {}, [
      ["path", "b", { d: "M108 38 Q102 47 104.8 51 Q108 54.5 111.2 51 Q114 47 108 38 Z" }],
      ["circle", "l", { cx: 106.8, cy: 48.5, r: 1.2 }],
    ]],
    think: () => ["g", "think", {}, [["circle", "b", { cx: 98, cy: 22, r: 3.6 }], ["circle", "b", { cx: 107, cy: 14, r: 3.6 }], ["circle", "b", { cx: 116, cy: 6, r: 3.6 }]]],
    zz: () => ["g", "zz", {}, [["path", "lnb", { d: "M93 22 H101 L93 30 H101" }], ["path", "lnb", { d: "M105 10 H111 L105 16 H111" }]]],
    bang: () => ["g", "bang", {}, [
      ["path", "lna", { d: "M7 27 L10 40" }], ["circle", "alarm", { cx: 10.6, cy: 46, r: 2.1 }],
      ["path", "lna", { d: "M113 27 L110 40" }], ["circle", "alarm", { cx: 109.4, cy: 46, r: 2.1 }],
    ]],
    hat: () => ["g", "hat", { transform: "rotate(7 60 26)" }, [
      ["path", "acc", { d: "M47 27 L60 2 L73 27 Q60 30 47 27 Z" }],
      ["path", "a", { d: "M52.5 16.5 L67.5 16.5 L70 21.5 L50 21.5 Z" }],
      ["circle", "b", { cx: 60, cy: 1.5, r: 3.6 }],
    ]],
    bits: () => ["g", "bits", {}, [
      ["rect", "acc", { x: 4, y: 20, width: 4.5, height: 6.5, rx: 1, transform: "rotate(25 6 23)" }],
      ["rect", "b", { x: 110, y: 38, width: 4.5, height: 6.5, rx: 1, transform: "rotate(-28 112 41)" }],
      ["rect", "a", { x: 103, y: 12, width: 4.5, height: 6.5, rx: 1, transform: "rotate(45 105 15)" }],
      ["circle", "alarm", { cx: 11, cy: 40, r: 2.2 }],
    ]],
    paw: () => ["g", "paw", {}, [
      ["path", "fur-base", { d: "M88 110 C96 100, 102 91, 106 83 C111 84, 114 87, 112 93 C108 101, 101 109, 95 114 Z" }],
      ["path", "d", { d: "M99.5 92 Q106 94 111.5 95.5 L110 98.5 Q104.5 97 98 95 Z", opacity: "0.7" }],
      ["ellipse", "fur-base", { cx: 108.5, cy: 82.5, rx: 10, ry: 9, transform: "rotate(12 108.5 82.5)" }],
      ["ellipse", "ear-in", { cx: 108.5, cy: 84.2, rx: 4.4, ry: 3.4, transform: "rotate(12 108.5 84.2)" }],
      ["circle", "ear-in", { cx: 103, cy: 78.2, r: 1.85 }],
      ["circle", "ear-in", { cx: 108.5, cy: 76.6, r: 1.85 }],
      ["circle", "ear-in", { cx: 113.8, cy: 79.0, r: 1.85 }],
    ]],
    bandage: () => ["g", "", {}, [
      ["rect", "l", { x: 37, y: 30, width: 17, height: 7.5, rx: 3, transform: "rotate(-18 45.5 33.8)", stroke: "#94a3b8", "stroke-width": 0.9 }],
      ["rect", "", { x: 42.2, y: 30.8, width: 6.6, height: 5.8, rx: 1, transform: "rotate(-18 45.5 33.8)", fill: "#e2e8f0" }],
      ["path", "lnd", { d: "M44 33.7 H45.1 M46.7 33.7 H47.8", transform: "rotate(-18 45.5 33.8)", "stroke-width": 1.2 }],
    ]],
  };

  // Each mood picks eyes, a mouth and extras. Unknown moods are "idle".
  const MOODS = {
    idle: { eyes: "open", mouth: "smile" },
    happy: { eyes: "happy", mouth: "open" },
    worried: { eyes: "worried", mouth: "wavy", brows: true, extras: ["drop"] },
    alarmed: { eyes: "wide", mouth: "o", earsBack: true, extras: ["bang"] },
    sleepy: { eyes: "closed", mouth: "flat", extras: ["zz"] },
    party: { eyes: "happy", mouth: "open", extras: ["hat", "bits"] },
    wave: { eyes: "happy", mouth: "open", extras: ["paw"] },
    curious: { eyes: "look", mouth: "flat", tilt: -7 },
    oops: { eyes: "dizzy", mouth: "wavy", extras: ["bandage"], tilt: 6 },
    thinking: { eyes: "look", mouth: "flat", extras: ["think"], tilt: 4 },
  };
  // The mascot's name is a setting (Settings → Fun touches); Baxter until it
  // loads. P.mascotName() gives it to other modules.
  const DEFAULT_NAME = "Baxter";
  const name = () => (fun && fun.settings && fun.settings.name) || DEFAULT_NAME;
  P.mascotName = name;
  const LABELS = { idle: " the raccoon", happy: " is happy", worried: " is worried", alarmed: " is alarmed", sleepy: " is sleepy",
    party: " is celebrating", wave: " waves hello", curious: " looks around", oops: " is dizzy", thinking: " is thinking" };

  // pip(mood, {size, label}) returns an <svg>. Pass label "" for a purely
  // decorative Baxter next to text that says the same thing.
  function pip(mood = "idle", opts = {}) {
    const m = MOODS[mood] ? mood : "idle";
    const d = MOODS[m];
    const size = opts.size || 96;
    const id = "p" + (++seq) + "-";
    const head = [ears(id, d.earsBack), ...headBase(id, d.brows), ...eyes[d.eyes](id), mouths[d.mouth]];
    const ex = (d.extras || []).map((x) => extras[x]());
    const svg = build(["svg", "pip m-" + m + " " + (opts.class || ""), { viewBox: "-4 -4 128 122", width: size, height: size * 122 / 128 }, [
      defs(id),
      body(id),
      ["g", "head", d.tilt ? { transform: `rotate(${d.tilt} 60 64)` } : {}, head.concat(ex.filter((x) => x[1] !== "paw" && x[1] !== "bits"))],
      ...ex.filter((x) => x[1] === "paw" || x[1] === "bits"),
    ]]);
    const label = opts.label ?? name() + LABELS[m];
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
  P.mascotOn = () => on("mascot");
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
    const node = P.h("a", { id: "pip-side", class: "pip-side", href: "#/doctor", title: name() + ": " + words[fun.mood] + ". Open Doctor." },
      pip(fun.mood, { size: 30, label: "" }), words[fun.mood] || "");
    if (el) el.replaceWith(node); else foot.prepend(node);
  }

  // ---------- empty pages and errors ----------
  // Any .empty block on a page gets Baxter looking around (or happy, for "no
  // problems" style messages). App.js marks a page that failed to load with
  // .page-error, which gets a dizzy Baxter.
  function decorate(root) {
    if (!on("mascot")) return;
    for (const el of root.querySelectorAll ? root.querySelectorAll(".empty:not([data-pip]), .page-error:not([data-pip])") : []) {
      el.dataset.pip = "1";
      if (el.classList.contains("page-error")) { el.classList.add("pip-error"); el.prepend(pip("oops", { size: 88, class: "pip-deco" })); continue; }
      const happy = /^\s*✓/.test(el.textContent);
      el.prepend(pip(happy ? "happy" : "curious", { size: 64, label: "", class: "pip-deco pip-empty" }));
    }
  }
  // Every page visit gets a new #view, so watch the shell around it.
  const shell = document.getElementById("shell");
  if (shell) new MutationObserver((ms) => { for (const m of ms) for (const n of m.addedNodes) if (n.nodeType === 1 && n.closest("#view")) { if (n.matches(".empty, .page-error")) decorate(n.parentNode); else decorate(n); } })
    .observe(shell, { childList: true, subtree: true });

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
  // celebrate shows confetti and a note from Baxter. P.celebrate(title, text) is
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
    // Check again every minute while the page is open, for Baxter's mood and
    // finished backups.
    setInterval(() => { if (!document.hidden && !document.getElementById("shell").classList.contains("hidden")) load().catch(() => {}); }, 60000);
  });

  // ---------- settings ----------
  P.settingsSections.push(() => {
    const { h, api, toast } = P;
    const box = h("div", { class: "fun-switches" }, h("p", { class: "muted" }, "Loading…"));
    const preview = h("div", { class: "fun-preview" });
    const draw = (s) => {
      const saveSettings = async (next) => { s = await api("PUT", "/fun/settings", next); fun = { ...(fun || {}), settings: s }; await load(); draw(s); toast("Saved"); };
      const sw = (key, label, hint) => h("label", {},
        h("input", { type: "checkbox", checked: s[key], onchange: async (e) => {
          try { await saveSettings({ ...s, [key]: e.target.checked }); }
          catch (ex) { e.target.checked = !e.target.checked; toast(ex.message, true); }
        } }),
        h("div", {}, h("b", {}, label), h("div", { class: "hint" }, hint)));
      const nm = s.name || DEFAULT_NAME;
      const input = h("input", { value: nm, maxlength: 24, "aria-label": "Mascot's name", placeholder: DEFAULT_NAME });
      const rename = async () => { if (input.value.trim() !== nm) try { await saveSettings({ ...s, name: input.value }); } catch (ex) { toast(ex.message, true); } };
      input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); rename(); } });
      const naming = h("div", { class: "fun-rename" }, h("b", {}, "Name"),
        h("div", { class: "fun-name" }, input, h("button", { class: "btn sm", type: "button", onclick: rename }, "Rename"),
          nm !== DEFAULT_NAME ? h("button", { class: "btn sm", type: "button", onclick: () => saveSettings({ ...s, name: "" }).catch((ex) => toast(ex.message, true)) }, "Back to " + DEFAULT_NAME) : null),
        h("div", { class: "hint" }, "What the raccoon is called everywhere, including in the assistant's chat."));
      box.replaceChildren(
        sw("mascot", nm + " the raccoon", nm + " shows on the dashboard, in the menu, beside the assistant's replies, on empty pages and errors, and in the welcome wizard. " + nm + "'s mood follows Doctor."),
        s.mascot ? naming : null,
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
