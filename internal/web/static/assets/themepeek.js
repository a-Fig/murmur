// A tiny drawing of the page in a theme, opened from that theme's button in Settings (#1131).
//
// It is a few shapes (a sidebar with conversations, two messages, a composer), no text and no copy of
// the page. Its colors are the page's own variables: style.css's theme blocks also select .peek and
// .peek-side, so setting data-theme on the drawing gives it that theme's palette, with nothing
// copied that could go stale and nothing shared with the page's own theme. It never changes
// the page's theme, takes no pointer or focus, and is hidden from assistive tech.
//
// Like the tip (tips.js), it lives outside #root, which every render rebuilds. A mouse that rests
// on a button shows it after a short wait; keyboard focus shows it at once; moving along the row
// swaps the theme without closing it. A touch chooses on tap and shows nothing.

import { h, root } from "./dom.js";

export { refreshPeek };

const WIDTH = 150; // the drawing's size (style.css .peek)
const HEIGHT = 96;
const GAP = 6;
const EDGE = 8;
const WAIT_MS = 180; // a mouse resting on a button, before the drawing opens

const part = (cls, ...kids) => h("span", { class: cls }, ...kids);
const row = (on) => part("peek-row" + (on ? " on" : ""), part("peek-dot"), part("peek-bar"));
const agent = (...lines) => part("peek-msg", part("peek-dot"), part("peek-lines", ...lines.map(() => part("peek-bar"))));
const peek = h("div", { class: "peek", "aria-hidden": "true", inert: true },
  part("peek-side", row(true), row(), row(), row()),
  part("peek-main", agent(1, 2), part("peek-bubble", part("peek-bar")), agent(1), part("peek-composer", part("peek-bar"), part("peek-send"))),
);
document.body.append(peek);

let wanted = null; // the button the drawing is for, or is about to be
let shownFor = ""; // the theme it shows, while it shows
let clicked = ""; // the key of a button just clicked, which doesn't reopen until the mouse leaves it
let timer = 0;
let closeTimer = 0;
let renderedAt = 0;
let by = ""; // what opened it: "hover" or "focus"

// place sits it just below the row of buttons, or above if there is no room, centered on the button.
// The row's edge, not the button's, so a row that wraps never has a button under the drawing.
function place() {
  if (!wanted?.isConnected) return close();
  const b = wanted.getBoundingClientRect();
  const g = (wanted.parentElement || wanted).getBoundingClientRect();
  const down = innerHeight - g.bottom - GAP - EDGE >= HEIGHT || g.top < HEIGHT + GAP + EDGE;
  const x = Math.max(EDGE, Math.min(b.left + b.width / 2 - WIDTH / 2, innerWidth - WIDTH - EDGE));
  const y = down ? g.bottom + GAP : g.top - GAP - HEIGHT;
  peek.style.left = x + "px";
  peek.style.top = Math.max(EDGE, Math.min(y, innerHeight - HEIGHT - EDGE)) + "px";
  peek.dataset.side = down ? "below" : "above";
}

function show(el, how) {
  by = how;
  wanted = el;
  shownFor = el.dataset.peek;
  peek.dataset.theme = shownFor;
  place();
  peek.classList.add("on");
}

function close() {
  clearTimeout(timer);
  clearTimeout(closeTimer);
  wanted = null;
  shownFor = "";
  peek.classList.remove("on");
}

// open waits a moment when nothing shows (a mouse sweeping across the row shows nothing until it
// rests), and swaps at once when something does.
function open(el, wait) {
  clearTimeout(timer);
  clearTimeout(closeTimer);
  if (el === wanted && shownFor) return place();
  if (shownFor || !wait) return show(el, wait ? "hover" : "focus");
  wanted = el;
  timer = setTimeout(() => wanted === el && show(el, "hover"), WAIT_MS);
}

const target = (node) => node?.closest?.("[data-peek]") || null;

document.addEventListener("pointerover", (e) => {
  if (e.pointerType === "touch") return;
  const el = target(e.target);
  if (el) return el.dataset.key === clicked ? undefined : open(el, true);
  clicked = "";
  if (wanted && by === "hover") close(); // a render under a still mouse brings a pointerover too; it mustn't close what focus opened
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
document.addEventListener(
  "pointerdown",
  (e) => {
    clicked = target(e.target)?.dataset.key || "";
    close();
  },
  true,
);
document.addEventListener("keydown", (e) => e.key === "Escape" && wanted && close());
// A render puts scroll positions back, which fires a scroll; the drawing outlives that.
document.addEventListener("scroll", () => (Date.now() - renderedAt > 250 ? close() : wanted && place()), { capture: true, passive: true });
addEventListener("resize", () => wanted && place());

// refreshPeek runs after each render, which rebuilds the buttons: the drawing moves to the button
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
