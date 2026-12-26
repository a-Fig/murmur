// The Settings view: the account, the theme, and each session's wake-up and busy settings.

import { icon } from "./icons.js";
import { h, when, agoEl, plural, root, committing } from "./dom.js";
import { ui, me, myName, accountOffers, primaryOffer, offeredNick, repoLabel } from "./state.js";
import { THEMES, theme, setTheme, starHidden, setStarHidden } from "./preferences.js";
import { AuthError, api } from "./api.js";
import { saveSettings, loadSettings, deny, poll } from "./sync.js";
import { announce, render } from "./render.js";
import { versionSection } from "./sidebar.js";
import { deviceLabel, host } from "./sessions.js";
import { REPO_FILES_OFF, attached } from "./files.js";
import { dmKey } from "./messages.js";
import { deviceColor } from "./faces.js";
import { composers, deviceMode, MODE_HELP, setMode } from "./composer.js";

export { minuteEdits, allReposSaves, cancelMinutes, settingsRow, moveToName, settingsPage, loadAllRepos };

// Settings.

const WAKE_CHOICES = [
  ["always", "Always"],
  ["within", "If idle under"],
  ["never", "Never"],
];

// Each wake choice's hover hint, in Settings and under Per session.
const WAKE_TIPS = {
  default: "Use this device's default Wake an idle session setting",
  always: "Start a new turn no matter how long the session has been idle",
  within: "Start a new turn only if idle for less than the minutes shown",
  never: "Never wake this session; messages wait in its inbox until it next runs",
};

// Minutes being typed are saved once the typing pauses. A choice made meanwhile, such as Never,
// cancels them: they belong to the Within it replaced.
const minuteEdits = new Map(); // a control's key → its timer

function cancelMinutes(key) {
  clearTimeout(minuteEdits.get(key));
  minuteEdits.delete(key);
}

function wakeControl(key, wake, onChange, withDefault, again = false) {
  const def = ui.settings?.defaultMinutes || 5;
  const choices = withDefault ? [["default", "Default"], ...WAKE_CHOICES] : WAKE_CHOICES;
  const current = wake ? wake.when : "default";
  const seg = h(
    "div",
    { class: "segmented", role: "group" },
    choices.map(([v, label]) =>
      h(
        "button",
        {
          "aria-pressed": current === v ? "true" : "false",
          "data-tip": WAKE_TIPS[v],
          "data-key": key + "-" + v,
          onclick: () => {
            if (v === current && !again) return;
            cancelMinutes(key);
            delete ui.rowErrors[key];
            onChange(v === "default" ? null : { when: v, minutes: v === "within" ? wake?.minutes || 0 : 0 });
          },
        },
        label,
      ),
    ),
  );
  if (current !== "within") return [seg];
  const input = h("input", {
    type: "number",
    min: 1,
    max: 1440,
    step: 1,
    inputmode: "numeric",
    placeholder: String(def),
    "aria-label": "Minutes idle",
    title: "Minutes it may be idle and still be woken, from 1 to 1440; blank means " + def + " minutes",
    "data-key": key + "-minutes",
    value: wake.minutes ? String(wake.minutes) : null,
    oninput: (e) => {
      cancelMinutes(key);
      const raw = e.target.value.trim();
      const timer = setTimeout(() => {
        minuteEdits.delete(key);
        const n = raw === "" ? 0 : Number(raw);
        if (!Number.isInteger(n) || n < 0 || n > 1440) {
          ui.rowErrors[key] = "Minutes must be a whole number from 1 to 1440.";
          render();
          return;
        }
        delete ui.rowErrors[key];
        onChange({ when: "within", minutes: n });
      }, 600);
      minuteEdits.set(key, timer);
    },
  });
  return [seg, h("span", { class: "field" }, input), h("span", { class: "field-suffix" }, "min")];
}

const BUSY_CHOICES = [
  ["subject", "Subject only"],
  ["whole", "Whole message"],
];

// Each busy choice's hover hint, in Settings and under Per session.
const BUSY_TIPS = {
  default: "Use this device's default While a session is working setting",
  subject: "While working, show only the incoming message's subject",
  whole: "While working, show the incoming message's full text",
};

function busyControl(key, busy, onChange, withDefault, again = false) {
  const choices = withDefault ? [["default", "Default"], ...BUSY_CHOICES] : BUSY_CHOICES;
  const current = busy || "default";
  return h(
    "div",
    { class: "segmented", role: "group" },
    choices.map(([v, label]) =>
      h(
        "button",
        {
          "aria-pressed": current === v ? "true" : "false",
          "data-tip": BUSY_TIPS[v],
          "data-key": key + "-" + v,
          onclick: () => {
            if (v !== current || again) onChange(v === "default" ? null : v);
          },
        },
        label,
      ),
    ),
  );
}

function settingsRow(key, title, description, control, extraClass = "") {
  return h(
    "div",
    { class: "row" },
    h(
      "div",
      { class: "row-grid " + extraClass },
      h("div", null, h("div", { class: "row-title", id: "row-" + key }, title), description && h("p", { class: "row-description" }, description)),
      // Named by the row's title, so each of a column of Always, Within and Never says whose it is.
      h("div", { class: "row-control", role: control ? "group" : null, "aria-labelledby": control ? "row-" + key : null }, control),
    ),
    ui.rowErrors[key] && h("p", { class: "row-error", "data-announce": "" }, ui.rowErrors[key]),
  );
}

