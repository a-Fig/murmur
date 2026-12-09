// Counting Murmur's use, and the private page that shows Tyler the counts, with the same numbers as
// markdown and JSON for an agent he gives a key to (#150).
//
// Since 2026-11-08 (#199) the only thing Murmur sends us is a public repo's address, once per repo
// (internal/publicrepo), kept in D1's repos table (migrations/). The daily check-ins of earlier
// versions (#148) are no longer stored; the rows they left in the checkins table are kept as
// history, shown at /stats/archive. What the stats page shows of those repos, the census reads
// from what they show anyone (src/repos.js, #259).

import statsHtml from './stats.html';
import archiveHtml from './stats-archive.html';
import { archiveNumbers, archiveReport } from './archive.js';
import { repoNumbers, repoReport } from './repos.js';
import { runCensus } from './census-run.js';
import { prefersMarkdown } from './accept.js';

const RELEASES = 'https://api.github.com/repos/a-Fig/murmur/releases/latest';
const LATEST_KEY = 'https://murmur.afig.dev/_cache/latest-release';
const VERSION = /^\d{1,4}\.\d{1,4}\.\d{1,4}(-[0-9A-Za-z.]{1,20})?$/;
const COOKIE = 'murmur_stats';

// POST /v1/checkin: the daily check-in that daemons from before #199 send. None is stored any more
// (Tyler, 2026-11-08), and the body isn't even read. It still answers with the latest release, which
// those daemons show in `mur version`, so they hear of the release that stops them sending it.
export async function checkIn(request, env, ctx) {
  if (request.method !== 'POST') {
    return new Response('Only POST.\n', { status: 405, headers: { Allow: 'POST' } });
  }
  return Response.json({ latest: await latestRelease(ctx) }, { headers: { 'Cache-Control': 'no-store' } });
}

// github.com/<owner>/<name>, as GitHub allows them to be spelled.
const REPO = /^github\.com\/([A-Za-z0-9][A-Za-z0-9-]{0,38})\/([A-Za-z0-9._-]{1,100})$/;

// POST /v1/repo: a public repo that uses Murmur, sent once per repo by internal/publicrepo. Its
// address is the whole request, and all that is kept, with the day it first came. A repo GitHub
// doesn't show to someone signed out is refused, so nothing private or made up is stored.
//
// Only a JSON body is taken (#299). A web page can make its visitors' browsers send a text/plain
// POST anywhere without asking, but application/json needs a CORS preflight, which this Worker
// doesn't answer, so a page can't have browsers spend the GitHub calls below. mur has sent this
// header since its first /v1/repo (internal/publicrepo).
export async function reportRepo(request, env) {
  if (request.method !== 'POST') {
    return new Response('Only POST.\n', { status: 405, headers: { Allow: 'POST' } });
  }
  const type = (request.headers.get('Content-Type') || '').split(';')[0].trim().toLowerCase();
  if (type !== 'application/json') {
    return new Response('Only application/json.\n', { status: 415, headers: { Accept: 'application/json' } });
  }
  const text = await readUpTo(request, 512);
  if (text === null) return new Response('Too long.\n', { status: 413 });
  let r;
  try {
    r = JSON.parse(text);
  } catch {
    return new Response('Not a repo.\n', { status: 400 });
  }
  const m = typeof r?.repo === 'string' ? REPO.exec(r.repo) : null;
  if (!m || m[2] === '.' || m[2] === '..') return new Response('Not a repo.\n', { status: 400 });
  const key = r.repo.toLowerCase();
  // A repo stored with this address as its current name was confirmed public when it came, so it
  // is answered from D1, without asking GitHub again or writing the row again (#299). Each repo's
  // clones each send it once, so this is most POSTs, and they no longer spend GITHUB_TOKEN's rate
  // limit. If D1 can't say, the repo is checked as if new. An address that is only a name a repo
  // used to have is asked about (#1250): after a rename GitHub lets a new repo take the old address.
  // It is found through repo_names, whose key starts with the name, as every write of a repo's name
  // adds it there: repos has no index on lower(name), so asking it directly read the whole table on
  // every POST (#1386). A name missing there is asked about and stored, which adds it.
  try {
    if (await env.DB.prepare(STORED).bind(key).first()) {
      return Response.json({ ok: true }, { headers: { 'Cache-Control': 'no-store' } });
    }
  } catch (err) {
    console.log(`looking up a repo: ${err}`);
  }
  // Stored only once GitHub confirms it public. When GitHub can't say, nothing is stored and the
  // daemon, told to try again, sends it again at its next look.
  const shown = await isPublic(m[1], m[2], env);
  if (shown.public === false) return new Response('Not a public repo on GitHub.\n', { status: 422 });
  if (shown.public === null) return new Response("GitHub couldn't confirm it is public; try again later.\n", { status: 503 });
  const day = new Date().toISOString().slice(0, 10);
  // Stored before the answer, so a report that isn't kept fails and the daemon tries again.
  try {
    await store(env.DB, key, r.repo, day, shown);
  } catch (err) {
    console.log(`storing a repo: ${err}`);
    return new Response('Not stored; try again later.\n', { status: 503 });
  }
  return Response.json({ ok: true }, { headers: { 'Cache-Control': 'no-store' } });
}

