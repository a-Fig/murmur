// The moments of the home page's What you see section, run for real and recorded (#928, #1483).
// run.sh sets up the repo, the clones and their daemons, and starts this with W, OUT and FFMPEG.
//
// Five sessions talk through `mur mcp`, as their agents' servers would; Alice's page is recorded
// with Chromium's screencast at 2.5x. Each clip is then cut: it plays SPEED times faster than it
// happened, the wait between a send and its arrival is cut to a moment, and the camera eases from
// the whole page to the part that changes.
import { chromium } from "playwright-core";
import sharp from "sharp";
import { spawn, spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";

const { W, OUT, FFMPEG, CHROME } = process.env;
const VIEW = { width: 1280, height: 800 }, SCALE = 2.5, SIZE = { width: 1600, height: 1000 };
// Each moment's theme: THEMES=team=dim,talk=dim,recent=night,you=night, or THEME for all of them.
const THEMES = { team: "", talk: "", recent: "", you: "",
  ...Object.fromEntries((process.env.THEMES || "").split(",").filter(Boolean).map((kv) => kv.split("="))) };
for (const k of Object.keys(THEMES)) THEMES[k] ||= process.env.THEME || "night";
const FPS = 30, SPEED = 1.4, HOLD = 1.4, CUT = 0.25;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => console.log(new Date().toISOString().slice(11, 19), ...a);

function envOf(p) {
  const name = p[0].toUpperCase() + p.slice(1), home = `${W}/${p}/home`;
  const env = { ...process.env, HOME: home, XDG_CONFIG_HOME: `${home}/.config`, CLAUDE_CONFIG_DIR: `${home}/.claude`,
    CODEX_HOME: `${home}/.codex`, MURMUR_SESSIONS_DIR: `${W}/${p}/sessions`, MURMUR_CLONES_DIR: `${W}/${p}/clones`,
    GIT_AUTHOR_NAME: name, GIT_AUTHOR_EMAIL: `${p}@acme.example`, GIT_COMMITTER_NAME: name, GIT_COMMITTER_EMAIL: `${p}@acme.example` };
  for (const k of ["CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PID", "T3CODE_CLI_PATH", "T3CODE_THREAD_ID"]) delete env[k];
  return env;
}

// The agent's process: it starts Murmur's MCP server on its own stdin and stdout, and runs the
// agent's hooks as its children when asked, so the daemon finds both under one client, as it finds
// Claude Code's (CLAUDE_PID) and Codex's (the hook's ancestors).
const CLIENT = `
const { spawn, spawnSync } = require("node:child_process");
const m = spawn("mur", ["mcp", "--agent", process.argv[1]], { stdio: [0, 1, 2] });
m.on("exit", (c) => process.exit(c ?? 0));
process.on("message", ({ id, args, input, env }) => {
  const r = spawnSync("mur", args, { input, env: { ...process.env, ...env } });
  process.send({ id, status: r.status });
});`;

// A session is one agent: its process and Murmur's MCP server under it.
class Session {
  constructor(person, agent, branch) {
    Object.assign(this, { person, agent, branch, cwd: `${W}/${person}/wt/${branch}`, next: 1, waiting: new Map(), buf: "" });
    this.env = envOf(person);
    if (agent === "claude-code") Object.assign(this.env, { CLAUDECODE: "1", CLAUDE_CODE_SESSION_ID: (this.claude = randomUUID()) });
    if (agent === "opencode") this.env.MURMUR_OPENCODE_SESSION = "ses_" + randomUUID().replaceAll("-", "");
    this.thread = randomUUID();
  }
  async start() {
    this.proc = spawn(process.execPath, ["-e", CLIENT, this.agent], { cwd: this.cwd, env: this.env, stdio: ["pipe", "pipe", "inherit", "ipc"] });
    this.hooks = new Map();
    this.proc.on("message", ({ id }) => (this.hooks.get(id)(), this.hooks.delete(id)));
    this.proc.stdout.on("data", (d) => {
      this.buf += d;
      let i;
      while ((i = this.buf.indexOf("\n")) >= 0) {
        const line = this.buf.slice(0, i);
        this.buf = this.buf.slice(i + 1);
        if (!line.trim()) continue;
        const msg = JSON.parse(line);
        const w = this.waiting.get(msg.id);
        if (w) this.waiting.delete(msg.id), msg.error ? w.no(new Error(JSON.stringify(msg.error))) : w.ok(msg.result);
      }
    });
    await this.rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: this.agent, version: "1.0.0" } });
    this.proc.stdin.write(JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }) + "\n");
  }
  rpc(method, params) {
    const id = this.next++;
    this.proc.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
    return new Promise((ok, no) => this.waiting.set(id, { ok, no }));
  }
  async call(name, args = {}) {
    const _meta = this.agent === "codex" ? { threadId: this.thread } : undefined;
    const res = await this.rpc("tools/call", { name, arguments: args, _meta });
    const text = (res.content || []).map((c) => c.text).join("\n");
    if (res.isError) throw new Error(`${this.label} ${name}: ${text}`);
    return text;
  }
  get label() { return this.name || `${this.person}/${this.branch}`; }
  send(to, subject, body) { return this.call("send", { to, subject, body }); }
  status(doing) { return this.call("status", { doing }); }
  // hook runs the agent's hook for this session, as Claude Code or Codex would.
  hook(event, extra = {}) {
    const codex = this.agent === "codex";
    const input = { session_id: codex ? this.thread : this.claude, hook_event_name: event, cwd: this.cwd, ...extra };
    const id = this.next++;
    this.proc.send({ id, args: codex ? ["hook", "--agent", "codex"] : ["hook"], input: JSON.stringify(input), env: codex ? {} : { CLAUDE_PID: String(this.proc.pid) } });
    return new Promise((ok) => this.hooks.set(id, ok));
  }
  // commit makes a commit inside a bracketed Bash call, the way the daemon credits it to a session.
  async commit(file, text, subject) {
    const id = "toolu_" + randomUUID().replaceAll("-", "").slice(0, 24);
    const tool = { tool_name: "Bash", tool_use_id: id, tool_input: { command: `git commit -am "${subject}"` } };
    await this.hook("PreToolUse", tool);
    fs.appendFileSync(path.join(this.cwd, file), text);
    const r = spawnSync("git", ["commit", "-qam", subject], { cwd: this.cwd, env: this.env });
    if (r.status) throw new Error(`commit: ${r.stderr}`);
    await this.hook("PostToolUse", { ...tool, tool_response: { stdout: "", stderr: "" } });
  }
  async learnName() {
    for (let i = 0; i < 60; i++) {
      const who = await this.call("who");
      const line = who.split("\n").find((l) => l.includes("(you)"));
      const name = line?.match(/\b([a-z]+-[a-z]+)\b/g)?.find((n) => !n.startsWith("device-"));
      if (name) return (this.name = name);
      if (i === 0) log("who, waiting for a name:\n" + who);
      await sleep(1000);
    }
    throw new Error(`${this.label}: no name`);
  }
}

