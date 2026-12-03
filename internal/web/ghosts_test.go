package web

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The ghosts' two modules, run by Node with what the tests need exported too (#1447). A harness sees
// art (ghostart.js), ghosts (ghosts.js) and some helpers, and prints a line for each thing wrong.
func runGhosts(t *testing.T, harness string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := static.ReadFile("static/assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write("package.json", `{"type":"module"}`)
	write("ghostart.js", read("ghostart.js"))
	write("ghosts.js", read("ghosts.js")+"\nexport { ghostMix, ghostSVG, colorGap, goTogether, BRIMS, waiting };\n")
	write("harness.js", `import * as art from "./ghostart.js";
import * as ghosts from "./ghosts.js";
const outlines = (l) => l.d.split("M").filter(Boolean).map((s) => s.replace("Z", "").split("L").map((p) => p.split(" ").map(Number)));
const inside = (p, P) => {
  let c = false;
  for (let i = 0, j = P.length - 1; i < P.length; j = i++) {
    const a = P[i], b = P[j];
    if (a[1] > p[1] !== b[1] > p[1] && p[0] < ((b[0] - a[0]) * (p[1] - a[1])) / (b[1] - a[1]) + a[0]) c = !c;
  }
  return c;
};
// Whether outline o has any of points in it. Most are nowhere near, so its box is tried first.
const covers = (o, points) => {
  const [x, X, y, Y] = [0, 0, 1, 1].map((d, i) => Math[i % 2 ? "max" : "min"](...o.map((p) => p[d])));
  return points.some((p) => p[0] >= x && p[0] <= X && p[1] >= y && p[1] <= Y && inside(p, o));
};
// What is wrong with a drawing: a point that isn't a number or is outside the tile, or something on
// top of the eyes or the mouth, which only eyewear may be. Only the bottom HEM of a body may run off
// the tile, which ghostSVG cuts it to.
const wrong = (mix) => {
  const layers = art.drawGhost(mix), out = [];
  const features = layers.filter((l) => l.name === "face" || l.name === "tongue").flatMap((l) => outlines(l).flat());
  const face = layers.findIndex((l) => l.name === "face");
  const bys = layers.filter((l) => l.name === "body").flatMap((l) => outlines(l).flat()).map((p) => p[1]);
  const hem = Math.max(...bys) - art.HEM * (Math.max(...bys) - Math.min(...bys)) - 0.01; // less 0.01 for rounding
  layers.forEach((l, i) => {
    const os = outlines(l);
    const off = (p) => !(Math.hypot(p[0] - 120, p[1] - 120) <= 120) && !(l.name === "body" && p[1] >= hem);
    if (os.flat().some(off)) out.push(l.name + " is outside the tile");
    if (i > face && l.item && art.PLACE[l.item] !== "eyes" && os.some((o) => covers(o, features))) out.push(l.name + " covers the face");
  });
  return out.map((w) => JSON.stringify(mix) + ": " + w);
};
const bad = [];
`+harness+`
console.log(bad.slice(0, 20).join("\n"));
`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, err := exec.CommandContext(ctx, node, filepath.Join(dir, "harness.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	if got := strings.TrimSpace(string(b)); got != "" {
		t.Error(got)
	}
}

// A name always gets the same ghost. This one changing means every session's does.
func TestGhostIsTheNames(t *testing.T) {
	t.Parallel()
	runGhosts(t, `
const got = JSON.stringify(ghosts.ghostMix("quiet-otter"));
const want = '{"shape":"block","flip":false,"body":"white","face":"sleepy","items":[{"item":"glasses","main":"red"},{"item":"straw","main":"sk"}],"seed":4040167424}';
if (got !== want) bad.push("quiet-otter is " + got + ", want " + want);
if (JSON.stringify(ghosts.ghostMix("quiet-otter")) !== got) bad.push("quiet-otter gets another ghost the second time");
`)
}

// No part of what a ghost holds or wears is the ghost's own colour, or near it. It is checked on
// the layers as drawn, so that a part ITEMS doesn't list can't get past. The ghosts fit too, and
// between them they have everything in the kit.
func TestGhostsWearNothingOfTheirOwnColour(t *testing.T) {
	t.Parallel()
	runGhosts(t, `
const seen = { shape: new Set(), body: new Set(), face: new Set(), item: new Set(), count: new Set(), mix: new Set() };
for (let i = 0; i < 1000; i++) {
  const mix = ghosts.ghostMix("name-" + i);
  const body = art.BODIES[mix.body].fill;
  for (const l of art.drawGhost(mix)) {
    if (l.item && l.name !== "hand" && !(ghosts.colorGap(l.fill, body) >= 0.17)) bad.push(JSON.stringify(mix) + ": " + l.name + " is " + l.fill);
  }
  bad.push(...wrong(mix));
  if (mix.items.length === 2 && !ghosts.goTogether(mix.items[0].item, mix.items[1].item)) bad.push(JSON.stringify(mix) + ": don't go together");
  for (const k of ["shape", "body", "face"]) seen[k].add(mix[k]);
  for (const { item } of mix.items) seen.item.add(item);
  seen.count.add(mix.items.length);
  seen.mix.add(JSON.stringify({ ...mix, seed: 0 }));
}
const all = { shape: Object.keys(art.SHAPES), body: Object.keys(art.BODIES), face: art.FACES, item: Object.keys(art.PLACE), count: [0, 1, 2] };
for (const [k, list] of Object.entries(all)) for (const v of list) if (!seen[k].has(v)) bad.push("no ghost has " + k + " " + v);
if (seen.mix.size < 990) bad.push("1000 names make only " + seen.mix.size + " ghosts");
`)
}

// The colours ITEMS lists for each accessory, which the colour rule goes by, are the ones it is drawn
// in, on bodies of different builds and on the two colours that change them.
func TestGhostItemsListEveryColour(t *testing.T) {
	t.Parallel()
	runGhosts(t, `
for (const item of Object.keys(art.PLACE)) {
  for (const body of ["black", "white", "pink"]) {
    const drawn = new Set();
    for (const shape of ["column", "wave", "puddle", "bell"]) {
      for (const l of art.drawGhost({ shape, flip: false, body, face: "smile", items: [{ item, main: "sk" }], seed: 1 })) {
        if (l.item && l.name !== "hand") drawn.add(l.fill);
      }
    }
    const paint = art.paints(item, "sk", body);
    const listed = new Set(art.ITEMS[art.PLACE[item]][item].split(" ").map((c) => paint[c]));
    for (const c of drawn) if (!listed.has(c)) bad.push(item + " on " + body + " is drawn in " + c + ", which ITEMS doesn't list");
    for (const c of listed) if (!drawn.has(c)) bad.push(item + " on " + body + " isn't drawn in " + c + ", which ITEMS lists");
  }
}
`)
}

// Any accessory fits any body: all of it inside the round tile, and nothing but eyewear over the
// eyes and mouth. Only what is on the head has come near a face, so only that is tried with each of
// the faces that reach furthest: wide eyelids, eyes to the side, and eyebrows. A quarter of the pairs
// that go together are tried, on one body each, and TestGhostsWearNothingOfTheirOwnColour tries what
// sessions get. The one exception is a frown with a brim between the ears, which ghostMix makes
// another face. A ghost takes several milliseconds to draw and check, so this tries about 2,200.
func TestGhostsFit(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("draws thousands of ghosts")
	}
	runGhosts(t, `
const shapes = Object.keys(art.SHAPES), items = Object.keys(art.PLACE);
const faces = ["happy", "side", "frown"];
let n = 0;
const check = (shape, face, ...on) => {
  n++;
  if (shape === "ears" && face === "frown" && on.some((item) => ghosts.BRIMS.includes(item))) return;
  bad.push(...wrong({ shape, flip: n % 2 === 0, body: "pink", face, items: on.map((item) => ({ item })), seed: n }));
};
for (const shape of shapes) {
  for (const item of items) for (const face of art.PLACE[item] === "head" ? faces : [art.FACES[n % art.FACES.length]]) check(shape, face, item);
}
let pairs = 0;
items.forEach((a, i) => {
  for (const b of items.slice(i + 1)) {
    if (ghosts.goTogether(a, b) && pairs++ % 4 === 0) check(shapes[n % shapes.length], art.FACES[n % art.FACES.length], a, b);
  }
});
`)
}

// A ghost's SVG is cut to the round tile, as the bottom of its hem may run past it.
func TestGhostSVGIsCutToTheTile(t *testing.T) {
	t.Parallel()
	runGhosts(t, `
const svg = ghosts.ghostSVG(ghosts.ghostMix("quiet-otter"));
const cut = /^<svg [^>]*><clipPath id="t"><circle cx="120" cy="120" r="120"\/><\/clipPath><g clip-path="url\(#t\)">(<path [^>]*\/>)+<\/g><\/svg>$/;
if (!cut.test(svg)) bad.push("the SVG isn't all paths in a group cut to the tile: " + svg.slice(0, 300));
`)
}

// A page with many new names draws their ghosts over several turns, not at once, and every image
// gets its ghost in the end, the same one for the same name.
func TestGhostsAreDrawnAFewAtATime(t *testing.T) {
	t.Parallel()
	runGhosts(t, `
let drawn = 0;
globalThis.URL.createObjectURL = () => "blob:" + ++drawn;
const imgs = Array.from({ length: 300 }, (_, i) => ({ name: "many-" + (i % 250), src: "" }));
// Twenty images a later render replaced, for names nothing on screen shows: never drawn.
const gone = Array.from({ length: 20 }, (_, i) => ({ name: "gone-" + i, src: "", isConnected: false }));
// And one replaced face whose name is also on screen: that face still gets nothing.
gone.push({ name: "many-249", src: "", isConnected: false });
for (const img of [...imgs, ...gone]) ghosts.ghostImage(img.name, img);
const first = drawn;
if (first === 0 || first >= 250) bad.push(first + " of 250 ghosts were drawn at once, want some but not all");
let turns = 0, most = 0;
for (let i = 0; i < 5000 && ghosts.waiting.size; i++) {
  const before = drawn;
  await new Promise((r) => setTimeout(r, 0));
  if (drawn > before) turns++;
  most = Math.max(most, drawn - before);
}
if (turns < 2 || most > 100) bad.push("the rest were drawn in " + turns + " turns, at most " + most + " in one; want a few at a time");
if (ghosts.waiting.size || imgs.some((img) => !img.src)) bad.push("some images never got a ghost");
if (gone.some((img) => img.src) || drawn > 250) bad.push("ghosts were drawn for images no longer shown");
// Each task gets a budget of its own: a later one draws again at once, and awaiting a microtask
// within one doesn't start another.
await new Promise((r) => setTimeout(r, 0));
const later = drawn;
let busy = 0; // ms spent in ghostImage in this task; the budget is 12, and one ghost can run past it
for (let i = 0; i < 250; i++) {
  const t = performance.now();
  ghosts.ghostImage("later-" + i, { src: "" });
  busy += performance.now() - t;
  await Promise.resolve();
}
if (drawn === later) bad.push("a later task drew nothing at once");
if (busy > 60) bad.push("one task spent " + Math.round(busy) + " ms drawing " + (drawn - later) + " ghosts, past its budget");
for (let i = 0; i < 5000 && ghosts.waiting.size; i++) await new Promise((r) => setTimeout(r, 0));
const by = new Map();
for (const img of imgs) if (by.has(img.name) && by.get(img.name) !== img.src) bad.push(img.name + " got two ghosts"); else by.set(img.name, img.src);
`)
}
