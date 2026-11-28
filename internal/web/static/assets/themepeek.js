// A small window that opens from a theme button in Settings and shows Murmur in that theme (#1131).
//
// The window is one iframe, kept for the page's life, whose document is built here from constants:
// <html data-theme="..."> and a link to the page's own style.css, so the miniature is styled by the
// same rules as the page, themes' fonts and media queries included, and nothing is copied that could
// go stale. Its markup uses the page's classes over a made-up conversation, and nothing from the
// person's own data. The frame has a desktop-sized viewport, scaled down with a CSS transform, so
// the desktop layout applies. It runs no script (sandbox without allow-scripts), takes no pointer
// or focus, and is hidden from assistive tech. Showing another theme changes only its data-theme.
//
// Like the tip (tips.js), the window lives outside #root, which every render rebuilds. A mouse that
// rests on a button shows it after a short wait; keyboard focus shows it at once; moving along the
// row swaps what it shows without closing it. A touch chooses on tap and shows no window. The
// preview never touches the page's own theme.

import { h, root } from "./dom.js";
import { icon } from "./icons.js";

export { refreshPeek };

const WIDTH = 416; // the window's size on the page; its frame is 1280 x 800, scaled by 0.325
const HEIGHT = 260;
const GAP = 10;
const EDGE = 8;
const WAIT_MS = 180; // a mouse resting on a button, before the window opens
const READY_MS = 4000; // how long a frame gets to load before this open gives up

const ic = (name) => icon(name).outerHTML;
const face = (ghost, accessory = "", dev = "dev-c6") =>
  `<span class="avatar dev-fill ${dev} avatar-ghost" aria-hidden="true"><img src="/assets/ghosts/${ghost}.svg" alt="">${accessory && `<img src="/assets/ghosts/${accessory}.svg" alt="">`}</span>`;
const pair = (a, b) => `<span class="avatar-pair">${a}${b}</span>`;
const row = (name, doing, pres, ghost, accessory, current) =>
  `<li class="side-li"><button class="side-session"${current ? ' aria-current="page"' : ""} tabindex="-1"><span class="pres-wrap">${face(ghost, accessory)}<span class="pres ${pres}"></span></span>` +
  `<span class="side-session-text"><span class="name-line"><span class="side-session-name truncate">${name}</span></span><span class="side-session-doing truncate">${doing}</span></span></button></li>`;
const chat = (title, preview, time, a, b, current) =>
  `<button class="chat-row"${current ? ' aria-current="true"' : ""} tabindex="-1">${pair(a, b)}<span class="chat-row-text"><span class="chat-row-line"><span class="chat-row-title truncate">${title}</span><span class="chat-row-time">${time}</span></span>` +
  `<span class="chat-row-line"><span class="chat-row-preview truncate">${preview}</span></span></span></button>`;
const theirs = (ghost, accessory, from, via, time, subject, body, first = true) =>
  `<article class="chat-msg chat-msg-face${first ? " chat-msg-first" : ""}">${first ? face(ghost, accessory) : '<span class="avatar-gap"></span>'}<div class="chat-msg-main">` +
  (first ? `<div class="chat-msg-head"><span class="chat-msg-from truncate">${from}</span><span class="chat-msg-via truncate">${via}</span><span class="chat-msg-time">${time}</span></div>` : "") +
  (subject ? `<div class="chat-msg-subject">${subject}</div>` : "") +
  `<div class="chat-msg-body rich"><p>${body}</p></div></div></article>`;
const mine = (body, first = true) => `<article class="chat-msg chat-msg-own${first ? " chat-msg-first" : ""}"><div class="chat-bubble rich"><p>${body}</p></div></article>`;

const otter = face("ghost-murmur", "", "dev-c6");
const ibis = face("ghost-psst", "acc-tophat", "dev-c1");
const finch = face("ghost-jabber", "acc-flower", "dev-c4");