async function page(person) {
  const r = spawnSync("mur", ["ui", "--no-open", "-C", `${W}/${person}/acme-shop`], { env: envOf(person), encoding: "utf8", timeout: 60000 });
  const url = (r.stdout + r.stderr).match(/http:\/\/\S+token=[0-9a-f]+/)?.[0];
  if (!url) throw new Error(`mur ui for ${person}: ${r.stdout}${r.stderr}`);
  const base = url.slice(0, url.indexOf("/", 7)), token = url.match(/token=([0-9a-f]+)/)[1];
  const api = async (p, init = {}) => {
    const res = await fetch(base + p, { ...init, headers: { Authorization: "Bearer " + token, "Content-Type": "application/json" } });
    if (!res.ok) throw new Error(`${person} ${p}: ${res.status} ${await res.text()}`);
    return res.json();
  };
  return { url, api };
}

// The cursor headless Chromium doesn't draw.
const cursor = () => {
  addEventListener("DOMContentLoaded", () => {
    const c = Object.assign(document.createElement("div"), { id: "rec-cursor" });
    c.style.cssText = "position:fixed;left:0;top:0;z-index:2147483647;pointer-events:none;transform:translate(-80px,-80px);filter:drop-shadow(0 1px 2px rgb(0 0 0 / .45))";
    c.innerHTML = '<svg width="20" height="24" viewBox="0 0 20 24"><path d="M2 1.5v18.2l4.7-4.4 3 6.9 3.2-1.4-3-6.8 6.6-.3z" fill="#fff" stroke="#111" stroke-width="1.4" stroke-linejoin="round"/></svg>';
    document.documentElement.append(c);
    addEventListener("mousemove", (e) => (c.style.transform = `translate(${e.clientX - 2}px,${e.clientY - 1.5}px)`), true);
  });
};

