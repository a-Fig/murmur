// Homepage interactions for murmur.afig.dev (loaded deferred so hero paints immediately).

(() => {
  // The eyes of the hero's two marks look at the pointer, a few of the mark's own units at most.
  // data-look is the drawing's width and, for each pair of eyes, its centre and reach. On a touch
  // screen they look at the finger, and while the page scrolls, the way it is going (#1595); a
  // moment after either, they look ahead again. Nothing moves with reduced motion.
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  // The marks are found once the page is parsed: this runs in the hero, before the end's mark exists.
  let marks = [];
  const find = () => {
    marks = [...document.querySelectorAll('.st svg[data-look], .end svg[data-look]')].map(svg => {
      const [vb, l, r] = svg.dataset.look.split(';');
      return { svg, vb: +vb, eyes: [l, r].map((e, i) => [svg.querySelectorAll('.st-eye')[i], ...e.split(',').map(Number)]) };
    });
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', find); else find();
  let at = null, queued = false, near = 40;
  const aim = () => {
    queued = false;
    for (const m of marks) {
      const b = m.svg.getBoundingClientRect();
      if (!b.width || b.bottom < 0) continue;
      const s = b.width / m.vb;
      for (const [g, cx, cy, max] of m.eyes) {
        if (!at) { g.style.transform = ''; continue; }
        const dx = at[0] - (b.left + cx * s), dy = at[1] - (b.top + cy * s), d = Math.hypot(dx, dy) || 1;
        const reach = Math.min(1, d / (max * s * near)) * max;
        g.style.transform = 'translate(' + (dx / d * reach).toFixed(2) + 'px,' + (dy / d * reach).toFixed(2) + 'px)';
      }
    }
  };
  const look = p => { at = p; if (!queued) { queued = true; requestAnimationFrame(aim); } };
  addEventListener('pointermove', e => { if (e.pointerType !== 'touch') { near = 40; look([e.clientX, e.clientY]); } }, { passive: true });
  document.documentElement.addEventListener('pointerleave', () => look(null));
  // A finger is close to a mark far more often than a pointer on a wide screen is, so the eyes
  // reach their full turn sooner.
  let rest = 0, lastY = scrollY;
  const soon = ms => { clearTimeout(rest); rest = setTimeout(() => look(null), ms); };
  const finger = e => { const t = e.touches[0]; if (t) { near = 12; clearTimeout(rest); look([t.clientX, t.clientY]); } };
  addEventListener('touchstart', finger, { passive: true });
  addEventListener('touchmove', finger, { passive: true });
  addEventListener('touchend', () => soon(1400), { passive: true });
  if (matchMedia('(hover: none)').matches) addEventListener('scroll', () => {
    const dy = scrollY - lastY; lastY = scrollY;
    if (Math.abs(dy) < 2) return;
    near = 12; look([innerWidth / 2, dy > 0 ? innerHeight * 1.6 : -innerHeight * .6]); soon(900);
  }, { passive: true });
})();


(() => {
  // The hero's tiles lean toward the pointer, up to 14px times each tile's --z.
  // Nothing moves on a touch screen or with reduced motion.
  const float = document.querySelector('.st-float');
  if (!float || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  addEventListener('pointermove', e => {
    if (e.pointerType === 'touch') return;
    float.style.setProperty('--px', ((e.clientX / innerWidth - .5) * 28).toFixed(1) + 'px');
    float.style.setProperty('--py', ((e.clientY / innerHeight - .5) * 28).toFixed(1) + 'px');
  }, { passive: true });
})();

(() => {
// Plays while on screen, from the start the first time it is seen. Someone who paused it, or
  // who asked for reduced motion, gets a still of the finished exchange and starts it themselves.
  const film = document.getElementById('film');
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  // A <source media> is chosen once, at load, so a page opened in a narrow window and then widened
  // kept the tall video inside the wide box. The video follows the window, as the box does.
  const tall = matchMedia('(max-aspect-ratio: 1/1), (max-width: 999px)');
  let filmReady = false;
  const pick = () => {
    if (!filmReady) return;
    const kind = tall.matches ? 'tall' : 'wide';
    film.poster = `/how-${kind}-${still ? 'last' : 'first'}.webp`;
    if (!film.currentSrc || film.currentSrc.endsWith(`/how-${kind}.mp4`)) return;
    const playing = !film.paused;
    film.src = `/how-${kind}.mp4`;
    if (playing) film.play().catch(() => {});
  };
  const loadFilm = () => {
    if (filmReady) return;
    filmReady = true;
    film.preload = 'auto';
    pick();
  };
  new IntersectionObserver((es, io) => {
    if (es[0].isIntersecting) { loadFilm(); io.disconnect(); }
  }, { rootMargin: '800px 0px' }).observe(film);
  tall.addEventListener('change', pick);
  // The browser's controls are for no-JS only; their dark bar would sit across the drawing.
  const btn = document.getElementById('filmBtn');
  film.controls = false;
  btn.hidden = false;
  const toggle = () => { loadFilm(); if (film.paused) film.play().catch(() => {}); else film.pause(); };
  btn.addEventListener('click', toggle);
  film.addEventListener('click', toggle);
  let wanted = !still, hiding = false;
  film.addEventListener('play', () => { wanted = true; btn.textContent = 'Pause'; });
  film.addEventListener('pause', () => { if (!hiding) { wanted = false; btn.textContent = 'Play'; } hiding = false; });
  new IntersectionObserver(([e]) => {
    if (e.isIntersecting) { loadFilm(); if (wanted) film.play().catch(() => {}); }
    else if (!film.paused) { hiding = true; film.pause(); }
  }, { threshold: .6 }).observe(film);

  // What you see: the tabs play their moments in turn while the window is on screen. A tab someone
  // picks plays once and stays. With reduced motion nothing plays by itself: each clip shows its last
  // frame, and a click on a tab or the clip plays it.
  const see = document.getElementById('see');
  if (see) {
    see.classList.add('js');
    const tabs = [...see.querySelectorAll('[role=tab]')];
    const media = [...see.querySelectorAll('.see-media > *')];
    const panel = document.getElementById('see-m');
    const STILL = 3500;
    let i = 0, auto = !still, onScreen = false, timer = 0, t0 = 0, raf = 0, hydrated = false;
    const isVideo = m => m.tagName === 'VIDEO';
    media.forEach(m => { if (isVideo(m)) m.controls = false; });
    const hydrateSee = () => {
      if (hydrated) return;
      hydrated = true;
      media.forEach(m => {
        if (!isVideo(m)) return;
        const p = m.dataset.poster;
        if (p) m.poster = still ? p.replace('-first', '-last') : p;
        m.preload = 'metadata';
      });
    };
    new IntersectionObserver((es, io) => {
      if (es[0].isIntersecting) { hydrateSee(); io.disconnect(); }
    }, { rootMargin: '100px 0px' }).observe(see);
    const bar = p => tabs.forEach((t, k) => { t.lastElementChild.style.transform = `scaleX(${k === i ? p : 0})`; });
    const tick = () => {
      const m = media[i];
      bar(isVideo(m) ? (m.duration ? m.currentTime / m.duration : 0) : Math.min(1, (performance.now() - t0) / STILL));
      raf = requestAnimationFrame(tick);
    };
    const stop = () => { clearTimeout(timer); cancelAnimationFrame(raf); media.forEach(m => { if (isVideo(m)) m.pause(); }); };
    // run plays the current tab: from the start when asked, else from where it was.
    const run = (fromStart, asked) => {
      stop();
      if (!onScreen || (still && !asked)) return;
      hydrateSee();
      const m = media[i];
      if (isVideo(m)) {
        if (fromStart) m.currentTime = 0;
        m.play().catch(() => {});
      } else {
        t0 = performance.now();
        if (auto) timer = setTimeout(() => show((i + 1) % media.length), STILL);
      }
      raf = requestAnimationFrame(tick);
    };
    const show = (n, asked) => {
      hydrateSee();
      i = n;
      tabs.forEach((t, k) => { t.setAttribute('aria-selected', String(k === n)); t.tabIndex = k === n ? 0 : -1; });
      media.forEach((m, k) => m.classList.toggle('on', k === n));
      see.querySelector('.see-win').dataset.theme = media[n].dataset.theme || '';
      panel.setAttribute('aria-labelledby', tabs[n].id);
      bar(0);
      run(true, asked);
    };
    media.forEach((m, k) => {
      if (!isVideo(m)) return;
      m.addEventListener('ended', () => { cancelAnimationFrame(raf); bar(1); if (auto) show((k + 1) % media.length); });
      m.addEventListener('click', () => { if (m.paused) run(m.ended, true); else stop(); });
    });
    tabs.forEach((t, k) => {
      t.addEventListener('click', () => { auto = false; show(k, true); });
      t.addEventListener('keydown', e => {
        const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
        if (!d) return;
        e.preventDefault();
        const n = (k + d + tabs.length) % tabs.length;
        tabs[n].focus(); auto = false; show(n, true);
      });
    });
    new IntersectionObserver(([e]) => { onScreen = e.isIntersecting; if (onScreen) run(false); else stop(); }, { threshold: .5 }).observe(panel);
  }

  // The trust strip runs as a tickerwhen its five claims don't fit on one line (see its CSS).
  const strip = document.querySelector('.st .st-trust');
  if (strip) {
    const items = [...strip.children];
    const calm = matchMedia('(prefers-reduced-motion: reduce)');
    let copies = [], queued = false;
    const fit = () => {
      queued = false;
      copies.forEach(c => c.remove()); copies = [];
      strip.classList.remove('tick', 'roll');
      if (strip.scrollWidth <= strip.clientWidth + 1) return;
      strip.classList.add('roll');
      if (calm.matches) return;
      const a = items[0].getBoundingClientRect(), b = items[items.length - 1].getBoundingClientRect();
      const loop = b.right - a.left + (parseFloat(getComputedStyle(strip).columnGap) || 0);
      copies = items.map(li => {
        const c = li.cloneNode(true);
        c.setAttribute('aria-hidden', 'true');
        c.querySelectorAll('a').forEach(x => { x.tabIndex = -1; });
        strip.appendChild(c);
        return c;
      });
      strip.scrollLeft = 0;
      strip.style.setProperty('--tick-loop', loop.toFixed(1) + 'px');
      strip.style.setProperty('--tick-dur', (loop / 40).toFixed(1) + 's');
      strip.classList.add('tick');
    };
    const later = () => { if (!queued) { queued = true; requestAnimationFrame(fit); } };
    let width = 0;
    new ResizeObserver(([e]) => { const w = Math.round(e.contentRect.width); if (w !== width) { width = w; later(); } }).observe(strip);
    if (calm.addEventListener) calm.addEventListener('change', later);
    if (document.fonts) document.fonts.ready.then(later);
  }

  // Works with: hovering, focusing, or clicking any harness or OS sweeps butter behind it and
  // updates the caption below. Without JS, the default T3 Code caption stays in place.
  const works = document.querySelector('#supported .works');
  if (works) {
    const items = [...works.querySelectorAll('.ag-btn, .os-btn')];
    const capName = document.getElementById('works-cap-name');
    const capHint = document.getElementById('works-cap-hint');
    const activate = btn => {
      items.forEach(b => {
        const on = b === btn;
        b.classList.toggle('is-active', on);
        b.setAttribute('aria-pressed', String(on));
      });
      const name = btn.dataset.name || '';
      const url = btn.dataset.url || '';
      if (url) {
        const a = document.createElement('a');
        a.href = url;
        a.textContent = name + ' ';
        const arrow = document.createElement('span');
        arrow.setAttribute('aria-hidden', 'true');
        arrow.textContent = '\u2197';
        a.appendChild(arrow);
        capName.replaceChildren(a);
      } else {
        capName.textContent = name;
      }
      capHint.textContent = btn.dataset.hint || '';
    };
    items.forEach(btn => {
      btn.addEventListener('pointerenter', e => { if (e.pointerType !== 'touch') activate(btn); });
      btn.addEventListener('focus', () => activate(btn));
      btn.addEventListener('click', () => activate(btn));
    });
  }

  // Copy buttons on the install commands; hidden without JS.
  document.querySelectorAll('.copy').forEach(b => {
    b.hidden = false;
    b.addEventListener('click', async () => {
      try { await navigator.clipboard.writeText(b.previousElementSibling.textContent); b.textContent = 'Copied'; }
      catch { b.textContent = 'Select it'; }
      setTimeout(() => { b.textContent = 'Copy'; }, 1400);
    });
  });
})();

(() => {
  // The bar (#996): frosted once the hero has scrolled away, and the link of the section in view marked.
  const nav = document.querySelector('.topnav');
  const hero = document.querySelector('main.st');
  if (!nav || !hero || !('IntersectionObserver' in window)) return;
  new IntersectionObserver(([e]) => {
    nav.classList.toggle('on', !e.isIntersecting);
    hero.classList.toggle('off', !e.isIntersecting);
  }, { rootMargin: '-56px 0px 0px 0px' }).observe(hero);
  const links = new Map([...nav.querySelectorAll('.tn-links a')].map(a => [a.hash.slice(1), a]));
  const shown = new Set();
  const mark = () => {
    const id = [...links.keys()].find(k => shown.has(k));
    for (const [k, a] of links) k === id ? a.setAttribute('aria-current', 'true') : a.removeAttribute('aria-current');
  };
  const io = new IntersectionObserver(es => {
    for (const e of es) e.isIntersecting ? shown.add(e.target.id) : shown.delete(e.target.id);
    mark();
  }, { rootMargin: '-40% 0px -55% 0px' });
  for (const id of links.keys()) { const el = document.getElementById(id); if (el) io.observe(el); }
})();


(() => {
  // On a phone (#1595; see its CSS): the bar, Security's rows and the tools' count.
  const phone = matchMedia('(max-width: 759px)');
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;

  // The bar names the section that has reached two fifths of the way down the screen, and comes
  // up once the hero is mostly scrolled past. Its links are plain anchors; the script only opens
  // and closes the list.
  const dock = document.querySelector('.dock');
  if (dock) {
    const toggle = dock.querySelector('.dock-toggle'), at = dock.querySelector('.dock-at');
    const links = dock.querySelector('.dock-links'), scrim = document.querySelector('.dock-scrim');
    const stops = [['what', 'Murmur'], ...[...links.querySelectorAll('a')].map(a => [a.getAttribute('href').slice(1), a.textContent])]
      .map(([id, name]) => [document.getElementById(id), name]).filter(([n]) => n);
    const open = on => {
      dock.classList.toggle('open', on); scrim.classList.toggle('on', on);
      toggle.setAttribute('aria-expanded', on); links.inert = !on;
    };
    toggle.addEventListener('click', () => open(!dock.classList.contains('open')));
    scrim.addEventListener('click', () => open(false));
    dock.addEventListener('click', e => { if (e.target.closest('.dock-links a, .dock-cta')) open(false); });
    addEventListener('keydown', e => { if (e.key === 'Escape' && dock.classList.contains('open')) { open(false); toggle.focus(); } });
    // A coding agent rarely runs on the phone in someone's hand, so where the phone has a share
    // sheet the bar's button shares the page: to the reader's own laptop, where the hero's button
    // copies the prompt, or to a teammate, since Murmur needs more than one person in a repo. It
    // shared the setup prompt for an hour; Tyler doubted anyone wants to share that (2026-12-12),
    // and as a message to a person it reads as stray text. Elsewhere, and if sharing fails, the
    // button stays the link to Setup that the markup has.
    const cta = dock.querySelector('.dock-cta');
    if (navigator.share) {
      const home = document.querySelector('link[rel="canonical"]');
      cta.innerHTML = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 15V3M7.5 7.5 12 3l4.5 4.5M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"/></svg>Share';
      cta.setAttribute('role', 'button');
      cta.addEventListener('click', async e => {
        e.preventDefault();
        try { await navigator.share({ title: document.title, url: home ? home.href : location.href.split('#')[0] }); }
        catch (err) { if (err.name !== 'AbortError') location.hash = 'setup'; }
      });
    }
    let now = null, queued = false;
    const place = () => {
      queued = false;
      let stop = stops[0];
      for (const s of stops) if (s[0].getBoundingClientRect().top <= innerHeight * .42) stop = s;
      if (stop !== now) {
        now = stop; at.textContent = stop[1];
        for (const a of links.querySelectorAll('a')) a.setAttribute('aria-current', a.getAttribute('href') === '#' + stop[0].id);
      }
      dock.classList.toggle('in', scrollY > innerHeight * .45);
    };
    addEventListener('scroll', () => { if (!queued) { queued = true; requestAnimationFrame(place); } }, { passive: true });
    addEventListener('resize', place);
    phone.addEventListener('change', () => open(false));
    document.documentElement.classList.add('has-dock');
    if (scrollY > 0) requestAnimationFrame(place);
  }

  // Security's points become rows on a phone and plain headings again on a wider screen.
  const spec = document.querySelector('#security .spec');
  if (spec) {
    const rows = on => {
      spec.classList.toggle('rows', on);
      [...spec.children].forEach((li, i) => {
        const h = li.querySelector('h3'), p = li.querySelector('p'), b = h.querySelector('button');
        if (on && !b) {
          const btn = document.createElement('button');
          btn.type = 'button'; p.id ||= 'spec-' + (i + 1);
          btn.setAttribute('aria-controls', p.id); btn.setAttribute('aria-expanded', i === 0);
          btn.append(...h.childNodes); h.append(btn);
          li.classList.toggle('open', i === 0);
          btn.addEventListener('click', () => btn.setAttribute('aria-expanded', li.classList.toggle('open')));
        } else if (!on && b) { h.append(...b.childNodes); b.remove(); li.classList.remove('open'); }
      });
    };
    phone.addEventListener('change', () => rows(phone.matches));
    rows(phone.matches);
  }

  // The tools' row: which card is at the left edge, and buttons and arrow keys for those not swiping.
  const gives = document.querySelector('.gives'), ctl = document.querySelector('.gives-ctl');
  if (gives && ctl) {
    const [prev, count, next] = ctl.children, cards = [...gives.children];
    const left = () => gives.getBoundingClientRect().left + parseFloat(getComputedStyle(gives).paddingLeft);
    const at = () => { const l = left(); let best = 0, d = Infinity; cards.forEach((c, i) => { const x = Math.abs(c.getBoundingClientRect().left - l); if (x < d) { d = x; best = i; } }); return best; };
    const go = i => { const c = cards[Math.max(0, Math.min(cards.length - 1, i))]; gives.scrollBy({ left: c.getBoundingClientRect().left - left(), behavior: calm ? 'auto' : 'smooth' }); };
    const show = () => { const i = at(); count.textContent = (i + 1) + ' / ' + cards.length; prev.disabled = i === 0; next.disabled = i === cards.length - 1; };
    gives.addEventListener('scroll', () => requestAnimationFrame(show), { passive: true });
    prev.addEventListener('click', () => go(at() - 1)); next.addEventListener('click', () => go(at() + 1));
    gives.addEventListener('keydown', e => { if (e.key === 'ArrowRight') go(at() + 1); else if (e.key === 'ArrowLeft') go(at() - 1); });
    const fit = init => {
      if (phone.matches) gives.tabIndex = 0; else gives.removeAttribute('tabindex');
      ctl.hidden = !phone.matches;
      if (phone.matches && !init) requestAnimationFrame(show);
    };
    phone.addEventListener('change', () => fit(false));
    fit(true);
  }
})();
