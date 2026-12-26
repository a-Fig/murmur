# Pictures in a pull request

How the before, the after and the GIF that `CLAUDE.md` asks for get into a pull request's body.

## Getting a picture into the body

`gh` can't upload images. This repo is public, so `scripts/pr-media.sh` puts them on a `pr-media`
branch and prints Markdown that embeds them by URL:

```sh
scripts/pr-media.sh 247 before.png after.png move.gif   # prints one Markdown image per file
scripts/pr-media.sh --remove 247                        # takes the PR's files off the branch again
```

Paste the printed lines under `## Screenshots` in the body. Things worth knowing:

- **Nothing in your checkout changes.** It uses only plumbing (`hash-object`, a temporary index,
  `commit-tree`, `push <sha>:refs/heads/pr-media`), never a checkout, so it is safe while someone
  edits the same working tree. The branch holds only pictures, none of the repo.
- **The URLs are pinned to a commit**, so a later push never changes a picture. Adding the same
  file again with new content gives new URLs; the old ones keep serving the old file.
- **It is public, and permanent.** Anyone can read the branch, and history keeps removed files, so
  `--remove` stops showing a file, it doesn't erase it. Check a screenshot for secrets first: the
  address `mur ui` prints carries a key, so capture the page, not a browser's address bar. Keep each
  file small (a GIF under a few MB); the script warns above 5 MB.
- Names are letters, digits, `.`, `_` and `-`; the extension is png, jpg, gif or webp.
- If two people push at once, it fetches the new tip and tries again, up to five times.

## Taking the pictures

Take the before from a build of the PR's base commit (`git worktree add ../base <sha>`), the after
from the branch, with the same data and window size so the two compare. `playwright-core` can take
both; `executablePath` points it at a Chromium you already have. For terminal output, put the text in
a `<pre>` on a dark page and screenshot that.

`ffmpeg` turns a recording into a GIF, with a palette so the colors hold:

```sh
ffmpeg -i recording.webm -vf "fps=12,scale=800:-1:flags=lanczos,split[a][b];[a]palettegen[p];[b][p]paletteuse" move.gif
```