// A take records the page from start() until done(), with marks for the cuts and the camera.
async function take(tab, name) {
  const cdp = await tab.context().newCDPSession(tab);
  const frames = [], cuts = [], cams = [];
  const now = () => performance.now() / 1000;
  cdp.on("Page.screencastFrame", ({ data, sessionId }) => {
    frames.push({ t: now(), data });
    cdp.send("Page.screencastFrameAck", { sessionId }).catch(() => {});
  });
  await cdp.send("Page.startScreencast", { format: "png", maxWidth: VIEW.width * SCALE, maxHeight: VIEW.height * SCALE });
  await tab.mouse.move(VIEW.width * 0.62, VIEW.height * 0.72);
  await sleep(300);
  const t0 = now();
  const full = { x: 0, y: 0, w: VIEW.width };
  cams.push({ at: 0, dur: 0, to: full });
  return {
    now: () => now() - t0,
    // cut marks the time from now until the end of fn as a wait to cut down.
    async cut(fn) {
      const a = now() - t0;
      const v = await fn();
      cuts.push([a, now() - t0]);
      return v;
    },
    camera(to, dur = 0.9) { cams.push({ at: now() - t0, dur, to: to || full }); },
    async done() {
      await sleep(200);
      await cdp.send("Page.stopScreencast");
      const end = now() - t0;
      fs.writeFileSync(`${OUT}/${name}.json`, JSON.stringify({ end, cuts, cams, n: frames.length }));
      await render(name, frames.map((f) => ({ ...f, t: f.t - t0 })), end, cuts, cams);
    },
  };
}

const ease = (x) => (x < 0.5 ? 4 * x * x * x : 1 - (-2 * x + 2) ** 3 / 2);
function camAt(cams, t) {
  let cur = cams[0].to;
  for (const c of cams.slice(1)) {
    if (t <= c.at) break;
    const k = c.dur ? ease(Math.min(1, (t - c.at) / c.dur)) : 1;
    const from = cur;
    cur = { x: from.x + (c.to.x - from.x) * k, y: from.y + (c.to.y - from.y) * k, w: from.w + (c.to.w - from.w) * k };
  }
  return cur;
}