function accountSection() {
  const a = me();
  const offers = !a ? accountOffers() : [];
  const offer = !a ? primaryOffer() : null;
  const takenOffer = !a && !offer ? offers.find((o) => o.taken || o.problem) : null;
  const acctNick = ui.state?.account?.nick || "";
  const offerNick = offer ? (acctNick || offer.nick || "") : "";
  const value = ui.accountDraft ?? (a?.name || offer?.name || ui.state?.account?.suggested || "");
  const nameNote = a?.taken
    ? "The person on " + a.taken + " chose this name first. Choose another; until you do, you can't send."
    : takenOffer
      ? (takenOffer.taken ? "Someone on " + takenOffer.taken + " already uses " + takenOffer.name + " here. Choose another below." : "Can't use " + takenOffer.name + " from " + takenOffer.repo + ": " + takenOffer.problem)
      : "Teammates and their agents see it, and send to it.";
  return h(
    "section",
    { class: "section" },
    h("div", { class: "section-head" }, h("h2", { class: "section-title" }, "You"), h("p", { class: "section-note" }, "How teammates see you and this device.")),
    h(
      "div",
      { class: "group" },
      offer && settingsRow(
        "offer",
        "Use " + offer.name + (offerNick ? " (" + offerNick + ")" : "") + " from " + offer.repo + "?",
        "Kept private on your machine. Accept to share your name with this repo's team." + (offer.nickProblem && !acctNick ? " " + offer.nickProblem : ""),
        h(
          "button",
          {
            class: "btn btn-primary btn-xs",
            "data-key": "settings-accept-offer",
            onclick: () => acceptOffer(offer),
          },
          "Accept",
        ),
      ),
      settingsRow("account", "Your name", nameNote, [
        h(
          "span",
          { class: "field account-field" },
          h("input", {
            type: "text",
            value,
            maxlength: 32,
            autocomplete: "nickname",
            spellcheck: "false",
            "aria-label": "Your name",
            title: "The name teammates and their agents see for you and address messages to",
            "aria-invalid": ui.rowErrors.account ? "true" : null,
            "data-key": "account-name",
            oninput: (e) => {
              ui.accountDraft = e.target.value;
            },
            onkeydown: (e) => {
              if (e.key === "Enter" && !committing(e)) {
                e.preventDefault();
                saveAccount(e.target.value.trim());
              }
            },
          }),
        ),
        h("button", { class: "btn btn-outline btn-xs", title: "Save this name so teammates and their agents can see and address you by it", "data-key": "account-save", onclick: (e) => saveAccount(e.currentTarget.parentElement.querySelector("input").value.trim()) }, a ? "Save" : "Choose"),
      ]),
      nickRow(),
      colorRow(),
    ),
  );
}

// The palette's names, in the order of the dev-c classes in style.css.
const COLORS = ["Rose", "Clay", "Ochre", "Olive", "Sage", "Sea green", "Teal", "Steel blue", "Violet", "Plum", "Berry", "Cocoa"];

// This device's color (#573): Auto, or one of the palette's that no other device has picked. A pick
// that lost to another device's is given up, and the row says whose it is now until Auto is pressed
// or another color picked. Buttons, not radios: each press is written to the remote, so the arrow
// keys mustn't pick.
function colorRow() {
  const acct = ui.state?.account;
  const pick = acct?.color || 0;
  const taken = new Map(); // a place in the palette, to who picked it
  for (const d of ui.state?.devices || []) if (!d.self && d.picked) taken.set(d.color, d.nick || d.owner || d.id);
  const swatch = (c, props, ...kids) => {
    const who = c ? taken.get(c - 1) : null;
    return h(
      "button",
      {
        ...props,
        "aria-pressed": c === pick ? "true" : "false",
        "aria-disabled": who ? "true" : null,
        "data-key": "color-" + c,
        onclick: () => !who && saveColor(c),
      },
      ...kids,
    );
  };
  return settingsRow(
    "color",
    "Device color",
    acct?.colorLost && !pick ? acct.colorLost + " claimed your color, so you are back on Auto." : "Color used for your sessions' avatars on everyone's page.",
    h(
      "div",
      { class: "swatches" },
      swatch(0, { class: "swatch-auto", "data-tip": "Let Murmur pick a color no other device is using" }, "Auto"),
      COLORS.map((name, i) => {
        const who = taken.get(i);
        return swatch(i + 1, { class: "swatch dev-c" + i, "aria-label": who ? name + ", " + who + "'s" : name, title: who ? who + "'s" : name });
      }),
    ),
    "row-stack",
  );
}

async function saveColor(color) {
  delete ui.rowErrors.color;
  if (color === (ui.state?.account?.color || 0) && !ui.state?.account?.colorLost) return render();
  try {
    const account = await api("/api/color", { method: "PUT", body: JSON.stringify({ color }) });
    if (ui.state) ui.state.account = { ...ui.state.account, ...account, color: account.color || 0, colorLost: account.colorLost || "" };
    poll();
  } catch (e) {
    if (e instanceof AuthError) return deny(e.token);
    ui.rowErrors.color = e.message;
  }
  render();
}

// This device's nickname (#533), as `mur nickname` sets it: a label teammates see beside the
// device's ID, and no address. This page calls its own device "This device", so the row says the
// nickname is what the others see.
function nickRow() {
  const acct = ui.state?.account;
  const nick = acct?.nick || "";
  const id = ui.state?.device || "";
  const offers = !acct?.name ? accountOffers() : [];
  const prefill = !acct?.name && !nick ? offeredNick() : "";
  const sourceRepo = prefill ? (offers.find((o) => o.nick === prefill)?.repo || "") : "";
  const nickProblem = !acct?.name && !nick && !prefill ? ((primaryOffer()?.nickProblem || offers.find((o) => o.nickProblem)?.nickProblem) || "") : "";
  const value = ui.nickDraft ?? (nick || prefill);
  const without = acct?.name ? "Without one, teammates see your name (" + acct.name + ")." : "";
  const fromNote = sourceRepo ? "Prefilled from " + sourceRepo + "." : nickProblem;
  return settingsRow("nick", "Device nickname", ["Shown to teammates beside this device's ID" + (id ? " (" + id + ")" : "") + ". Display label only; messages cannot be sent to it.", without, fromNote].filter(Boolean).join(" "), [
    h(
      "span",
      { class: "field account-field" },
      h("input", {
        type: "text",
        value,
        maxlength: 32,
        placeholder: "None",
        autocomplete: "off",
        autocapitalize: "none",
        spellcheck: "false",
        "aria-label": "Device nickname",
        title: "Optional label teammates see beside this device's ID; nothing is addressed to it",
        "aria-invalid": ui.rowErrors.nick ? "true" : null,
        "data-key": "nick-name",
        oninput: (e) => {
          ui.nickDraft = e.target.value;
        },
        onkeydown: (e) => {
          if (e.key === "Enter" && !committing(e)) {
            e.preventDefault();
            saveNick(e.target.value.trim());
          }
        },
      }),
    ),
    h("button", { class: "btn btn-outline btn-xs", title: "Save this nickname beside this device's ID for teammates", "data-key": "nick-save", onclick: (e) => saveNick(e.currentTarget.parentElement.querySelector("input").value.trim()) }, "Save"),
    nick && h("button", { class: "btn btn-ghost btn-xs", title: "Clear the nickname; teammates see your name beside this device instead", "data-key": "nick-clear", onclick: () => saveNick("") }, "Clear"),
  ]);
}

