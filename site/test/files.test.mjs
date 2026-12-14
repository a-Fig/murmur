// The files machines read on murmur.afig.dev: the sitemap, robots.txt, llms.txt, and the pages'
// metadata and JSON-LD. Each is checked against its format and against the files it points at.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const SITE = 'https://murmur.afig.dev';
const root = fileURLToPath(new URL('..', import.meta.url)); // site/
const read = path => readFileSync(join(root, path), 'utf8');

// Where a URL on the site comes from: a static file, or an agent page the Worker serves from
// docs/agents/ (src/worker.js).
function source(url) {
  assert.ok(url.startsWith(SITE + '/'), `${url} is not on ${SITE}`);
  const path = url.slice(SITE.length);
  const page = /^\/(setup|join|use)$/.exec(path)?.[1];
  if (page) return join(root, '..', 'docs', 'agents', `${page}.md`);
  return join(root, path.endsWith('/') ? path + 'index.html' : path);
}

test('the sitemap follows the sitemaps.org protocol and lists pages that exist', () => {
  const xml = read('sitemap.xml');
  assert.match(xml, /^<\?xml version="1\.0" encoding="UTF-8"\?>\n/);
  assert.match(xml, /<urlset xmlns="http:\/\/www\.sitemaps\.org\/schemas\/sitemap\/0\.9">/);
  assert.ok(Buffer.byteLength(xml) < 50 * 1024 * 1024);
  const urls = [...xml.matchAll(/<url>([\s\S]*?)<\/url>/g)].map(m => m[1]);
  assert.ok(urls.length > 0 && urls.length <= 50000);
  const today = new Date().toISOString().slice(0, 10);
  const seen = new Set();
  for (const u of urls) {
    const loc = /<loc>([^<]+)<\/loc>/.exec(u)?.[1];
    const lastmod = /<lastmod>([^<]+)<\/lastmod>/.exec(u)?.[1];
    assert.ok(loc, 'a url without a loc');
    assert.ok(!seen.has(loc), `${loc} listed twice`);
    seen.add(loc);
    assert.ok(!/[&<>"']/.test(loc), `${loc} needs escaping`);
    assert.ok(existsSync(source(loc)), `${loc} has no page`);
    if (/^https:\/\/murmur\.afig\.dev\/(setup|join|use)$/.test(loc)) {
      assert.equal(lastmod, undefined, `${loc} changes with docs/agents, so it has no lastmod`);
      continue;
    }
    assert.match(lastmod ?? '', /^\d{4}-\d{2}-\d{2}$/, `${loc}'s lastmod`);
    assert.ok(!Number.isNaN(Date.parse(lastmod)) && lastmod <= today, `${loc}'s lastmod ${lastmod}`);
  }
  for (const page of ['/', '/daemon/', '/more/', '/about/', '/privacy/', '/contact/', '/setup', '/join', '/use']) assert.ok(seen.has(SITE + page), `${page} missing`);
});

test('robots.txt allows crawling and names the sitemap', () => {
  const robots = read('robots.txt');
  assert.match(robots, /^User-agent: \*$/m);
  assert.match(robots, /^Sitemap: https:\/\/murmur\.afig\.dev\/sitemap\.xml$/m);
  assert.doesNotMatch(robots, /^Disallow: \/\s*$/m);
});

// The <head> metadata both pages share, and the og:image they point at.
function checkMeta(html, canonical) {
  assert.match(html, /<html lang="en">/);
  assert.ok(html.includes(`<link rel="canonical" href="${canonical}">`), 'canonical');
  assert.ok(html.includes(`<meta property="og:url" content="${canonical}">`), 'og:url');
  assert.match(html, /<meta property="og:type" content="(website|article)">/);
  assert.match(html, /<meta property="og:title" content="[^"]+">/);
  assert.match(html, /<meta property="og:description" content="[^"]+">/);
  const image = /<meta property="og:image" content="([^"]+)">/.exec(html)?.[1];
  assert.ok(image, 'og:image');
  assert.ok(existsSync(source(image)), `${image} doesn't exist`);
  assert.match(html, /<meta name="twitter:card" content="summary_large_image">/);
}