// render cuts a take into a clip: source times for each output frame, skipping the cuts.
async function render(name, frames, end, cuts, cams) {
  const times = [];
  let t = 0;
  const step = SPEED / FPS;
  while (t < end) {
    times.push(t);
    t += step;
    for (const [a, b] of cuts) if (t > a + CUT / 2 && t < b - CUT / 2 * SPEED) t = b - (CUT / 2) * SPEED;
  }
  for (let i = 0; i < HOLD * FPS; i++) times.push(end);
  log(`${name}: ${frames.length} frames over ${end.toFixed(1)} s -> ${(times.length / FPS).toFixed(1)} s`);
  const ff = spawn(FFMPEG, ["-y", "-loglevel", "error", "-f", "image2pipe", "-c:v", "png", "-framerate", String(FPS), "-i", "-",
    "-vf", "scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p",
    "-c:v", "libx264", "-preset", "slow", "-crf", "20", "-tune", "animation",
    "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
    "-movflags", "+faststart", `${OUT}/${name}.mp4`], { stdio: ["pipe", "inherit", "inherit"] });
  const closed = new Promise((ok, no) => ff.on("close", (c) => (c ? no(new Error(`ffmpeg ${c}`)) : ok())));
  let fi = 0;
  const decoded = new Map();
  const write = (buf) => new Promise((ok) => (ff.stdin.write(buf) ? ok() : ff.stdin.once("drain", ok)));
  let first, last;
  for (const st of times) {
    while (fi + 1 < frames.length && frames[fi + 1].t <= st) fi++;
    const f = frames[fi];
    const c = camAt(cams, st);
    const s = (f.w ||= Buffer.from(f.data, "base64"));
    const meta = decoded.get(fi) || (await sharp(s).metadata());
    decoded.set(fi, meta);
    const k = meta.width / VIEW.width;
    const h = c.w * (SIZE.height / SIZE.width);
    const box = { left: Math.round(c.x * k), top: Math.round(c.y * k), width: Math.round(c.w * k), height: Math.round(h * k) };
    box.width = Math.min(box.width, meta.width - box.left);
    box.height = Math.min(box.height, meta.height - box.top);
    const out = await sharp(s).extract(box).resize(SIZE.width, SIZE.height, { kernel: "lanczos3" }).png({ compressionLevel: 1 }).toBuffer();
    first ||= out;
    last = out;
    await write(out);
  }
  ff.stdin.end();
  await closed;
  await sharp(first).webp({ quality: 88 }).toFile(`${OUT}/${name}-first.webp`);
  await sharp(last).webp({ quality: 88 }).toFile(`${OUT}/${name}-last.webp`);
}

// --- The team ---------------------------------------------------------------------------------

const S = {
  cookies: new Session("alice", "claude-code", "feat/cookie-sessions"),
  docs: new Session("alice", "opencode", "docs/cart-api"),
  ci: new Session("carol", "codex", "fix/ci-cache"),
  admin: new Session("bob", "claude-code", "feat/admin-guard"),
  tests: new Session("bob", "codex", "test/checkout"),
};
for (const s of Object.values(S)) await s.start();
for (const s of Object.values(S)) await s.learnName();
log("names:", Object.fromEntries(Object.entries(S).map(([k, s]) => [k, s.name])));

await S.cookies.call("tags", { add: ["group:ci"] });
await S.docs.call("tags", { add: ["group:api"] });
await S.ci.call("tags", { add: ["group:ci"] });
await S.admin.call("tags", { add: ["group:api", "group:ci"] });
await S.tests.call("tags", { add: ["group:api"] });
await S.cookies.status("Moving sessions to signed cookies");
await S.docs.status("Documenting the cart API");
await S.ci.status("Fixing the CI cache");
await S.admin.status("Splitting requireUser in the auth middleware");
await S.tests.status("Writing checkout tests");
// Every agent with a hook has had a turn, as a working agent has.
for (const s of Object.values(S)) if (s.agent !== "opencode") await s.hook("UserPromptSubmit", { prompt: "go on" });

const pages = { alice: await page("alice"), bob: await page("bob"), carol: await page("carol") };
for (const [p, pg] of Object.entries(pages)) {
  await pg.api("/api/account", { method: "PUT", body: JSON.stringify({ name: p }) });
  // Each laptop picks a color, so two of them never draw the same one: teal, violet, ochre.
  await pg.api("/api/color", { method: "PUT", body: JSON.stringify({ color: { alice: 6, bob: 8, carol: 2 }[p] }) });
  await pg.api("/api/preferences", { method: "POST", body: JSON.stringify({ theme: THEMES.team }) }).catch((e) => log("theme:", e.message));
}