// Whether ?1, lowercased, is a stored repo's current name.
export const STORED = 'SELECT 1 FROM repo_names n JOIN repos r ON r.repo = n.repo WHERE n.name = ?1 AND lower(r.name) = ?1';

// Stores a repo GitHub showed public, reported at `address` (key is it lowercased), on `day`, with
// what GitHub said of it (#1250): its ID and current name, when its API answered. A repo already
// stored under that ID, by a name it had or has, only gains the address. Otherwise it is a new row,
// keyed by the address unless that is already a key, as an old address taken by a new repo is;
// then by its ID. With no ID (only git answered) and the address taken, nothing is stored, and the
// daemon sends it again at its next look.
async function store(db, key, address, day, gh) {
  const name = gh.name ? 'github.com/' + gh.name : address;
  const names = [...new Set([key, name.toLowerCase()])];
  const alias = (n, repo) => db.prepare('INSERT INTO repo_names (name, repo) VALUES (?1, ?2) ON CONFLICT DO NOTHING').bind(n, repo);
  if (gh.id) {
    const had = await db.prepare('SELECT repo FROM repos WHERE github_id = ?1').bind(gh.id).first();
    if (had) {
      await db.batch([db.prepare('UPDATE repos SET name = ?2 WHERE repo = ?1').bind(had.repo, name), ...names.map(n => alias(n, had.repo))]);
      return;
    }
  }
  // With no ID, an address that a repo with no ID yet has had is that repo's: the census asks
  // GitHub about that address each day, as the repo's own, and a new repo made there is found then.
  // An address only a repo with an ID used to have isn't asked about again, so a new repo there
  // could be missed for good: that waits, below, for an answer with an ID.
  if (!gh.id && await db.prepare(
    'SELECT 1 FROM repo_names n JOIN repos r ON r.repo = n.repo WHERE n.name = ?1 AND r.github_id IS NULL',
  ).bind(key).first()) return;
  const taken = await db.prepare('SELECT 1 FROM repos WHERE repo = ?1 UNION ALL SELECT 1 FROM repo_names WHERE name = ?1').bind(key).first();
  if (taken && !gh.id) throw new Error(`${key} is another repo's address, and GitHub gave no ID`);
  const row = taken ? `gh:${gh.id}` : key;
  // Two clones reporting a new repo at once both insert it, by two addresses perhaps; the second
  // finds the row, or the ID, already there. Its addresses go to whichever row holds the repo.
  await db.prepare('INSERT INTO repos (repo, name, first, github_id) VALUES (?1, ?2, ?3, ?4) ON CONFLICT DO NOTHING')
    .bind(row, name, day, gh.id ?? null).run();
  const held = gh.id ? (await db.prepare('SELECT repo FROM repos WHERE github_id = ?1').bind(gh.id).first())?.repo ?? row : row;
  await db.batch(names.map(n => alias(n, held)));
}

// Whether GitHub shows owner/name to someone signed out: { public: true, false, or null when GitHub
// can't say }, with the repo's ID and current owner/name when the API said (#1250).
// The API answers first. A Worker shares Cloudflare's egress addresses, and others have usually
// spent the API's rate limit for them (#253), so when the API can't say, git's own endpoint on github.com does.
async function isPublic(owner, name, env) {
  return (await publicOnApi(owner, name, env)) ?? { public: await publicByGit(owner, name) };
}

