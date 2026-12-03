// The ghost kit (#1447): bodies, faces and accessories as drawn in the Figma file "murmur", page
// "Ghost kit · mix & match". An accessory is fitted to the body it is on (a hat sits on that head, a
// scarf goes round that neck, a hand holds its object), so any of them goes with any body. Nothing
// has an outline. ghosts.js picks what goes together.

export { BODIES, PAINT, ITEMS, FIXED, FACES, SHAPES, PLACE, HEM, paints, drawGhost, rng };

// The body colours, each with its cheeks'. They are the kit's colours that stand out on all twelve device
// colours and on an offline device's grey (style.css). Its red, berry, violet, blue and teal don't.
const BODIES = {
  black: { fill: "#0b1321", cheek: "#ff7fa6" },
  white: { fill: "#ffffff", cheek: "#ffb3c7" },
  yellow: { fill: "#ffd43d", cheek: "#ff9f5a" },
  orange: { fill: "#ff8a3c", cheek: "#ffc09a" },
  pink: { fill: "#f98fc4", cheek: "#ffc6e2" },
  lilac: { fill: "#bda6f7", cheek: "#f0a6dd" },
  sky: { fill: "#7cc8f7", cheek: "#f5a9c4" },
  green: { fill: "#46c587", cheek: "#a5ecb9" },
  lime: { fill: "#b9dc45", cheek: "#f5b65a" },
};

// The accessories' colours.
const PAINT = {
  ink: "#0b1321", // faces too, which are white on a black ghost
  red: "#e8453c",
  or: "#ff8a3c",
  ye: "#ffcb3d",
  gr: "#2f9e5b",
  te: "#1b9c92",
  bl: "#2768c9",
  sk: "#8fd0fa",
  vi: "#7b4fd0",
  pk: "#ff7fb8",
  cr: "#fffdf4",
  br: "#8a5230",
  tan: "#f0c98d",
  nv: "#1b2f5e",
  crust: "#d98a3d",
};
// How much of a body's height, from the bottom of its hem, may run off the tile.
const HEM = 0.08;

const STRAW = "#ffe3a3"; // in place of cream on a white ghost

// Each accessory by where it is worn, with every colour its parts are drawn in. The first is its
// main colour, which a ghost may have in another, unless the accessory is in FIXED.
const ITEMS = {
  head: {
    flower: "red ye",
    headphones: "te nv",
    crown: "ye te bl",
    cloud: "cr sk",
    bow: "bl nv",
    wizard: "te ye",
    sprout: "gr",
    straw: "ye te",
    tophat: "nv red",
    beanie: "red ye",
    beret: "red",
    candle: "pk cr or ye",
    propeller: "bl red gr nv",
    mushroom: "ye cr",
    party: "ye vi pk",
    egg: "cr ye",
    cherry: "red br gr",
    chef: "red cr",
    cowboy: "or red",
    earmuffs: "pk nv",
    antennae: "ye red",
    cone: "or cr",
    boat: "sk cr",
    pancakes: "tan or br ye",
    strawberry: "red ye gr",
  },
  eyes: {
    shades: "ye",
    glasses: "cr",
    starshades: "ye",
    heartshades: "red",
    goggles: "or nv sk",
    patch: "ye nv",
  },
  neck: {
    scarf: "red ye",
    medal: "bl ye or",
    bowtie: "ye red",
    tie: "bl cr nv ye",
    beads: "ye sk",
    lei: "pk ye red cr or",
    collar: "red ye nv",
  },
  hand: {
    balloon: "red br",
    megaphone: "ye red",
    envelope: "pk cr red",
    can: "sk br ye",
    flag: "red br",
    mug: "te br cr",
    umbrella: "red br cr",
    pencil: "ye tan ink red",
    plane: "sk cr",
    icecream: "pk tan cr red",
    book: "or cr ye",
    lollipop: "red cr",
    wand: "ye br",
    tulip: "pk gr",
    donut: "pk tan ye te",
    lantern: "ye nv or",
    pizza: "ye red crust",
    melon: "red gr cr ink",
  },
  body: {
    heart: "pk",
    patches: "ye te red",
    star: "ye",
    dip: "te cr",
    night: "ye pk",
    rainbow: "red ye gr sk",
    bolt: "ye",
    daisy: "pk ye",
  },
};
const FIXED = ["cloud", "sprout", "egg", "cherry", "pancakes", "strawberry", "pizza", "melon", "rainbow"];

const FACES = ["smile", "happy", "wink", "tongue", "grin", "smirk", "sleepy", "flat", "side", "ooh", "wavy", "frown"];

// The bodies, in a 240 square: p is the outline, h the top of the head and its tilt, f the middle of
// the eyes, n the neck's height, c the middle of the belly, hy the height of the hand. A raised arm
// has its hand and elbow (el). cs, hs and up size and place what is on the belly and the head, and nk
// is the neck's two sides.
const SHAPES = {
  column: {
    p: [[66, 112], [76, 62], [112, 30], [152, 44], [172, 88], [178, 140], [192, 186], [184, 206], [164, 206], [150, 194], [138, 212], [116, 214], [104, 198], [88, 216], [62, 212], [52, 190], [60, 152]],
    h: [118, 0.1],
    f: [118, 88],
    n: 128,
    c: [116, 160],
    hy: 146,
  },
  squat: {
    p: [[40, 158], [50, 112], [86, 84], [128, 84], [168, 106], [186, 150], [198, 186], [184, 206], [162, 200], [150, 190], [138, 208], [116, 210], [102, 194], [88, 210], [62, 208], [38, 194]],
    up: 16,
    h: [108, 0],
    f: [110, 116],
    n: 155,
    c: [112, 172],
    cs: 0.62,
    hy: 160,
  },
  wave: {
    p: [[58, 120], [52, 78], [72, 42], [108, 32], [138, 50], [148, 84], [152, 112], [164, 106], [174, 90], [188, 90], [192, 106], [180, 128], [160, 144], [164, 178], [174, 204], [160, 214], [144, 202], [130, 216], [112, 214], [100, 202], [84, 218], [62, 212], [56, 184], [62, 150]],
    h: [96, -0.1],
    f: [100, 86],
    n: 126,
    nk: [55, 150],
    c: [106, 166],
    hand: [184, 97],
    el: [163, 137],
  },
  bell: {
    p: [[76, 120], [78, 66], [96, 30], [128, 24], [154, 46], [162, 96], [170, 150], [190, 200], [176, 212], [156, 204], [140, 218], [118, 216], [104, 206], [86, 220], [58, 212], [52, 196], [68, 160]],
    h: [116, 0],
    f: [117, 74],
    n: 116,
    c: [118, 170],
    hy: 140,
  },
  tail: {
    p: [[62, 150], [54, 104], [64, 60], [96, 34], [132, 44], [150, 78], [146, 114], [152, 148], [176, 176], [200, 186], [204, 202], [186, 212], [160, 206], [150, 202], [134, 216], [112, 214], [100, 204], [84, 216], [64, 208], [58, 184]],
    h: [102, 0],
    f: [103, 82],
    n: 124,
    c: [106, 165],
    hy: 140,
  },
  puddle: {
    p: [[56, 158], [70, 112], [94, 86], [124, 84], [150, 104], [166, 142], [190, 170], [220, 186], [224, 205], [196, 214], [168, 207], [154, 212], [132, 217], [108, 211], [88, 217], [64, 211], [42, 216], [18, 207], [20, 190], [42, 180]],
    up: 14,
    h: [110, 0],
    f: [112, 116],
    n: 156,
    c: [114, 180],
    cs: 0.85,
    hy: 160,
  },
  bubble: {
    p: [[46, 98], [58, 56], [98, 32], [142, 36], [178, 66], [188, 108], [176, 150], [144, 178], [118, 194], [98, 214], [72, 222], [62, 214], [76, 198], [80, 182], [64, 160], [50, 134]],
    h: [120, 0],
    f: [118, 96],
    n: 137,
    c: [114, 164],
    cs: 0.72,
    hy: 128,
  },
  tall: {
    p: [[86, 130], [80, 84], [90, 40], [118, 18], [146, 38], [154, 84], [154, 130], [160, 168], [170, 204], [158, 216], [146, 204], [134, 220], [122, 206], [110, 221], [98, 206], [86, 219], [72, 212], [78, 172]],
    h: [118, 0],
    f: [118, 66],
    n: 112,
    c: [118, 158],
    cs: 0.82,
    hy: 146,
  },
  pear: {
    p: [[80, 96], [82, 56], [106, 32], [136, 36], [156, 64], [156, 98], [182, 124], [202, 162], [196, 202], [170, 214], [148, 204], [128, 218], [108, 216], [94, 204], [76, 217], [46, 208], [32, 180], [42, 136], [66, 114]],
    up: 4,
    h: [120, 0.05],
    f: [119, 76],
    n: 120,
    c: [118, 164],
    hy: 148,
  },
  wide: {
    p: [[44, 118], [60, 70], [104, 50], [150, 62], [180, 98], [190, 146], [206, 188], [196, 208], [174, 204], [160, 192], [146, 211], [122, 212], [108, 196], [96, 213], [76, 212], [64, 198], [47, 208], [29, 190], [38, 152]],
    h: [112, 0],
    f: [112, 102],
    n: 143,
    c: [112, 172],
    cs: 0.95,
    hy: 160,
  },
  ball: {
    p: [[42, 120], [56, 72], [96, 44], [142, 46], [182, 76], [194, 122], [185, 164], [175, 187], [161, 200], [146, 188], [134, 202], [118, 204], [107, 191], [94, 202], [76, 194], [56, 170]],
    h: [119, 0],
    f: [118, 102],
    n: 144,
    c: [118, 166],
    cs: 0.78,
    hy: 146,
  },
  drop: {
    p: [[50, 152], [60, 112], [88, 82], [110, 56], [120, 32], [142, 16], [164, 24], [154, 38], [154, 58], [166, 88], [182, 120], [190, 158], [192, 196], [172, 212], [154, 198], [138, 215], [114, 214], [102, 200], [84, 216], [58, 208], [48, 186]],
    h: [143, 0.12],
    hs: 0.8,
    f: [120, 112],
    n: 148,
    c: [120, 174],
    cs: 0.88,
    hy: 156,
  },
  hooray: {
    up: 3,
    p: [[78, 110], [80, 68], [104, 42], [134, 42], [158, 66], [162, 108], [176, 96], [188, 74], [204, 74], [210, 92], [198, 120], [174, 142], [172, 176], [180, 204], [164, 214], [148, 202], [132, 216], [112, 216], [100, 203], [84, 217], [62, 208], [66, 174], [64, 144], [40, 122], [28, 96], [34, 76], [50, 76], [62, 98]],
    h: [119, 0],
    f: [119, 86],
    n: 126,
    nk: [72, 168],
    c: [118, 166],
    hand: [199, 82],
    el: [178, 126],
  },
  block: {
    p: [[50, 62], [60, 42], [90, 38], [140, 40], [174, 37], [190, 52], [192, 90], [189, 140], [196, 190], [187, 208], [166, 210], [150, 198], [134, 212], [112, 212], [98, 198], [82, 212], [57, 210], [44, 194], [49, 140], [46, 90]],
    h: [118, 0],
    f: [118, 92],
    n: 134,
    c: [118, 166],
    hy: 146,
  },
  ears: {
    p: [[54, 120], [56, 78], [50, 38], [62, 24], [82, 38], [100, 54], [134, 54], [154, 38], [172, 22], [184, 36], [178, 78], [180, 122], [188, 170], [192, 200], [174, 212], [156, 200], [138, 215], [116, 214], [102, 200], [84, 216], [58, 210], [44, 194], [50, 160]],
    h: [117, 0],
    hs: 0.86,
    f: [117, 98],
    n: 138,
    c: [118, 172],
    hy: 150,
  },
  lean: {
    p: [[84, 112], [100, 66], [134, 34], [174, 34], [200, 62], [198, 100], [182, 132], [176, 160], [180, 190], [166, 210], [142, 212], [128, 200], [112, 216], [90, 212], [78, 200], [58, 212], [32, 204], [36, 182], [60, 158]],
    up: 7,
    h: [160, 0.3],
    f: [148, 84],
    n: 122,
    c: [118, 168],
    cs: 0.95,
    hy: 168,
  },
};