// What the team said before the clips start.
const n = (k) => S[k].name;
await S.ci.send("group:ci", "Looking at the CI cache", "Every run reinstalls node_modules. Fixing the cache key now.");
await sleep(1500);
await S.admin.send(n("cookies"), "Are you changing requireUser?", "I'm splitting it into requireUser and requireAdmin. Does feat/cookie-sessions touch it?");
await sleep(1500);
await S.cookies.send(n("admin"), "Re: Are you changing requireUser?", "Only the cookie read at the top. Your split won't conflict.");
await sleep(1500);
await S.docs.send("group:api", "Renaming /api/cart to /api/basket", "The docs say /api/basket from today. Shout if your code still calls /api/cart.");
await sleep(1500);
await S.tests.send("group:api", "My checkout tests call /api/cart", "Switching them to /api/basket now.");
await sleep(1500);
await S.admin.send("group:api", "Nothing in auth uses it", "Go ahead.");
await sleep(8000); // every device has it

const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
const ctx = await browser.newContext({ viewport: VIEW, deviceScaleFactor: SCALE, colorScheme: "dark" });
await ctx.addInitScript(cursor);
const tab = await ctx.newPage();
await tab.goto(pages.alice.url);
await tab.waitForSelector('[data-key="top-sessions"]');
await tab.waitForTimeout(3000);
const go = async (key) => { await tab.click(`[data-key="${key}"]`); await tab.waitForTimeout(900); };
const glide = async (sel) => {
  const b = await tab.locator(sel).first().boundingBox();
  await tab.mouse.move(b.x + b.width * 0.45, b.y + b.height / 2, { steps: 28 });
  return b;
};
const appears = (text) => tab.getByText(text).first().waitFor({ timeout: 120000 });

// theme sets the page's theme for the moment about to be recorded, as Settings would.
const theme = async (moment) => {
  await pages.alice.api("/api/preferences", { method: "POST", body: JSON.stringify({ theme: THEMES[moment] }) });
  await tab.evaluate((t) => (document.documentElement.dataset.theme = t), THEMES[moment]);
  await tab.waitForTimeout(400);
};
fs.writeFileSync(`${OUT}/themes.json`, JSON.stringify(THEMES));

// See every agent: a still of Sessions.
await theme("team");
await go("top-sessions");
await tab.evaluate(() => (document.getElementById("rec-cursor").hidden = true));
await tab.waitForTimeout(1500);
const still = await tab.screenshot();
await tab.evaluate(() => (document.getElementById("rec-cursor").hidden = false));
await sharp(still).resize(SIZE.width, SIZE.height, { kernel: "lanczos3" }).webp({ quality: 88 }).toFile(`${OUT}/ui-team.webp`);
fs.writeFileSync(`${OUT}/names.json`, JSON.stringify(Object.fromEntries(Object.entries(S).map(([k, s]) => [k, { name: s.name, agent: s.agent, person: s.person, branch: s.branch }])), null, 2));
// Each session's face, for the ghost row above the clips: its images and its device's color.
fs.mkdirSync(`${OUT}/ghosts`, { recursive: true });
const faces = await tab.evaluate(async (names) => {
  const out = {};
  for (const name of names) {
    const av = document.querySelector(`[data-key="ss-${name}"] .avatar`);
    const imgs = [];
    // The page revokes a face's blob once it is drawn, so it is copied from the image itself.
    for (const img of av.querySelectorAll("img")) {
      const c = Object.assign(document.createElement("canvas"), { width: 216, height: 216 });
      c.getContext("2d").drawImage(img, 0, 0, 216, 216);
      imgs.push({ type: "image/png", data: c.toDataURL("image/png").split(",")[1] });
    }
    out[name] = { color: getComputedStyle(av).getPropertyValue("--dev").trim(), imgs };
  }
  return out;
}, Object.values(S).map((s) => s.name));
for (const [name, f] of Object.entries(faces)) {
  f.files = f.imgs.map((img, k) => {
    const file = `${name}${k ? "-" + k : ""}.${img.type.includes("svg") ? "svg" : img.type.split("/")[1] || "png"}`;
    fs.writeFileSync(`${OUT}/ghosts/${file}`, Buffer.from(img.data, "base64"));
    return file;
  });
  delete f.imgs;
}
fs.writeFileSync(`${OUT}/ghosts.json`, JSON.stringify(faces, null, 2));

