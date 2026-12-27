# Lowkey Media Viewer: a personal fork

This is a personal fork of [SteveCastle/loki](https://github.com/SteveCastle/loki), the Lowkey Media Viewer and Lowkey Media Server. It carries a few fixes and features I use on my own library, kept small and separate so the original author can pick up any of them.

**Looking for the program itself?** Download it from [lowkeyviewer.com](https://lowkeyviewer.com) or the [upstream repository](https://github.com/SteveCastle/loki). The original README is [README.upstream.md](README.upstream.md).

## What's different here

See **[FORK_CHANGES.md](FORK_CHANGES.md)** for the full guide: commit hashes, what each change does, screenshots, and the `git cherry-pick` commands to apply a feature on its own.

| Feature | What it changes |
|---|---|
| Rating tag from Auto Tag | Auto Tag also adds a rating tag: `general`, `sensitive`, `questionable` or `explicit` ([#153](https://github.com/SteveCastle/loki/issues/153)) |
| Auto Tag skips non-media files | Audio and other files no longer fail Auto Tag on every run |
| Frames for every video type and AVIF | `.m4v`, `.avif` and other video files no longer fail Auto Tag, Embed and Faces |
| Corrupt files are skipped | Undecodable files are skipped by Auto Tag, Embed and Faces instead of failing every run |
| Date sort uses the file's modified time | A new `media.mtime` column, used by the viewer and server date sort, the File Info card and the Media Browser |
| Workflow improvements | Every task has **run after** / **run next** sockets, an example Library Refresh workflow, and a Run a Workflow panel on the Home page. Library Refresh also groups similar images and speeds up searches, queued by its Process step |
| A typed search line | The viewer's search box takes a line with E-Hentai's operators (`"long hair" -comic ~cat$ ~dog$ people:anna`) and suggests tags while you type |
| Faster library searches | First searches on a large library take a second or three instead of 7 to 44. Small libraries get this at start-up, large ones from a **Speed Up Searches** job |
| Similar images as one item | The library lists near-identical images once, as the least censored and then sharpest one, with the number of files the bar holds on them (and how many of those a search found), and a faded bar beside the open image shows the others. Up and Down move through them. A group forms around the image it is listed as, and a search lists one of two look-alikes even when they are in different groups, so an image's look-alikes aren't listed again. Exact copies and files that score 100% can be left out |
| Changeable keyboard shortcuts | Click a shortcut in the viewer's settings to give it another key |
| Videos the browser can't decode | Motion JPEG and other undecodable videos play in the desktop viewer from a converted copy, and the error screen no longer offers to remove a file that is still on disk |
| Jobs keep their results when the database is busy | A save waits for its turn instead of failing with "database is locked", ingest no longer blocks other jobs, and both programs use an SQLite without the WAL corruption bug |
| Tag thumbnails don't wait for tag counts | The tag list's counts run on their own connection, so thumbnails and other queries aren't held up by them |
| Writes take turns | The server's jobs save in the order they asked, so one isn't kept waiting for seconds while others go first |
| Searches from memory | The server keeps the library's tags in memory, so searches finish several times sooner. The viewer uses it when the server is running, and searches by itself when it isn't |
| A compact library | An optional conversion that stores files and tags as numbers, so the library takes much less space and tag searches are quicker. It is checked row by row, and can be converted back at any time |
| Shorter job records | A finished job keeps the first and last 500 lines of its log instead of all of it |
| Thumbnail cleanup with the viewer open | It no longer fails, and with it Library Refresh, because the viewer has a file of its browser engine locked |
| Hard links for identical files | A **Hard Link Duplicates** job stores identical files once and keeps every file and library item |
| One content, many files | The library knows which files hold the same bytes. Tags, faces and fingerprints are worked out once for each contents, a moved or renamed file keeps its entry, and Ingest can hard-link a new copy, or a file that another program wrote again, to the file the library already has. Library Refresh does all of it |
| Autoplay needs the loops and the time | With both a time and a number of loops set, a video or animated GIF plays its loops and stays at least the time, instead of leaving at whichever comes first. One at least ten times as long as the time is played through once |
| Loops of a short video are counted once | A video under two seconds no longer counts a loop on every time update |
| GIF loops in the web viewer | The web viewer reads a GIF's duration from the server as seconds, so its loops are timed instead of one being reported on every check |
| Autoplay plays the look-alikes behind a picture | A picture that stands for its look-alikes in the list shows each of them for a second, and a pass through them all counts as one loop |
| How censored each look-alike is | The server and the desktop app tell the viewer each file's censor level with the similar sets |
| Autoplay skips censored versions | Censored versions behind a picture that is not censored are not played, unless a setting says to |
| Autoplay loads the next file ahead | The file autoplay shows next is loaded while the one before is still on screen, so a picture or GIF is there the moment it is shown, with a setting to turn that off |
| Autoplay keeps the next video ready | The video autoplay shows next waits, loaded and unseen, in the player that will show it, so it has its first picture and its size the moment its turn comes |
| An optimized GIF keeps its results | A library GIF that gif_optimizer made smaller keeps its tags, faces and fingerprint, and is hard-linked to its copies again |
| New GIFs optimized before they are hashed | Ingest can run gif_optimizer on new GIFs first, so the hash they get is the one they keep, and the same GIF downloaded again is recognized |
| Tests leave your own logs alone | Running the server's tests no longer adds entries to the developer's own query log and workflow runs |

![Run a Workflow panel on the Home page](docs/fork/home-run-workflow.png)

## Versioning

The version in `package.json` stays the same as upstream's (currently 2.42.0). This fork publishes no releases, and its Release workflow is disabled. The viewer doesn't update itself, because the updates would be upstream's and replace the fork's build.
