// A session's ghost (#1447), mixed from the kit in ghostart.js. Its name picks everything, so it
// wears the same one on every page and machine, and nothing is sent or kept. Changing the kit's
// lists, or the order things are picked in, gives sessions other ghosts.

import { BODIES, ITEMS, FIXED, FACES, SHAPES, PLACE, paints, drawGhost, rng } from "./ghostart.js";

export { ghostImage };

// What an accessory's main colour can be: the kit's colours that stand out on the device colours.
// Its green, teal, blue and violet don't.
const MAINS = ["red", "or", "ye", "sk", "pk", "cr", "nv"];

const BRIMS = ["straw", "cowboy", "boat"];

const ghostURLs = new Map(); // by name
const waiting = new Map(); // name: the images waiting for its ghost
const BUDGET_MS = 12; // drawing a page's ghosts gets this much of each turn of the event loop
let spent = -1; // ms spent drawing in this task, or -1 once a later task has begun

// Shows a name's ghost in img. A ghost takes a few milliseconds to draw the first time, so a page
// with hundreds of new names (a long Settled list) would stop for a second if it drew them all at
// once. So each turn of the event loop draws ghosts for BUDGET_MS, and the rest are drawn over the
// next turns, each image filled in when its ghost is ready; until then the tile shows its colour.
// An image a later render has replaced is left out, so a view that was closed doesn't hold up the
// one on screen.
// The URL is a blob: the content policy allows those as images, and the page is drawn again often,
// with a short URL in place of 14 KB of drawing. It is kept until the page closes.
function ghostImage(name, img) {
  const url = ghostURLs.get(name);
  if (url) {
    img.src = url;
    return;
  }
  const now = performance.now();
  if (spent < 0) {
    spent = 0;
    setTimeout(() => (spent = -1), 0); // in a later task: a microtask could run within this one
  }
  if (spent < BUDGET_MS && !waiting.size) {
    img.src = draw(name);
    spent += performance.now() - now;
    return;
  }
  if (!waiting.size) setTimeout(drawWaiting, 0);
  if (!waiting.has(name)) waiting.set(name, new Set());
  waiting.get(name).add(img);
}

function drawWaiting() {
  const start = performance.now();
  for (const [name, imgs] of waiting) {
    waiting.delete(name);
    const shown = [...imgs].filter((img) => img.isConnected !== false);
    if (!shown.length) continue;
    const url = draw(name);
    for (const img of shown) img.src = url;
    if (performance.now() - start > BUDGET_MS) break;
  }
  if (waiting.size) setTimeout(drawWaiting, 0);
}

function draw(name) {
  let url = ghostURLs.get(name);
  if (!url) {
    url = URL.createObjectURL(new Blob([ghostSVG(ghostMix(name))], { type: "image/svg+xml" }));
    ghostURLs.set(name, url);
  }
  return url;
}

// A mix as an SVG, cut to the round tile, which the bottom of a hem may run past (HEM in
// ghostart.js).
function ghostSVG(mix) {
  const paths = drawGhost(mix).map((l) => '<path d="' + l.d + '" fill="' + l.fill + (l.rule ? '" fill-rule="' + l.rule : "") + '"/>');
  return '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 240"><clipPath id="t"><circle cx="120" cy="120" r="120"/></clipPath><g clip-path="url(#t)">' + paths.join("") + "</g></svg>";
}

// What a name's ghost is made of. One in ten has no accessory, four in ten have two, and the rest
// have one.
function ghostMix(name) {
  let n = 2166136261; // FNV-1a
  for (const ch of name) n = Math.imul(n ^ ch.codePointAt(0), 16777619) >>> 0;
  const r = rng(n);
  const pick = (list) => list[Math.floor(r() * list.length)];
  const mix = { shape: pick(Object.keys(SHAPES)), flip: r() < 0.5, body: pick(Object.keys(BODIES)), face: pick(FACES), items: [], seed: n };
  const roll = r();
  const want = roll < 0.1 ? 0 : roll < 0.5 ? 2 : 1;
  for (let tries = 0; mix.items.length < want && tries < 200; tries++) {
    const item = pick(Object.keys(PLACE));
    const main = FIXED.includes(item) ? undefined : pick(MAINS);
    if (!itemSuits(item, main, mix.body)) continue;
    if (mix.items.every((o) => goTogether(o.item, item) && (!main || o.main !== main))) mix.items.push({ item, main });
  }
  // Between the ears, a brim is low enough to cover a frown's eyebrows.
  if (mix.shape === "ears" && mix.face === "frown" && mix.items.some((o) => BRIMS.includes(o.item))) mix.face = "wavy";
  return mix;
}

// How different two #rrggbb colours look, in OKLab: 0 for the same, 1 for black and white.
function colorGap(a, b) {
  const [p, q] = [a, b].map((hex) => {
    const [r, g, bl] = [1, 3, 5].map((i) => {
      const v = parseInt(hex.slice(i, i + 2), 16) / 255;
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
    });
    const l = Math.cbrt(0.4122 * r + 0.5363 * g + 0.0815 * bl);
    const m = Math.cbrt(0.2119 * r + 0.6807 * g + 0.1074 * bl);
    const s = Math.cbrt(0.0883 * r + 0.2817 * g + 0.63 * bl);
    return [0.2105 * l + 0.7936 * m - 0.0041 * s, 1.978 * l - 2.4286 * m + 0.4506 * s, 0.0259 * l + 0.7828 * m - 0.8087 * s];
  });
  return Math.hypot(p[0] - q[0], p[1] - q[1], p[2] - q[2]);
}

// Whether a body can have an accessory in this main colour. The designer's rule is that a ghost
// never holds anything of its own colour, or near it, and that goes for each part of the object.
// Here it covers what a ghost wears too, which would look like a hole in it. The main colour also
// has to differ from the other parts, so that a flower's middle shows.
function itemSuits(item, main, body) {
  const paint = paints(item, main, body);
  const [first, ...rest] = ITEMS[PLACE[item]][item].split(" ").map((c) => paint[c]);
  if ([first, ...rest].some((c) => colorGap(c, BODIES[body].fill) < 0.17)) return false;
  return !main || rest.every((c) => colorGap(first, c) >= 0.1);
}

// Whether two accessories fit on one ghost. They are worn in different places, and these pairs,
// which would cover each other, are left out: one round the neck and one on the belly, a held
// object and a dipped hem, and something over the ears and something over the eyes.
function goTogether(a, b) {
  const both = (x, y) => (x.includes(a) && y.includes(b)) || (x.includes(b) && y.includes(a));
  if (PLACE[a] === PLACE[b] || both(Object.keys(ITEMS.neck), Object.keys(ITEMS.body))) return false;
  return !both(Object.keys(ITEMS.hand), ["dip"]) && !both(["earmuffs", "headphones"], Object.keys(ITEMS.eyes));
}