test('the home page has its canonical URL, language and Open Graph tags', () => {
  checkMeta(read('index.html'), `${SITE}/`);
});

test('the daemon page has its canonical URL, language and Open Graph tags', () => {
  checkMeta(read('daemon/index.html'), `${SITE}/daemon/`);
});

// The words a reader sees: the body, without scripts, styles, drawings or tags.
function visibleText(html) {
  const body = /<body[^>]*>([\s\S]*)<\/body>/.exec(html)?.[1] ?? '';
  return body
    .replace(/<(script|style|svg|noscript)\b[\s\S]*?<\/\1>/g, ' ')
    .replace(/<[^>]+>/g, ' ')
    .replace(/&[a-z]+;|&#\d+;/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

// About, Privacy and Contact: what an agent or a person checks before trusting the site.
for (const [page, title] of [['about', /About/], ['privacy', /Privacy/], ['contact', /Contact/], ['more', /Other ways/]]) {
  test(`the ${page} page exists, has its metadata, and says something`, () => {
    const file = `${page}/index.html`;
    assert.ok(existsSync(join(root, file)), `${file} missing`);
    const html = read(file);
    checkMeta(html, `${SITE}/${page}/`);
    assert.match(/<title>([^<]+)<\/title>/.exec(html)?.[1] ?? '', title);
    assert.match(html, /<meta name="description" content="[^"]{50,}">/);
    const text = visibleText(html);
    assert.ok(text.length >= 500, `${page} has ${text.length} characters of text`);
    // A heading's name is its text alone; a subtitle goes beside it, not inside.
    for (const [h2] of html.matchAll(/<h2>[\s\S]*?<\/h2>/g)) assert.match(h2, /^<h2>[^<]+<\/h2>$/, `${page}: ${h2}`);
    // Its stylesheet is published with it.
    for (const [, href] of html.matchAll(/<link rel="stylesheet" href="(\/[^"]+)">/g)) assert.ok(existsSync(source(SITE + href)), `${href} missing`);
  });
}

test('the privacy page dates itself and points at join.md as the full account', () => {
  const html = read('privacy/index.html');
  assert.match(visibleText(html), /As of \d{4}-\d{2}-\d{2}/);
  assert.ok(html.includes('docs/agents/join.md#what-murmurafigdev-receives-and-why'));
  // Fonts are self-hosted, so no page contacts Google Fonts.
  assert.ok(existsSync(join(root, 'fonts', 'inter-latin-v21.woff2')), 'self-hosted Inter font missing');
  for (const host of ['fonts.googleapis.com', 'fonts.gstatic.com']) assert.ok(!html.includes(host), `privacy page still references ${host}`);
});

test('every page ends with the same links, and each one leads somewhere', () => {
  const pages = ['index.html', 'daemon/index.html', 'more/index.html', 'about/index.html', 'privacy/index.html', 'contact/index.html',
    ...answerPages().map(p => p.slice(1) + 'index.html')];
  for (const file of pages) {
    const html = read(file);
    const foot = /<footer class="site-foot">([\s\S]*?)<\/footer>/.exec(html)?.[1];
    assert.ok(foot, `${file} has no footer`);
    // After <main>, so it is the page's contentinfo landmark.
    assert.ok(html.indexOf('<footer class="site-foot">') > html.lastIndexOf('</main>'), `${file}'s footer is inside <main>`);
    const hrefs = [...foot.matchAll(/<a href="([^"]+)"/g)].map(m => m[1]);
    assert.deepEqual(hrefs, ['/about/', '/daemon/', '/more/', '/privacy/', '/contact/', 'https://github.com/a-Fig/murmur'], file);
    for (const href of hrefs.filter(h => h.startsWith('/'))) assert.ok(existsSync(source(SITE + href)), `${href} has no page`);
  }
});

test('the home page\'s JSON-LD parses, says what Murmur is, and uses words the page uses', () => {
  const html = read('index.html');
  const blocks = [...html.matchAll(/<script type="application\/ld\+json">([\s\S]*?)<\/script>/g)].map(m => JSON.parse(m[1]));
  assert.equal(blocks.length, 1);
  const [ld] = blocks;
  assert.equal(ld['@context'], 'https://schema.org');
  const byType = Object.fromEntries(ld['@graph'].map(n => [n['@type'], n]));
  const app = byType.SoftwareApplication;
  assert.ok(app);
  // An open-source project kept by one person: no organization is invented for it.
  assert.equal(byType.Organization, undefined);
  assert.equal(app.author['@type'], 'Person');
  for (const key of ['name', 'description', 'url', 'applicationCategory', 'operatingSystem', 'offers', 'keywords']) assert.ok(app[key], key);
  assert.equal(app.name, 'Murmur');
  assert.equal(app.url, `${SITE}/`);
  assert.ok(existsSync(source(app.image)));
  assert.equal(app.description, /<meta name="description" content="([^"]+)">/.exec(html)[1]);
  // Search engines and agents take these as the product's terms, so each must be on the page.
  const text = html.replace(/<script[\s\S]*?<\/script>|<style[\s\S]*?<\/style>|<[^>]+>/g, ' ').toLowerCase();
  for (const word of app.keywords.split(',').map(w => w.trim())) assert.ok(text.includes(word.toLowerCase()), `keyword ${word} isn't on the page`);
});

test('llms.txt follows llmstxt.org and says when to use Murmur', () => {
  const txt = read('llms.txt');
  const lines = txt.split('\n');
  assert.match(lines[0], /^# Murmur$/);
  assert.match(lines.find((l, i) => i > 0 && l.trim()) ?? '', /^> /, 'a blockquote summary after the title');
  assert.ok(!/^#{3,} /m.test(txt), 'only H1 and H2 headings');
  assert.equal((txt.match(/^# /gm) || []).length, 1, 'one H1');
  // Before the first H2, any markdown but headings; after it, each section is a list of links.
  const sections = txt.split(/^## /m).slice(1);
  assert.ok(sections.length > 0);
  for (const section of sections) {
    const [, ...body] = section.split('\n');
    for (const line of body.filter(l => l.trim())) {
      assert.match(line, /^- \[[^\]]+\]\(https:\/\/[^)\s]+\)(: .+)?$/, `not a link list item: ${line}`);
    }
  }
  const intro = txt.split(/^## /m)[0];
  assert.match(intro, /When to use Murmur/);
  assert.match(intro, /How to call it/);
  // The tools it names are the ones the use page documents.
  const use = readFileSync(join(root, '..', 'docs', 'agents', 'use.md'), 'utf8');
  for (const tool of ['who', 'lookup', 'status', 'tags', 'send', 'inbox', 'mute']) {
    assert.ok(intro.includes('`' + tool + '`'), `llms.txt doesn't name ${tool}`);
    assert.ok(use.includes('`' + tool + '`'), `use.md doesn't document ${tool}`);
  }
});

test('the tests, the npm files and node_modules are not published with the site', () => {
  const ignored = read('.assetsignore').split('\n');
  for (const name of ['test', 'package.json', 'package-lock.json', 'node_modules']) assert.ok(ignored.includes(name), name);
});

test('the home page\'s links within the page each lead to a section on it, and the hero leads to Setup', () => {
  const html = read('index.html');
  const ids = new Set([...html.matchAll(/\sid="([^"]+)"/g)].map(m => m[1]));
  const anchors = [...html.matchAll(/<a [^>]*href="#([^"]+)"/g)].map(m => m[1]);
  assert.ok(anchors.length > 0);
  for (const id of anchors) assert.ok(ids.has(id), `#${id} has no element`);
  const hero = /<main class="st[^"]*">([\s\S]*?)<\/main>/.exec(html)?.[1] ?? '';
  // It copies Setup's prompt with JS; without JS, or when the clipboard refuses, it goes to Setup.
  assert.match(hero, /<a class="button st-prompt" href="#setup">/, 'the hero\'s button goes to Setup');
  assert.match(html, /<div class="cmd"><span>Prompt<\/span><code[^>]*>Please help me set up this repo with Murmur, following https:\/\/murmur\.afig\.dev\/setup\. Ask me before installing anything\.<\/code>/, 'Setup\'s first command is the prompt the hero copies');
});

test('the hero\'s button shows the same prompt it copies (#1234)', () => {
  const html = read('index.html');
  const source = /const (\w+) = document\.querySelector\('#setup \.cmd code'\);/.exec(html)?.[1];
  assert.ok(source, 'the script reads Setup\'s prompt');
  assert.ok(html.includes(`navigator.clipboard.writeText(${source}.textContent)`), 'the button copies it');
  assert.ok(html.includes(`${source}.textContent.split(`), 'the card is built from it, a line per sentence');
  assert.ok(html.includes(`if (quote.textContent !== ${source}.textContent) quote.textContent = ${source}.textContent;`), 'and falls back to it whole if the words ever differ');
  assert.ok(html.includes(`prompt.setAttribute('aria-describedby', pop.id)`), 'the card is the button\'s description');
});

test('the Star us on GitHub buttons beg with Tyler\'s five lines (#1240)', () => {
  const html = read('index.html');
  for (const line of [
    "We don't charge for Murmur. But we do beg for ",
    'Murmur is free and open source. A star is the only way to pay us.',
    'Please, please, please.',
    'No price, no account, no ads. Just a star, if Murmur earned it.',
    "['Please.']",
  ]) assert.ok(html.includes(line), line);
  // The 3rd and 5th lines, the two please lines, weigh twice the others.
  assert.ok(html.includes('STAR_WEIGHTS = [1, 1, 2, 1, 2]'));
  assert.equal(html.match(/const STAR_LINES = \[([\s\S]*?)\n  \];/)[1].match(/^    \(\) =>/gm).length, 5);
  assert.equal(html.match(/class="gh-star /g).length, 2);
  assert.ok(!/class="gh-star[^>]*aria-label/.test(html), 'the visible text is the name');
});

// The answer pages (#1590): /questions/ and /vs/, an index for each and a page per question or
// comparison, written so an AI search engine finds the answer to one question on one page.
function answerPages() {
  const pages = [];
  for (const dir of ['questions', 'vs']) {
    pages.push(`/${dir}/`);
    for (const e of readdirSync(join(root, dir), { withFileTypes: true })) if (e.isDirectory()) pages.push(`/${dir}/${e.name}/`);
  }
  return pages;
}

test('each answer page has its metadata, names its question, and answers it first', () => {
  const pages = answerPages();
  assert.ok(pages.filter(p => /^\/questions\/./.test(p)).length >= 10, 'about ten questions');
  assert.ok(pages.filter(p => /^\/vs\/./.test(p)).length >= 1, 'a comparison');
  for (const page of pages) {
    const html = read(page.slice(1) + 'index.html');
    checkMeta(html, SITE + page);
    const title = /<title>([^<]+)<\/title>/.exec(html)?.[1];
    const h1 = /<h1[^>]*>([^<]+)<\/h1>/.exec(html)?.[1];
    assert.ok(title && title === h1, `${page}: the title is the heading`);
    assert.match(html, /<meta name="description" content="[^"]{50,}">/, page);
    // An index introduces itself under its title. A question or comparison page keeps only the
    // question on the blue, and its answer is the first thing on the sheet below it.
    const lead = (page.split('/').length === 3
      ? /<\/h1>\s*<p class="lead">([\s\S]*?)<\/p>/
      : /<\/h1>\s*<\/div>\s*<\/header>\s*<main class="sheet">\s*<div class="sheet-in">\s*<p class="answer">([\s\S]*?)<\/p>/).exec(html)?.[1];
    assert.ok(lead && lead.replace(/<[^>]+>/g, '').length >= 40, `${page}: no answer under the question`);
    for (const [h2] of html.matchAll(/<h2[^>]*>[\s\S]*?<\/h2>/g)) assert.match(h2, /^<h2[^>]*>[^<]+<\/h2>$/, `${page}: ${h2}`);
    // Every link within the site leads to a page.
    for (const [, href] of html.matchAll(/href="(\/[^"#]*)"/g)) assert.ok(existsSync(source(SITE + href)), `${page} links to ${href}, which has no page`);
  }
});

test('each question page\'s FAQPage JSON-LD is its question and the answer it shows', () => {
  for (const page of answerPages().filter(p => /^\/questions\/./.test(p))) {
    const html = read(page.slice(1) + 'index.html');
    const json = /<script type="application\/ld\+json">([\s\S]*?)<\/script>/.exec(html)?.[1];
    assert.ok(json, `${page} has no JSON-LD`);
    const ld = JSON.parse(json);
    assert.equal(ld['@type'], 'FAQPage');
    assert.equal(ld.url, SITE + page);
    const [q] = ld.mainEntity;
    const unescape = s => s.replace(/&#39;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
    assert.equal(q.name, unescape(/<h1[^>]*>([^<]+)<\/h1>/.exec(html)[1]), `${page}: the question`);
    const lead = /<p class="answer">([\s\S]*?)<\/p>/.exec(html)[1].replace(/<[^>]+>/g, '');
    assert.equal(q.acceptedAnswer.text, unescape(lead), `${page}: the answer`);
  }
});

test('the sitemap and llms.txt list every answer page, and the home page links to them', () => {
  const xml = read('sitemap.xml');
  const llms = read('llms.txt');
  for (const page of answerPages()) {
    assert.ok(xml.includes(`<loc>${SITE}${page}</loc>`), `sitemap is missing ${page}`);
    if (page !== '/vs/') assert.ok(llms.includes(`](${SITE}${page})`), `llms.txt is missing ${page}`);
  }
  assert.ok(read('index.html').includes('<a href="/questions/">'), 'the home page\'s Questions link to the rest');
});

test('the questions index\'s sentence can reach every question, and each choice finds one', () => {
  const html = read('questions/index.html');
  const choices = id => [...new RegExp(`<select id="${id}"[^>]*>([\\s\\S]*?)</select>`).exec(html)[1].matchAll(/value="([^"]+)"/g)].map(m => m[1]);
  const fors = choices('for'), abouts = choices('about');
  assert.deepEqual([fors[0], abouts[0]], ['any', 'all'], 'the sentence starts on every question');
  const rows = [...html.matchAll(/<li([^>]*)><a href="\/(?:questions|vs)\//g)].map(m => m[1]);
  assert.ok(rows.length > 0);
  const tags = rows.map(attrs => ({
    for: /data-for="([^"]+)"/.exec(attrs)?.[1]?.split(' ') ?? [],
    about: /data-about="([^"]+)"/.exec(attrs)?.[1],
  }));
  for (const t of tags) {
    assert.ok(t.for.length && t.for.every(f => fors.includes(f) && f !== 'any'), `who a row is for: ${t.for}`);
    assert.ok(abouts.includes(t.about) && t.about !== 'all', `what a row is about: ${t.about}`);
  }
  for (const f of fors.slice(1)) assert.ok(tags.some(t => t.for.includes(f)), `no question for "${f}"`);
  for (const a of abouts.slice(1)) assert.ok(tags.some(t => t.about === a), `no question about "${a}"`);
});

test('each answer page\'s back button leads to its index, not the home page', () => {
  for (const dir of ['questions', 'vs']) {
    for (const slug of readdirSync(join(root, dir), { withFileTypes: true }).filter(d => d.isDirectory()).map(d => d.name)) {
      const html = read(`${dir}/${slug}/index.html`);
      assert.match(html, new RegExp(`<a class="back" href="/${dir}/">`), `${dir}/${slug}`);
    }
  }
});