async function saveNick(nick) {
  delete ui.rowErrors.nick;
  if (nick === (ui.state?.account?.nick || "")) {
    ui.nickDraft = null;
    return render(); // nothing to change
  }
  try {
    const account = await api("/api/nick", { method: "PUT", body: JSON.stringify({ nick }) });
    if (ui.state) ui.state.account = { ...ui.state.account, ...account, nick: account.nick || "" };
    ui.nickDraft = null;
    announce(nick ? "This device is now called " + nick + "." : "Nickname cleared.");
    poll();
  } catch (e) {
    if (e instanceof AuthError) return deny(e.token);
    ui.rowErrors.nick = e.message; // it starts with a nickname, ID or name, all lowercase
  }
  render();
}

// A direct conversation's key has the person's name in it, so a new name moves what is unsent to the
// conversation's new key. Left under the old one, it would be out of reach, and would hold up a reload.
// It goes before what the new key may already hold, as when another page of this device gave the name.
function moveToName(was, name) {
  if (!was || was === name) return;
  const rekey = (key) => {
    if (!key.startsWith("dm:")) return key;
    const pair = JSON.parse(key.slice(3));
    return pair.includes(was) ? dmKey(name, pair.find((n) => n !== was) || name) : key;
  };
  for (const [key, el] of [...composers]) {
    const moved = rekey(key);
    if (moved === key) continue;
    const newer = composers.get(moved)?.value;
    if (newer) el.value = el.value ? el.value + "\n" + newer : newer;
    composers.delete(key);
    composers.set(moved, el);
    el.dataset.key = "composer-" + moved;
    el.dataset.composer = moved;
  }
  for (const [key, files] of [...attached]) {
    const moved = rekey(key);
    if (moved === key) continue;
    attached.delete(key);
    attached.set(moved, [...files, ...(attached.get(moved) || [])]);
  }
  if (ui.fileNote) ui.fileNote.key = rekey(ui.fileNote.key);
  for (const item of ui.outbox) {
    const moved = rekey(item.key);
    if (moved === item.key) continue;
    const pair = JSON.parse(moved.slice(3));
    item.key = moved;
    item.conversation = { ...item.conversation, key: moved, pair, title: pair.join(" & ") };
  }
  ui.restored = null;
}

async function acceptOffer(offer) {
  const acct = ui.state?.account;
  const nick = acct?.nick ? null : (offer.nick || null);
  await putAccount(offer.name, nick, "offer");
}

async function saveAccount(name) {
  const a = me();
  const acct = ui.state?.account;
  let nick = null;
  if (!a && !acct?.nick) {
    const rawNick = (ui.nickDraft ?? offeredNick()).trim();
    if (rawNick) nick = rawNick;
  }
  await putAccount(name, nick, "account");
}

async function putAccount(name, nick, errKey) {
  delete ui.rowErrors.offer;
  delete ui.rowErrors.account;
  const body = nick === null ? { name } : { name, nick };
  try {
    const account = await api("/api/account", { method: "PUT", body: JSON.stringify(body) });
    const was = myName();
    if (ui.state) ui.state.account = { ...ui.state.account, ...account, offers: account.offers || [] };
    moveToName(was, account.name);
    ui.accountDraft = null;
    ui.nickDraft = null;
    poll();
  } catch (e) {
    if (e instanceof AuthError) return deny(e.token);
    if (e.message.startsWith("claimed ")) {
      ui.rowErrors.nick = e.message;
    } else {
      ui.rowErrors[errKey] = e.message;
    }
    poll();
  }
  render();
}

// Each session's own settings, both of them on one row, folded under the defaults so a device with
// many sessions doesn't fill the page. It is folded until opened (Tyler, 2026-11-16); the fold
// says how many sessions there are and how many set their own.
function perSessionFold(rows, set) {
  ui.settingsOpen = ui.settingsOpen || new Set();
  if (!rows.length) return [];
  const open = ui.settingsOpen.has("sessions");
  const head = h(
    "button",
    {
      class: "row row-fold",
      "aria-expanded": open ? "true" : "false",
      title: open ? "Hide the wake and while-working choices set per session" : "Show the wake and while-working choices set per session on this device",
      "data-key": "fold-sessions",
      onclick: () => {
        open ? ui.settingsOpen.delete("sessions") : ui.settingsOpen.add("sessions");
        render();
      },
    },
    icon("chevronRight", "row-fold-chev"),
    h("span", { class: "row-title" }, "Per session"),
    h("span", { class: "row-fold-meta" }, plural(rows.length, "session") + (set ? " · " + set + " set" : "")),
  );
  if (open) for (const r of rows) r.classList.add("row-sub");
  return [head, ...(open ? rows : [])];
}

