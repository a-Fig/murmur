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
change from drafts. At the proportions of `lockup-on-blue.svg` the glass broke the letters apart, so
the mark is drawn at 85% of its size and the letters at 145%, on the same base line, behind glass
weak enough that the mark's eyes survive. On a phone (600px and narrower, #498) the wordmark is
there alone, behind the gentlest glass, as Tyler asked.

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

The `mur ui` page opens in Dim. Dark and Light use T3 Code's tokens; Sky, Murmur Night and Murmur Day
come from the Figma v3 design (#416, #1182) and use Rubik. Their colours, with the contrast of each,
are in `internal/web/static/assets/style.css`.

A theme changes only the colours of the sidebar's top corner (#1068, #1102). The lockup there is one
drawing in four fills, in `internal/web/static/assets/`: `lockup-white.svg` for Dark, Dim and Murmur
Night, `lockup-ink.svg` for Light, `lockup-navy.svg` for Sky and `lockup-blue.svg` for Murmur Day.
Blue text on Murmur Night is light blue (`#9CCBF3`), since the v3 blue (`#1767B0`) is 3.2:1 on its
page. Murmur Day's bubbles are `#1767B0`, where the design draws blue/500, on which cream is 3.4:1.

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
`site/src/how-scene.html` by `site/src/render-video.mjs`. `docs/assets/murmur-demo.gif` comes from
the wide film, played 1.3 times as fast (Tyler, 2026-11-23), at about 14 frames a second, 960px wide. A change to the palette means rendering all
of them again.

`site/og.jpg` is a capture of the home page's hero (#488), taken in Chromium at 1200x735 and twice the
pixel density, with the hero's minimum height set to 735px and the line for agents hidden, and scaled
down to 1200x735. All six pages share it, so a change to the hero means taking it again.