// The API's answer, { public, id, name }, or null when it can't give one (a rate limit, an outage). GITHUB_TOKEN, if that
// secret is set, only raises the rate limit: a private repo it can see answers private: true, and
// is refused.
async function publicOnApi(owner, name, env) {
  const headers = { 'User-Agent': 'murmur-site', Accept: 'application/vnd.github+json' };
  if (env.GITHUB_TOKEN) headers.Authorization = `Bearer ${env.GITHUB_TOKEN}`;
  try {
    const res = await fetch(`https://api.github.com/repos/${owner}/${name}`, { headers, signal: AbortSignal.timeout(5000) });
    if (res.status === 404) return { public: false };
    if (!res.ok) throw new Error(`GitHub answered ${res.status}`);
    // A renamed repo's old address redirects to /repositories/<id>, which fetch follows.
    const r = await res.json();
    if (r.private !== false) return { public: false };
    const full = typeof r.full_name === 'string' && /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9._-]{1,100}$/.test(r.full_name);
    return { public: true, id: Number.isSafeInteger(r.id) && r.id > 0 ? r.id : null, name: full ? r.full_name : null };
  } catch (err) {
    console.log(`is ${owner}/${name} public, by the API: ${err}`);
    return null;
  }
}

// What git itself is told, signed out, by github.com/owner/name/info/refs: 200 for a public repo, 401
// for a private or missing one. The repo's own page would do, but the same address is also a topic,
// a product page and more (github.com/topics/javascript answers 200), so it can't say a repo is
// there. A renamed repo redirects to its new name and is followed; the address stored is still the
// one reported, since it leads to a public repo. Anything else is no answer.
async function publicByGit(owner, name) {
  try {
    // Protocol 2, so a big repo answers with its capabilities and not every ref.
    const res = await fetch(`https://github.com/${owner}/${name}/info/refs?service=git-upload-pack`, {
      headers: { 'User-Agent': 'git/murmur-site', 'Git-Protocol': 'version=2' }, signal: AbortSignal.timeout(5000),
    });
    res.body?.cancel();
    if (res.status === 401 || res.status === 404) return false;
    if (res.status !== 200) throw new Error(`GitHub answered ${res.status}`);
    if (res.headers.get('Content-Type') !== 'application/x-git-upload-pack-advertisement') throw new Error('not git');
    return true;
  } catch (err) {
    console.log(`is ${owner}/${name} public, by git: ${err}`);
    return null;
  }
}

// The body as text, or null if it is longer than max bytes, without reading past max.
async function readUpTo(request, max) {
  if (Number(request.headers.get('Content-Length')) > max) return null;
  if (!request.body) return '';
  const reader = request.body.getReader(), chunks = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > max) {
      await reader.cancel();
      return null;
    }
    chunks.push(value);
  }
  const all = new Uint8Array(size);
  let at = 0;
  for (const c of chunks) {
    all.set(c, at);
    at += c.byteLength;
  }
  return new TextDecoder().decode(all);
}

// The latest release's version, without the v, from GitHub at most once an hour per data center;
// "" if GitHub can't say.
async function latestRelease(ctx) {
  const cache = caches.default;
  const hit = await cache.match(LATEST_KEY);
  if (hit) return hit.text();
  try {
    const res = await fetch(RELEASES, {
      headers: { 'User-Agent': 'murmur-site', Accept: 'application/vnd.github+json' },
      signal: AbortSignal.timeout(5000),
    });
    if (!res.ok) throw new Error(`GitHub answered ${res.status}`);
    const tag = String((await res.json()).tag_name || '').replace(/^v/, '');
    if (!VERSION.test(tag)) throw new Error(`no version in ${JSON.stringify(tag)}`);
    ctx.waitUntil(cache.put(LATEST_KEY, new Response(tag, { headers: { 'Cache-Control': 'max-age=3600' } })));
    return tag;
  } catch (err) {
    console.log(`latest release: ${err}`);
    return '';
  }
}

