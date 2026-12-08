// Puts a take from run.sh into the site: node site/src/record-ui/apply.mjs <out-dir>, from the repo.
// Copies the clips, posters, still and faces into site/, and rewrites the What you see section's
// ghost row and descriptions with the take's session names, which the registry picks at random.
import fs from "node:fs";
import path from "node:path";

const out = process.argv[2];
const site = path.resolve(path.dirname(new URL(import.meta.url).pathname.replace(/^\/(\w:)/, "$1")), "../..");
const names = JSON.parse(fs.readFileSync(path.join(out, "names.json"), "utf8"));
const faces = JSON.parse(fs.readFileSync(path.join(out, "ghosts.json"), "utf8"));
const n = Object.fromEntries(Object.entries(names).map(([k, v]) => [k, v.name]));

for (const f of fs.readdirSync(out)) if (/^ui-.*\.(mp4|webp)$/.test(f)) fs.copyFileSync(path.join(out, f), path.join(site, f));
const ghosts = path.join(site, "ghosts");
for (const f of fs.readdirSync(ghosts)) fs.rmSync(path.join(ghosts, f));
for (const f of Object.values(faces).flatMap((x) => x.files)) fs.copyFileSync(path.join(out, "ghosts", f), path.join(ghosts, f));

const row = ["cookies", "docs", "ci", "admin", "tests"].map((k, i) => {
  const face = faces[n[k]];
  const imgs = face.files.map((f) => `<img src="/ghosts/${f}" alt="" width="54" height="54">`).join("");
  return `<li><span class="gh" style="--c: ${face.color}; --i: ${i}">${imgs}</span>${n[k]}</li>`;
}).join("");

const alt = {
  "ui-team.webp": `The mur ui page listing five agents on three laptops: Alice's own, Carol's and Bob's. Each has a ghost, a name, its branch, and what it's doing, such as ${n.cookies}, moving sessions to signed cookies.`,
  "ui-talk.mp4": `A new message arrives in group:ci from ${n.ci}: CI cache is fixed on main. Alice opens it, and two replies arrive: ${n.admin} on Bob's laptop rebased and went green, and ${n.cookies} takes the flaky checkout test.`,
  "ui-recent.mp4": `The Recent page. New entries arrive at the top: ${n.cookies}'s commit on feat/cookie-sessions, ${n.ci} now watching main's first cached build, ${n.docs} now writing the /api/basket examples, and a message from ${n.admin}: requireAdmin is in.`,
  "ui-you.mp4": `Alice clicks Message beside her agent ${n.cookies} and types: Thanks. Open the PR once CI is green. The page shows Waiting for ${n.cookies}, then its reply: PR is open. CI went green in 3 minutes. feat/cookie-sessions is up for review.`,
};

const index = path.join(site, "index.html");
let html = fs.readFileSync(index, "utf8");
html = html.replace(/(<ul class="ghosts" aria-hidden="true">)[\s\S]*?(<\/ul>)/, `$1${row}$2`);
html = html.replace(/(<img class="on" src="\/ui-team\.webp"[^>]*? alt=")[^"]*(")/, `$1${alt["ui-team.webp"]}$2`);
for (const clip of ["ui-talk.mp4", "ui-recent.mp4", "ui-you.mp4"]) {
  html = html.replace(new RegExp(`(aria-label=")[^"]*("><source src="/${clip.replace(".", "\\.")}")`), `$1${alt[clip]}$2`);
}
// Each moment carries its theme, which the window frame around it takes.
const themes = fs.existsSync(path.join(out, "themes.json")) ? JSON.parse(fs.readFileSync(path.join(out, "themes.json"), "utf8")) : {};
const theme = (moment) => themes[moment] || "night";
html = html.replace(/<img class="on"( data-theme="[a-z]+")? src="\/ui-team\.webp"/, `<img class="on" data-theme="${theme("team")}" src="/ui-team.webp"`);
for (const [moment, file] of [["talk", "ui-talk"], ["recent", "ui-recent"], ["you", "ui-you"]]) {
  const video = new RegExp(`<video( data-theme="[a-z]+")? ([^>]*><source src="/${file}\\.mp4")`);
  html = html.replace(video, `<video data-theme="${theme(moment)}" $2`);
}
html = html.replace(/<div class="see-win"( data-theme="[a-z]+")?>/, `<div class="see-win" data-theme="${theme("team")}">`);
fs.writeFileSync(index, html);
console.log("applied", out, n);