// One session's row under Per session: its wake-up and what it is shown while working, each
// Default until it is set.
function sessionSettingsRow(s, wake, busy, saveWake, saveBusy) {
  const line = (label, ...control) => h("div", { class: "ps-line" }, h("span", { class: "ps-label" }, label), h("div", { class: "row-control ps-control", role: "group", "aria-label": label + ", " + s.name }, control));
  return h(
    "div",
    { class: "row" },
    h(
      "div",
      { class: "ps-row" },
      h("div", { class: "row-title ps-name" }, h("span", { class: "truncate", "data-profile": s.name }, s.name), s.agent && h("span", { class: "badge badge-secondary" }, s.agent)),
      line("Wake", wakeControl("wake-" + s.name, wake, (w) => saveWake(s.name, w), true)),
      line("While working", busyControl("busy-" + s.name, busy, (b) => saveBusy(s.name, b), true)),
    ),
    ui.rowErrors["wake-" + s.name] && h("p", { class: "row-error", "data-announce": "" }, ui.rowErrors["wake-" + s.name]),
  );
}

// Each theme's hover hint describes its palette.
const THEME_TIPS = {
  dark: "Black page like T3 Code's dark theme",
  dim: "Soft dark-grey page, lighter than Dark",
  light: "White page with dark text",
  sky: "Pale blue panes with navy text, Rubik and butter message bubbles",
  night: "Near-black navy panes with white text, Rubik and blue message bubbles",
  day: "Butter page with a cream sidebar, navy text, Rubik and blue message bubbles",
};

function themeSection() {
  return h(
    "section",
    { class: "section" },
    h("div", { class: "section-head" }, h("h2", { class: "section-title" }, "Appearance"), h("p", { class: "section-note" }, "Shared by the app and browser on this device.")),
    h(
      "div",
      { class: "group" },
      settingsRow(
        "theme",
        "Theme",
        null,
        h(
          "div",
          { class: "segmented", role: "radiogroup", "aria-label": "Theme" },
          THEMES.map(([id, label]) =>
            // A radio group: one Tab stop, the arrow keys move the choice (WCAG 4.1.2).
            h(
              "button",
              {
                role: "radio",
                "aria-checked": theme === id ? "true" : "false",
                tabindex: theme === id ? 0 : -1,
                "aria-description": THEME_TIPS[id], // the popup (themepeek.js) shows it, so no tip too
                "data-key": "theme-" + id,
                "data-peek": id,
                onclick: () => setTheme(id),
                onkeydown: (e) => {
                  const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
                  if (!step) return;
                  e.preventDefault();
                  const i = THEMES.findIndex(([t]) => t === theme);
                  const next = THEMES[(i + step + THEMES.length) % THEMES.length][0];
                  setTheme(next);
                  root.querySelector(`[data-key="theme-${next}"]`)?.focus();
                },
              },
              label,
            ),
          ),
        ),
      ),
      settingsRow(
        "star",
        "Star us on GitHub",
        "The button at the top right that asks for a star.",
        onOffControl("star", !starHidden, (on) => {
          if (!on && !starHidden) starFalls(root.querySelector('[data-key="star-off"]'));
          setStarHidden(!on);
        }, ["Hide the button", "Show the button"], { label: "Star us on GitHub", again: true }),
      ),
    ),
  );
}