// The page's markup in miniature: its sidebar, a conversation list and an open conversation, with a
// made-up conversation. Everything here is a constant (nothing from a message or a person), and
// nothing in it can take focus (every button has tabindex -1, the frame is inert).
const SAMPLE =
  `<div class="app"><aside class="sidebar" data-app-sidebar="" id="sidebar"><div class="sidebar-header"><img class="brand-mark" src="/assets/lockup-white.svg" alt="">` +
  `<button class="repo-btn" tabindex="-1"><span class="dot ok"></span><span class="repo-name truncate">huddle</span>${ic("chevronDown")}</button><button class="icon-btn" tabindex="-1">${ic("panel")}</button></div>` +
  `<div class="sidebar-content"><nav class="sidebar-group g-top"><button class="menu-button" tabindex="-1">${ic("users")}<span class="label">Sessions</span><span class="menu-count">6</span></button>` +
  `<button class="menu-button" aria-current="page" tabindex="-1">${ic("message")}<span class="label">Conversations</span><span class="menu-count">4</span></button>` +
  `<button class="menu-button" tabindex="-1">${ic("clock")}<span class="label">Recent</span></button></nav>` +
  `<div class="sidebar-group dev-group"><button class="device-link" tabindex="-1">${ic("chevronRight")}<span class="label"><span class="dev-swatch dev-c6"></span><span class="dev-name truncate">This device</span></span><span class="dev-you">you</span><span class="menu-count">3</span></button>` +
  `<ul class="sidebar-menu side-sessions">${row("quiet-otter", "Adding empty states", "pres-on", "ghost-murmur", "", true)}${row("calm-finch", "Reviewing the API", "pres-idle", "ghost-jabber", "acc-flower")}${row("brave-heron", "Fixing the mobile nav", "pres-on", "ghost-psst", "acc-tophat")}</ul></div></div>` +
  `<div class="sidebar-foot"><div class="foot-account"><button class="account-chip" tabindex="-1"><span class="avatar dev-fill dev-c3 avatar-person">S</span><span class="account-name truncate">sam</span></button><button class="icon-btn" tabindex="-1">${ic("settings")}</button></div></div></aside>` +
  `<main class="main"><div class="content content-chat"><div class="page chat-page"><div class="chat chat-open"><nav class="chat-list g-list"><div class="g-head"><div class="g-head-row"><div class="g-head-text"><h2>Conversations</h2><p class="g-head-doing">4 conversations</p></div>` +
  `<div class="g-head-actions"><button class="icon-btn" tabindex="-1">${ic("users")}</button><button class="icon-btn" tabindex="-1">${ic("compose")}</button></div></div></div>` +
  `<label class="field g-search">${ic("search")}<input type="search" placeholder="Search conversations" tabindex="-1" disabled></label>` +
  `<div class="segmented g-kinds" role="tablist"><button role="tab" aria-selected="true" tabindex="-1">All<span class="g-tab-n">4</span></button><button role="tab" aria-selected="false" tabindex="-1">Direct<span class="g-tab-n">3</span></button><button role="tab" aria-selected="false" tabindex="-1">Group<span class="g-tab-n">1</span></button></div>` +
  `${chat("quiet-otter", "quiet-otter: Pushed, CI is running", "now", otter, finch, true)}${chat("calm-finch &amp; brave-heron", "calm-finch: API review is done", "6m ago", finch, ibis)}` +
  `${chat("group:frontend", "brave-heron: Mobile nav is fixed", "21m ago", ibis, otter)}${chat("sam &amp; calm-finch", "calm-finch: Re: Rate limits", "1h ago", finch, ibis)}</nav>` +
  `<section class="chat-pane"><header class="chat-head"><button class="chat-back" tabindex="-1">${ic("arrowLeft")}</button>${pair(otter, finch)}<div class="chat-head-text"><h2 class="chat-title truncate">quiet-otter</h2><span class="chat-about truncate">Active now</span></div></header>` +
  `<div class="chat-thread"><div class="chat-day"><span>Today</span></div>` +
  `${theirs("ghost-murmur", "", "quiet-otter", "claude-code", "10:42 AM", "Empty states", "Added them to the sessions list. Could you read the copy?")}${mine("Looks good. Ship it.")}` +
  `${theirs("ghost-murmur", "", "quiet-otter", "claude-code", "10:51 AM", "", "Pushed, and CI is running. I'll tell you when it passes.")}</div>` +
  `<div class="pane-foot"><div class="composer-wrap"><div class="composer"><textarea class="composer-input" rows="1" placeholder="Message quiet-otter" tabindex="-1" readonly></textarea>` +
  `<div class="composer-bar"><button class="composer-attach" tabindex="-1">${ic("paperclip")}</button><button class="composer-chip" tabindex="-1"><span class="status-dot pres-on"></span><span class="truncate">quiet-otter</span>${ic("chevronDown")}</button>` +
  `<span class="composer-hint"><kbd>Enter</kbd> to send</span><button class="composer-send" tabindex="-1" disabled>${ic("arrowUp")}</button></div></div></div></div></section></div></div></div></main></div>`;

