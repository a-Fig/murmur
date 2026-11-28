// A small window that opens from a theme button in Settings and shows Murmur in that theme (#1131).
//
// The window is one iframe, kept for the page's life, whose document is built here from constants, with DOM calls:
// <html data-theme="..."> and a link to the page's own style.css, so the miniature is styled by the
// same rules as the page, themes' fonts and media queries included, and nothing is copied that could
// go stale. Its markup uses the page's classes over a made-up conversation, and nothing from the
// person's own data. The frame has a desktop-sized viewport, scaled down with a CSS transform, so
// the desktop layout applies. It runs no script (none is put in it; a sandbox attribute would stop WebKit
// from loading its stylesheet), takes no pointer or focus, and is hidden from assistive tech. Showing another theme changes only its data-theme.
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

const t = (tag, cls, ...kids) => h(tag, cls ? { class: cls } : null, ...kids);
const b = (cls, ...kids) => h("button", { class: cls, tabindex: "-1" }, ...kids);
const img = (name) => h("img", { src: "/assets/ghosts/" + name + ".svg", alt: "" });
const face = (ghost, accessory, dev = "dev-c6") => h("span", { class: "avatar dev-fill " + dev + " avatar-ghost", "aria-hidden": "true" }, img(ghost), accessory && img(accessory));
const pair = (a, c) => t("span", "avatar-pair", a, c);
const row = (name, doing, pres, ghost, accessory, current) =>
  t("li", "side-li", h("button", { class: "side-session", "aria-current": current ? "page" : null, tabindex: "-1" }, t("span", "pres-wrap", face(ghost, accessory), t("span", "pres " + pres)), t("span", "side-session-text", t("span", "name-line", t("span", "side-session-name truncate", name)), t("span", "side-session-doing truncate", doing))));
const chat = (title, preview, time, a, c, current) =>
  h("button", { class: "chat-row", "aria-current": current ? "true" : null, tabindex: "-1" }, pair(a, c), t("span", "chat-row-text", t("span", "chat-row-line", t("span", "chat-row-title truncate", title), t("span", "chat-row-time", time)), t("span", "chat-row-line", t("span", "chat-row-preview truncate", preview))));
const theirs = (ghost, accessory, time, subject, body, first = true) =>
  t("article", "chat-msg chat-msg-face" + (first ? " chat-msg-first" : ""), first ? face(ghost, accessory) : t("span", "avatar-gap"),
    t("div", "chat-msg-main", first && t("div", "chat-msg-head", t("span", "chat-msg-from truncate", "quiet-otter"), t("span", "chat-msg-via truncate", "claude-code"), t("span", "chat-msg-time", time)), subject && t("div", "chat-msg-subject", subject), t("div", "chat-msg-body rich", t("p", "", body))));
const mine = (body) => t("article", "chat-msg chat-msg-own chat-msg-first", t("div", "chat-bubble rich", t("p", "", body)));
const tab = (label, n, on) => h("button", { role: "tab", "aria-selected": on ? "true" : "false", tabindex: "-1" }, label, t("span", "g-tab-n", n));