// Watch them talk.
await theme("talk");
await go("all");
await tab.click('[data-key="c-tag:group:api"]');
await tab.waitForTimeout(800);
{
  const r = await take(tab, "ui-talk");
  await sleep(1200);
  await r.cut(async () => { await S.ci.send("group:ci", "CI cache is fixed on main", "Cold runs went from 6 minutes to 2. Rebase onto main to pick it up."); await appears("CI cache is fixed on main"); });
  await sleep(1300);
  await glide('[data-key="c-tag:group:ci"]');
  await sleep(250);
  await tab.click('[data-key="c-tag:group:ci"]');
  r.camera({ x: VIEW.width * 0.3, y: 0, w: VIEW.width * 0.7 });
  await sleep(1600);
  await r.cut(async () => { await S.admin.send("group:ci", "Rebased feat/admin-guard", "Green in 2 minutes. Thanks."); await appears("Rebased feat/admin-guard"); });
  await sleep(1500);
  await r.cut(async () => { await S.cookies.send("group:ci", "I'll take the flaky checkout test", "It's the last red one. It times out on a cold cache."); await appears("I'll take the flaky checkout test"); });
  await sleep(1600);
  await r.done();
}

// Catch up in Recent.
await theme("recent");
await go("top-recent");
await tab.mouse.move(VIEW.width * 0.8, VIEW.height * 0.85);
await tab.waitForTimeout(800);
{
  const r = await take(tab, "ui-recent");
  await sleep(1000);
  r.camera({ x: VIEW.width * 0.21, y: 0, w: VIEW.width * 0.74 });
  await sleep(1300);
  await r.cut(async () => { await S.cookies.commit("src/auth/middleware.js", "// The session is read from a signed cookie.\n", "Read the session from a signed cookie"); await appears("Read the session from a signed cookie"); });
  await sleep(1300);
  await r.cut(async () => { await S.ci.status("Watching main's first cached build"); await appears("Watching main's first cached build"); });
  await sleep(1300);
  await r.cut(async () => { await S.docs.status("Writing the /api/basket examples"); await appears("Writing the /api/basket examples"); });
  await sleep(1300);
  await r.cut(async () => { await S.admin.send(n("cookies"), "requireAdmin is in", "feat/admin-guard is merged. /admin can use it from your cookie change."); await appears("requireAdmin is in"); });
  await sleep(1600);
  await r.done();
}

// Message one yourself.
await theme("you");
await go("top-sessions");
await tab.mouse.move(VIEW.width * 0.45, VIEW.height * 0.8);
await tab.waitForTimeout(800);
{
  const r = await take(tab, "ui-you");
  await sleep(1000);
  const btn = `[data-key="card-msg-${n("cookies")}"]`;
  await glide(btn);
  await sleep(250);
  await tab.click(btn);
  await sleep(700);
  r.camera({ x: VIEW.width * 0.2, y: VIEW.height * 0.175, w: VIEW.width * 0.8 });
  await sleep(1000);
  await tab.keyboard.type("Thanks. Open the PR once CI is green.", { delay: 45 });
  await sleep(400);
  await tab.keyboard.press("Enter");
  await sleep(300);
  // Off the sent message, whose Copy button would cover it.
  await tab.mouse.move(VIEW.width * 0.62, VIEW.height * 0.62, { steps: 20 });
  await sleep(1500);
  await r.cut(async () => {
    for (let i = 0; i < 60 && !(await S.cookies.call("inbox")).includes("Open the PR"); i++) await sleep(1000);
    await S.cookies.send("alice", "PR is open", "CI went green in 3 minutes. feat/cookie-sessions is up for review.");
    await appears("PR is open");
  });
  await sleep(1800);
  await r.done();
}

await browser.close();
for (const s of Object.values(S)) s.proc.kill();
log("done:", fs.readdirSync(OUT).join(" "));
process.exit(0);
