// Renders the hero's clip, from site/: node src/render-hero.mjs src/hero-scene.html . [wide|tall]
// Needs playwright-core importable, Chromium at the path below, and ffmpeg on PATH. It writes
// hero-<shape>.mp4, one loop of the scene, and hero-<shape>-first.png and -last.png: the empty first
// frame the clip starts from, and the finished exchange that people who asked for less motion see
// instead of the clip. Convert both to .webp. GIF=1 also writes hero-<shape>.gif, for places that
// can't play video.
// paint(t) is pure, so each frame is the page at an exact time and the loop closes on itself.
import { chromium } from 'playwright-core';
import { spawn, spawnSync } from 'node:child_process';
import path from 'node:path';
import fs from 'node:fs';
import { pathToFileURL } from 'node:url';

const [source, outDir, only] = process.argv.slice(2);
const FPS = 30, STILL = 7;
const FORMATS = {
  wide: { viewport: { width: 760, height: 150 }, scale: 2, crf: 24 },
  tall: { viewport: { width: 360, height: 356 }, scale: 3, crf: 24 },
};
const chrome = path.join(process.env.LOCALAPPDATA, 'ms-playwright', 'chromium-1248', 'chrome-win64', 'chrome.exe');
fs.mkdirSync(outDir, { recursive: true });

const br = await chromium.launch({ executablePath: chrome });
try {
  for (const [name, f] of Object.entries(FORMATS)) {
    if (only && only !== name) continue;
    const ctx = await br.newContext({ viewport: f.viewport, deviceScaleFactor: f.scale });
    const page = await ctx.newPage();
    await page.goto(pathToFileURL(path.resolve(source)).href + '?t=0');
    await page.evaluate(() => document.fonts.ready);
    const loop = await page.evaluate(() => window.__loop);
    const shot = async t => { await page.evaluate(v => window.__paint(v), t); return page.screenshot({ type: 'png' }); };
    const out = path.join(outDir, `hero-${name}.mp4`);
    const ff = spawn('ffmpeg', ['-y', '-loglevel', 'error', '-f', 'image2pipe', '-c:v', 'png', '-framerate', String(FPS), '-i', '-',
      '-vf', 'scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p',
      '-c:v', 'libx264', '-preset', 'slow', '-crf', String(f.crf), '-tune', 'animation',
      '-colorspace', 'bt709', '-color_primaries', 'bt709', '-color_trc', 'bt709', '-color_range', 'tv',
      '-movflags', '+faststart', '-an', out], { stdio: ['pipe', 'inherit', 'inherit'] });
    const done = new Promise((ok, no) => ff.on('close', c => c ? no(new Error(`ffmpeg ${c}`)) : ok()));
    const frames = Math.round(loop * FPS);
    for (let i = 0; i < frames; i++) {
      const png = await shot(i / FPS);
      if (i === 0) fs.writeFileSync(path.join(outDir, `hero-${name}-first.png`), png);
      if (!ff.stdin.write(png)) await new Promise(r => ff.stdin.once('drain', r));
    }
    ff.stdin.end();
    await done;
    fs.writeFileSync(path.join(outDir, `hero-${name}-last.png`), await shot(STILL));
    console.log(out, (fs.statSync(out).size / 1e3).toFixed(0), 'kB');
    if (process.env.GIF) {
      const gif = path.join(outDir, `hero-${name}.gif`);
      spawnSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', out, '-vf',
        'fps=15,split[a][b];[a]palettegen=max_colors=48:stats_mode=diff[p];[b][p]paletteuse=dither=none', gif], { stdio: 'inherit' });
      console.log(gif, (fs.statSync(gif).size / 1e3).toFixed(0), 'kB');
    }
    await ctx.close();
  }
} finally {
  await br.close();
}