// The stats, for whoever holds a key: Tyler in a browser, and agents he gives one to (#150). Two
// views, each a page, the same numbers as markdown, and as JSON, which the page draws:
//
// - /stats, /stats/report.md, /stats/data?days=N: the public repos that use Murmur, and what the
//   census reads from them (#259, src/repos.js).
// - POST /stats/run-census: start the census now, rate-limited (src/census-run.js, #557).
// - /stats/archive, /stats/archive/report.md, /stats/archive/data?days=N: the check-ins of earlier
//   versions, which are no longer stored (src/archive.js).
//
// A page's own address answers with the markdown report for anything but a browser, or a browser
// whose Accept asks for markdown.
//
// The keys are the STATS_KEY secret: one or more, separated by spaces or commas, so each reader has
// its own and one can be revoked by putting the secret again without it. A key is taken from a
// `?key=` in the address, an `Authorization: Bearer` header, or the cookie a browser is given: a
// browser that opens /stats?key=... is sent to /stats with the key in a cookie, so it leaves the
// address bar at once. Anything else is answered in place, since a fetch tool may follow a redirect
// without keeping the cookie. Without a key, as without the secret, none of it exists.
const VIEWS = {
  '/stats': { html: statsHtml, numbers: repoNumbers, report: repoReport, days: 90 },
  '/stats/archive': { html: archiveHtml, numbers: archiveNumbers, report: archiveReport, days: 14 },
};

export async function stats(request, env) {
  const url = new URL(request.url);
  const notFound = () => new Response('Not found.\n', { status: 404, headers: { 'X-Robots-Tag': 'noindex' } });
  const keys = String(env.STATS_KEY || '').split(/[\s,]+/).filter(Boolean);
  if (keys.length === 0) return notFound();
  const given = url.searchParams.get('key');
  const bearer = /^Bearer\s+(\S+)\s*$/i.exec(request.headers.get('Authorization') || '')?.[1];
  const cookie = (request.headers.get('Cookie') || '').split(';').map(s => s.trim()).find(s => s.startsWith(COOKIE + '='));
  const inCookie = cookie ? safeDecode(cookie.slice(COOKIE.length + 1)) : null;
  const key = given ?? bearer ?? inCookie;
  if (key === null || !(await anyOf(key, keys))) return notFound();

  const path = url.pathname.replace(/\/$/, '');
  const base = path.replace(/\/(report\.md|data|run-census)$/, '');
  const view = VIEWS[base];
  if (!view) return notFound();
  // Only /stats can start a census: the archive is history, and its numbers no longer change.
  if (path.endsWith('/run-census')) {
    if (path !== '/stats/run-census') return notFound();
    return runCensus(request, env, { 'Cache-Control': 'no-store', 'X-Robots-Tag': 'noindex' });
  }
  const page = path === base;
  if (page && given !== null && request.headers.get('Sec-Fetch-Mode') === 'navigate') {
    return new Response(null, {
      status: 303,
      headers: {
        Location: base,
        'Set-Cookie': `${COOKIE}=${encodeURIComponent(key)}; Path=/stats; Max-Age=31536000; HttpOnly; Secure; SameSite=Lax`,
        'Cache-Control': 'no-store',
      },
    });
  }
  const headers = { 'Cache-Control': 'no-store', 'X-Robots-Tag': 'noindex' };
  const days = Math.min(730, Math.max(14, parseInt(url.searchParams.get('days'), 10) || view.days));
  const fromCookie = given === null && bearer === undefined;
  if (page && fromCookie && !prefersMarkdown(request.headers.get('Accept'))) {
    return new Response(view.html, {
      headers: { ...headers, 'Content-Type': 'text/html; charset=utf-8', Link: `<${base}/report.md>; rel="alternate"; type="text/markdown"` },
    });
  }
  if (page || path === base + '/report.md') {
    const text = view.report(await view.numbers(env.DB, days), url.origin);
    return new Response(text, { headers: { ...headers, 'Content-Type': 'text/markdown; charset=utf-8' } });
  }
  return Response.json(await view.numbers(env.DB, days), { headers });
}

function safeDecode(s) {
  try {
    return decodeURIComponent(s);
  } catch {
    return null;
  }
}

// Whether key is one of keys, comparing with every one so the time taken doesn't say which.
async function anyOf(key, keys) {
  let found = false;
  for (const k of keys) found = (await same(key, k)) || found;
  return found;
}

async function same(a, b) {
  const enc = new TextEncoder();
  const [x, y] = [enc.encode(a), enc.encode(b)];
  return x.byteLength === y.byteLength && crypto.subtle.timingSafeEqual(x, y);
}