// An easter egg for hiding the Star button (Tyler, 2026-12-08: "like a dream dying"): a star with
// a sad face drops from under the Off button, loses its color as it falls, and crumbles into specks.
// Someone who asked for reduced motion never gets it.
const SVG_NS = "http://www.w3.org/2000/svg";
function svgEl(tag, attrs) {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  return el;
}
function starFalls(from) {
  if (!from || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const r = from.getBoundingClientRect();
  const star = svgEl("svg", { viewBox: "0 0 24 24", class: "sad-star" });
  star.append(
    svgEl("path", { fill: "currentColor", stroke: "currentColor", "stroke-width": 1.2, "stroke-linejoin": "round", d: "M12 2.5l2.9 6 6.6.8-4.9 4.5 1.3 6.5L12 17l-5.9 3.3 1.3-6.5L2.5 9.3l6.6-.8z" }),
    svgEl("path", { class: "sad-star-face", d: "M9.3 10.9l1.6.5M14.7 10.9l-1.6.5M10.9 15.1q1.1-.8 2.2 0" }),
    svgEl("circle", { class: "sad-star-eye", cx: 10.4, cy: 12.3, r: 0.75 }),
    svgEl("circle", { class: "sad-star-eye", cx: 13.6, cy: 12.3, r: 0.75 }),
  );
  // Specks shed one after another, each drifting a little to its own side.
  const specks = [-7, 5, -2, 8, -5, 2, 0].map((dx, i) => {
    const s = h("span", { class: "star-speck" });
    s.style.setProperty("--dx", dx + "px");
    s.style.animationDelay = 0.7 + i * 0.25 + "s";
    return s;
  });
  const el = h("div", { class: "star-falls", "aria-hidden": "true" }, h("div", { class: "star-sway" }, star), specks);
  el.style.left = r.left + r.width / 2 + "px";
  el.style.top = r.bottom + 4 + "px";
  specks.at(-1).addEventListener("animationend", () => el.remove());
  document.body.append(el);
}

// Settings (#775, Tyler, 2026-11-16) is one screen for the repo that is open, grouped by what each
// setting is about: you, messages to your sessions, files, mutes. Every one of those is this
// repo's, since a device is one clone. The theme and About apply to every repo (everyRepoSections).
function settingsSection(key, title, note, ...rows) {
  return h(
    "section",
    { class: "section", "data-key": "set-" + key },
    h("div", { class: "section-head" }, h("h2", { class: "section-title" }, title), note && h("p", { class: "section-note" }, note)),
    h("div", { class: "group" }, ...rows),
  );
}

// Every setting is a segmented control, on/off ones too: one kind of control across Settings
// (Tyler, 2026-11-17, #862). hints says what Off and On each do, on hover.
function onOffControl(key, on, save, hints, { disabled, label, again } = {}) {
  return h(
    "div",
    { class: "segmented", role: "group", "aria-label": label },
    [[false, "Off"], [true, "On"]].map(([v, label], i) =>
      h("button", { "aria-pressed": on === v ? "true" : "false", "data-tip": hints?.[i], "data-key": key + (v ? "-on" : "-off"), disabled, onclick: () => (on !== v || again) && save(v) }, label),
    ),
  );
}

const REPO_MODES = {
  team: ["Team", "Every teammate can read messages sent in Team mode."],
  private: ["Private", "Only the devices involved can read each new message."],
  off: ["Off", "New records are readable by anyone with access to the repo."],
};

async function saveRepoPolicy(change) {
  if (ui.repoPolicyBusy) return;
  const token = ui.token;
  ui.repoPolicyBusy = true;
  ui.rowErrors["repo-policy"] = "";
  render();
  try {
    await api("/api/repo-policy", { method: "PATCH", body: JSON.stringify(change) });
    if (token === ui.token) await poll();
  } catch (e) {
    if (e instanceof AuthError) return deny(e.token);
    if (token === ui.token) ui.rowErrors["repo-policy"] = e.message;
  } finally {
    ui.repoPolicyBusy = false;
    render();
  }
}

const REPO_SUBAGENTS_OFF = "The mesh owner turned off subagents for this repo.";

function repoPolicySection() {
  const state = ui.state;
  if (!state?.meshOwner) return null;
  const mode = state.encryptionMode || "team";
  const [label, help] = REPO_MODES[mode] || [mode, ""];
  const allowFiles = !state.repoFilesOff;
  const allowSubagents = !state.repoSubagentsOff;
  const owner = state.devices.find((d) => d.id === state.meshOwner);
  const ownerName = owner?.person?.name || (owner ? deviceLabel(owner) : state.meshOwner);
  const pending = state.ownsMesh && ui.repoModeChoice !== mode ? ui.repoModeChoice : null;
  const chooseMode = (value) => {
    const target = value ? "repo-mode-cancel" : "repo-mode-" + (pending || mode);
    ui.repoModeChoice = value;
    render();
    root.querySelector('[data-key="' + target + '"]')?.focus();
  };
  const modes = h(
    "div",
    { class: "segmented", role: "group", "aria-label": "Encryption mode" },
    Object.entries(REPO_MODES).map(([value, [text, hint]]) =>
      h("button", { "aria-pressed": mode === value ? "true" : "false", "data-key": "repo-mode-" + value, "data-tip": hint, disabled: ui.repoPolicyBusy, onclick: () => chooseMode(mode === value ? null : value) }, text),
    ),
  );
  const confirm = pending && settingsRow(
    "repo-mode-confirm",
    "Switch encryption to " + REPO_MODES[pending][0] + "?",
    REPO_MODES[pending][1] + (pending === "off" ? " On a public repo, anyone on the internet can read new records." : "") +
      " Existing history keeps the protection it had when it was written.",
    [
      h("button", { class: "btn btn-outline btn-xs", "data-key": "repo-mode-cancel", onclick: () => chooseMode(null) }, "Cancel"),
      h("button", { class: "btn btn-primary btn-xs", "data-key": "repo-mode-apply", disabled: ui.repoPolicyBusy, onclick: () => {
        ui.repoModeChoice = null;
        saveRepoPolicy({ encryptionMode: pending });
      } }, "Switch mode"),
    ],
  );
  return settingsSection(
    "repo-policy",
    "Mesh policy",
    state.ownsMesh ? "Changes apply to everyone in this repo." : "Managed by the mesh owner, " + ownerName + ".",
    settingsRow("repo-mode", "Encryption mode", help, state.ownsMesh ? modes : h("span", null, label)),
    confirm,
    settingsRow(
      "repo-files",
      "Allow files",
      allowFiles ? "People and agents can attach files when their device settings allow it." : REPO_FILES_OFF + " Older devices may still publish attachments.",
      state.ownsMesh ? onOffControl("repo-files", allowFiles, (value) => saveRepoPolicy({ allowFiles: value }), null, { disabled: ui.repoPolicyBusy, label: "Allow files" }) : h("span", null, allowFiles ? "On" : "Off"),
    ),
    settingsRow(
      "repo-subagents",
      "Subagents can use Murmur",
      allowSubagents
        ? "Subagents can join the mesh when a person turns them on for their device. Each gets a subagent tag."
        : REPO_SUBAGENTS_OFF + " No subagent can join or send.",
      state.ownsMesh ? onOffControl("repo-subagents", allowSubagents, (value) => saveRepoPolicy({ allowSubagents: value }), null, { disabled: ui.repoPolicyBusy, label: "Subagents can use Murmur" }) : h("span", null, allowSubagents ? "On" : "Off"),
    ),
    settingsRow(
      "repo-rotate",
      "Rotate the team key automatically",
      (state.ownsMesh ? "When on, this device" : "When on, the owner's device") +
        " checks GitHub daily and rotates the team key if someone loses push access (first check records the baseline). " +
        (state.ownsMesh ? "Run mur rotate --force for anyone removed earlier. " : "For anyone removed earlier, the owner runs mur rotate --force. ") +
        "Teammates pause reading until a device with the new key syncs. Requires gh signed in." +
        (mode === "team" ? "" : " Applies only in Team mode."),
      state.ownsMesh ? onOffControl("repo-rotate", !!state.autoRotate, (value) => saveRepoPolicy({ autoRotate: value }), null, { disabled: ui.repoPolicyBusy, label: "Rotate the team key automatically" }) : h("span", null, state.autoRotate ? "On" : "Off"),
    ),
    settingsRow(
      "repo-signed",
      "Require signed messages",
      "When on, Murmur verifies who signed each new message. Devices older than v0.5.7 need to update for their messages to be delivered.",
      state.ownsMesh ? onOffControl("repo-signed", !!state.requireSigned, (value) => saveRepoPolicy({ requireSigned: value }), null, { disabled: ui.repoPolicyBusy, label: "Require signed messages" }) : h("span", null, state.requireSigned ? "On" : "Off"),
    ),
    ui.rowErrors["repo-policy"] && h("p", { class: "row-error", role: "alert" }, ui.rowErrors["repo-policy"]),
    state.ownsMesh && ownerCloneRow(),
  );
}

// Ownership is this clone's keys in .git/murmur, so deleting the clone first strands the mesh (#1287).
function ownerCloneRow() {
  return settingsRow(
    "repo-owner-clone",
    "This clone owns the mesh",
    "Deleting this clone or its .git/murmur folder locks mesh settings, key rotation, and ownership transfer (reading and sending keep working). " +
      "Before deleting it, run mur owner transfer DEVICE with another device's ID from mur who.",
    null,
  );
}

// What each tab holds, for its hover hint (#1353): whose settings, and which repos they cover.
function tabHint(id) {
  if (id === "all") return "Your settings for every repo on this device, and repos you join later.";
  if (id === "repo") return "Settings for everyone in this repo. Only the mesh owner can change them.";
  return "Your settings for this repo, on this device. Appearance and About are for every repo.";
}

function settingsTabs(tabs, tab) {
  const choose = (id) => {
    ui.settingsTab = id;
    if (id !== "repo") ui.repoModeChoice = null;
    render();
    root.querySelector("#settings-tab-" + id)?.focus();
  };
  const ids = tabs.map(([id]) => id);
  return h(
    "div",
    { class: "segmented settings-tabs", role: "tablist", "aria-label": "Settings scope" },
    tabs.map(([id, label]) =>
      h("button", {
        id: "settings-tab-" + id,
        "data-key": "settings-tab-" + id,
        role: "tab",
        "aria-selected": tab === id ? "true" : "false",
        "aria-controls": "settings-panel",
        "data-tip": tabHint(id),
        "data-tip-side": "below",
        "aria-description": tabHint(id), // the tip's aria-describedby takes over while it shows, so it is read once
        tabindex: tab === id ? 0 : -1,
        onclick: () => choose(id),
        onkeydown: (event) => {
          const key = event.key;
          if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(key)) return;
          event.preventDefault();
          const i = ids.indexOf(id);
          const step = key === "ArrowRight" ? 1 : key === "ArrowLeft" ? -1 : 0;
          choose(key === "Home" ? ids[0] : key === "End" ? ids[ids.length - 1] : ids[(i + step + ids.length) % ids.length]);
        },
      }, label),
    ),
  );
}