// The page's markup in miniature: its sidebar, a conversation list and an open conversation, over a
// made-up conversation, built with the page's own h and icons. Everything is a constant (nothing from
// a message or a person), and nothing in it can take focus (every button has tabindex -1, and the
// frame is inert).
function sample() {
  const otter = face("ghost-murmur", "");
  const ibis = face("ghost-psst", "acc-tophat", "dev-c1");
  const finch = face("ghost-jabber", "acc-flower", "dev-c4");
  return t("div", "app",
    h("aside", { class: "sidebar", "data-app-sidebar": "", id: "sidebar" },
      t("div", "sidebar-header", h("img", { class: "brand-mark", src: "/assets/lockup-white.svg", alt: "" }), b("repo-btn", t("span", "dot ok"), t("span", "repo-name truncate", "huddle"), icon("chevronDown")), b("icon-btn", icon("panel"))),
      t("div", "sidebar-content",
        t("nav", "sidebar-group g-top", b("menu-button", icon("users"), t("span", "label", "Sessions"), t("span", "menu-count", "6")),
          h("button", { class: "menu-button", "aria-current": "page", tabindex: "-1" }, icon("message"), t("span", "label", "Conversations"), t("span", "menu-count", "4")),
          b("menu-button", icon("clock"), t("span", "label", "Recent"))),
        t("div", "sidebar-group dev-group", b("device-link", icon("chevronRight"), t("span", "label", t("span", "dev-swatch dev-c6"), t("span", "dev-name truncate", "This device")), t("span", "dev-you", "you"), t("span", "menu-count", "3")),
          t("ul", "sidebar-menu side-sessions", row("quiet-otter", "Adding empty states", "pres-on", "ghost-murmur", "", true), row("calm-finch", "Reviewing the API", "pres-idle", "ghost-jabber", "acc-flower"), row("brave-heron", "Fixing the mobile nav", "pres-on", "ghost-psst", "acc-tophat")))),
      t("div", "sidebar-foot", t("div", "foot-account", b("account-chip", t("span", "avatar dev-fill dev-c3 avatar-person", "S"), t("span", "account-name truncate", "sam")), b("icon-btn", icon("settings"))))),
    t("main", "main", t("div", "content content-chat", t("div", "page chat-page", t("div", "chat chat-open",
      t("nav", "chat-list g-list",
        t("div", "g-head", t("div", "g-head-row", t("div", "g-head-text", t("h2", "", "Conversations"), t("p", "g-head-doing", "4 conversations")), t("div", "g-head-actions", b("icon-btn", icon("users")), b("icon-btn", icon("compose"))))),
        t("label", "field g-search", icon("search"), h("input", { type: "search", placeholder: "Search conversations", tabindex: "-1", disabled: true })),
        h("div", { class: "segmented g-kinds", role: "tablist" }, tab("All", "4", true), tab("Direct", "3"), tab("Group", "1")),
        chat("quiet-otter", "quiet-otter: Pushed, CI is running", "now", otter, finch, true), chat("calm-finch & brave-heron", "calm-finch: API review is done", "6m ago", face("ghost-jabber", "acc-flower", "dev-c4"), ibis),
        chat("group:frontend", "brave-heron: Mobile nav is fixed", "21m ago", face("ghost-psst", "acc-tophat", "dev-c1"), face("ghost-murmur", "")), chat("sam & calm-finch", "calm-finch: Re: Rate limits", "1h ago", face("ghost-jabber", "acc-flower", "dev-c4"), face("ghost-psst", "acc-tophat", "dev-c1"))),
      t("section", "chat-pane",
        t("header", "chat-head", b("chat-back", icon("arrowLeft")), pair(face("ghost-murmur", ""), face("ghost-jabber", "acc-flower", "dev-c4")), t("div", "chat-head-text", t("h2", "chat-title truncate", "quiet-otter"), t("span", "chat-about truncate", "Active now"))),
        t("div", "chat-thread", t("div", "chat-day", t("span", "", "Today")),
          theirs("ghost-murmur", "", "10:42 AM", "Empty states", "Added them to the sessions list. Could you read the copy?"), mine("Looks good. Ship it."),
          theirs("ghost-murmur", "", "10:51 AM", "", "Pushed, and CI is running. I'll tell you when it passes.")),
        t("div", "pane-foot", t("div", "composer-wrap", t("div", "composer",
          h("textarea", { class: "composer-input", rows: "1", placeholder: "Message quiet-otter", tabindex: "-1", readonly: true }),
          t("div", "composer-bar", b("composer-attach", icon("paperclip")), b("composer-chip", t("span", "status-dot pres-on"), t("span", "truncate", "quiet-otter"), icon("chevronDown")), t("span", "composer-hint", h("kbd", null, "Enter"), " to send"), h("button", { class: "composer-send", tabindex: "-1", disabled: true }, icon("arrowUp"))))))))))));
}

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
// can't be had (a blocked frame, a stylesheet that didn't load): then there is no window. The frame
// starts as a blank document of the page's own origin, which inherits its content policy, and its
// document is filled with DOM calls: <html data-theme>, a link to style.css, and sample().
function ready(theme) {
  if (frame && !loading) return Promise.resolve(frame.contentDocument);
  if (loading) return loading;
  const mine = document.createElement("iframe");
  frame = mine;
  mine.className = "peek-frame";
  mine.setAttribute("tabindex", "-1");
  mine.setAttribute("aria-hidden", "true");
  mine.setAttribute("title", "");
  mine.inert = true;
  frameTheme = theme;
  loading = new Promise((resolve) => {
    let filled = false;
    let timer = 0;
    const fail = () => {
      clearTimeout(timer);
      mine.remove();
      if (frame === mine) frame = null;
      loading = null;
      resolve(null);
    };
    const fill = () => {
      const doc = mine.contentDocument;
      if (filled || !doc?.documentElement || doc.readyState === "uninitialized") return;
      filled = true;
      doc.documentElement.lang = "en";
      doc.documentElement.dataset.theme = theme;
      const link = doc.createElement("link");
      link.rel = "stylesheet";
      link.href = "/assets/style.css";
      link.addEventListener("error", fail);
      link.addEventListener("load", () => {
        clearTimeout(timer);
        let ok = false;
        try {
          ok = link.sheet?.cssRules.length > 0;
        } catch {}
        if (!ok) return fail();
        doc.body.append(sample());
        loading = null;
        resolve(doc);
      });
      doc.head.append(link);
    };
    timer = setTimeout(fail, READY_MS);
    mine.addEventListener("load", fill);
    screen.append(mine);
    fill(); // Chrome has the blank document at once; a browser that loads it later fires load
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
