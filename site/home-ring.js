// Crew Ring (#what) interactive animation for murmur.afig.dev.
(() => {
  const root = document.getElementById('what');
  if (!root || !window.IntersectionObserver || !window.ResizeObserver) return;
  const stage = root.querySelector('.cr-stage');
  const cv = root.querySelector('.cr-ring');
  const g = cv.getContext('2d');
  const line = root.querySelector('.cr-line');
  const git = root.querySelector('.cr-git');
  const live = root.querySelector('.cr-sr[aria-live]');
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const TAU = Math.PI * 2, Q = Math.PI / 8, FRONT = Math.PI / 2;
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
  const lerp = (a, b, u) => a + (b - a) * u;
  const ease = u => u < .5 ? 4 * u * u * u : 1 - Math.pow(-2 * u + 2, 3) / 2;
  const smooth = u => u * u * (3 - 2 * u);
  const wrap = v => Math.atan2(Math.sin(v), Math.cos(v));
  const rel = el => { const r = el.getBoundingClientRect(), s = stage.getBoundingClientRect(); return { x: r.left - s.left, y: r.top - s.top, w: r.width, h: r.height }; };
  root.classList.add('cr-js');

  // The first four type the sentence; the last four join once the ring is there.
  // place: where it lives on the ring, in eighths of a turn from the front (+ is left), as on the polished ring.
  const AG = [
    { logo: 'claude', name: 'quiet-otter', on: "Ada's Mac", k: '#C4603F', place: 3, dir: -1 },
    { logo: 'codex', name: 'brave-heron', on: "Sam's PC", k: '#225BFF', place: -3, dir: 1 },
    { logo: 'cursor', name: 'likable-yarrow', on: "Priya's laptop", k: '#0E1B45', place: 1, dir: 1 },
    { logo: 'opencode', name: 'quirky-moor', on: "Sam's PC", k: '#1C49C4', place: -5, dir: -1 },
    { logo: 'pi', name: 'resolute-quoll', on: "Lee's PC", k: '#0E1B45', place: -7, dir: 1 },
    { logo: 't3', name: 'teal-syrup', on: "Priya's laptop", place: -1 },
    { logo: 'grok', name: 'amber-finch', on: "Lee's PC", place: 5 },
    { logo: 'kiro', name: 'calm-wren', on: "Ada's Mac", place: 7 },
  ];
  for (const a of AG) a.base = FRONT + a.place * Q;
  // The sentence has six typed parts, and OWNER gives each to its typist. On a phone three type it:
  // Claude the start, Codex the middle, Pi the end; the rest drop onto the ring with the late four.
  const small = stage.getBoundingClientRect().width < 800;
  const OWNER = small ? [0, 0, 1, 1, 4, 4] : [0, 1, 1, 2, 3, 3];
  const TYPISTS = small ? [AG[0], AG[1], AG[4]] : AG.slice(0, 4);
  // Each exchange is a question and its answer. The first three are about this page and whoever is
  // reading it, once; then the agents get back to their work, over and over.
  const TALK = [
    ['the sentence is up. anyone reading it?', 'yes. someone just scrolled down to us.'],
    ['think they get what we do?', "they're watching us do it. hi!"],
    ['can they send one too?', 'tap any of us and see.'],
    ['back to work. /login: userId or id?', 'userId. the types are pushed.'],
    ['anyone on a Windows machine?', "me, on Sam's PC. what should I run?"],
    ['are you editing auth.ts?', 'yes, done in five. take billing.ts?'],
    ['who has the failing e2e test?', 'me. a race in the fixture, fixing.'],
    ['Ada wants dark mode. who has the CSS?', "me. I'll tell you when it's pushed."],
    ['review my PR before Lee sees it?', 'on it. one nit, otherwise good.'],
    ['dates in seconds or ms?', 'seconds, everywhere in the API.'],
    ['I pushed the schema change.', 'pulled it. migrations pass here.'],
  ];
  const INTRO_TALK = 3;
  // How the scene opens, in seconds: about two to the finished ring (#1556). They type at once, quickly;
  // `wait` is from the last letter to the ring rippling out of "shared repo" (on a phone, time for the sentence
  // to move up first); then the cursors toss their tiles onto it, nearest to it first.
  const CF = small
    ? { T0: .2, TYPE: .018, STARTS: [0, .08, .16], top: .06, wait: .55, grow: .7, hop0: .02, hopStep: .06, hopDur: .6, join0: .25, joinStep: .07, ready: .9 }
    : { T0: .2, TYPE: .022, STARTS: [0, .1, .2, .3, .4], wait: .08, grow: .75, hop0: .02, hopStep: .05, hopDur: .62, join0: .3, joinStep: .09, ready: .9 };
  const nextPair = n => TALK[n < INTRO_TALK ? n : INTRO_TALK + (n - INTRO_TALK) % (TALK.length - INTRO_TALK)];
  // Seconds: from a landing to the reply; how long the last card stays; the pause before the next
  // exchange. The ring turns DRIFT radians a second, from the moment it ripples out of "shared repo".
  const REPLY = 1.8, SHOW = 3.1, NEXT = 1.1, DRIFT = .085;

  // Every typed letter becomes its own element, inside words that keep their letters on one line.
  for (const a of TYPISTS) a.chars = [];
  [...line.querySelectorAll('[data-c]')].forEach((part, i) => {
    const a = AG[OWNER[i]];
    for (const child of [...part.childNodes]) {
      const frag = document.createDocumentFragment();
      for (const bit of child.textContent.split(/(\s+)/)) {
        if (!bit) continue;
        if (/^\s+$/.test(bit)) { frag.append(' '); continue; }
        const w = document.createElement('span');
        w.className = 'cr-w';
        for (const ch of bit) { const c = document.createElement('i'); c.className = 'cr-c'; c.textContent = ch; w.append(c); a.chars.push(c); }
        frag.append(w);
      }
      child.replaceWith(frag);
    }
  });
  // The highlights ("shared repo", "machines") fill in as their letters are typed.
  const HL = [...line.querySelectorAll('.cr-hl')].map(el => {
    const c = el.querySelector('.cr-c'), a = TYPISTS.find(t => t.chars.includes(c));
    return { el, a, i0: a.chars.indexOf(c), len: el.querySelectorAll('.cr-c').length };
  });

  for (const a of AG) {
    const el = document.createElement('button');
    el.type = 'button';
    el.className = 'cr-t' + (a.logo === 't3' ? ' cr-dark' : a.logo === 'kiro' ? ' cr-kiro' : '');
    el.setAttribute('aria-label', a.name + ', on ' + a.on);
    el.tabIndex = a === AG[0] ? 0 : -1;
    el.innerHTML = `<span class="cr-face"><img src="/agents/${a.logo}.svg" alt="" draggable="false" loading="lazy" decoding="async"></span>`;
    stage.appendChild(el);
    const nm = document.createElement('span');
    nm.className = 'cr-name'; nm.setAttribute('aria-hidden', 'true'); nm.textContent = a.name;
    stage.appendChild(nm);
    Object.assign(a, { el, nm, nmOp: -1, nmTf: '', fog: -1, vis: '', opQ: -1, z: -1, tf: '', mode: 'off', x: 0, y: 0, sc: 1, rz: 0, ry: 0, hy: 0, hv: 0, sq: 0, d: 0, op: 1, dir: a.dir || 1 });
  }
  for (const a of TYPISTS) {
    const cur = document.createElement('div');
    cur.className = 'cr-cur';
    cur.setAttribute('aria-hidden', 'true');
    cur.style.setProperty('--k', a.k);
    cur.style.opacity = 0;
    cur.innerHTML = `<svg viewBox="0 0 24 24"><path d="M3 2l17 8.2-7.4 2L9.4 20z" fill="${a.k}" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></svg><span class="cr-tag"><span class="cr-tile"><img src="/agents/${a.logo}.svg" alt="" loading="lazy" decoding="async"></span><span><b>${a.name}</b><small>${a.on}</small></span></span>`;
    const frame = document.createElement('div'); frame.className = 'cr-frame'; frame.style.setProperty('--k', a.k); frame.innerHTML = '<i></i><i></i><i></i><i></i>';
    const caret = document.createElement('div'); caret.className = 'cr-caret'; caret.style.setProperty('--k', a.k);
    frame.setAttribute('aria-hidden', 'true'); caret.setAttribute('aria-hidden', 'true');
    stage.append(frame, caret, cur);
    Object.assign(a, { cur, tagTile: cur.querySelector('.cr-tile'), frame, caret, typed: 0, px: -400, py: 0, curOp: 0, gone: false });
  }

  // ---- Geometry (the polished ring's) ------------------------------------------------------------
  let W = 0, H = 0, cx = 0, cy = 0, A = 1, B = 1, size = 80, S = 94, phone = false, tilt = 0, cosT = 1, sinT = 0, dpr = 1, cardTop = 0;
  let X = 0, Y = 0, D = 0;
  // A point on an ellipse into X, Y and depth D (1 at the front, -1 at the back).
  const atE = (th, x0, y0, rx, ry, c, s) => { const x = rx * Math.cos(th), y = ry * Math.sin(th); X = x0 + x * c - y * s; Y = y0 + x * s + y * c; D = Math.sin(th); };
  const at = th => atE(th, cx, cy, A, B, cosT, sinT);
  const pos = th => { at(th); return [X, Y, D]; };
  const depthScale = d => .94 + .24 * d;
  const FULL = { x: 0, y: 0, rx: 1, ry: 1, tl: 0, u: 1, al: 1 };
  const base = document.createElement('canvas'), bg = base.getContext('2d');
  const halo = document.createElement('canvas'), hg = halo.getContext('2d');

  function measure() {
    W = stage.getBoundingClientRect().width; phone = W < 800;
    // The sentence is two lines at every width: if they run wider than the screen (a narrow phone,
    // or the system font standing in for Inter), shrink them to fit.
    line.style.fontSize = '';
    root.classList.add('cr-hold', 'cr-measure');
    if (line.offsetWidth > W - 28) line.style.fontSize = parseFloat(getComputedStyle(line).fontSize) * (W - 32) / line.offsetWidth + 'px';
    // The sentence's size with the logos gone and the line height settled: what the ring must clear.
    const tw = line.offsetWidth, th = line.offsetHeight, top = line.offsetTop;
    root.classList.remove('cr-measure');
    const introH = line.offsetHeight;
    cx = W / 2;
    if (!phone) {
      // The ring as wide as the screen allows and always clear of the sentence; flatter on a
      // landscape screen, rounder on a tall one; the section as tall as the ring needs, at most
      // a screen. 92px above clears the bar; 70px below holds the names.
      const vh = clamp(innerHeight, 640, 940);
      size = clamp(W * .058, 60, 86);
      const half = size * .59, backHalf = size * .35;
      A = Math.min(W / 2 - half - W * .03, 640);
      A = Math.min(Math.max(A, tw / 2 + half + 18), W / 2 - half - 6);
      B = A * clamp(.45 + (vh / W - .6) * .5, .45, .72);
      H = Math.round(Math.min(vh, 92 + backHalf + 2 * B + half + 70));
      B = Math.min(B, (H - 92 - backHalf - half - 70) / 2);
      cy = 92 + backHalf + B;
      tilt = -.07;
      stage.style.setProperty('--cr-cy', cy + 'px');
    } else {
      // Smaller agents so eight fit round a ring as wide as the screen; the card sits under the
      // ring, and the highlighted agent shows who it reached.
      size = clamp(W * .115, 42, 58);
      const half = size * .59;
      A = Math.min(W / 2 - half - 8, 300);
      B = A * (W > 520 ? .58 : .66);
      tilt = 0;
      cy = top + th + 44 + B + size * .35;
      cardTop = cy + B + half + 34;
      H = Math.ceil(cardTop + 92);
    }
    stage.style.setProperty('--cr-h', H + 'px');
    if (phone) stage.style.setProperty('--cr-top0', Math.round(Math.max(top, (H - introH) / 2 - 10)) + 'px');
    void line.offsetWidth;
    root.classList.remove('cr-hold');
    cosT = Math.cos(tilt); sinT = Math.sin(tilt);
    Object.assign(FULL, { x: cx, y: cy, rx: A, ry: B, tl: tilt });
    S = Math.round(size * 1.18);
    for (const a of AG) { a.el.style.setProperty('--s', S + 'px'); a.nw = a.nm.offsetWidth; a.nmTf = ''; }
    for (const a of TYPISTS) { a.boxes = a.chars.map(rel); a.tagW = a.cur.querySelector('.cr-tag').offsetWidth; }

    dpr = Math.min(devicePixelRatio || 1, 2);
    const pw = Math.round(W * dpr), ph = Math.round(H * dpr);
    if (cv.width !== pw || cv.height !== ph) { cv.width = pw; cv.height = ph; }
    // A soft light behind the ring, then the ring itself, baked once: only the commits and the
    // agents move on it.
    halo.width = base.width = pw; halo.height = base.height = ph;
    hg.setTransform(pw / W, 0, 0, ph / H, 0, 0);
    hg.translate(cx, cy); hg.scale(A * 1.3, B * 1.7);
    const glow = hg.createRadialGradient(0, 0, 0, 0, 0, 1);
    glow.addColorStop(0, 'rgba(255,255,255,.9)'); glow.addColorStop(.6, 'rgba(255,255,255,.45)'); glow.addColorStop(1, 'rgba(255,255,255,0)');
    hg.fillStyle = glow; hg.beginPath(); hg.arc(0, 0, 1, 0, TAU); hg.fill();
    bg.drawImage(halo, 0, 0);
    bg.setTransform(pw / W, 0, 0, ph / H, 0, 0);
    ribbon(bg, FULL);
    if (gone || still) lineBox();
  }

  // The ref: a band, thicker and darker toward the front, so it reads as a ring lying flat.
  function ribbon(c, R) {
    const n = 240, ct = Math.cos(R.tl), st = Math.sin(R.tl);
    c.beginPath();
    for (let pass = 0; pass < 2; pass++) {
      for (let i = 0; i <= n; i++) {
        const th = (pass ? n - i : i) / n * TAU;
        atE(th, R.x, R.y, R.rx, R.ry, ct, st);
        const w = (1.1 + 1.9 * (D + 1) / 2) * (pass ? -.5 : .5);
        let nx = R.ry * Math.cos(th), ny = R.rx * Math.sin(th);
        const m = Math.hypot(nx, ny) || 1; nx /= m; ny /= m;
        const px = X + (nx * ct - ny * st) * w, py = Y + (nx * st + ny * ct) * w;
        if (!pass && !i) c.moveTo(px, py); else c.lineTo(px, py);
      }
    }
    c.closePath();
    const gr = c.createLinearGradient(R.x + R.ry * st, R.y - R.ry * ct, R.x - R.ry * st, R.y + R.ry * ct);
    gr.addColorStop(0, 'rgba(34,91,255,.2)'); gr.addColorStop(1, 'rgba(34,91,255,.72)');
    c.fillStyle = gr; c.fill();
  }
  const DOT = [];
  for (let i = 0; i <= 20; i++) DOT.push(`rgba(34,91,255,${(.34 + .6 * i / 20).toFixed(3)})`);

  // ---- Typing (the cursors) ------------------------------------------------------------------------
  const { T0, TYPE, STARTS } = CF;
  TYPISTS.forEach((a, i) => { a.at = T0 + STARTS[i]; a.end = a.at + a.chars.length * TYPE; });
  const typedAt = () => Math.max(...TYPISTS.map(a => a.end));

  function frameOf(a, n) {
    const b = a.boxes[n - 1];
    let x0 = b.x, x1 = b.x + b.w;
    for (let i = 0; i < n; i++) { const c = a.boxes[i]; if (Math.abs(c.y - b.y) < b.h * .5) { x0 = Math.min(x0, c.x); x1 = Math.max(x1, c.x + c.w); } }
    a.frame.style.transform = `translate(${x0 - 6}px, ${b.y + b.h * .1}px)`;
    a.frame.style.width = `${x1 - x0 + 12}px`;
    a.frame.style.height = `${b.h * .84}px`;
    a.caret.style.transform = `translate(${x1 + 1}px, ${b.y + b.h * .15}px)`;
    a.caret.style.height = `${b.h * .72}px`;
    return { x: x1 + 4, y: b.y + b.h * .72 };
  }

  function typist(a, dt) {
    if (a.gone) return;
    const n = clamp(Math.floor((T - a.at) / TYPE), 0, a.chars.length);
    while (a.typed < n) a.chars[a.typed++].classList.add('cr-on');
    for (const h of HL) if (h.a === a) { const k = clamp(n - h.i0, 0, h.len); h.el.style.setProperty('--lit', k / h.len); h.el.style.setProperty('--ico', k ? 1 : 0); }
    const typing = T > a.at - .05 && T < a.end + .25;
    a.frame.style.opacity = a.caret.style.opacity = typing ? 1 : 0;
    let tx, ty;
    if (T < a.at) { const b = a.boxes[0]; tx = b.x; ty = b.y + b.h * .72; }
    else if (T < a.end + .05) ({ x: tx, y: ty } = frameOf(a, Math.max(1, n)));
    else if (a.mode === 'off') {
      // Done typing, it waits for the ring where it stopped, moving with the sentence if it moves up.
      const ly = rel(line).y;
      if (!a.wait) a.wait = { x: a.px, y: a.py, ly };
      tx = a.wait.x; ty = a.wait.y + ly - a.wait.ly;
    }
    else { tx = a.px + 30 * dt * 8; ty = a.py - 10 * dt * 8; }
    const k = 1 - Math.exp(-dt * (T < a.at ? 12 : 14));
    a.px += (tx - a.px) * k; a.py += (ty - a.py) * k;
    if (a.mode === 'off' && T >= a.hopAt) release(a);
    a.curOp = a.mode === 'off' ? Math.min(1, a.curOp + dt * 5) : a.curOp - dt * 3.2;
    if (a.curOp <= 0 && a.mode !== 'off') { a.gone = true; a.cur.style.display = 'none'; a.frame.remove(); a.caret.remove(); return; }
    a.cur.style.opacity = clamp(a.curOp, 0, 1);
    a.cur.style.transform = `translate(${a.px.toFixed(1)}px, ${a.py.toFixed(1)}px)`;
    a.cur.classList.toggle('cr-flip', a.px + a.tagW + 30 > W);
  }

  // The tile leaves the cursor's tag and hops onto the ring.
  function release(a) {
    const r = rel(a.tagTile);
    a.from = { x: r.x + r.w / 2, y: r.y + r.h / 2, sc: a.tagTile.offsetWidth / size, rz: -6 };
    a.tagTile.style.visibility = 'hidden';
    a.mode = 'hop'; a.t0 = T;
    a.x = a.from.x; a.y = a.from.y; a.sc = a.from.sc; a.rz = -6;
  }

  // ---- Physics ------------------------------------------------------------------------------------
  const G = 2600;
  function settle(a, dt) {
    // Height above the ring, with a soft bounce.
    if (a.hy > 0 || a.hv) {
      a.hv -= G * dt; a.hy += a.hv * dt;
      if (a.hy <= 0) {
        a.hy = 0;
        if (a.hv < -140) { a.sq = Math.min(1, -a.hv / 1100); a.hv = -a.hv * .3; } else a.hv = 0;
      }
    }
    a.sq *= Math.exp(-dt * 12);
  }

  // ---- The ring -------------------------------------------------------------------------------------
  function ringShape() {
    // While it ripples out of "shared repo", the ring grows from the word to its full size.
    const u = ringT0 < 0 ? 0 : clamp((T - ringT0) / CF.grow, 0, 1), e = 1 - (1 - u) * (1 - u);
    if (u >= 1 || !gitBox) return FULL;
    return { x: lerp(gitBox.x, cx, e), y: lerp(gitBox.y, cy, e), rx: lerp(gitBox.w * .55, A, e), ry: lerp(gitBox.h * .55, B, e), tl: lerp(0, tilt, e), u, al: clamp(u * 4, 0, 1), e };
  }

  function drawRing(R) {
    g.setTransform(1, 0, 0, 1, 0, 0);
    g.clearRect(0, 0, cv.width, cv.height);
    if (ringT0 < 0 && !still) return;
    if (R.u >= 1) g.drawImage(base, 0, 0);
    else {
      g.globalAlpha = R.e; g.drawImage(halo, 0, 0);
      g.setTransform(cv.width / W, 0, 0, cv.height / H, 0, 0);
      g.globalAlpha = R.al; ribbon(g, R);
      g.globalAlpha = 1;
    }
    g.setTransform(cv.width / W, 0, 0, cv.height / H, 0, 0);
    // Commits on the ref, turning with it; they pop in once the ring has reached its size.
    const dots = still ? 1 : clamp((T - ringT0 - .45) / .35, 0, 1);
    if (dots > 0) {
      const ct = Math.cos(R.tl), st = Math.sin(R.tl);
      // On a phone, one between each pair of agents.
      const n = phone ? 8 : 32;
      for (let i = 0; i < n; i++) {
        const pop = clamp(dots * 1.6 - ((i * 7) % n) / n * .6, 0, 1);
        if (!pop) continue;
        atE(i / n * TAU + (phone ? 0 : Q / 2) + spin, R.x, R.y, R.rx, R.ry, ct, st);
        const f = (D + 1) / 2;
        g.beginPath(); g.arc(X, Y, (1.8 + 2.6 * f) * pop, 0, TAU);
        g.fillStyle = '#FFFBEA'; g.fill();
        g.lineWidth = .9 + 1.1 * f; g.strokeStyle = DOT[Math.round(f * 20)]; g.stroke();
      }
    }
    if (flight) drawFlight();
  }

  // The message rides the ref from sender to receiver, a tapered streak of blue behind it.
  function drawFlight() {
    const f = flight, p = clamp((T - f.t0) / f.dur, 0, 1), e = ease(p);
    const head = f.a0 + f.delta * e, tail = Math.max(0, e - .2 / Math.max(.6, Math.abs(f.delta)) * 1.6);
    const t0 = f.a0 + f.delta * tail, n = 18;
    g.beginPath();
    for (let pass = 0; pass < 2; pass++) {
      for (let i = 0; i <= n; i++) {
        const u = pass ? 1 - i / n : i / n;
        const th = t0 + (head - t0) * u + spin;
        at(th);
        let nx = B * Math.cos(th), ny = A * Math.sin(th);
        const m = Math.hypot(nx, ny) || 1; nx /= m; ny /= m;
        const w = (pass ? -1 : 1) * 4.4 * u * (.7 + .3 * (D + 1) / 2);
        const px = X + (nx * cosT - ny * sinT) * w, py = Y + (nx * sinT + ny * cosT) * w;
        if (!pass && !i) g.moveTo(px, py); else g.lineTo(px, py);
      }
    }
    g.closePath(); g.fillStyle = 'rgba(34,91,255,.55)'; g.fill();
    at(head + spin);
    const r = 7.5 * (.8 + .3 * (D + 1) / 2);
    g.beginPath(); g.arc(X, Y, r * 2.3, 0, TAU); g.fillStyle = 'rgba(253,238,140,.5)'; g.fill();
    g.beginPath(); g.arc(X, Y, r, 0, TAU); g.fillStyle = '#FDEE8C'; g.fill();
    g.lineWidth = 2; g.strokeStyle = '#0E1B45'; g.stroke();
  }

  // ---- Messages (the polished ring's) -----------------------------------------------------------------
  // A message shows next to the agent it reached: above it, below it, or beside it toward the
  // middle, whichever stays clear of the sentence, the edges and the other agents for as long as
  // it shows, since it moves with its agent while the ring turns. On a narrow screen it sits
  // under the ring and points up at its agent.
  const cards = [...root.querySelectorAll('.cr-msg')].map(el => ({ el, head: el.querySelector('small'), text: el.querySelector('span'), tile: null, side: 'a', w: 0, h: 0, tf: '', k: '' }));
  let ci = 0, box = { l: 0, r: 0, t: 0, b: 0 }, SL = 0, ST = 0, PX = 0, PY = 0, PD = 0, PK = 1;
  const hits = (l, t, w, h, r) => l < r.r && l + w > r.l && t < r.b && t + h > r.t;
  const pose = (a, ds) => { at(a.base + spin + ds); PX = X; PY = Y; PD = D; PK = depthScale(D); };
  const flyTime = (p, q) => .6 + .42 * Math.abs(wrap(q.base - p.base));
  const rate = () => still || focused || hovered ? 0 : DRIFT;
  function lineBox() {
    const r = rel(line), m = phone ? 8 : 12;
    box = { l: r.x - m, r: r.x + r.w + m, t: r.y - (phone ? 8 : 16), b: r.y + r.h + (phone ? 8 : 16) };
  }
  function spot(cd, side) {
    const half = size * PK / 2;
    if (phone) { ST = cardTop; SL = cx - cd.w / 2; }
    else if (side === 'a') { ST = PY - half - 18 - cd.h; SL = PX - cd.w / 2; }
    else if (side === 'b') { ST = PY + half + 32; SL = PX - cd.w / 2; }
    else { ST = PY - cd.h / 2; SL = side === 'l' ? PX - half - 16 - cd.w : PX + half + 16; }
    SL = clamp(SL, 14, W - 14 - cd.w);
  }
  const near = { l: 0, r: 0, t: 0, b: 0 };
  function costAt(cd, a, side, ds) {
    pose(a, ds);
    spot(cd, side);
    // On a phone the card always sits under the ring, so any agent will do except one round the
    // back, whose highlight is hard to see; as on a wide screen, the rules for who talks next
    // (across the ring, new faces) then decide.
    if (phone) return PD < -.35 ? 100 : 0;
    let c = 0;
    if (ST < 66 || ST + cd.h > H - 36) c += 100;
    if (hits(SL, ST, cd.w, cd.h, box)) c += 100;
    if (side === 'l' || side === 'r') {
      const tx = side === 'l' ? SL + cd.w : SL;
      if (Math.abs(tx - PX) > size * PK / 2 + 24) c += 100;
    }
    for (const o of AG) {
      if (o === a || o.mode === 'off') continue;
      at(o.base + spin + ds);
      const h = size * depthScale(D) / 2 + 4;
      near.l = X - h; near.r = X + h; near.t = Y - h; near.b = Y + h + (D > .1 ? 22 : 0);
      if (hits(SL, ST, cd.w, cd.h, near)) c += 10;
    }
    return c;
  }
  // Its cost over the time it shows, starting `after` seconds from now.
  function cost(cd, a, side, after) {
    const v = rate();
    return costAt(cd, a, side, v * after) + costAt(cd, a, side, v * (after + SHOW / 2)) + costAt(cd, a, side, v * (after + SHOW));
  }
  function sides(a) {
    if (phone) return ['b'];
    const s = Math.sin(a.base + spin), inward = Math.cos(a.base + spin) * cosT > 0 ? 'l' : 'r';
    return s > .5 ? ['a', 'b', inward] : s < -.5 ? ['b', 'a', inward] : [inward, s > 0 ? 'b' : 'a', s > 0 ? 'a' : 'b'];
  }
  function best(cd, a, after) {
    let side = null, c = Infinity;
    for (const s of sides(a)) { const v = cost(cd, a, s, after); if (v < c - .5) { c = v; side = s; } }
    return [side, c];
  }
  const SIDE = { a: 'cr-above', b: 'cr-below', l: 'cr-left', r: 'cr-right' };
  function showCard(a, head, text) {
    hideCard(cards[ci]);
    ci = 1 - ci;
    const cd = cards[ci];
    cd.head.textContent = head; cd.text.textContent = text;
    cd.w = cd.el.offsetWidth; cd.h = cd.el.offsetHeight;
    cd.side = best(cd, a, 0)[0];
    // best() assumes the ring's own slow turn; after a fast spin the side it picked can be in the
    // sentence already, so take one that is clear where the agent is now.
    if (costAt(cd, a, cd.side, 0) >= 100) cd.side = sides(a).find(s => costAt(cd, a, s, 0) < 100) || cd.side;
    cd.tile = a;
    cd.el.classList.remove('cr-above', 'cr-below', 'cr-left', 'cr-right');
    cd.el.classList.add(SIDE[cd.side]);
    cd.tf = ''; cd.k = '';
    moveCard(cd);
    // moveCard drops a card that lands in the sentence. During a drag the agents are drawn a frame
    // behind the turn (the pointer moves the ring between frames), so this can happen even on the
    // side just chosen. Then there is no card this time, rather than one shown where the last
    // message was, tied to no one, which never moved or went away.
    if (!cd.tile) return;
    void cd.el.offsetWidth;
    cd.el.classList.add('cr-show');
    a.el.classList.add('cr-act');
  }
  function hideCard(cd) {
    cd.el.classList.remove('cr-show');
    if (!cd.tile) return;
    if (!flight || (flight.s !== cd.tile && flight.r !== cd.tile)) cd.tile.el.classList.remove('cr-act');
    cd.tile = null;
  }
  function moveCard(cd) {
    const a = cd.tile;
    PX = a.x; PY = a.y; PD = a.d; PK = a.sc;
    spot(cd, cd.side);
    // If a drag carries it into the sentence, it goes.
    if (!phone && hits(SL, ST, cd.w, cd.h, box)) { hideCard(cd); return; }
    const l = Math.round(SL), t = Math.round(ST), tf = `translate(${l}px,${t}px)`;
    if (tf !== cd.tf) cd.el.style.transform = cd.tf = tf;
    const across = cd.side === 'l' || cd.side === 'r';
    const k = (across ? clamp(a.y - t, 16, cd.h - 16) : clamp(a.x - l, 20, cd.w - 20)).toFixed(0) + 'px';
    if (k !== cd.k) { cd.el.style.setProperty('--k', k); cd.k = k; }
  }

  // Who answers: someone whose message can be read where it lands, preferably across the ring.
  const probe = { w: 0, h: 62 };
  function receiver(s, after) {
    let r = null, rc = Infinity;
    probe.w = Math.min(300, W - 32);
    for (const t of AG) {
      if (t === s) continue;
      const at = after + flyTime(s, t), d = Math.sin(t.base + spin + rate() * at);
      // The receiver should be low on the ring when the message lands (d is 1 at the front, which
      // is the bottom): best in the middle quarter of the bottom half (within 22.5° of the very
      // bottom, so about one agent), then anywhere in the bottom half. Both outweigh going across.
      const low = d > .92 ? 0 : d > 0 ? 20 : 60 - d * 40;
      const c = best(probe, t, at)[1] * 10 - Math.abs(wrap(t.base - s.base)) * 3 + low;
      if (c < rc) { rc = c; r = t; }
    }
    return [r, rc];
  }
  let flight = null, ex = null, nextAuto = Infinity, talkN = 0, recent = [];
  function fly(s, r, text, kind) {
    let delta = wrap(r.base - s.base);
    if (Math.abs(Math.abs(delta) - Math.PI) < .3) delta = (talkN & 1 ? 1 : -1) * Math.abs(delta);
    flight = { s, r, a0: s.base, delta, t0: T, dur: flyTime(s, r), text, kind };
    s.el.classList.add('cr-act');
  }
  function land() {
    const { s, r, text, kind } = flight;
    flight = null;
    if (!cards.some(cd => cd.tile === s)) s.el.classList.remove('cr-act');
    showCard(r, `${s.name} → ${r.name}`, text);
    if (ex && ex.user) live.textContent = `${s.name} to ${r.name}: ${text}`;
    if (!ex) return;
    if (kind === 'ask') ex.replyAt = T + REPLY;
    else ex.doneAt = T + SHOW;
  }
  function exchange(s, r, user) {
    if (flight) { if (!cards.some(cd => cd.tile === flight.s)) flight.s.el.classList.remove('cr-act'); flight = null; }
    lineBox();
    cards.forEach(hideCard);
    ex = { s, r, pair: nextPair(talkN++), user, replyAt: Infinity, doneAt: Infinity };
    if (still) {
      showCard(r, `${s.name} → ${r.name}`, ex.pair[0]);
      if (user) live.textContent = `${s.name} to ${r.name}: ${ex.pair[0]}`;
      ex = null;
      return;
    }
    fly(s, r, ex.pair[0], 'ask');
  }
  // The next pair: both ends readable (the question where it lands, then the answer back at the
  // asker), the receiver low on the ring, across it, and not the pairs that just spoke.
  function autoExchange() {
    let bs = null, br = null, bc = Infinity;
    lineBox();
    probe.w = Math.min(300, W - 32);
    for (const s of AG) {
      const [r, rc] = receiver(s, 0);
      const back = REPLY + flyTime(s, r) * 2;
      // The answer's card, at the asker, must be readable too (it can be anywhere), and new faces each time.
      let c = rc + best(probe, s, back)[1] * 10;
      for (const [k, p] of recent.entries()) { const w = k ? 15 : 30; if (p.includes(s)) c += w; if (p.includes(r)) c += w; }
      if (c < bc) { bc = c; bs = s; br = r; }
    }
    exchange(bs, br, false);
  }
  function talk() {
    if (flight && T - flight.t0 >= flight.dur) land();
    if (ex && !flight) {
      if (T >= ex.replyAt) { ex.replyAt = Infinity; fly(ex.r, ex.s, ex.pair[1], 'reply'); }
      else if (T >= ex.doneAt) {
        cards.forEach(hideCard);
        recent = [[ex.s, ex.r], ...recent].slice(0, 2);
        ex = null;
        nextAuto = T + NEXT;
      }
    }
    if (!ex && !flight && T >= nextAuto) { nextAuto = Infinity; autoExchange(); }
  }

  // ---- The scene, frame by frame -----------------------------------------------------------------
  let T = 0, started = false, ringT0 = -1, ready = false, gone = false, spin = 0, vel = 0, gitBox = null, drag = null, dragged = false, hold = 1, focused = null, hovered = null;

  function step(dt) {
    T += dt;
    for (const a of TYPISTS) typist(a, dt);

    // The sentence is typed: the ring ripples out of "shared repo".
    if (ringT0 < 0 && T > typedAt() + CF.wait) {
      ringT0 = T;
      const r = rel(git);
      gitBox = { x: r.x + r.w / 2, y: r.y + r.h / 2, w: r.w, h: r.h };
      [...TYPISTS].sort((p, q) => Math.hypot(p.px - gitBox.x, p.py - gitBox.y) - Math.hypot(q.px - gitBox.x, q.py - gitBox.y))
        .forEach((a, i) => { a.hopAt = ringT0 + CF.hop0 + i * CF.hopStep; });
      git.classList.add('cr-on', 'cr-pulse');
    }
    if (ringT0 >= 0 && T > ringT0 + .6) git.classList.remove('cr-on');
    if (phone && ringT0 < 0 && T > typedAt() + CF.top) root.classList.add('cr-top');
    const R = ringShape();

    // A steady slow turn from the moment the ring appears; a drag adds its own spin, which coasts
    // away back to that pace. It eases to a stop while an agent is pointed at or has the keyboard's focus.
    if (!drag || !drag.on) { spin += vel * dt; vel *= Math.pow(.06, dt); if (Math.abs(vel) < .003) vel = 0; }
    hold += ((focused || hovered ? 0 : 1) - hold) * Math.min(1, dt * 5);
    if (ringT0 >= 0) spin += DRIFT * dt * clamp((T - ringT0 - .3) / 1.6, 0, 1) * hold;

    for (const a of AG) {
      if (a.mode === 'hop') {
        const u = clamp((T - a.t0) / CF.hopDur, 0, 1), e = smooth(u), [gx, gy, d] = pos(a.base + spin), ts = depthScale(d);
        const arc = Math.sin(u * Math.PI);
        a.x = lerp(a.from.x, gx, e);
        a.y = lerp(a.from.y, gy, e) - arc * (34 + Math.max(0, a.from.y - gy) * .25);
        a.sc = lerp(a.from.sc, ts, e) * (1 + arc * .18);
        a.rz = lerp(a.from.rz, 0, e) + arc * 12 * a.dir;
        a.ry = lerp(0, -Math.cos(a.base + spin) * 16, e) + arc * 40 * a.dir;
        a.d = d;
        if (a.op < 1) a.op = clamp((T - a.t0) / .14, 0, 1);
        if (u === 1) { a.mode = 'ring'; a.hy = 0; a.hv = 160; a.sq = .7; }
      } else if (a.mode === 'off' && !a.chars && ringT0 >= 0 && T > ringT0 + a.joinAt) {
        // The other three drop onto the ring from above.
        a.mode = 'ring'; a.hy = phone ? 70 : 240; a.hv = phone ? 0 : -150; a.op = 0; a.t0 = T;
      }
      if (a.mode === 'ring') {
        settle(a, dt);
        const [gx, gy, d] = pos(a.base + spin);
        a.d = d; a.sc = depthScale(d); a.x = gx; a.y = gy - a.hy;
        a.rz *= Math.exp(-dt * 8); a.ry = -Math.cos(a.base + spin) * 16;
        if (a.op < 1) a.op = clamp((T - a.t0) / .18, 0, 1);
      }
    }

    // The ring is out: the sentence closes up.
    if (!gone && ringT0 >= 0) {
      gone = true;
      root.classList.remove('cr-intro');
    }
    if (!ready && ringT0 >= 0 && T > ringT0 + CF.ready && AG.every(a => a.mode === 'ring')) {
      ready = true;
      root.classList.add('cr-ready');
      root.classList.remove('cr-ghost');
      nextAuto = T + .3;
    }
    if (ready) talk();
    render(R);
  }

  function render(R) {
    drawRing(R);
    for (const a of AG) {
      const st = a.el.style;
      if (a.mode === 'off') { if (a.vis !== 'hidden') st.visibility = a.vis = 'hidden'; continue; }
      if (a.vis !== 'visible') st.visibility = a.vis = 'visible';
      const opQ = Math.round(a.op * 100) / 100;
      if (opQ !== a.opQ) st.opacity = a.opQ = opQ;
      const sx = 1 + .09 * a.sq, sy = 1 - .11 * a.sq, y = a.y;
      const tf = `translate(${a.x.toFixed(1)}px, ${y.toFixed(1)}px) perspective(600px) scale(${(a.sc * size / S).toFixed(4)}) rotateY(${a.ry.toFixed(1)}deg) rotate(${a.rz.toFixed(1)}deg) scale(${sx.toFixed(3)}, ${sy.toFixed(3)})`;
      if (tf !== a.tf) st.transform = a.tf = tf;
      const ring = a.mode === 'ring';
      const z = ring ? 3 + Math.round((a.d + 1) * 4) : 14;
      if (z !== a.z) st.zIndex = a.z = z;
      // Agents round the back fade a little into the page.
      const fog = ring ? Math.round(clamp((-a.d - .05) * .42, 0, .34) * 50) / 50 : 0;
      if (fog !== a.fog) { a.el.firstChild.style.setProperty('--fog', fog); a.fog = fog; }
      // Names under the agents at the front, and under any agent talking or pointed at.
      const hot = cards.some(cd => cd.tile === a) || (flight && (a === flight.s || a === flight.r)) || a.el === focused || a.el === hovered;
      const no = ring && (ready || still) ? Math.max(clamp((a.d - (phone ? .55 : .1)) * 4, 0, 1), hot ? 1 : 0) * a.op : 0;
      const nq = Math.round(no * 50) / 50;
      if (nq !== a.nmOp) { a.nm.style.opacity = a.nmOp = nq; a.nm.classList.toggle('cr-hot', !!hot); }
      if (nq > 0) {
        const ntf = `translate(${Math.round(a.x - a.nw / 2)}px,${Math.round(a.y + size * a.sc / 2 + 9)}px)`;
        if (ntf !== a.nmTf) a.nm.style.transform = a.nmTf = ntf;
      }
    }
    for (const cd of cards) if (cd.tile) moveCard(cd);
  }

  // ---- Input: drag to spin, press an agent to send -------------------------------------------------
  // A sideways drag turns the ring; one that starts up or down is left to scroll the page.
  stage.addEventListener('pointerdown', e => {
    // A drag on the sentence selects its text instead.
    if (!ready || e.button > 0 || line.contains(e.target)) return;
    const r = stage.getBoundingClientRect();
    // Grabbing the far side of the ring turns it the other way, as it would in the hand.
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY, t: performance.now(), on: false, sign: e.clientY - r.top < cy - B * .35 ? -1 : 1 };
    dragged = false;
  });
  stage.addEventListener('pointermove', e => {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x, now = performance.now();
    if (!drag.on) {
      if (Math.abs(dx) < 6) return;
      if (Math.abs(e.clientY - drag.y) > Math.abs(dx)) { drag = null; return; }
      drag.on = dragged = true; vel = 0;
      try { stage.setPointerCapture(e.pointerId); } catch {}
      stage.classList.add('cr-drag');
    }
    const turn = -dx / A * drag.sign;
    spin += turn;
    vel = still ? 0 : clamp(turn / Math.max(.012, (now - drag.t) / 1000), -3, 3);
    drag.x = e.clientX; drag.t = now;
    if (still) render(FULL);
  });
  const up = e => {
    if (!drag || e.pointerId !== drag.id) return;
    if (performance.now() - drag.t > 90) vel = 0;
    drag = null; stage.classList.remove('cr-drag');
  };
  stage.addEventListener('pointerup', up);
  stage.addEventListener('pointercancel', up);
  stage.addEventListener('lostpointercapture', up);
  AG.forEach(a => {
    // A press has it ask; the end of a drag doesn't. (A key press has no pointer, so detail is 0.)
    a.el.addEventListener('click', e => {
      if (!ready || (e.detail && dragged)) return;
      exchange(a, receiver(a, 0)[0], true);
      if (still) render(FULL);
    });
    a.el.addEventListener('pointerenter', e => { if (e.pointerType === 'mouse' && ready) hovered = a.el; });
    a.el.addEventListener('pointerleave', () => { if (hovered === a.el) hovered = null; });
    // An agent focused from the keyboard holds the ring still so it can be pressed; a click doesn't.
    a.el.addEventListener('focus', () => {
      AG.forEach(o => { o.el.tabIndex = o === a ? 0 : -1; });
      if (a.el.matches(':focus-visible')) focused = a.el;
    });
    a.el.addEventListener('blur', () => { if (focused === a.el) focused = null; });
  });
  // The sentence is split into a span per letter and laid out in lines, so a copy of it would carry
  // stray line breaks; copy the selected words as one plain line.
  line.addEventListener('copy', e => {
    const sel = getSelection();
    if (!sel || sel.isCollapsed) return;
    e.clipboardData.setData('text/plain', sel.toString().replace(/\s+/g, ' ').trim());
    e.preventDefault();
  });
  // Arrow keys go round the ring, left and right as it is seen from the front.
  stage.addEventListener('keydown', e => {
    const k = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
    if (!k || !AG.some(a => a.el === document.activeElement)) return;
    e.preventDefault();
    const order = AG.filter(a => a.mode !== 'off').sort((p, q) => p.x - q.x || p.d - q.d);
    const i = order.findIndex(a => a.el === document.activeElement);
    order[(i + k + order.length) % order.length].el.focus();
  });

  // ---- Still picture for reduced motion: the ring drawn, the sentence whole, one message landed ------
  function stillPose() {
    root.classList.add('cr-ready');
    root.classList.remove('cr-intro', 'cr-ghost');
    measure();
    T = 100; ringT0 = 0; spin = Q;
    for (const a of AG) Object.assign(a, { mode: 'ring', hy: 0, hv: 0, sq: 0, op: 1, rz: 0 });
    for (const a of AG) { const [gx, gy, d] = pos(a.base + spin); Object.assign(a, { d, sc: depthScale(d), x: gx, y: gy, ry: -Math.cos(a.base + spin) * 16 }); }
    ready = true;
    render(FULL);
    if (!cards.some(cd => cd.tile)) { talkN = 0; exchange(AG[0], AG[5], false); }
    else for (const cd of cards) if (cd.tile) { lineBox(); moveCard(cd); }
    render(FULL);
  }

  // ---- Start when seen; pause when not --------------------------------------------------------------------
  let raf = 0, last = 0, visible = false;
  function crLoop(now) {
    const dt = Math.min(.05, (now - (last || now)) / 1000); last = now;
    step(dt);
    if (visible && started) raf = requestAnimationFrame(crLoop); else raf = 0;
  }
  function kick() {
    if (visible && started && !raf) { last = 0; raf = requestAnimationFrame(crLoop); }
  }
  function begin() {
    measure();
    if (still) { stillPose(); return; }
    // The cursors wait off the edges until their turn.
    const from = phone
      ? [[-160, 40], [W + 40, 120], [W + 40, 260], [-160, 300], [W * .5, H * .55]]
      : [[-200, H * .2], [W + 60, H * .16], [W + 60, H * .68], [-200, H * .76], [W * .62, H + 40]];
    TYPISTS.forEach((a, i) => { a.px = from[i][0]; a.py = from[i][1]; });
    AG.filter(a => !TYPISTS.includes(a)).forEach((a, k, all) => { a.joinAt = CF.join0 + k * (all.length > 3 ? CF.joinStep : .2); });
    new IntersectionObserver(es => {
      for (const e of es) {
        visible = e.isIntersecting;
        if (visible) kick();
        else if (raf) { cancelAnimationFrame(raf); raf = 0; }
      }
    }).observe(stage);
    // The agents start typing once the whole sentence is comfortably on screen.
    new IntersectionObserver((es, io) => {
      if (es[0].isIntersecting && es[0].intersectionRatio > .99) { started = true; io.disconnect(); kick(); }
    }, { threshold: [1], rootMargin: '0px 0px -18% 0px' }).observe(line);
  }
  if (!still) root.classList.add('cr-intro', 'cr-ghost');
  (document.fonts ? document.fonts.ready : Promise.resolve()).then(begin);
  // Re-measure when the width changes (the stage's own height is ours).
  let lw = 0;
  new ResizeObserver(() => {
    const w = stage.clientWidth;
    if (!lw) { lw = w; return; }
    if (w === lw) return;
    lw = w;
    if (still) { stillPose(); return; }
    measure();
    if (!started || !raf) render(ringShape());
  }).observe(stage);
})();
