# Brand

The brand dates from 2026-11-10. Its source is Tyler's Figma file, "murmur"; the files here were
cut from that file's SVG export, so the shapes are the designer's and nothing was redrawn.

## Taglines

Kept for later use; not on the site yet (2026-11-14).

- **Your team's agents, moving as one.** Tyler's pick. A murmuration is a flock of starlings moving as one with no leader, which is what Murmur does for a team's agents: they steer each other, and no single agent orchestrates.
- **Murmur: agent swarms for teams.** The plainer sibling, for positioning Murmur as the practical way for a team to run an agent swarm.

Evidence to pair with them: at the AIE x MLH hackathon at Code Summit (2026-11-13), 4 people ran 21 Claude Code sessions on 4 laptops for about 4 hours on github.com/a-Fig/cue, with 44 merged PRs and 225 agent messages, and the result held together.

## The mark

Two agents side by side that read as an M: two agents in one repo, talking. The left one has round
eyes; the right one's are slanted like a quotation mark.

| File | What it is |
| --- | --- |
| `docs/assets/brand/mark.svg` | The mark, filled, ink |
| `docs/assets/brand/mark-outline.svg` | The mark, outlined, ink |
| `docs/assets/brand/wordmark.svg` | "murmur" in Fredoka One, as outlines, ink |
| `docs/assets/brand/lockup.svg` | The mark as the M of "murmur", outlined, ink, for light grounds |
| `docs/assets/brand/lockup-on-blue.svg` | The same, filled: cream mark, butter letters |
| `docs/assets/brand/lockup-stacked-on-blue.svg` | The mark over the wordmark, cream and butter |
| `docs/assets/brand/icon.svg` | The cream mark on a blue tile: the tab icon and app icon |
| `docs/assets/banner.svg` | The README's header |
| `docs/assets/brand/social-preview.png` | 1280x640, for the GitHub repo's social preview, which is set by hand in the repo's settings |

`site/favicon.svg` and `internal/web/static/assets/favicon.svg` are copies of `icon.svg`, because
the site and the binary each serve their own files. `site/favicon-32.png` and
`site/apple-touch-icon.png` are rasters of it; the touch icon has square corners, since iOS rounds
them.

The Figma file's rules: leave one eye-width of clear space on every side, keep the mark at least
24px wide and the inline lockup at least 96px wide, and never redraw or stretch either. Another
color is a change of `fill`, not a new drawing.

## Where the logo appears

- README: the banner at the top, the icon at the foot.
- Tab icons: the site's and the `mur ui` page's. `mur ui` also shows the icon on its sign-in gate,
  and the inline lockup at the top of its sidebar.
- Home page: the lockup behind the hero's reeded glass (on a phone, the wordmark there and the
  mark at the hero's foot), the mark in the hero's top left corner on screens 1000px and wider, the mark before "Murmur daemon" in the How it works diagram, and the
  lockup at the start of the footer.
- About, Privacy, Contact and Other ways to use Murmur: the mark in the back pill, the lockup in
  the footer.
- The daemon page: the mark in the back pill, the lockup in the footer, in cream.
- The stats pages: the mark on the header's blue tile.
- `site/og.jpg`, the card a shared link shows: the home page's hero.

The hero's lockup (2026-11-12, #488) is the one place the logo is changed, and Tyler chose each
change from drafts. It took the place of the word "murmur" in Inter. The mark is drawn at 85% of its
size in `lockup-on-blue.svg` and the letters at 145%, on the same base line: at the file's
proportions the letters were small enough that the glass broke them apart. Both are blurred and bent
by the glass, at under half the strength the Inter word had (11 against 24), which is the most the
mark's eyes survive. The eyes of that mark, and of the one in the corner, follow the pointer by a few
units; they stay holes cut from the designer's shapes, and nothing moves on a touch screen or with
reduced motion.