function settingsPage() {
  const tabs = [["device", "This device"]];
  if (ui.allRepos) tabs.push(["all", "All repos"]);
  if (ui.state?.meshOwner) tabs.push(["repo", "Repo settings"]);
  const tab = tabs.some(([id]) => id === ui.settingsTab) ? ui.settingsTab : "device";
  const sections = tab === "repo" ? repoPolicySection() : tab === "all" ? allReposSettings() : deviceSettings();
  const tabbed = tabs.length > 1;
  return h(
    "div",
    { class: "page" },
    settingsScope(tab),
    tabbed && settingsTabs(tabs, tab),
    h("div", { class: "settings-panel", id: "settings-panel", role: tabbed ? "tabpanel" : null, "aria-labelledby": tabbed ? "settings-tab-" + tab : null }, sections),
  );
}

function deviceSettings() {
  const sections = [ui.state ? accountSection() : null];
  if (ui.settings) {
    const set = ui.settings;
    // A session is shown by its address until its name lands, and the daemon keeps these settings
    // by name: one saved under the address would never apply, so the session isn't offered (#43).
    const local = ((ui.state?.devices || []).find((d) => d.self)?.sessions || []).filter((s) => !s.name.includes("/")).sort((a, b) => a.name.localeCompare(b.name));
    const wakeOver = set.sessionWake || {};
    const busyOver = set.sessionBusy || {};
    const saveWake = (name, w) => {
      // From the settings as they are now: a pause in typing minutes can end after another choice
      // was made.
      const next = { ...(ui.settings.sessionWake || {}) };
      if (w) next[name] = w;
      else delete next[name];
      saveSettings({ ...ui.settings, sessionWake: next });
    };
    const saveBusy = (name, b) => {
      const next = { ...(ui.settings.sessionBusy || {}) };
      if (b) next[name] = b;
      else delete next[name];
      saveSettings({ ...ui.settings, sessionBusy: next });
    };
    const own = local.filter((s) => wakeOver[s.name] || busyOver[s.name]).length;
    sections.push(
      settingsSection(
        "messages",
        "Messages to your sessions",
        null,
        settingsRow(
          "mode",
          "Availability",
          MODE_HELP[deviceMode()],
          h(
            "div",
            { class: "segmented", role: "group" },
            [["online", "Online"], ["dnd", "Do not disturb"], ["invisible", "Invisible"]].map(([v, label]) =>
              h("button", { "aria-pressed": deviceMode() === v ? "true" : "false", "data-tip": MODE_HELP[v], "data-key": "mode-" + v, onclick: () => deviceMode() !== v && setMode(v) }, label),
            ),
          ),
        ),
        settingsRow(
          "wake",
          "Wake an idle session",
          "Controls when another session's message starts a turn in an idle session. Direct messages from a person always wake it unless set to Never.",
          wakeControl("wake", set.wake, (w) => saveSettings({ ...ui.settings, wake: w || { when: "within" } }, false, "", ["wake"]), false),
        ),
        settingsRow("busy", "While a session is working", "What a session sees when a message arrives mid-turn.", busyControl("busy", set.busy || "subject", (b) => saveSettings({ ...ui.settings, busy: b }, false, "", ["busy"]), false)),
        perSessionFold(
          local.map((s) => sessionSettingsRow(s, wakeOver[s.name] || null, busyOver[s.name] || null, saveWake, saveBusy)),
          own,
        ),
      ),
    );
    if (ui.state?.repoSubagentsOff) {
      sections.push(settingsSection("subagents", "Subagents", REPO_SUBAGENTS_OFF));
    } else {
      sections.push(
        settingsSection(
          "subagents",
          "Subagents",
          null,
          settingsRow(
            "allow-subagents",
            "Let subagents on this device use Murmur",
            set.allowSubagents
              ? "Subagents on this device can join the mesh and send messages. Each gets a subagent tag."
              : "Subagents stay off Murmur. Their parent session works as usual.",
            onOffControl(
              "allow-subagents",
              !!set.allowSubagents,
              (v) => saveSettings({ ...ui.settings, allowSubagents: v }, false, "allowSubagents"),
              [
                "Keep subagents on this device off Murmur; their parent session works as usual",
                "Let subagents on this device join Murmur and send messages, tagged subagent",
              ],
              { label: "Let subagents on this device use Murmur" },
            ),
          ),
        ),
      );
    }
    const fileRows = (...args) => filesRows((prop, v) => saveSettings({ ...ui.settings, [prop]: v }, false, prop), ...args);
    if (ui.state?.repoFilesOff) {
      sections.push(settingsSection("files", "Files", REPO_FILES_OFF));
    } else sections.push(
      settingsSection(
        "files",
        "Files",
        null,
        fileRows(
          "send-files",
          "Send files",
          !!set.sendFiles,
          "You can attach screenshots, logs, and diffs to messages from this page.",
          "File sending is off for this device. Attaching a file will prompt you to turn it on.",
          "sendFiles",
          !!set.agentsSendOff,
          "Your agents here can also send files (from this repo or the temp folder only).",
          "Only you can send files here. Agents' file messages are blocked, and they are told you can enable this.",
          "agentsSendOff",
          ["Block file sending from this device; attaching a file will prompt you to turn it on", "Allow you (and your agents, if Agents too is on) to attach files from this device"],
          ["Block agents on this device from sending files; they are told you can enable it", "Allow agents on this device to send files from this repo or the temp folder"],
        ),
        fileRows(
          "receive-files",
          "Receive files",
          !!set.receiveFiles,
          "Files sent by other devices are downloaded into this repo's .git folder and shown here.",
          "Messages arrive without attachments (files are not downloaded, and senders are told).",
          "receiveFiles",
          !!set.agentsReceiveOff,
          "Your agents here also receive files sent to them.",
          "Only you receive files here. Your agents here still get message text, and senders are told files were withheld.",
          "agentsReceiveOff",
          ["Do not download files sent here; messages arrive without them and senders are told", "Download files sent here into this repo's .git folder and display them here"],
          ["Only you receive files here; agents here get messages without attachments and senders are told", "Allow agents on this device to receive attached files along with messages"],
        ),
      ),
    );
    if (ui.settingsError) sections.push(h("p", { class: "row-error section-head", "data-announce": "" }, ui.settingsError));
  }

  const mutes = ui.state?.mutes || [];
  sections.push(
    settingsSection(
      "mutes",
      "Mutes",
      "A muted session's messages don't reach the session that muted it.",
      mutes.length === 0
        ? h("div", { class: "row-empty" }, "None")
        : mutes.map((m) => {
            const key = "mute-" + m.by + "-" + m.muted;
            const at = when(m.at);
            return settingsRow(
              key,
              h(
                "span",
                { class: "mute-line" },
                icon("bellOff"),
                h("span", { class: "truncate" }, m.by),
                h("span", { class: "verb" }, "muted"),
                h("span", { class: "truncate" }, m.muted),
              ),
              at && agoEl("span", "", at),
              m.canUnmute &&
                h(
                  "button",
                  {
                    class: "btn btn-outline btn-xs",
                    title: "Unmute: " + m.by + " starts receiving " + m.muted + "'s messages again",
                    "data-key": key,
                    disabled: ui.muting.has(key),
                    onclick: () => unmute(m, key),
                  },
                  "Unmute",
                ),
              "keep-inline",
            );
          }),
    ),
  );

  sections.push(everyRepoSections());
  return sections;
}

