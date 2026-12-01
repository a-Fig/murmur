// Building elements and formatting what they show. h makes elements from tags, attributes and text
// only, so nothing from the bus can become markup.

export { h, when, orderedAt, ago, stamp, agoEl, tick, plural, root, held, committing };

// True for the Enter that only accepts an input method's suggestion (Japanese, Chinese, Korean...).
// WebKit, Safari and the desktop app's window among them, ends the composition before it sends that
// keydown, so isComposing is already false there; only keyCode 229 marks it.
const committing = (e) => e.isComposing || e.keyCode === 229;

// DOM.

function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) {
      el.addEventListener(k.slice(2), v);
      (el.listeners ||= []).push([k.slice(2), v]); // for graft, which moves them to the node kept
    } else el.setAttribute(k, v === true ? "" : String(v));
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false || kid === "") continue;
    // The focused node, if it outlasts renders (a composer), stays in the page; a mark takes its
    // place in the new tree, for graft.
    el.append(kid === held.el ? held.mark : kid instanceof Node ? kid : String(kid));
  }
  return el;
}

// Time.

function when(s) {
  if (!s) return null;
  const t = Date.parse(s);
  return Number.isNaN(t) || t < Date.UTC(2000, 0, 1) ? null : t;
}

// When a message goes in its conversation: its own time, but never later than it arrived (sortAt, set
// in sync.js), so a sender's fast clock can't put tomorrow's date among today's. Null when it has none.
function orderedAt(m) {
  const t = when(m.at);
  return t && Math.min(t, m.sortAt ?? Date.now());
}

function ago(t) {
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 45) return "now";
  if (s < 3600) return Math.max(1, Math.round(s / 60)) + "m ago";
  if (s < 86400) return Math.floor(s / 3600) + "h ago";
  return Math.floor(s / 86400) + "d ago";
}

function stamp(t) {
  return new Date(t).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    second: "2-digit",
  });
}

// An element whose text is a relative time, kept current by the ticker.
function agoEl(tag, cls, t, prefix = "") {
  return h(tag, { class: cls, "data-ago": t, "data-prefix": prefix, title: stamp(t) }, prefix + ago(t));
}

function tick() {
  for (const el of document.querySelectorAll("[data-ago]")) {
    el.textContent = el.dataset.prefix + ago(Number(el.dataset.ago));
  }
}

function plural(n, word) {
  return n + " " + word + (n === 1 ? "" : "s");
}

// Shell.

const root = document.getElementById("root");

const held = { el: null, mark: null }; // the focused element while a render builds around it