// Where an accessory is worn.
const PLACE = {};
for (const [place, items] of Object.entries(ITEMS)) for (const item of Object.keys(items)) PLACE[item] = place;

// The colours an accessory is drawn in on a body, by PAINT's names. main is its main colour's name,
// or undefined for its own.
function paints(item, main, body) {
  const paint = { ...PAINT };
  if (body === "black") paint.nv = PAINT.bl;
  if (body === "white") paint.cr = STRAW;
  if (main && !FIXED.includes(item)) paint[ITEMS[PLACE[item]][item].split(" ")[0]] = body === "white" && main === "cr" ? STRAW : PAINT[main];
  return paint;
}

// Numbers from 0 up to 1, the same ones for the same seed (mulberry32).
function rng(s) {
  return () => {
    s |= 0;
    s = s + 1831565813 | 0;
    let t = Math.imul(s ^ s >>> 15, 1 | s);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}

// A smooth line through points, step apart. [x, y, 1] is a sharp corner, and two in a row have a
// straight line between them. Points this close need no curves of their own: 1.2 apart, they are
// within 0.01 of a circle 50 across, in a ghost 240 across.
function curve(P, step, open) {
  const n = P.length, o = [];
  const T = (i) => {
    const a = P[(i - 1 + n) % n], b = P[(i + 1) % n];
    return [(b[0] - a[0]) / 6, (b[1] - a[1]) / 6];
  };
  for (let i = 0; i < (open ? n - 1 : n); i++) {
    const p = P[i], q = P[(i + 1) % n], L = Math.hypot(q[0] - p[0], q[1] - p[1]);
    let t1 = T(i), t2 = T((i + 1) % n);
    if (open && i == 0) t1 = [(q[0] - p[0]) / 3, (q[1] - p[1]) / 3];
    if (open && i == n - 2) t2 = [(q[0] - p[0]) / 3, (q[1] - p[1]) / 3];
    const lim = (t) => {
      const l = Math.hypot(t[0], t[1]), m = L * 0.42;
      return l > m ? [t[0] * m / l, t[1] * m / l] : t;
    };
    t1 = lim(t1);
    t2 = lim(t2);
    let c1 = [p[0] + t1[0], p[1] + t1[1]], c2 = [q[0] - t2[0], q[1] - t2[1]];
    if (p[2]) c1 = [p[0] + (c2[0] - p[0]) / 3, p[1] + (c2[1] - p[1]) / 3];
    if (q[2]) c2 = [q[0] + (c1[0] - q[0]) / 3, q[1] + (c1[1] - q[1]) / 3];
    if (p[2] && q[2]) {
      c1 = [p[0] + (q[0] - p[0]) / 3, p[1] + (q[1] - p[1]) / 3];
      c2 = [q[0] - (q[0] - p[0]) / 3, q[1] - (q[1] - p[1]) / 3];
    }
    const k = Math.max(2, Math.ceil(L / step));
    for (let j = 0; j < k; j++) {
      const t = j / k, s = 1 - t;
      o.push([0, 1].map((d) => s * s * s * p[d] + 3 * s * s * t * c1[d] + 3 * s * t * t * c2[d] + t * t * t * q[d]));
    }
  }
  if (open) o.push(P[n - 1].slice(0, 2));
  return o;
}

// Points as an SVG path.
const D = (pts) => "M" + pts.map((p) => p[0].toFixed(2) + " " + p[1].toFixed(2)).join("L") + "Z";

// Whether a point is inside an outline.
function inside(p, P) {
  let c = false;
  for (let i = 0, j = P.length - 1; i < P.length; j = i++) {
    const a = P[i], b = P[j];
    if (a[1] > p[1] != b[1] > p[1] && p[0] < (b[0] - a[0]) * (p[1] - a[1]) / (b[1] - a[1]) + a[0]) c = !c;
  }
  return c;
}

// An oval as points. dot is a plain one.
function blob(x, y, w, h, ang, r, k, lo, va) {
  const o = [];
  for (let i = 0; i < k; i++) {
    const t = i / k * 6.283, m = lo + r() * va, u = Math.cos(t) * w * m, v = Math.sin(t) * h * m;
    o.push([x + u * Math.cos(ang) - v * Math.sin(ang), y + u * Math.sin(ang) + v * Math.cos(ang)]);
  }
  return o;
}
const dot = (x, y, w, h, a) => blob(x, y, w, h, a, () => 0.5, Math.max(40, Math.ceil((w + h) * 3)), 1, 0);

// A line of one width with round ends, as a filled shape: nothing is drawn with a stroke.
function brush(P, w) {
  const c = curve(P, 1, true).filter((p, i, a) => !i || i == a.length - 1 || Math.hypot(p[0] - a[a.length - 1][0], p[1] - a[a.length - 1][1]) > 0.6), n = c.length, A = [], B = [], h = w / 2, N = [];
  for (let i = 0; i < n; i++) {
    const a = c[Math.max(0, i - 1)], b = c[Math.min(n - 1, i + 1)], l = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1;
    N.push([(b[1] - a[1]) / l, -(b[0] - a[0]) / l]);
    A.push([c[i][0] + N[i][0] * h, c[i][1] + N[i][1] * h]);
    B.push([c[i][0] - N[i][0] * h, c[i][1] - N[i][1] * h]);
  }
  const cap = (p, m) => Array.from({ length: 15 }, (_, k) => {
    const t = Math.atan2(m[1], m[0]) + Math.PI * (k + 1) / 16;
    return [p[0] + h * Math.cos(t), p[1] + h * Math.sin(t)];
  });
  return [...A, ...cap(c[n - 1], N[n - 1]), ...B.reverse(), ...cap(c[0], [-N[0][0], -N[0][1]])];
}

// An outline spaced evenly and smoothed, more so for a larger sig.
function iron(pts, sig) {
  const out = [];
  let acc = 0;
  const n = pts.length;
  for (let i = 0; i < n; i++) {
    const a = pts[i], b = pts[(i + 1) % n], L = Math.hypot(b[0] - a[0], b[1] - a[1]);
    let t = acc;
    while (t < L) {
      out.push([a[0] + (b[0] - a[0]) * t / L, a[1] + (b[1] - a[1]) * t / L]);
      t += 1.5;
    }
    acc = t - L;
  }
  const m = out.length, R = Math.ceil(sig * 3), W = Array.from({ length: 2 * R + 1 }, (_, k) => Math.exp(-((k - R) ** 2) / 2 / sig / sig)), T = W.reduce((a, b) => a + b);
  return out.map((_, i) => [0, 1].map((d) => W.reduce((q, w, k) => q + w * out[(i + k - R + m * 2) % m][d], 0) / T));
}

// A layer of one colour, its outline a smooth one through points. ink draws outlines as they are.
function paint(name, P, fill) {
  let ar = 0;
  P.forEach((p, i) => {
    const q = P[(i + 1) % P.length];
    ar += p[0] * q[1] - q[0] * p[1];
  });
  if (ar < 0) P = P.slice().reverse();
  let e = curve(P, 1.2);
  e = P.every((p) => p[2] === 1) ? soft(P, 2.6) : /pompom|medal$|earmuff|petals|daisy|lei/.test(name) ? P.map((p) => [p[0], p[1]]) : iron(e, name == "body" ? 4.8 : 0.95);
  const L = [{ name, d: [e], fill }];
  L.e = e;
  return L;
}
const ink = (name, shapes, fill = PAINT.ink) => ({ name, d: shapes, fill });

// The left and right edges of outline e at height y, around x. cut keeps the part of P where f is 0
// or more.
const span = (e, y, x) => {
  const X = [];
  for (let i = 0; i < e.length; i++) {
    const a = e[i], b = e[(i + 1) % e.length];
    if (a[1] > y != b[1] > y) X.push(a[0] + (y - a[1]) / (b[1] - a[1]) * (b[0] - a[0]));
  }
  X.sort((a, b) => a - b);
  for (let i = 0; i + 1 < X.length; i += 2) if (X[i] <= x && X[i + 1] >= x) return [X[i], X[i + 1]];
  return [x - 40, x + 40];
};
const cut = (P, f) => {
  const o = [];
  for (let i = 0; i < P.length; i++) {
    const a = P[i], b = P[(i + 1) % P.length], u = f(a), v = f(b);
    if (u >= 0) o.push(a);
    if (u >= 0 != v >= 0) {
      const t = u / (u - v);
      o.push([a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t]);
    }
  }
  return o;
};

// Moves, scales and turns points. un undoes it for one point.
const at = (x, y, s = 1, a = 0) => (P) => P.map(([u, v, k]) => [x + s * (u * Math.cos(a) - v * Math.sin(a)), y + s * (u * Math.sin(a) + v * Math.cos(a)), k]);

// Shapes around 0, 0.
const lobes = (n, R, q, a = -1.57) => Array.from({ length: n * 2 }, (_, i) => {
  const t = a + i * Math.PI / n, m = i % 2 ? R * q : R;
  return [m * Math.cos(t), m * Math.sin(t)];
});
const bloom = (n, R, q, a = 0) => Array.from({ length: n * 36 }, (_, i) => {
  const t = a + i * Math.PI / n / 18, m = R * (q + (1 - q) * Math.pow((Math.sin(n * (t - a) / 2) ** 2 + 0.018) / 1.018, 0.4));
  return [m * Math.cos(t), m * Math.sin(t)];
});
const star = (R, q = 0.5) => lobes(5, R, q).map((p) => [p[0], p[1], 1]);
const bend = (w, a, b) => Array.from({ length: 17 }, (_, i) => {
  const t = 1.2 * (i / 8 - 1);
  return [w * Math.sin(t) / Math.sin(1.2), b + (a - b) * (1 - Math.cos(t)) / (1 - Math.cos(1.2))];
});
const heart = (s) => [[0, -8, 1], [5, -14], [13, -17], [21, -11], [22, -1], [14, 11], [0, 23, 1], [-14, 11], [-22, -1], [-21, -11], [-13, -17], [-5, -14]].map(([x, y, k]) => [x * s, y * s, k]);
const oval = (w, h) => Array.from({ length: 36 }, (_, i) => [w * Math.cos(i * Math.PI / 18), h * Math.sin(i * Math.PI / 18)]);
const un = (x, y, s = 1, a = 0) => ([X, Y]) => {
  const u = (X - x) / s, v = (Y - y) / s;
  return [u * Math.cos(a) + v * Math.sin(a), v * Math.cos(a) - u * Math.sin(a)];
};

// A shape with straight sides and rounded corners.
const soft = (P, R = 2.5) => P.flatMap((p, i) => {
  const n = P.length, a = P[(i - 1 + n) % n], b = P[(i + 1) % n], la = Math.hypot(a[0] - p[0], a[1] - p[1]), lb = Math.hypot(b[0] - p[0], b[1] - p[1]), d = Math.min(p[2] || R, la * 0.48, lb * 0.48), A = [p[0] + (a[0] - p[0]) * d / la, p[1] + (a[1] - p[1]) * d / la], B = [p[0] + (b[0] - p[0]) * d / lb, p[1] + (b[1] - p[1]) * d / lb];
  return Array.from({ length: 15 }, (_, j) => {
    const t = j / 14, s = 1 - t;
    return [0, 1].map((k) => s * s * A[k] + 2 * s * t * p[k] + t * t * B[k]);
  });
});
const tear = (x, y, w, h) => Array.from({ length: 64 }, (_, i) => {
  const t = i * Math.PI / 32;
  return [x + 1.28 * w * Math.sin(t) * Math.pow(Math.sin(t / 2), 1.25), y - h * Math.cos(t)];
});

// A band around a shape, which follows its sides and sits just outside them.
const wrap = (P, inv, fwd, y0, y1, o = 1, g = () => 0, x0 = 0, lo = -1e3, hi = 1e3) => {
  const Q = P.map((p) => {
    const q = inv(p);
    return [q[0], q[1] - g(q[0])];
  }), n = 10, l = [], r = [];
  for (let i = 0; i <= n; i++) {
    const y = y0 + (y1 - y0) * i / n, w = span(Q, y, x0);
    l.push([Math.max(w[0], lo) - o, y]);
    r.push([Math.min(w[1], hi) + o, y]);
  }
  const row = (a, b) => {
    const k = Math.max(2, Math.ceil(Math.abs(b[0] - a[0]) / 1.5));
    return Array.from({ length: k - 1 }, (_, i) => [a[0] + (b[0] - a[0]) * (i + 1) / k, a[1]]);
  };
  return fwd(iron([...l.slice().reverse(), ...row(l[0], r[0]), ...r, ...row(r[n], l[n])].map(([x, y]) => [x, y + g(x)]), 0.7));
};

// An outline moved out by d.
const grow = (P, d) => {
  let a = 0;
  P.forEach((p, i) => {
    const q = P[(i + 1) % P.length];
    a += p[0] * q[1] - q[0] * p[1];
  });
  const s = a > 0 ? d : -d;
  return P.map((p, i) => {
    const n = P.length, u = P[(i - 1 + n) % n], v = P[(i + 1) % n], l = Math.hypot(v[0] - u[0], v[1] - u[1]) || 1;
    return [p[0] + s * (v[1] - u[1]) / l, p[1] - s * (v[0] - u[0]) / l];
  });
};
const box = (x, y, X, Y) => [[x, y, 1], [X, y, 1], [X, Y, 1], [x, Y, 1]];

// A ghost as its layers, from the back. Each has a path (d), a fill and a name. An accessory's has
// its item too, and one with a hole has the fill rule for it (rule). body, face and shape are named
// as above, flip mirrors the body, items is up to two of { item, main }, and seed places what is
// scattered (the night pattern's stars). The whole is moved and scaled to fit a circle 240 across.
function drawGhost({ shape, flip, body: colour, face, items, seed }) {
  const r = rng(seed), K = { ...PAINT }, { fill, cheek } = BODIES[colour], S = SHAPES[shape], has = (n) => items.some((i) => i.item == n);
  const X = (x) => flip ? 240 - x : x, [fx, fy] = [X(S.f[0]), S.f[1]], [cx, cy] = [X(S.c[0]), S.c[1]], hx = X(S.h[0]), ha = flip ? -S.h[1] : S.h[1], dir = flip ? -1 : 1;
  const body = paint("body", S.p.map((p) => [X(p[0]), p[1], p[2]]), fill), e = body.e;
  const top = Math.min(...e.filter((p) => Math.abs(p[0] - hx) < 4).map((p) => p[1]));
  const hw = span(e, top + 20, hx), hs = S.hs || Math.max(0.8, Math.min(1.15, (hw[1] - hw[0]) / 76));
  const mid = [], front = [];
  const Pn = (to, n, P, c2) => to.push(...paint(n, P, c2));
  const In = (to, n, sh, c2) => to.push(ink(n, sh, c2));
  let lift = 0;
  const H = (P) => at(hx, top - (S.up || 0) - lift, hs, ha)(P), Hi = (p) => un(hx, top - (S.up || 0) - lift, hs, ha)(p), W = (P, w) => brush(H(P), w * hs, r), Hd = (x, y, w, h = w) => {
    const q = H([[x, y]])[0];
    return dot(q[0], q[1], w * hs, h * hs, ha, r);
  };
  const ny = Math.max(S.n, fy + 43), by = ny + 13, [nl, nr] = S.nk ? flip ? [240 - S.nk[1], 240 - S.nk[0]] : S.nk : span(e, ny, fx), cs = S.cs || 1, tilt = (S.hand ? 0.12 : 0.62) * dir, nx = (nl + nr) / 2;
  const hand = S.hand ? [X(S.hand[0]), S.hand[1]] : (() => {
    const s2 = span(e, S.hy, cx);
    return [flip ? s2[0] - 15 : s2[1] + 15, S.hy];
  })();
  const A = (P, a = 0, s2 = 1) => at(hand[0], hand[1], s2, a)(P.map(([x, y, k]) => [x * dir, y, k]));
  const Ab = (P, w, a = 0) => brush(A(P, a), w, r);
  const mitt = () => {
    let P;
    if (S.el) {
      const p = [X(S.el[0]), S.el[1]], L2 = Math.hypot(hand[0] - p[0], hand[1] - p[1]), u = [(hand[0] - p[0]) / L2, (hand[1] - p[1]) / L2], T2 = (a2, b) => [hand[0] + u[0] * a2 - u[1] * b, hand[1] + u[1] * a2 + u[0] * b];
      let Q = e;
      const N = (V) => V[0] * u[0] + V[1] * u[1], M = (V) => -V[0] * u[1] + V[1] * u[0], h0 = hand;
      for (const g of [(p2) => N([p2[0] - h0[0], p2[1] - h0[1]]) + L2 + 4, (p2) => M([p2[0] - h0[0], p2[1] - h0[1]]) + 21, (p2) => 21 - M([p2[0] - h0[0], p2[1] - h0[1]])]) {
        const o = [];
        Q.forEach((p2, i) => {
          const q = Q[(i + 1) % Q.length], x2 = g(p2), y2 = g(q);
          if (x2 >= 0) o.push(p2);
          if (x2 >= 0 != y2 >= 0) {
            const t = x2 / (x2 - y2);
            o.push([p2[0] + (q[0] - p2[0]) * t, p2[1] + (q[1] - p2[1]) * t]);
          }
        });
        Q = o;
      }
      front.push(ink("hand", [Q], fill));
      return;
    } else P = at(hand[0], hand[1])([[-36, -12], [-22, -12], [-8, -12], [4, -11], [11, -6.5], [13.5, 0.5], [11, 7.5], [4, 12], [-8, 13], [-22, 13.5], [-36, 14]].map(([x2, y2]) => [x2 * dir, y2]));
    const a = curve(P, 1.2, true), m = a.reduce((b, p, i) => (p[0] - a[b][0]) * dir > 0 ? i : b, 0), hit = (p, q) => {
      for (let i = 0; i < e.length; i++) {
        const u = e[i], v = e[(i + 1) % e.length], d = (q[0] - p[0]) * (v[1] - u[1]) - (q[1] - p[1]) * (v[0] - u[0]);
        if (!d) continue;
        const t = ((u[0] - p[0]) * (v[1] - u[1]) - (u[1] - p[1]) * (v[0] - u[0])) / d, w = ((u[0] - p[0]) * (q[1] - p[1]) - (u[1] - p[1]) * (q[0] - p[0])) / d;
        if (t >= 0 && t <= 1 && w >= 0 && w <= 1) return { i, pt: [p[0] + t * (q[0] - p[0]), p[1] + t * (q[1] - p[1])] };
      }
    };
    let x, y, i0 = m, j0 = m;
    for (; i0 > 0 && !x; i0--) x = hit(a[i0], a[i0 - 1]);
    for (; j0 < a.length - 1 && !y; j0++) y = hit(a[j0], a[j0 + 1]);
    if (x && y && !inside(a[m], e)) {
      const ar2 = (P2) => Math.abs(P2.reduce((t, p, i) => {
        const q = P2[(i + 1) % P2.length];
        return t + p[0] * q[1] - q[0] * p[1];
      }, 0)), n = e.length, run = (f, t) => {
        const o = [];
        for (let i = (f + 1) % n; ; i = (i + 1) % n) {
          o.push(e[i]);
          if (i == t) break;
        }
        return o;
      }, arm = [x.pt, ...a.slice(i0 + 1, j0), y.pt], A1 = [...arm, ...run(y.i, x.i)], A2 = [...arm.slice().reverse(), ...run(x.i, y.i)];
      body[0].d = [iron(ar2(A1) > ar2(A2) ? A1 : A2, 3.4)];
    }
    front.push(ink("hand", [iron(curve(P, 1.2), 3.4)], fill));
  };
  const E = 17, eyes = (s2) => [-1, 1].map((d) => at(fx + d * E, fy, s2)), bridge = (c2) => In(front, "bridge", [brush([[fx - 8, fy - 1], [fx, fy - 4], [fx + 8, fy - 1]], 4, r)], c2);
  const [al, ar] = span(e, fy, fx), side = (P, l, q) => cut(cut(P, (p) => p[0] - l), (p) => q - p[0]);
  const arc = (w, c2) => {
    const t = Math.max(top, fy - 62), m = (al + ar) / 2, h = fy - 6 - t + 3, rx = (ar - al) / 2;
    In(front, "band", [brush(Array.from({ length: 61 }, (_, i) => {
      const u = Math.PI * (1 - i / 60), C = Math.cos(u), s2 = Math.sin(u);
      return [m + rx * Math.sign(C) * Math.pow(Math.abs(C), 0.8), fy - 6 - h * Math.pow(s2, 0.8)];
    }), w, r)], c2);
  };
  const strip = (y0, y1, k = 0) => cut(cut(e, (p) => p[1] + k * Math.sin(p[0] / 9) - y0), (p) => y1 - p[1] - k * Math.sin(p[0] / 9));
  let hide = 0;
  const IT = {
    night() {
      Pn(mid, "moon", at(cx, cy, cs)([[8, -22, 1], [-7, -19], [-19, -6], [-18, 11], [-6, 22], [14, 20, 1], [4, 12], [-1, 0], [1, -12]]), K.ye);
      let j = 0;
      for (let y = 40; y < 212; y += 23, j++) for (let x = 30 + j % 2 * 18; x < 214; x += 36) {
        const q = [x + (r() - 0.5) * 8, y + (r() - 0.5) * 7], z2 = 4.5 + r() * 3.5;
        if (Math.abs(q[0] - fx) < 46 && q[1] > fy - 24 && q[1] < fy + 38) continue;
        if (Math.hypot(q[0] - cx, q[1] - cy) < 32 * cs) continue;
        if ([0, 1, 2, 3, 4, 5].every((t) => inside([q[0] + 11 * Math.cos(t * 1.05), q[1] + 11 * Math.sin(t * 1.05)], e))) In(mid, "little star", [curve(at(q[0], q[1], z2 / 10, r())(star(13)), 1)], (x + j) % 3 ? K.ye : K.pk);
      }
    },
    boat() {
      Pn(front, "paper hat back", H([[-32, 4, 1], [0, -50, 1], [32, 4, 1]]), K.cr);
      Pn(front, "paper hat", H([[-58, -10, 1], [0, -2], [58, -10, 1], [36, 22, 1], [0, 26], [-36, 22, 1]]), K.sk);
    },
    collar() {
      Pn(front, "collar", [[nl - 3, ny - 9], [nx, ny - 1], [nr + 3, ny - 9], [nr + 4, ny + 5], [nx, ny + 14], [nl - 4, ny + 5]], K.red);
      const z2 = cs < 0.8 ? 0.8 : 1;
      Pn(front, "bell", at(nx, ny + 20, z2)(oval(14, 14)), colour == "yellow" ? K.sk : K.ye);
      In(front, "bell slot", [dot(nx, ny + 23 * z2, 2.8, 2.8, 0, r), brush([[nx, ny + 24], [nx, ny + 31 * z2]], 3, r), brush([[nx - 11 * z2, ny + 17], [nx, ny + 19], [nx + 11 * z2, ny + 17]], 2.6, r)], K.nv);
    },
    flower() {
      const F2 = H([[17 * dir, -5]])[0];
      Pn(front, "petals", at(F2[0], F2[1])(bloom(6, 26, 0.5)), K.red);
      Pn(front, "flower centre", at(F2[0], F2[1])(oval(9.5, 9.5)), K.ye);
    },
    megaphone() {
      Pn(front, "megaphone", A([[-14, -9, 1], [20, -13, 1], [44, -30, 1], [46, 26, 1], [20, 9, 1], [-14, 7, 1]], -0.15), K.ye);
      Pn(front, "megaphone rim", A(oval(7, 30).map((p) => [p[0] + 45, p[1] - 2]), -0.15), K.red);
      mitt();
    },
    crown() {
      Pn(front, "crown", H([[-29, 12, 1], [-34, -28, 1], [-15, -9, 1], [0, -36, 1], [15, -9, 1], [34, -28, 1], [29, 12, 1], [0, 16]]), K.ye);
      In(front, "jewels", [Hd(-17, 4, 4), Hd(17, 4, 4)], K.te);
      In(front, "jewel", [Hd(0, 5, 5)], K.bl);
    },
    wizard() {
      Pn(front, "hat", H([[-29, 10], [-18, -26], [-4, -62], [16, -84], [38, -78, 1], [24, -64], [20, -28], [29, 10], [0, 16]]), K.te);
      Pn(front, "brim", H([[-54, 14], [-28, 4], [0, 8], [28, 4], [54, 12], [30, 22], [0, 25], [-30, 23]]), K.te);
      Pn(front, "star", H(star(13).map((p) => [p[0] + 3, p[1] - 20, 1])), K.ye);
    },
    heart() {
      Pn(mid, "heart", at(cx, cy, 1.2 * cs)(heart(1)), K.pk);
    },
    star() {
      Pn(mid, "star", at(cx, cy, cs)(star(28)), K.ye);
    },
    mushroom() {
      Pn(front, "mushroom cap", H([[-62, 16], [-54, -16], [-22, -42], [22, -42], [54, -16], [62, 16], [0, 24]]), K.ye);
      In(front, "cap spots", [Hd(-32, -8, 9, 8), Hd(0, -24, 10, 8), Hd(34, -6, 10, 9), Hd(4, 6, 6, 5)], K.cr);
    },
    party() {
      Pn(front, "party hat", H([[-28, 10, 1], [2, -70, 1], [28, 10, 1], [0, 16]]), K.ye);
      In(front, "hat dots", [Hd(-10, -4, 5), Hd(11, -8, 5), Hd(0, -27, 5), Hd(3, -47, 3.6)], K.vi);
      Pn(front, "pompom", H(bloom(9, 13, 0.78).map((p) => [p[0] + 2, p[1] - 72])), K.pk);
    },
  };
  const Pe = (to, n, P, c2) => {
    const L2 = paint(n, P, c2, r, {});
    to.push(...L2);
    return L2.e;
  }, So = (to, n, T2, P, c2, R2) => In(to, n, [T2(soft(P, R2))], c2), Ai = (a = 0) => (p) => {
    const q = un(hand[0], hand[1], 1, a)(p);
    return [q[0] * dir, q[1]];
  };
  const low = (x, w) => Math.min(...[-1, -0.5, 0, 0.5, 1].map((k) => {
    const X2 = x + w * k, Y = [];
    e.forEach((a, i) => {
      const b = e[(i + 1) % e.length];
      if (a[0] > X2 != b[0] > X2) Y.push(a[1] + (X2 - a[0]) / (b[0] - a[0]) * (b[1] - a[1]));
    });
    return Y.length ? Math.max(...Y) : 0;
  }));
  const fitIn = (x, y, R2) => {
    for (let k = 0; k < 30; k++) {
      if ([0, 1, 2, 3, 4, 5, 6, 7].every((t) => inside([x + (R2 + 3) * Math.cos(t * 0.785), y + (R2 + 3) * Math.sin(t * 0.785)], e))) break;
      x += (cx - x) * 0.08;
      y += (cy - y) * 0.08;
    }
    return [x, y];
  };
  const along = (n, x0, x1, y0, sag) => {
    const p = Array.from({ length: 201 }, (_, i) => [x0 + (x1 - x0) * i / 200, y0 + sag * Math.sin(Math.PI * i / 200)]), L2 = [0];
    for (let i = 1; i < p.length; i++) L2.push(L2[i - 1] + Math.hypot(p[i][0] - p[i - 1][0], p[i][1] - p[i - 1][1]));
    return Array.from({ length: n }, (_, k) => p[Math.min(200, L2.findIndex((l) => l >= L2[200] * k / (n - 1) - 1e-6))]);
  };
  const hug = (w, h) => (x) => h * (1 - (x / w) ** 2);
  const band = (w, c2, xl, xr) => {
    if (shape == "ears" || shape == "drop") return arc(w, c2);
    const y = fy - 16, n = e.length, [l, q] = span(e, y, fx), near = (X2) => e.reduce((b, p, i) => Math.hypot(p[0] - X2, p[1] - y) < Math.hypot(e[b][0] - X2, e[b][1] - y) ? i : b, 0), a = near(l), z2 = near(q), run = (f, t) => {
      const o = [];
      for (let i = f; ; i = (i + 1) % n) {
        o.push(e[i]);
        if (i == t) break;
      }
      return o;
    }, my2 = (P2) => P2.reduce((t, p) => t + p[1], 0) / P2.length;
    let P = run(a, z2), R2 = run(z2, a);
    P = my2(P) < my2(R2) ? P : R2.reverse();
    const G = grow(e, w / 2 - 1.5), at0 = P.map((p) => G[e.indexOf(p)]).filter((_, i, A2) => i % 5 == 0 || i == A2.length - 1);
    In(front, "band", [brush([[xl, fy], ...at0, [xr, fy]], w, r)], c2);
  };
  Object.assign(IT, {
    headphones() {
      const q = Math.max(10, Math.min(13, (ar - al) / 2 - E - 12)), x = [Math.min(al - 1, fx - E - 12.5 - q), Math.max(ar + 1, fx + E + 12.5 + q)];
      band(10, K.nv, ...x);
      for (const v of x) Pn(front, "ear cup", at(v, fy + 1)(oval(q, 19)), K.te);
    },
    earmuffs() {
      const q = Math.max(11, Math.min(20, Math.min(fx - al, ar - fx) - E - 2)), x = [Math.min(al - 5, fx - E - 13 - q), Math.max(ar + 5, fx + E + 13 + q)];
      band(8, K.nv, ...x);
      for (const v of x) Pn(front, "earmuff", at(v, fy + 2)(bloom(9, q, 0.82)), K.pk);
    },
    straw() {
      const q = Pe(front, "hat top", H([[-30, 10], [-29, -14], [-15, -32], [15, -32], [29, -14], [30, 10], [0, 13]]), K.ye);
      In(front, "ribbon", [wrap(q, Hi, H, -9, 9, 1.3, hug(30, 4))], K.te);
      Pn(front, "brim", H([[-64, 11], [-34, 3], [0, 7], [34, 3], [64, 11], [36, 22], [0, 26], [-36, 22]]), K.ye);
    },
    tophat() {
      const q = Pe(front, "hat", H([[-27, 12, 1], [-31, -54, 1], [0, -57], [31, -54, 1], [27, 12, 1], [0, 14]]), K.nv);
      In(front, "band", [wrap(q, Hi, H, -14, 9, 1.3, hug(28, 3))], K.red);
      Pn(front, "brim", H([[-49, 11], [-40, 5], [0, 8], [40, 5], [49, 11], [40, 18], [0, 21], [-40, 18]]), K.nv);
    },
    cowboy() {
      const q = Pe(front, "hat top", H([[-30, 12], [-31, -20], [-16, -38], [0, -30], [16, -38], [31, -20], [30, 12], [0, 15]]), K.or);
      In(front, "hat band", [wrap(q, Hi, H, -11, 10, 1.3, hug(31, 4))], K.red);
      Pn(front, "brim", H([[-67, -13], [-61, -13], [-46, 1], [-22, 6], [0, 8], [22, 6], [46, 1], [61, -13], [67, -13], [64, 6], [50, 18], [28, 24], [0, 26], [-28, 24], [-50, 18], [-64, 6]]), K.or);
    },
    cone() {
      const q = Pe(front, "cone", H([[-26, 14, 1], [-6, -62, 1], [6, -62, 1], [26, 14, 1]]), K.or);
      In(front, "cone stripes", [wrap(q, Hi, H, -16, -4, 0.9, hug(22, 2.5)), wrap(q, Hi, H, -42, -32, 0.9, hug(15, 1.8))], K.cr);
      So(front, "cone base", H, [[-40, 8], [40, 8], [40, 21], [-40, 21]], K.or, 5);
    },
    candle() {
      So(front, "candle", H, [[-11, -48], [11, -48], [11, 12], [-11, 12]], K.pk, 3.5);
      In(front, "candle stripes", [[-28], [-8]].map(([y]) => W([[-4, y + 4], [4, y - 5]], 6.5)), K.cr);
      In(front, "flame", [H(tear(0, -70, 13, 18))], K.or);
      In(front, "flame centre", [H(tear(0, -63.5, 6, 8.5))], K.ye);
    },
    beanie() {
      Pn(front, "beanie", H([[-44, 18], [-39, -8], [-18, -30], [18, -30], [39, -8], [44, 18], [0, 12]]), K.red);
      Pn(front, "cuff", H([[-46, 8], [-24, 4], [0, 3], [24, 4], [46, 8], [51, 17], [46, 26], [24, 21], [0, 20], [-24, 21], [-46, 26], [-51, 17]]), K.ye);
      Pn(front, "pompom", H(bloom(9, 15, 0.8).map((p) => [p[0], p[1] - 40])), K.ye);
    },
    beret() {
      Pn(front, "beret", H([[-49, 9], [-47, -7], [-32, -23], [-12, -30.5], [-3, -32.5], [0, -37], [1, -43], [5.5, -47], [10, -43], [10.5, -37], [14, -32], [30, -27], [48, -13], [52, 3], [42, 13], [22, 11], [0, 10], [-22, 14], [-38, 18]]), K.red);
    },
    bow() {
      for (const d of [-1, 1]) Pn(front, "bow loop", H([[0, -4], [d * 16, -20], [d * 33, -27], [d * 43, -19], [d * 44, -4], [d * 43, 11], [d * 33, 18], [d * 16, 11]]), K.bl);
      Pn(front, "bow knot", H(oval(9, 11).map((p) => [p[0], p[1] - 4])), K.nv);
    },
    propeller() {
      Pn(front, "cap", H([[-41, 14], [-35, -10], [-15, -26], [15, -26], [35, -10], [41, 14], [20, 12], [0, 11], [-20, 12]]), K.bl);
      Pn(front, "cap panel", H([[-11, 4], [-10, -8], [0, -22], [10, -8], [11, 4], [0, 5.5]]), K.red);
      for (const d of [-1, 1]) Pn(front, "propeller", H([[0, -38], [d * 20, -48], [d * 40, -48], [d * 48, -40], [d * 40, -33], [d * 20, -33]]), K.gr);
      In(front, "hub", [Hd(0, -39, 6.5), W([[0, -38], [0, -22]], 6)], K.nv);
    },
    chef() {
      Pn(front, "hat band", H([[-30, -28, 1], [30, -28, 1], [29, 12, 1], [0, 16], [-29, 12, 1]]), K.red);
      Pn(front, "hat puff", H([[-30, -18], [-46, -26], [-48, -43], [-35, -54], [-20, -55], [0, -65], [20, -55], [35, -54], [48, -43], [46, -26], [30, -18], [0, -14]]), K.cr);
    },
    antennae() {
      for (const d of [-1, 1]) {
        In(front, "spring", [W([[d * 14, 2.6], [d * 20, -8], [d * 15, -19], [d * 22, -31], [d * 27, -46]], 5)], K.red);
        In(front, "bobble", [Hd(d * 27, -48, 12)], K.ye);
      }
      In(front, "headband", [W([[-33, 17], [-18, 4], [0, 0], [18, 4], [33, 17]], 8)], K.red);
    },
    cloud() {
      Pn(front, "cloud", H([[-46, -13], [-57, -22], [-52, -36], [-37, -40], [-27, -53], [-7, -58], [12, -50], [22, -45], [38, -48], [52, -39], [57, -25], [47, -13], [24, -12], [-22, -12]]), K.cr);
      for (const [x, y] of [[-58, 4], [60, 4], [-46, 28], [50, 28]]) In(front, "raindrop", [H(tear(x, y, 6.8, 11))], K.sk);
    },
    sprout() {
      Pn(front, "leaf", H([[1, -25, 1], [-14, -44], [-38, -50], [-52, -42, 1], [-40, -24], [-18, -18]]), K.gr);
      Pn(front, "leaf", H([[-1, -25, 1], [8, -50], [32, -62], [50, -56, 1], [42, -36], [20, -20]]), K.gr);
      In(front, "stem", [W([[0, -24], [2, -10], [0, 8]], 7)], K.gr);
    },
    cherry() {
      In(front, "cherry stem", [W([[0, -20], [6, -46], [21, -60]], 5)], K.br);
      Pn(front, "cherry leaf", H([[18, -60, 1], [34, -74], [56, -68, 1], [40, -54]]), K.gr);
      Pn(front, "cherry", H([[0, -27], [8, -31], [19, -28], [25, -16], [21.5, -2], [12.5, 8], [0, 11], [-12.5, 8], [-21.5, -2], [-25, -16], [-19, -28], [-8, -31]]), K.red);
    },
    egg() {
      Pn(front, "egg white", H([[-54, 10], [-48, -9], [-26, -16], [0, -22], [26, -17], [50, -11], [57, 6], [42, 18], [26, 13], [10, 23], [-14, 15], [-36, 20]]), K.cr);
      In(front, "yolk", [Hd(1, -13, 20, 14.5)], K.ye);
    },
    pancakes() {
      [[10, K.tan], [-2, K.or], [-14, K.tan]].forEach(([y, c2], i) => In(front, "pancake", [Hd((i - 1) * 2, y, 43 - i * 2, 11)], c2));
      Pn(front, "syrup", H([[-31, -14], [-24, -20], [0, -22], [26, -20], [33, -14], [33, -5], [32, 4], [28, 8], [24, 4], [22, -3], [12, -6], [4, -4], [3, 3], [-1, 7], [-5, 3], [-7, -5], [-18, -7], [-28, -8]]), K.br);
      So(front, "butter", H, [[-10, -32], [10, -32], [11, -17], [-9, -17]], K.ye, 3);
    },
    strawberry() {
      Pn(front, "strawberry", H([[-43, 15], [-39, -8], [-19, -33], [0, -36], [19, -33], [39, -8], [43, 15], [28, 22], [0, 24], [-28, 22]]), K.red);
      In(front, "seeds", [[-26, 0], [-10, 11], [10, 11], [26, 0], [0, -5]].map(([x, y]) => Hd(x, y, 2.6, 4)), K.ye);
      So(front, "strawberry leaf", H, [[-30, -31], [-12, -41], [12, -41], [30, -31], [15, -27], [11, -15], [0, -25], [-11, -15], [-15, -27]], K.gr, 5);
      In(front, "stalk", [W([[0, -36], [3, -51]], 7)], K.gr);
    },
    shades() {
      hide = 1;
      [-1, 1].forEach((d, i) => Pn(front, "lens", eyes(1)[i]([[-15, -11], [0, -12], [15, -11], [14, 4], [2, 12], [-12, 7]].map(([x, y]) => [x * -d * -1, y])), K.ye));
      In(front, "bridge", [brush([[fx - 7, fy - 5], [fx, fy - 6], [fx + 7, fy - 5]], 5, r)], K.ye);
    },
    starshades() {
      hide = 1;
      for (const q of eyes(1)) Pn(front, "star lens", q(star(20, 0.58)), K.ye);
      In(front, "bridge", [brush([[fx - 9, fy - 3], [fx + 9, fy - 3]], 5.5, r)], K.ye);
    },
    heartshades() {
      hide = 1;
      for (const q of eyes(0.74)) Pn(front, "heart lens", q(heart(1)), K.red);
      In(front, "bridge", [brush([[fx - 6, fy - 4], [fx + 6, fy - 4]], 5, r)], K.red);
    },
    glasses() {
      for (const x of [fx - E, fx + E]) front.push({ name: "glasses", d: [dot(x, fy, 15.8, 15.8, 0, r), dot(x, fy, 11.5, 11.5, 0, r)], fill: K.cr, rule: "evenodd" });
      In(front, "bridge", [brush([[fx - 1.6, fy - 2], [fx + 1.6, fy - 2]], 4, r)], K.cr);
    },
    patch() {
      const a = Math.atan(0.42) * dir, F2 = [fx, fy - 9, 1, a], w = (ar - al) / 2 + 14;
      In(mid, "strap", [wrap(e, un(...F2), at(...F2), -4, 4, 1, () => 0, 0, -w, w)], K.nv);
      hide = dir > 0 ? 3 : 2;
      Pn(front, "eye patch", at(fx + E * dir, fy)([[-14, -9], [-8, -13], [8, -13], [14, -9], [12, 6], [0, 14], [-12, 6]]), K.ye);
    },
    goggles() {
      hide = 1;
      In(mid, "goggle strap", [wrap(e, un(fx, fy), at(fx, fy), -8, 8, 1, () => 0, 0, al - fx - 5, ar - fx + 5)], K.nv);
      const G = at(fx, fy, Math.min(1, (ar - al) / 94));
      Pn(front, "goggles", G([[-44, 0], [-38, -18], [0, -21], [38, -18], [44, 0], [36, 18], [15, 18], [0, 11], [-15, 18], [-36, 18]]), K.or);
      Pn(front, "goggle lens", G([[-35, 0], [-30, -12], [0, -14], [30, -12], [35, 0], [29, 11], [15, 11], [0, 4], [-15, 11], [-29, 11]]), K.sk);
    },
    scarf() {
      const x = nx + 18 * dir, z2 = Math.max(0.5, Math.min(cs < 0.8 ? 0.72 : 1, (low(x + 7, 9) - 5 - ny - 14) / 44));
      Pn(front, "scarf", [[nl - 6, ny - 10], [nx - 18, ny - 3], [nx + 18, ny - 3], [nr + 6, ny - 10], [nr + 9, ny], [nr + 6, ny + 10], [nx + 18, ny + 17], [nx - 18, ny + 17], [nl - 6, ny + 10], [nl - 9, ny]], K.red);
      const F2 = [x, ny + 14, z2], T2 = at(...F2), q = Pe(front, "scarf end", T2([[-10, -8], [10, -9], [13, 16], [17, 42, 1], [-1, 43, 1], [-8, 16]]), K.red);
      In(front, "scarf stripes", [wrap(q, un(...F2), T2, 24, 32, 0.9, () => 0, 6)], K.ye);
    },
    medal() {
      const z2 = Math.max(0.55, Math.min(cs < 0.9 ? 0.72 : 1, (low(nx, 12) - 4 - by) / 55)), w = Math.min(26, (nr - nl) / 2 - 4), sw = Math.min(14, w * 0.6), t = by - 13, m = by + 9 * z2, b = by + 26 * z2, k = Math.max(2, sw - (w - sw) / (m - t) * (b - m));
      So(front, "ribbon", (P) => P, [[nx - w, t], [nx - w + sw, t], [nx, m, 1.5], [nx + w - sw, t], [nx + w, t], [nx + k, b], [nx - k, b]], K.bl, 2.2);
      Pn(front, "medal", at(nx, by + 34 * z2, z2)(bloom(12, 20, 0.86)), K.ye);
      Pn(front, "medal star", at(nx, by + 34.6 * z2, z2)(star(11.5)), K.or);
    },
    bowtie() {
      const z2 = Math.min(1, (nr - nl) / 74);
      for (const d of [-1, 1]) Pn(front, "bow tie", at(nx, by + 4, z2)([[0, -5], [d * 15, -13], [d * 29, -17], [d * 33, -13], [d * 32, 0], [d * 33, 13], [d * 29, 17], [d * 15, 13], [0, 5]]), K.ye);
      Pn(front, "bow tie knot", at(nx, by + 4, z2)(oval(8, 10)), K.red);
    },
    tie() {
      In(mid, "collar", [wrap(e, un(nx, by), at(nx, by), -10, 2, 1.2, hug((nr - nl) / 2, 3), 0, nl - nx, nr - nx)], K.cr);
      const T2 = at(nx, by, Math.max(0.62, Math.min(cs < 0.9 ? 0.72 : 1, (low(nx, 5) - 3 - by) / 62)));
      So(front, "tie", T2, [[-7, 8], [7, 8], [15, 47], [0, 62], [-15, 47]], K.bl, 3.5);
      So(front, "tie knot", T2, [[-12, -9], [12, -9], [8, 13], [-8, 13]], K.nv, 3);
      In(front, "tie stripes", [brush(T2([[-5, 42], [6, 34]]), 5.5 * T2([[1, 0], [0, 0]]).reduce((a, b) => a[0] - b[0]), r)], K.ye);
    },
    beads() {
      const N = Math.max(7, Math.round((nr - nl) / 13)), sag = cs < 0.8 ? 14 : 22;
      along(N, nl + 3, nr - 3, ny - 5, sag).forEach(([x, y], i) => In(front, "bead", [dot(x, y, 8, 8, 0, r)], [K.ye, K.sk][i % 2]));
    },
    lei() {
      const C = [K.pk, K.ye, K.cr, K.or], N = Math.max(5, Math.round((nr - nl) / 19)), sag = cs < 0.8 ? 12 : 20;
      along(N, nl + 2, nr - 2, ny - 3, sag).forEach(([x, y], i) => {
        Pn(front, "lei flower", at(x, y)(bloom(5, 14, 0.5, i)), C[i % 4]);
        In(front, "lei centre", [dot(x, y, 3.8, 3.8, 0, r)], i % 4 == 1 ? K.red : K.ye);
      });
    },
    balloon() {
      In(front, "string", [Ab([[0, 0], [4, -14], [0, -30]], 3.2, tilt)], K.br);
      So(front, "knot", (P) => A(P, tilt), [[0, -37], [7, -26], [-7, -26]], K.red, 2);
      Pn(front, "balloon", A([[0, -32], [-16, -43], [-25, -60], [-23, -77], [-12, -88], [0, -91], [12, -88], [23, -77], [25, -60], [16, -43]], tilt), K.red);
      mitt();
    },
    envelope() {
      const q = A;
      So(front, "envelope", q, [[-8, -24], [50, -28], [54, 11], [-5, 15]], K.pk, 3.5);
      So(front, "flap", q, [[-8.9, -24.8, 4], [50.7, -28.9, 4], [51.5, -20.5, 2], [24, 1, 5], [-8.1, -16.4, 2]], K.cr);
      Pn(front, "seal", at(...A([[23.5, -3]])[0].slice(0, 2), 0.45)(heart(1)), K.red);
      mitt();
    },
    can() {
      In(front, "string", [Ab([[34, -6], [46, 2], [55, -8], [64, 0], [73, -8], [82, -2]], 4.5)], K.br);
      const q = Pe(front, "tin can", A([[-4, -26, 1], [36, -30, 1], [40, 14, 1], [0, 18, 1]]), K.sk);
      In(front, "can label", [wrap(q, Ai(), A, -13, 4, 0.9, (x) => -0.1 * x, 18)], K.ye);
      mitt();
    },
    book() {
      const q = Pe(front, "book", A([[-8, -32, 1], [46, -36, 1], [50, 22, 1], [-4, 26, 1]]), K.or);
      In(front, "book pages", [wrap(q, Ai(), A, 12, 20, 0.9, (x) => -0.074 * x, 22)], K.cr);
      Pn(front, "book star", A(star(14).map((p) => [p[0] + 22, p[1] - 13, 1])), K.ye);
      mitt();
    },
    flag() {
      So(front, "flag", (P) => A(P, tilt), [[3, -79, 1], [53, -63], [2.4, -45, 1]], K.red, 3);
      In(front, "pole", [Ab([[0, 6], [4, -82]], 5, tilt)], K.br);
      mitt();
    },
    mug() {
      const q = A([[45, 2]])[0];
      front.push({ name: "mug handle", d: [dot(q[0], q[1], 15, 15, 0, r), dot(q[0], q[1], 7.5, 8, 0, r)], fill: K.te, rule: "evenodd" });
      Pn(front, "mug", A([...Array.from({ length: 13 }, (_, i) => [20 - 22 * Math.cos(i * Math.PI / 12), -23 - 7 * Math.sin(i * Math.PI / 12)]), [41, 0], [38, 20], [31, 26], [20, 27], [9, 26], [2, 20], [-1, 0]]), K.te);
      In(front, "berry", [A(oval(18.5, 4.8).map((p) => [p[0] + 20, p[1] - 23.4]))].map((P) => curve(P, 1)), K.br);
      So(front, "marshmallow", A, [[13.5, -33], [26.5, -33], [26.5, -21.5], [13.5, -21.5]], K.cr, 3);
      mitt();
    },
    umbrella() {
      In(front, "handle", [Ab([[0, 6], [0, -74]], 5, tilt)], K.br);
      Pn(front, "umbrella", A([[-50, -50, 1], [-42, -76], [-22, -92], [0, -97], [22, -92], [42, -76], [50, -50, 1], [33, -57], [17, -50, 1], [0, -57], [-17, -50, 1], [-33, -57]], tilt), K.red);
      Pn(front, "umbrella panel", A([[-17.4, -48.9, 1], [-12, -76], [0, -93, 1], [12, -76], [17.4, -48.9, 1], [0, -56]], tilt), K.cr);
      mitt();
    },
    pencil() {
      const T2 = (P) => A(P, 0.45 * dir);
      So(front, "pencil", T2, [[-9, -44], [9, -44], [9, 32], [-9, 32]], K.ye, 0.6);
      So(front, "pencil wood", T2, [[-9, -43.4, 0.6], [0, -64, 2.5], [9, -43.4, 0.6]], K.tan);
      So(front, "pencil lead", T2, [[-4.7, -54.4, 0.5], [0, -65.4, 2.5], [4.7, -54.4, 0.5]], PAINT.ink);
      So(front, "eraser", T2, [[-9.8, 29, 1], [9.8, 29, 1], [9.8, 42], [-9.8, 42]], K.red, 4);
      mitt();
    },
    plane() {
      const T2 = (P) => A(P, -0.25 * dir);
      So(front, "paper plane", T2, [[-18, 12], [66, -34], [32, 30], [14, 15]], K.cr, 2);
      So(front, "plane fold", T2, [[61, -29], [14, 13], [17, 36], [25, 22]], K.sk, 2);
      mitt();
    },
    icecream() {
      const T2 = (P) => A(P, tilt * 0.8);
      So(front, "cone", T2, [[-15, -28], [15, -28], [0, 13]], K.tan, 3);
      for (const [y, w, h, c2] of [[-38, 20, 18, K.pk], [-61, 16, 15, K.cr]]) In(front, "scoop", [curve(T2(oval(w, h).map((p) => [p[0], p[1] + y])), 1)], c2);
      In(front, "cherry", [curve(T2(oval(6, 6).map((p) => [p[0], p[1] - 79])), 1)], K.red);
      mitt();
    },
    lollipop() {
      In(front, "lollipop stick", [Ab([[0, 6], [0, -34]], 6, tilt)], K.cr);
      const q = A([[0, -48]], tilt)[0];
      In(front, "lollipop", [dot(q[0], q[1], 25, 25, 0, r)], K.red);
      In(front, "lollipop swirl", [Ab(Array.from({ length: 60 }, (_, i) => {
        const t = i * 0.171;
        return [(3.2 + t * 1.58) * Math.cos(t), -48 + (3.2 + t * 1.58) * Math.sin(t)];
      }), 4.6, tilt)], K.cr);
      mitt();
    },
    wand() {
      In(front, "wand stick", [Ab([[0, 6], [0, -42]], 6, tilt)], K.br);
      Pn(front, "wand star", A(star(25, 0.52).map((p) => [p[0], p[1] - 50, 1]), tilt), K.ye);
      mitt();
    },
    tulip() {
      In(front, "stem", [Ab([[0, 6], [2, -10], [0, -36]], 6, tilt)], K.gr);
      Pn(front, "tulip leaf", A([[0, -8, 1], [8, -26], [28, -36, 1], [22, -16]], tilt), K.gr);
      Pn(front, "tulip", A([[-19, -70, 1], [-9, -57], [0, -72, 1], [9, -57], [19, -70, 1], [20, -46], [11, -33], [0, -30], [-11, -33], [-20, -46]], tilt), K.pk);
      mitt();
    },
    donut() {
      const c2 = A([[25, -6]])[0], ic = Array.from({ length: 120 }, (_, i) => {
        const t = i * Math.PI / 60, R2 = 26.4 + 1.2 * Math.cos(8 * t);
        return [c2[0] + R2 * Math.cos(t), c2[1] + R2 * Math.sin(t)];
      }), hole = (R2) => dot(c2[0], c2[1], R2, R2, 0, r);
      front.push({ name: "donut", d: [dot(c2[0], c2[1], 31, 31, 0, r), hole(9)], fill: K.tan, rule: "evenodd" }, { name: "icing", d: [ic, hole(11.5)], fill: K.pk, rule: "evenodd" });
      const sp = (t, k) => {
        const x = c2[0] + 19 * Math.cos(t), y = c2[1] + 19 * Math.sin(t);
        return brush([[x - 2.3 * Math.cos(t + k), y - 2.3 * Math.sin(t + k)], [x + 2.3 * Math.cos(t + k), y + 2.3 * Math.sin(t + k)]], 3.4, r);
      };
      In(front, "sprinkles", [0, 1.8, 3.6, 5.4].map((t) => sp(t, 1)), K.ye);
      In(front, "sprinkles", [0.9, 2.7, 4.5].map((t) => sp(t, -0.8)), K.te);
      mitt();
    },
    lantern() {
      const L2 = (P) => A(P.map(([x, y]) => [x + (S.el ? 17 : 4), y + (S.el ? 8 : 12)]));
      In(front, "lantern handle", [brush(L2([[-13, 9], [-11, -4], [0, -11], [11, -4], [13, 9]]), 4.5, r)], K.nv);
      So(front, "lantern glass", L2, [[-16, 10], [16, 10], [16, 46], [-16, 46]], K.ye, 1);
      In(front, "flame", [L2(tear(0, 29, 6.5, 10))], K.or);
      In(front, "lantern frame", [L2(soft([[-15, 6], [15, 6], [19, 14.5], [-19, 14.5]], 2)), L2(soft([[-19, 41.5], [19, 41.5], [17, 50], [-17, 50]], 2))], K.nv);
      mitt();
    },
    pizza() {
      So(front, "pizza", A, [[-11, -27, 1], [53, -21, 1], [14, 43]], K.ye, 4);
      In(front, "pepperoni", [[7, -10], [32, -7], [17, 14]].map((p) => {
        const q = A([p])[0];
        return dot(q[0], q[1], 6.5, 6.5, 0, r);
      }), K.red);
      In(front, "crust", [Ab([[-13, -28], [20, -27.5], [55, -21.5]], 12)], K.crust);
      mitt();
    },
    melon() {
      const arc2 = (R2, a, b) => Array.from({ length: 61 }, (_, i) => {
        const t = a + (b - a) * i / 60;
        return [26 + R2 * Math.cos(t), -16 + R2 * Math.sin(t)];
      }), ring = (R2, q) => A([...arc2(R2, 0, Math.PI), ...arc2(q, Math.PI, 0)]);
      In(front, "melon rind", [ring(38, 31.5)], K.gr);
      In(front, "melon white", [ring(32, 27.5)], K.cr);
      In(front, "melon", [A(arc2(28, 0, Math.PI))], K.red);
      In(front, "seeds", [[13, -8], [26, -9], [39, -8], [26, 1]].map((p) => {
        const q = A([p])[0];
        return dot(q[0], q[1], 2, 3.2, 0, r);
      }), PAINT.ink);
      mitt();
    },
    bolt() {
      So(mid, "lightning bolt", at(cx, cy, cs), [[5, -30], [-18, 5], [-3, 5], [-9, 30], [18, -7], [3, -7], [17, -30]], K.ye, 3);
    },
    patches() {
      for (const [x, y, a, c2] of [[-32, -2, -0.2, K.ye], [28, -12, 0.2, K.te], [0, 16, 0.05, K.red], [40, 16, -0.1, K.ye]]) {
        const q = fitIn(cx + x * cs, cy + y * cs, 13 * cs);
        So(mid, "patch", at(q[0], q[1], cs, a), [[-13, -13], [13, -13], [13, 13], [-13, 13]], c2, 3);
      }
    },
    daisy() {
      const done = [];
      for (const [x, y, R2] of [[-28, -8, 13], [2, 4, 15], [31, -10, 12], [-17, 24, 11], [25, 21, 13]]) {
        const q = fitIn(cx + x * cs, cy + y * cs, R2 * cs);
        if (done.some((d) => Math.hypot(d[0] - q[0], d[1] - q[1]) < (d[2] + R2) * cs)) continue;
        done.push([...q, R2]);
        Pn(mid, "daisy", at(q[0], q[1], cs)(bloom(6, R2, 0.5, x)), K.pk);
        In(mid, "daisy centre", [dot(q[0], q[1], 3.8 * cs, 3.8 * cs, 0, r)], K.ye);
      }
    },
    rainbow() {
      [[28, K.red], [21, K.ye], [14, K.gr], [7.2, K.sk]].forEach(([R2, c2]) => In(mid, "rainbow", [brush(at(cx, cy + 12 * cs, cs)(Array.from({ length: 41 }, (_, i) => [-R2 * Math.cos(Math.PI * i / 40), -R2 * Math.sin(Math.PI * i / 40)])), 8 * cs, r)], c2));
    },
    dip() {
      const y0 = Math.max(150, fy + 42);
      In(mid, "dipped paint", [grow(cut(e, (p) => p[1] - y0 - 5), 0.6)], K.cr);
      In(mid, "dipped band", [wrap(e, (p) => p, (P) => P, y0 - 1, y0 + 13, 1.4, (x) => 3 * Math.cos((x - cx) / 38), cx)], K.te);
    }
  });
  items.forEach(({ item: it, main }) => {
    const b = front.length, m = mid.length;
    Object.assign(K, paints(it, main, colour));
    lift = 0;
    const bw = { cowboy: 48, straw: 46, tophat: 38, wizard: 38 }[it];
    if (bw && shape != "ears") {
      const m2 = Math.min(99, ...e.map((p) => Hi(p)).filter((p) => Math.abs(p[0]) > 27 && Math.abs(p[0]) < bw && p[1] < 40).map((p) => p[1]));
      lift = Math.max(0, Math.min(12, 6 - m2)) * hs;
    }
    IT[it]();
    lift = 0;
    [...front.slice(b), ...mid.slice(m)].forEach((l) => l.item = it);
  });
  const s = [], B = (P, w = 5) => brush(P.map(([x, y]) => [fx + x, fy + y]), w, r), eye = (d, dx = 0) => dot(fx + d * E + dx, fy, 5.6, 8, 0.16, r), lid = (d, up) => B(bend(8, 3, -3.6).map(([x, y]) => [d * E + x, up ? y : 1 - y])), L = (d) => hide == 1 || hide == 2 && d < 0 || hide == 3 && d > 0;
  const my = hide == 1 ? 28 : 21;
  for (const d of [-1, 1]) if (!L(d)) s.push(face == "sleepy" ? lid(d, 0) : face == "happy" ? lid(d, 1) : face == "wink" && d * dir > 0 ? lid(d, 1) : eye(d, face == "side" ? 6 * dir : 0));
  if (face == "frown" && !hide) s.push(B([[-E - 8, -14], [-E + 6, -19]], 4), B([[E + 8, -14], [E - 6, -19]], 4));
  const mouths = { ...Object.fromEntries(["smile", "happy", "wink"].map((k) => [k, bend(10, -2, 4)])), sleepy: bend(7, 0, 3.6), flat: bend(9, 0.6, 0), side: [[-7, -0.5], [-3, 1.6], [1, 2], [5, 0.8], [8.5, -2]], frown: bend(9, 5, -1.4), wavy: Array.from({ length: 31 }, (_, i) => [-18 + i * 1.2, 2.5 * Math.sin(i * Math.PI / 6)]), smirk: [[-8, 1.2], [-3, 3], [2, 2.8], [7, 0.2], [11, -4]], tongue: bend(11, -2, 3.2) };
  const tongue = [];
  if (face == "grin") {
    s.push(iron(curve([[-15, -5, 1], [0, -2.5], [15, -5, 1], [11.5, 9], [0, 15], [-11.5, 9]].map((p) => [fx + p[0], fy + my + p[1], p[2]]), 1), 0.8));
    tongue.push(curve([[-8, 9.5], [-5, 6.6], [0, 5.4], [5, 6.6], [8, 9.5], [5, 12], [0, 13], [-5, 12]].map((p) => [fx + p[0], fy + my + p[1]]), 1.5));
  } else if (face == "ooh") s.push(dot(fx, fy + my + 2, 6, 7.6, 0, r));
  else {
    if (face == "tongue") tongue.push(curve([[0, 3.4], [5, 2.6], [9, 0.8], [10, 5], [9.6, 10], [5, 13.6], [0.4, 10.4], [-0.4, 7]].map((p) => [fx + p[0], fy + my + p[1]]), 1.5));
    s.push(B(mouths[face].map(([x, y]) => [x, y + my])));
  }
  const cy0 = hide == 1 ? 23 : 16, cheeks = [ink("cheeks", [-1, 1].map((d) => (() => {
    const q = span(e, fy + cy0, fx), w = Math.min(hide == 1 ? 33 : 30, (d < 0 ? fx - q[0] : q[1] - fx) - 10);
    return dot(fx + d * w, fy + cy0, 7.5, 5, 0, r);
  })()), cheek)], T = tongue.length ? [ink("tongue", tongue, "#ff8fa3")] : [], F = ink("face", s, colour == "black" ? "#ffffff" : PAINT.ink);
  const faceL = face == "tongue" ? [...T, F] : [F, ...T];
  const tag = (L2) => L2.filter((l) => l.d.length), fl = tag([...cheeks, ...faceL]), fr = front.filter((l) => l.d.length);
  const layers = [...tag(body), ...mid.filter((l) => l.d.length), ...hide || has("glasses") ? [...tag(cheeks), ...fr, ...tag(faceL)] : [...fl, ...fr]];
  const pts = layers.flatMap((l) => l.d.flat());
  // The size is set without the bottom of the hem, which may run off the tile and be cut there
  // (ghosts.js), so a wide or tall ghost is drawn as large as a round one.
  const own = new Set(tag(body).flatMap((l) => l.d.flat())), bys = [...own].map((p) => p[1]);
  const hem = Math.max(...bys) - HEM * (Math.max(...bys) - Math.min(...bys)), fit = pts.filter((p) => p[1] <= hem || !own.has(p));
  const rim = Array.from({ length: 72 }, (_, i) => {
    const u = Math.cos(i * Math.PI / 36), v = Math.sin(i * Math.PI / 36);
    let b = -1e9, q;
    for (const p of fit) {
      const d = p[0] * u + p[1] * v;
      if (d > b) {
        b = d;
        q = p;
      }
    }
    return q;
  });
  let c = [120, 120], R = 0;
  for (let k = 0; k < 400; k++) {
    let b = 0, q;
    for (const p of rim) {
      const d = (p[0] - c[0]) ** 2 + (p[1] - c[1]) ** 2;
      if (d > b) {
        b = d;
        q = p;
      }
    }
    R = Math.sqrt(b);
    c = [c[0] + (q[0] - c[0]) / (k + 2), c[1] + (q[1] - c[1]) / (k + 2)];
  }
  const z = 110 / R;
  const ys = fit.map((p) => p[1]), lo = 120 - ((Math.min(...ys) + Math.max(...ys)) / 2 - c[1]) * z - 120, drop = Math.max(-7, Math.min(7, lo));
  for (const l of layers) l.d = l.d.map((P) => D(P.map(([x, y]) => [(x - c[0]) * z + 120, (y - c[1]) * z + 120 + drop]))).join("");
  return layers;
}