// Appearance and About end both This device and All repos, below a divider: one set of settings,
// shown in both places (Tyler, 2026-12-02, #1453).
function everyRepoSections() {
  return h("div", { class: "settings-everywhere" }, themeSection(), versionSection());
}

// Files are off both ways until the person turns them on (#765, Tyler, 2026-11-16), in a repo or,
// with All repos, in every repo and those joined later (#816, Tyler, 2026-11-28).
// Each way, a main setting for the person and their agents, and once it is on, one that keeps it
// from the agents (Tyler, 2026-11-16). save(prop, value) saves one switch. A switch that is
// neither on nor off (All repos, not set there) has neither pressed.
function filesRows(save, key, title, on, onText, offText, prop, agentsOff, agentsOnText, agentsOffText, agentsProp, hints, agentsHints, again = false) {
  const rows = [settingsRow(key, title, on ? onText : offText, onOffControl(key, on, (v) => save(prop, v), hints, { again }))];
  if (on) {
    const sub = settingsRow(
      "agents-" + key,
      "Agents too",
      agentsOff ? agentsOffText : agentsOnText,
      onOffControl("agents-" + key, agentsOff === undefined ? undefined : !agentsOff, (v) => save(agentsProp, !v), agentsHints, { again }),
    );
    sub.classList.add("row-sub");
    rows.push(sub);
  }
  return rows;
}

// Settings for all repos (#816): a change on this tab is made in every repo on this device, and in
// repos joined later. Each repo's own tab can change it there afterwards, and a choice clicked
// again here brings every repo back to it. Only the defaults for sessions and the file switches are
// in its record; web/allrepos.go says why. Changes go one at a time, so the last answer is the
// record as the last change left it. The tab shows once the first load answers; a daemon that keeps
// no record (404), or a load that fails, shows none.
let allReposQueue = Promise.resolve();
let allReposSaves = 0; // changes asked for and not yet answered

