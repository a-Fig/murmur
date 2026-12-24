// Letting the page go while nobody can see the desktop app's window (docs/design/desktop.md). The
// window asks; a page that holds nothing it would lose answers with where it is, and is gone. A
// page made in its place finds that in its address and carries on there.

import { root } from "./dom.js";
import { ui, unreadIds } from "./state.js";
import { inApp, settingsSaving, unsettled } from "./sync.js";
import { tagQueues } from "./tags.js";
import { readingPlace, readFrom } from "./messages.js";
import { minuteEdits, allReposSaves } from "./settings.js";
import { savingPreference } from "./preferences.js";
import { fetched } from "./files.js";

export { sleep, takeKept, carryOn, scrollBack, unveil, missed };

// What of ui is where the page is, rather than what it was told.
const KEPT = ["conversation", "conversationAnchor", "chatListTop", "draftTo", "draftGroup", "newMark", "filter", "tagFilter", "recentKind", "recentWho", "settingsTab", "sessTab", "convKind", "sq", "cq", "showOlder", "takenAsked", "notice"];
const KEPT_SETS = ["openSettled", "openQuiet", "closedDevices", "settingsOpen"];

// Whether something would be lost with the page: words being written, a choice half made, a change
// the daemon hasn't answered, the news that one failed, or a file on its way. What is typed in a
// search box is kept.
function busy() {
  return !!(
    ui.conn !== "ok" || unsettled() || settingsSaving || minuteEdits.size || tagQueues.size || allReposSaves ||
    ui.setup || ui.picker || ui.tagMenu || ui.repoMenu || ui.profile || ui.viewer || ui.membersOpen || ui.selecting || ui.tagInput ||
    ui.armed || ui.leaving || ui.repoModeChoice || ui.repoPolicyBusy || ui.updatesBusy || ui.installing || ui.restarting || ui.reloadDue ||
    savingPreference() || ui.settingsError || ui.preferenceError || Object.values(ui.rowErrors).some(Boolean) ||
    [...fetched.values()].some((f) => f.state === "loading") ||
    ui.muting.size || ui.readLocal.size || ui.readHeld || ui.accountDraft != null || ui.nickDraft != null ||
    [...root.querySelectorAll("input:not([type=search]), textarea")].some((el) => el.value !== el.defaultValue)
  );
}

// The page's ground, as numbers: what the window shows until there is a page again.
function ground() {
  const c = document.createElement("canvas").getContext("2d");
  c.fillStyle = getComputedStyle(document.body).backgroundColor;
  c.fillRect(0, 0, 1, 1);
  return [...c.getImageData(0, 0, 1, 1).data].slice(0, 3);
}

function sleep() {
  if (typeof window.murmurSleeps !== "function" || busy()) return;
  const at = { hash: location.hash, ui: {}, sets: {}, notes: [...ui.notes], reading: readingPlace(), scroll: scrollers().map((el) => el?.scrollTop || 0) };
  for (const k of KEPT) if (ui[k] != null) at.ui[k] = ui[k];
  for (const k of KEPT_SETS) if (ui[k]?.size) at.sets[k] = [...ui[k]];
  window.murmurSleeps({ host: location.host, token: ui.token, kept: JSON.stringify(at), unread: unreadIds(), colour: ground(), theme: document.documentElement.dataset.theme }).catch(() => {});
}

function scrollers() {
  return [root.querySelector(".content"), root.querySelector(".sidebar-content, .mini-scroll")];
}

let kept = null; // where the page before this one was, until this one is there
let told = null; // the unread messages the person was told of while there was no page

// takeKept takes those out of the address, if they are in it.
function takeKept() {
  kept = told = null;
  if (!inApp()) return;
  const part = (name) => location.hash.slice(1).split("&").find((p) => p.startsWith(name))?.slice(name.length);
  const ids = part("told=");
  if (ids != null) told = new Set(ids.split(","));
  const at = part("kept=");
  if (at == null) return;
  // Nothing shows until there is something to show: an empty page would flash up each time.
  root.style.visibility = "hidden";
  setTimeout(unveil, 2000);
  try {
    const got = JSON.parse(decodeURIComponent(at.replaceAll("+", " ")));
    if (got.ui && got.sets) kept = got;
  } catch {}
}

// missed is what of the first messages is news all the same: what came after the app last asked for
// the unread ones and before this page did (#1660).
function missed(messages, unread = []) {
  return told ? messages.filter((m) => unread.includes(m.id) && !told.has(m.id)) : [];
}

// unveil shows the page, and tells the app's window once it is on the screen: until then the window
// shows a picture of the last one. The engine says when: its first frame takes about 0.1 s, and
// without the picture that would be a flash of nothing.
function unveil() {
  if (!root.style.visibility) return;
  root.style.visibility = "";
  const painted = new Promise((done) => {
    new PerformanceObserver(done).observe({ type: "largest-contentful-paint" });
    setTimeout(done, 500); // it says nothing if what it paints is smaller than what it had
  });
  painted.then(() => requestAnimationFrame(() => requestAnimationFrame(() => window.murmurDrawn?.())));
}

// carryOn puts the page there: as it starts, and again once it has its messages, as what it draws
// before then lets go of a conversation it doesn't find.
function carryOn() {
  if (!kept) return;
  ui.carriedOn = true;
  ui.appFront ??= false; // a page made because the window came into sight has the focus, in front or not; the window says which
  history.replaceState(null, "", location.pathname + location.search + kept.hash);
  for (const k of KEPT) if (kept.ui[k] != null) ui[k] = kept.ui[k];
  for (const k of KEPT_SETS) if (kept.sets[k]) ui[k] = new Set(kept.sets[k]);
  ui.notes = new Map(kept.notes);
  readFrom(kept.reading);
}

// scrollBack puts the panes where they were, once the messages are drawn.
function scrollBack() {
  scrollers().forEach((el, i) => el && kept?.scroll?.[i] && (el.scrollTop = kept.scroll[i]));
  kept = null;
}