const srcdoc = (theme) =>
  `<!doctype html><html lang="en" data-theme="${theme}"><head><meta charset="utf-8"><link rel="stylesheet" href="/assets/style.css"></head><body>${SAMPLE}</body></html>`;

const caption = h("p", { class: "peek-caption" });
const screen = h("div", { class: "peek-screen" });
const peek = h("div", { class: "peek", "aria-hidden": "true", inert: true }, screen, caption);
document.body.append(peek);

let frame = null; // the iframe, made on the first open
let loading = null; // the promise of its first load, while it is in flight
let frameTheme = ""; // the theme its document shows
let wanted = null; // the button the window is for, or is about to be
let shownFor = ""; // the theme the window shows, while it shows
let timer = 0;
let closeTimer = 0;
let epoch = 0; // bumps on each open and close, so a slow load can tell it was overtaken
let renderedAt = 0;
let by = ""; // what opened it: "hover" or "focus"

const NARROW = matchMedia("(max-width: 456px)");
const REDUCED = matchMedia("(prefers-reduced-motion: reduce)");

// ready makes the frame and resolves to its document once the stylesheet has loaded, or null if it
// can't be had (a blocked frame, a stylesheet that didn't load): then there is no window.
function ready(theme) {
  if (frame && !loading) return Promise.resolve(frame.contentDocument);
  if (loading) return loading;
  frame = document.createElement("iframe");
  frame.className = "peek-frame";
  frame.setAttribute("sandbox", "allow-same-origin"); // no script; same origin so style.css and the fonts load
  frame.setAttribute("tabindex", "-1");
  frame.setAttribute("aria-hidden", "true");
  frame.setAttribute("title", "");
  frame.inert = true;
  frameTheme = theme;
  const mine = frame;
  loading = new Promise((resolve) => {
    const fail = () => {
      mine.remove();
      if (frame === mine) frame = null;
      loading = null;
      resolve(null);
    };
    const t = setTimeout(fail, READY_MS);
    mine.addEventListener("load", () => {
      clearTimeout(t);
      let ok = false;
      try {
        const sheet = mine.contentDocument.styleSheets[0];
        ok = !!sheet && sheet.cssRules.length > 0;
      } catch {}
      if (!ok) return fail();
      loading = null;
      resolve(mine.contentDocument);
    });
    mine.srcdoc = srcdoc(theme);
    screen.append(mine);
  });
  return loading;
}

// themeIn puts the frame on a theme, and waits for the fonts that theme brings, so the window
// doesn't show a font that is about to change.
async function themeIn(doc, theme) {
  if (frameTheme !== theme) {
    doc.documentElement.dataset.theme = theme;
    frameTheme = theme;
  }
  void doc.body.offsetHeight; // style the page, so its fonts are asked for
  await Promise.race([doc.fonts.ready, new Promise((r) => setTimeout(r, 1000))]);
}