function loadAllRepos() {
  const token = ui.token;
  allReposQueue = allReposQueue.then(async () => {
    try {
      const got = await api("/api/settings/all");
      if (token === ui.token && !allReposSaves) ui.allRepos = got || {};
    } catch (e) {
      if (e instanceof AuthError) return deny(e.token);
      if (token === ui.token && !ui.allRepos) ui.allRepos = false;
    }
    render();
  });
}

function saveAllRepos(change) {
  const token = ui.token;
  ui.allRepos = { ...ui.allRepos, ...change };
  delete ui.rowErrors["all-repos"];
  render();
  allReposSaves++;
  allReposQueue = allReposQueue.then(async () => {
    try {
      const saved = await api("/api/settings/all", { method: "PUT", body: JSON.stringify(change) });
      if (token !== ui.token) return;
      if (allReposSaves === 1) ui.allRepos = saved || {};
      loadSettings(); // this repo took the change as it was saved
      poll(); // the file switches show in the state
    } catch (e) {
      if (e instanceof AuthError) return deny(e.token);
      if (token === ui.token) ui.rowErrors["all-repos"] = e.message;
    } finally {
      allReposSaves--;
    }
    if (ui.rowErrors["all-repos"] && !allReposSaves) loadAllRepos();
    render();
  });
}

const ALL_UNSET = "Each repo keeps its own.";

function allReposSettings() {
  const all = ui.allRepos || {};
  const save = (prop, v) => saveAllRepos({ [prop]: v });
  return [
    settingsSection(
      "all-messages",
      "Messages to your sessions",
      null,
      settingsRow(
        "all-wake",
        "Wake an idle session",
        all.wake ? "When another session's message may start an idle session's turn." : ALL_UNSET,
        wakeControl("all-wake", all.wake || null, (w) => saveAllRepos({ wake: w || { when: "within" } }), false, true),
      ),
      settingsRow("all-busy", "While a session is working", all.busy ? "What it is shown when a message arrives mid-turn." : ALL_UNSET, busyControl("all-busy", all.busy || null, (b) => saveAllRepos({ busy: b }), false, true)),
    ),
    settingsSection(
      "all-subagents",
      "Subagents",
      "A repo's mesh owner can turn subagents off there.",
      settingsRow(
        "all-allow-subagents",
        "Let subagents on this device use Murmur",
        all.allowSubagents
          ? "Subagents can join the mesh in every repo that allows them. Each gets a subagent tag."
          : all.allowSubagents === false
            ? "Subagents stay off Murmur in every repo."
            : ALL_UNSET,
        onOffControl(
          "all-allow-subagents",
          all.allowSubagents,
          (v) => save("allowSubagents", v),
          [
            "Keep subagents off Murmur in every repo on this device",
            "Let subagents join Murmur in every repo that allows them, tagged subagent",
          ],
          { label: "Let subagents on this device use Murmur", again: true },
        ),
      ),
    ),
    settingsSection(
      "all-files",
      "Files",
      "A repo's mesh owner can turn files off there.",
      filesRows(
        save,
        "all-send-files",
        "Send files",
        all.sendFiles,
        "You can attach files in every repo that allows them.",
        all.sendFiles === false ? "No files go out from any repo." : ALL_UNSET,
        "sendFiles",
        all.agentsSendOff,
        all.agentsSendOff === false ? "So can your agents." : ALL_UNSET,
        all.agentsSendOff ? "Only you send files." : ALL_UNSET,
        "agentsSendOff",
        ["Send no files from any repo on this device", "Let you attach files in every repo that allows them"],
        ["Agents may not send files from any repo", "Where the repo allows files, agents may send them, only from their repo or the temp folder"],
        true,
      ),
      filesRows(
        save,
        "all-receive-files",
        "Receive files",
        all.receiveFiles,
        "Files sent here are downloaded, in every repo that allows them.",
        all.receiveFiles === false ? "Messages arrive without their files." : ALL_UNSET,
        "receiveFiles",
        all.agentsReceiveOff,
        all.agentsReceiveOff === false ? "So are files sent to your agents." : ALL_UNSET,
        all.agentsReceiveOff ? "Only you get files." : ALL_UNSET,
        "agentsReceiveOff",
        ["Download no files in any repo; senders are told", "Download files sent here into the repo's .git folder, in every repo that allows them"],
        ["Only you receive files; agents get messages without them", "Where the repo allows files, agents receive those sent to them as well"],
        true,
      ),
    ),
    ui.rowErrors["all-repos"] && h("p", { class: "row-error section-head", "data-announce": "" }, ui.rowErrors["all-repos"]),
    everyRepoSections(),
  ];
}

// Which repo, and which device, the settings above the line are for: in mur app the repo picker
// switches between repos, each with settings of its own.
function settingsScope(tab) {
  if (!ui.state) return null;
  if (tab === "all") return h("p", { class: "settings-scope" }, "Applies to every repo on this device and any repo you join later. Click an active choice again to reset per-repo overrides.");
  const showDevice = tab === "device";
  const self = (ui.state.devices || []).find((d) => d.self);
  return h(
    "p",
    { class: "settings-scope" },
    tab === "repo" ? "Settings for everyone in " : "Your settings for ",
    h("strong", null, repoLabel()),
    showDevice && self ? [" on ", h("span", { class: "dev-swatch " + deviceColor(self), "aria-hidden": "true" }), h("strong", null, self.nick || host(self.id))] : null,
  );
}

async function unmute(m, key) {
  ui.muting.add(key);
  delete ui.rowErrors[key];
  render();
  try {
    await api("/api/unmute", { method: "POST", body: JSON.stringify({ by: m.by, muted: m.muted }) });
    ui.state.mutes = ui.state.mutes.filter((x) => !(x.by === m.by && x.muted === m.muted));
  } catch (e) {
    if (e instanceof AuthError) return deny(e.token);
    ui.rowErrors[key] = e.message;
  }
  ui.muting.delete(key);
  render();
}