On a phone (600px and narrower, #498) the hero is cleaner: the wordmark alone in butter where the
lockup is, the mark in cream at the hero's foot with its lower third below the edge, and only the
headline and the button over the glass; the sentence that explains Murmur opens How it works
instead. The wordmark is behind the gentlest glass (scale 4), as Tyler asked on 2026-11-12 for less
bend in it than #498's draft had.

## Color

Three colors and one neutral: blue and cream carry the page, butter is the one loud accent, ink is
the text. Every other step is a tint or shade of these four, and each is a value the site already
uses. `docs/brand.html` shows them all, with the logo on each ground; open it in a browser.

| Name | Hex | Use |
| --- | --- | --- |
| blue/100 | `#DCE6FF` | Chips behind code on cream |
| blue/500 | `#225BFF` | The brand blue: page grounds, the icon's tile, links on cream |
| blue/700 | `#1640BF` | Text on blue/100, pressed states |
| butter/300 | `#FEF6C4` | A quiet highlight |
| butter/500 | `#FDEE8C` | The accent: the hero word, the primary button, message cards |
| butter/700 | `#E6CC3F` | Butter where it needs an edge on cream |
| cream/100 | `#FFFBEA` | The sheets, text on blue and ink, the mark on blue |
| cream/200 | `#F5F2E3` | Surfaces on cream |
| cream/300 | `#DDD7B8` | Borders and rules |
| ink/500 | `#3A4670` | Secondary text |
| ink/700 | `#16265C` | Surfaces on ink |
| ink/900 | `#0E1B45` | Text, dark grounds, the logo on light grounds |

| Token | Light | Dark |
| --- | --- | --- |
| bg/canvas | cream/100 | ink/900 |
| bg/surface | cream/200 | ink/700 |
| bg/brand | blue/500 | blue/500 |
| bg/highlight | butter/500 | butter/500 |
| text/primary | ink/900 | cream/100 |
| text/secondary | ink/500 | cream/300 |
| text/link | blue/500 | butter/500 |
| logo/ink | ink/900 | cream/100 |
| logo/accent | blue/500 | butter/500 |
| border/default | cream/300 | ink/500 |

Contrast, measured 2026-11-10: cream on blue/500 is 5.1:1 and blue/500 on cream is the same, so
either carries body text. Butter on blue/500 is 4.4:1, which is right for the logo and large text
and just short of the 4.5:1 a sentence needs. Ink on butter is 14.1:1.

The Figma file proposes a different palette: a lighter blue `#258EE3`, cream `#FFFDF4`, butter
`#FFEF8C` and navy `#05224D`. The site was built in it on 2026-11-10 and Tyler preferred the look
it already had, so this palette stayed and the logo files were colored to match. Cream on
`#258EE3` is 3.4:1, below what body text needs.

## Type

The wordmark is Fredoka One and ships as outlines, so nothing loads the font. The site is set in
Inter; the only Fredoka on it is the logo's own letters. The Figma
file proposes Rubik for text and JetBrains Mono for commands. The desktop page's Sky theme
uses Rubik.

## The mur ui page

The `mur ui` page opens in Dim, with a dark sidebar, a lighter list and the lightest grey behind
the conversation. Dark and Light use T3 Code's tokens (`internal/web/static/assets/style.css`).

Every theme shares the sidebar's top corner, which Murmur Night brought in (#1068, #1102): the
Figma v3 inline lockup with the fold button beside it, then the repo picker as a bordered, rounded
select. A theme changes only its colours there. The lockup is one drawing in four fills, in
`internal/web/static/assets/`: `lockup-white.svg` (exported from Figma) for Dark, Dim and Murmur
Night, `lockup-ink.svg` (ink/900) for Light, `lockup-navy.svg` (Sky's `#05224D` text) for Sky and
`lockup-blue.svg` (blue/500, `#258EE3`, as the v3 design's light frame draws it) for Murmur Day.

Sky takes Rubik, navy text and the sky and butter colors from the Figma v3 design (#416).
A pale blue sidebar and conversation list frame a cream-to-sky thread, with butter for
a person's own messages. The panes keep the desktop page's spacing and hierarchy.

Murmur Night (added 2026-11-22 as Night; renamed with Murmur Day on 2026-11-26 when they replaced
the earlier cream-and-ink Murmur theme, #1182; theme id `night`) is the Figma v3 design's dark
version, also in Rubik, and copies its layout as well as its colours: the conversation list, the
thread and the other views float as rounded glass panels on a navy backdrop with soft blue glows.
Panes are near-black navy (`#0B1321`), text white, quieter text blue-grey (`#A8B8CF`, `#B8C5D8` in
the sidebar), and the v3 blue (`#1767B0`) marks what is pressed, the picked sidebar row and a
person's own messages: white on it is 5.8:1. As text on the page that blue is 3.2:1, so the
new-messages line and a copied button use light blue (`#9CCBF3`) instead. The layout needs the page
768px or wider; narrower, Murmur Night keeps the colours on the usual layout.

Murmur Day (added 2026-11-23 as Day, theme id `day`) is the v3 design's light version (#1018's light
frame), drawn as Murmur Night is: Rubik, and on screens 768px or wider the same floating layout,
here white glass cards (white at 74%, with white edges and the frame's soft shadow) on a butter page
(`#FFF6C2`) under blurred sky and butter glows, as the frame's four blobs are. The sidebar is cream
(`#FFFDF4`) with butter (`#FFEF8C`) for the picked row, text navy (`#05224D`, quieter `#3A4F73`, 7:1
or more). The v3 blue marks what is pressed and a person's own messages. The frame draws its bubbles
in blue/500, where cream is 3.4:1, so Murmur Day uses `#1767B0`, Murmur Night's blue, where cream is
5.7:1. Sky, an earlier take on the same light palette, keeps the usual panes, a blue sidebar and
butter bubbles.

A session's face is a ghost (#579) and a person's is their initial, both on their device's colour;
a person has no ring (Tyler, 2026-11-15; the first version had it the other way round).

One session in four gets a classic ghost (#579): one of 16 ghosts (`ghost-*.svg` in
`internal/web/static/assets/ghosts/`) and one of 15 accessories (`acc-*.svg`) or none, 256 faces in
all. They are named for ways of talking quietly (murmur, hush, whisper, psst), and their bodies are
the brand's light tints. `scripts/ghosts.py` draws them and `docs/ghosts.html`, a sheet of every
one. The kit was to replace them, and Tyler kept them beside it at a fixed one in four (2026-12-02),
so they aren't lost among the kit's thousands of mixes. A session that had a classic and still gets
one keeps the same one (`classicGhost` in `faces.js`).

Since 2026-12-01 (#1447) the other three in four are mixed from the kit in the Figma file "murmur"
(page "Ghost kit · mix & match"): 16 shapes, each facing either way, 9 body colours, 12 expressions
and 64 accessories for the head, eyes, neck, hand and belly. One ghost in ten has no accessory, four
in ten have two, and the rest have one. The style is the logo's: smooth, flat shapes with tilted oval
eyes and no outlines. A black ghost has a white face. Shapes, colours and expressions alone make
3,456 ghosts, before any accessory.

- **The name picks the mix** (`ghostMix` in `ghosts.js`), so a session wears the same ghost
  everywhere. The new kit gave every session a new ghost, and so would changing the kit's lists.
- **A ghost never holds anything of its own colour** (the designer's rule, 2026-11-30). It goes for
  every part of the object, and near matches count. The page also applies it to what a ghost wears.
  The least difference allowed is 0.17 in OKLab (`itemSuits`), and the tests check it on ghosts as
  drawn.
- **The colours are the ones that show on every device colour** and on offline grey. The kit's red,
  berry, violet, blue and teal bodies, and its green, teal, blue and violet as an accessory's main
  colour, are left out, because each fades into at least one. Figma draws the ghosts on circles in
  the brand's colours. The page keeps the device's colour, which says whose machine a session is on
  (#560).
- **They are drawn in the browser** (`ghostart.js`), because an accessory is fitted to the body it is
  on: art for each pair would be several megabytes. A ghost takes
  about 4 ms to draw in Node, and took 9 ms in a browser on a busy machine (2026-12-01). Each name's
  is drawn once while the page is open, so a list with 150 new names paused that page for 1.3 s.
- **Each ghost is drawn as large as fits the round tile** (2026-12-02, Tyler: some were too small).
  The bottom 8% of a body's hem may run off the tile and is cut there, so a wide or tall ghost
  isn't shrunk to fit its corners (`HEM` in `ghostart.js`). Everything else stays inside.
- **A session's name and its ghost are separate** (Tyler, 2026-12-02): the name is only hashed to
  pick the mix. The names' words are the ones in `internal/names`, not the kit's ghosts' names.
- **The site** (`site/ghosts/`) has its own copies of seven of the classic pieces.

## Renders

`site/how-wide.mp4`, `site/how-tall.mp4` and their posters are rendered from
`site/src/how-scene.html` by `site/src/render-video.mjs`. The hero's clip, `site/hero-wide.mp4`,
`site/hero-tall.mp4` and their posters, is rendered from `site/src/hero-scene.html` by
`site/src/render-hero.mjs` (2026-12-08). `docs/assets/murmur-demo.gif` comes from
the wide film, played 1.3 times as fast (Tyler, 2026-11-23), at about 14 frames a second, 960px wide. A change to the palette means rendering all
of them again.

`site/og.jpg` is a capture of the home page's hero (2026-11-12, #488; before that it was the film's
last frame). It was taken in Chromium at 1200x735 and twice the pixel density, with the hero's
minimum height set to 735px and the line for agents hidden, at a moment the glint was crossing, and
scaled down to 1200x735. All six pages share it, so a change to the hero means taking it again.