function place() {
  if (!wanted?.isConnected) return close();
  const r = wanted.getBoundingClientRect();
  const w = Math.min(WIDTH, innerWidth - 2 * EDGE);
  const ht = peek.offsetHeight || HEIGHT + 40;
  const below = innerHeight - r.bottom - GAP - EDGE;
  const above = r.top - GAP - EDGE;
  const down = below >= ht || below >= above;
  const x = Math.max(EDGE, Math.min(r.left + r.width / 2 - w / 2, innerWidth - w - EDGE));
  const y = down ? r.bottom + GAP : r.top - GAP - ht;
  peek.style.left = x + "px";
  peek.style.top = Math.max(EDGE, Math.min(y, innerHeight - ht - EDGE)) + "px";
  peek.style.setProperty("--peek-arrow", Math.max(16, Math.min(r.left + r.width / 2 - x, w - 16)) + "px");
  peek.dataset.side = down ? "below" : "above";
}

async function show(el, how) {
  by = how;
  const id = el.dataset.peek;
  const mark = ++epoch;
  wanted = el;
  const doc = await ready(id);
  if (!doc || mark !== epoch) return;
  await themeIn(doc, id);
  if (mark !== epoch || !wanted?.isConnected) return;
  caption.replaceChildren(h("strong", null, el.textContent.trim()), " " + (el.getAttribute("aria-description") || ""));
  const was = shownFor;
  shownFor = id;
  place();
  if (!was) {
    // Opening: nothing animates under reduced motion.
    peek.classList.toggle("calm", REDUCED.matches);
  }
  peek.classList.add("on");
}

function close() {
  clearTimeout(timer);
  clearTimeout(closeTimer);
  epoch++;
  wanted = null;
  shownFor = "";
  peek.classList.remove("on");
}

// open waits a moment when nothing shows (a mouse sweeping across the row shows nothing until it
// rests), and swaps at once when something does.
function open(el, wait) {
  clearTimeout(timer);
  clearTimeout(closeTimer);
  if (NARROW.matches) return;
  if (el === wanted && shownFor === el.dataset.peek) return place();
  if (shownFor || !wait) return show(el, wait ? "hover" : "focus");
  wanted = el;
  const mark = ++epoch;
  timer = setTimeout(() => mark === epoch && show(el, "hover"), WAIT_MS);
}

const target = (node) => node?.closest?.("[data-peek]") || null;

document.addEventListener("pointerover", (e) => {
  if (e.pointerType === "touch") return;
  const el = target(e.target);
  if (el) open(el, true);
  else if (wanted && by === "hover") close(); // a render under a still mouse brings a pointerover too; it mustn't close what focus opened
});
document.documentElement.addEventListener("pointerleave", close);
addEventListener("blur", close);
document.addEventListener("focusin", (e) => {
  const el = target(e.target);
  if (el && e.target.matches(":focus-visible")) open(el, false);
});
// Focus moves from one button to the next through a blur: closing waits a tick for the focusin.
document.addEventListener("focusout", () => {
  if (by !== "focus") return;
  clearTimeout(closeTimer);
  closeTimer = setTimeout(close, 50);
});
document.addEventListener("pointerdown", (e) => e.pointerType === "touch" && close(), true);
document.addEventListener("keydown", (e) => e.key === "Escape" && wanted && close());
// A render puts scroll positions back, which fires a scroll; the window outlives that.
document.addEventListener("scroll", () => (Date.now() - renderedAt > 250 ? close() : wanted && place()), { capture: true, passive: true });
addEventListener("resize", () => wanted && place());

// refreshPeek runs after each render, which rebuilds the buttons: the window moves to the button
// with the same key, or goes if the page has left Settings.
function refreshPeek() {
  renderedAt = Date.now();
  if (!wanted) return;
  const key = wanted.dataset.key;
  const el = wanted.isConnected ? wanted : key ? root.querySelector(`[data-key="${CSS.escape(key)}"]`) : null;
  if (!el?.dataset.peek) return close();
  wanted = el;
  if (shownFor) place();
}
