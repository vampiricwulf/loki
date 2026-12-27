# Changes in this fork, for cherry-picking

This fork carries a handful of changes on top of [SteveCastle/loki](https://github.com/SteveCastle/loki) `master`. Each feature below can be taken on its own. Every group was cherry-picked onto upstream `master` by itself and checked to apply cleanly, build (`go build ./...`) and pass the Go tests for `tasks`, `media` and the server package.

The version in `package.json` is the same as upstream's (2.42.0), and the fork doesn't publish releases.

## At a glance

| # | Feature | Area | Commits, in order | Size |
|---|---|---|---|---|
| 1 | [Rating tag from Auto Tag](#1-rating-tag-from-auto-tag-153) | ONNX tagger | `bef71d2` | small |
| 2 | [Auto Tag skips non-media files](#2-auto-tag-skips-non-media-files) | server | `43b6195` | 3 lines |
| 3 | [Frames for every video type and AVIF](#3-frames-for-every-video-type-and-avif) | server | `bfe67bc` | small |
| 4 | [Corrupt files are skipped, not retried forever](#4-corrupt-files-are-skipped-not-retried-forever) | tagger, embed, faces workers | `162fab9` (needs 3) | medium |
| 5 | [Date sort uses the file's real modified time](#5-date-sort-uses-the-files-real-modified-time) | server, viewer, web UI | `4d27acc` `2fa534b` `18b584e` `caa36a8` `8dca9af` `71a00d5` `bccdf57` (the last needs `b40854a` from 20) | large |
| 6 | [Workflow ordering, examples, and running from Home](#6-workflow-ordering-examples-and-running-from-home) | workflow editor, Home page | `94004f6` `fc7db26` `13834ed` `a4e7f08` `17b9e30` (the last needs 8 and `d730758` from 10) | medium |
| 7 | [A typed search line](#7-a-typed-search-line) | viewer, server | `76c5648` `1865476` `471496a` `edd6ce5` `9b15f4a` `1199373` `342518c` `76384f6` `a7b951d` `2af43d5` `a9a3c4b` `023efde` `6cbdd43` (needs `4d27acc` and `2fa534b` from 5) | large |
| 8 | [Faster library searches](#8-faster-library-searches) | server, viewer | `90a2009` `a428d52` (needs 7) | medium |
| 9 | [Tests leave your own logs alone](#9-tests-leave-your-own-logs-alone) | server tests | `c7c5a61` | small |
| 10 | [Similar images as one item](#10-similar-images-as-one-item) | server, viewer | `d730758` `17a5add` `f7bfbdf` `1e22568` `9f631d1` `225c8e1` `840f663` `222b9af` `de1d35e` `cb48fa0` `f6c2ffd` `4293b75` (needs 7, and 11 before `1e22568`) | large |
| 11 | [Changeable keyboard shortcuts](#11-changeable-keyboard-shortcuts) | viewer | `b2e331b` (needs `17a5add` and `f7bfbdf` from 10) | medium |
| 12 | [Videos the browser can't decode](#12-videos-the-browser-cant-decode) | viewer | `7a12c3b` `982daa3` | medium |
| 13 | [Jobs keep their results when the database is busy](#13-jobs-keep-their-results-when-the-database-is-busy) | server, viewer | `6ebb2a5` `114e4f4` `4dde266` `89ab50a` `f0a0d61` `e12da72` (`114e4f4` needs `4d27acc` from 5) | medium |
| 14 | [Tag thumbnails don't wait for tag counts](#14-tag-thumbnails-dont-wait-for-tag-counts) | viewer | `b1c687a` | small |
| 15 | [Writes take turns](#15-writes-take-turns) | server | `820fceb` | small |
| 16 | [Searches from memory](#16-searches-from-memory) | server, viewer | `194aec8` `1b4cfd1` `d734ead` (needs 5, 7 and `4dde266` `f0a0d61` from 13) | medium |
| 17 | [A compact library](#17-a-compact-library) | server, viewer | `ea22c90` `ec11cd0` `db4c5b2` `f984d59` `36161f3` `6a09ef1` `43c4915` `7e91df0` `5177d3c` `ef601e2` `30698f5` `84d26e4` `9632b0c` (needs 5, 7, 8, 10, 11, 13, 14, 15, 16) | large |
| 18 | [Shorter job records](#18-shorter-job-records) | server | `301f4ff` (needs `90a2009` from 8) | small |
| 19 | [Thumbnail cleanup with the viewer open](#19-thumbnail-cleanup-with-the-viewer-open) | server | `431bc58` | small |
| 20 | [Hard links for identical files](#20-hard-links-for-identical-files) | server | `b40854a` `1c537e0` `39acbca` (the last needs `17b9e30` from 6) | medium |
| 21 | [One content, many files](#21-one-content-many-files) | server, viewer | `2f354b2` `8a75c0c` `455c239` `0fd2195` `4da2dce` `aacd623` `d035654` `554bf23` `98c146e` `d6004d0` `7eefe8e` `bc2338d` `458e465` `ffc4869` `dfcef00` (needs 5, 6, 7, 8, 10, 11, 13 to 17 and 20) | large |
| 22 | [Autoplay needs the loops and the time](#22-autoplay-needs-the-loops-and-the-time) | viewer | `0b06216` | small |
| 23 | [Loops of a short video are counted once](#23-loops-of-a-short-video-are-counted-once) | viewer | `028f097` | small |
| 24 | [GIF loops in the web viewer](#24-gif-loops-in-the-web-viewer) | web viewer | `09d7b00` | small |
| 25 | [Autoplay plays the look-alikes behind a picture](#25-autoplay-plays-the-look-alikes-behind-a-picture) | viewer | `ac794d9` (needs 10 and 22) | small |
| 26 | [How censored each look-alike is](#26-how-censored-each-look-alike-is) | server, viewer | `673e015` (needs 10, and 21 up to `d035654`) | small |
| 27 | [Autoplay skips censored versions](#27-autoplay-skips-censored-versions) | viewer | `4e69193` (needs 25 and 26) | small |
| 28 | [Autoplay loads the next file ahead](#28-autoplay-loads-the-next-file-ahead) | viewer | `5142824` (needs 27) | small |
| 29 | [Autoplay keeps the next video ready](#29-autoplay-keeps-the-next-video-ready) | viewer | `900e4a6` (needs 12, 23 and 28) | small |
| 30 | [An optimized GIF keeps its results](#30-an-optimized-gif-keeps-its-results) | server | `e9ec59e` (needs 21) | small |
| 31 | [New GIFs optimized before they are hashed](#31-new-gifs-optimized-before-they-are-hashed) | server | `5340d61` (needs 30) | medium |
| 32 | [Autoplay plays a long video once](#32-autoplay-plays-a-long-video-once) | viewer | `8d753bc` `0e98246` (needs 29) | small |

Each commit makes one change. The history is a straight line on top of upstream `master`:

```mermaid
gitGraph
  commit id: "upstream master"
  branch fork
  commit id: "bef71d2 rating"
  commit id: "43b6195 autotag ext"
  commit id: "bfe67bc frames"
  commit id: "162fab9 undecodable"
  commit id: "4d27acc mtime"
  commit id: "2fa534b viewer"
  commit id: "18b584e File Info"
  commit id: "caa36a8 checkbox"
  commit id: "8dca9af column"
  commit id: "94004f6 sockets"
  commit id: "fc7db26 labels"
  commit id: "13834ed examples"
  commit id: "a4e7f08 Home panel"
  commit id: "76c5648 LINE queries"
  commit id: "1865476 orientation"
  commit id: "471496a line jobs"
  commit id: "edd6ce5 parser"
  commit id: "9b15f4a search line"
  commit id: "c7c5a61 test logs"
  commit id: "90a2009 search indexes"
  commit id: "a428d52 spare indexes"
  commit id: "1199373 tag gaps"
  commit id: "342518c similarity jobs"
  commit id: "76384f6 curly quotes"
  commit id: "a7b951d old searches"
  commit id: "2af43d5 early click"
  commit id: "a9a3c4b late click"
  commit id: "023efde empty line"
  commit id: "6cbdd43 in: values"
  commit id: "d730758 similar job"
  commit id: "17b9e30 refresh steps"
  commit id: "17a5add list helper"
  commit id: "f7bfbdf one per set"
  commit id: "b2e331b shortcuts"
  commit id: "1e22568 side bar"
  commit id: "7a12c3b playable copy"
  commit id: "982daa3 error screen"
  commit id: "9f631d1 least censored"
  commit id: "225c8e1 GIFs in the bar"
  commit id: "6ebb2a5 retry locked"
  commit id: "114e4f4 short ingest writes"
  commit id: "4dde266 wait to write"
  commit id: "89ab50a tags in one write"
  commit id: "f0a0d61 server SQLite"
  commit id: "e12da72 viewer SQLite"
  commit id: "b1c687a count connection"
  commit id: "820fceb write queue"
  commit id: "194aec8 list writer"
  commit id: "1b4cfd1 search index"
  commit id: "d734ead viewer asks it"
  commit id: "ea22c90 compact layout"
  commit id: "ec11cd0 server tag edits"
  commit id: "db4c5b2 viewer tag edits"
  commit id: "f984d59 index reads it"
  commit id: "36161f3 search by number"
  commit id: "6a09ef1 half precision"
  commit id: "43c4915 conversion"
  commit id: "7e91df0 viewer refuses newer"
  commit id: "5177d3c Compact Library page"
  commit id: "301f4ff shorter logs"
  commit id: "ef601e2 one tag index"
  commit id: "30698f5 back to original"
  commit id: "84d26e4 keeps both copies"
  commit id: "431bc58 skip browser files"
  commit id: "b40854a linked uploads"
  commit id: "1c537e0 hard link job"
  commit id: "39acbca in the example"
  commit id: "840f663 hide exact copies"
  commit id: "71a00d5 dates only move forward"
  commit id: "bccdf57 linked dates stay"
  commit id: "222b9af hide 100% matches"
  commit id: "2f354b2 content numbers"
  commit id: "8a75c0c one result per content"
  commit id: "455c239 ingest knows contents"
  commit id: "0fd2195 link identical files"
  commit id: "4da2dce queue grouping and indexes"
  commit id: "aacd623 example reordered"
  commit id: "d035654 copies by whole file"
  commit id: "de1d35e finds missed pairs"
  commit id: "cb48fa0 groups around the best file"
  commit id: "f6c2ffd one of two look-alikes in a search"
  commit id: "4293b75 the number is the side bar's"
  commit id: "554bf23 links a file written again"
  commit id: "98c146e a new copy is compared with its file"
  commit id: "d6004d0 another end is noticed"
  commit id: "7eefe8e a name the link job replaced"
  commit id: "bc2338d large files read to the end"
  commit id: "458e465 the other names of a changed file"
  commit id: "ffc4869 older contents get their hash"
  commit id: "dfcef00 two more tests"
  commit id: "0b06216 autoplay: loops and time"
  commit id: "028f097 short video loops"
  commit id: "09d7b00 GIF seconds"
  commit id: "ac794d9 autoplay: look-alikes"
  commit id: "673e015 censor levels"
  commit id: "4e69193 autoplay: skip censored"
  commit id: "5142824 autoplay: next file loaded ahead"
  commit id: "900e4a6 autoplay: next video kept ready"
  commit id: "e9ec59e contents: optimized GIFs"
  commit id: "5340d61 ingest: optimize new GIFs"
  commit id: "8d753bc web viewer: streams loop"
  commit id: "0e98246 autoplay: long videos once"
  commit id: "9632b0c analysis reads half precision"
```

### Taking everything

```bash
git remote add wulf https://github.com/vampiricwulf/loki.git
git fetch wulf
git cherry-pick -x bef71d2 43b6195 bfe67bc 162fab9 4d27acc 2fa534b 18b584e caa36a8 8dca9af 94004f6 fc7db26 13834ed a4e7f08 76c5648 1865476 471496a edd6ce5 9b15f4a c7c5a61 90a2009 a428d52 1199373 342518c 76384f6 a7b951d 2af43d5 a9a3c4b 023efde 6cbdd43 d730758 17b9e30 17a5add f7bfbdf b2e331b 1e22568 7a12c3b 982daa3 9f631d1 225c8e1 6ebb2a5 114e4f4 4dde266 89ab50a f0a0d61 e12da72 b1c687a 820fceb 194aec8 1b4cfd1 d734ead ea22c90 ec11cd0 db4c5b2 f984d59 36161f3 6a09ef1 43c4915 7e91df0 5177d3c 301f4ff ef601e2 30698f5 84d26e4 431bc58 b40854a 1c537e0 39acbca 840f663 71a00d5 bccdf57 222b9af 2f354b2 8a75c0c 455c239 0fd2195 4da2dce aacd623 d035654 de1d35e cb48fa0 f6c2ffd 4293b75 554bf23 98c146e d6004d0 7eefe8e bc2338d 458e465 ffc4869 dfcef00 0b06216 028f097 09d7b00 ac794d9 673e015 4e69193 5142824 900e4a6 e9ec59e 5340d61 8d753bc 0e98246 9632b0c
```

`162fab9` stops with a conflict in the imports of `media-server/cmd/embed/main.go`, because `upstream/master` now imports `encoding/json` where it adds `errors`. Keep both lines; nothing else conflicts.

The result is the same as this fork's `master`, apart from this guide, the README and the commit below.

### Not for upstream

`5fba6ae` removes the viewer's update check at start (`checkForUpdatesInBackground` in `src/main/main.ts`). It asks for upstream's releases, and installing one replaced the fork's build. The "Check for updates" button stays: it only shows the newest version. The commit is left out of the list above.

### Taking one feature

Use that feature's commits from the table, in the order shown. For example, to take only the workflow changes:

```bash
git cherry-pick -x 94004f6 fc7db26 13834ed a4e7f08
```

Within a group the commits build on each other, so take the whole group or a prefix of it. In feature 5, `4d27acc` is the base and the other five add to it. In feature 6, `94004f6` is the base, and `17b9e30` can be left out: it adds two jobs from features 8 and 10 to the example. Feature 7 needs the first two commits of feature 5, because its queries return the modified time. `1865476` is a separate fix that can be taken alone. The commits of feature 7 after `9b15f4a` are fixes to it. Each applies on its own after `9b15f4a`, except that `342518c` needs `1199373`, and `6cbdd43` needs the ones before it. Feature 8 needs feature 7, whose recorded queries its tests check; `a428d52` needs `90a2009`. In feature 10, the server's job (`d730758`) and the helper (`17a5add`) each apply alone; the rest needs feature 7. Features 10 and 11 meet in the key handling, so to take both in full use `d730758 17a5add f7bfbdf b2e331b 1e22568 9f631d1 225c8e1`, in that order, after feature 7. The two commits of feature 12 need nothing else, and `7a12c3b` can be taken without `982daa3`. In feature 13, `6ebb2a5`, `4dde266`, `89ab50a` and `e12da72` each apply alone; `114e4f4` needs `4d27acc` and `6ebb2a5`, and `f0a0d61` needs `4dde266`. Feature 4 needs feature 3: without it, `.m4v` and `.avif` files would be skipped for good instead of tagged. Feature 21 needs most of the others, as its section says, but its `4da2dce` applies alone.

The ONNX workers (`cmd/onnxtag`, `cmd/embed`) are built separately from the server. Features 1 and 4 change them, so they need rebuilding with `media-server/scripts/fetch-bundled-deps.{ps1,sh}` as well as the server.

---

## 1. Rating tag from Auto Tag (#153)

Commit `bef71d2`, in `onnxtag/onnxtag.go` with a new `rating_test.go`.

The WD tagger models score four rating classes, which the tagger used to drop. Auto Tag now adds the top-scoring class as a tag (`general`, `sensitive`, `questionable` or `explicit`), with no score threshold, ahead of the character and general tags. It is aimed at [SteveCastle/loki#153](https://github.com/SteveCastle/loki/issues/153), "ONNX Tagger missing tags".

For example, the tags for one image:

```text
before:  1girl, solo, outdoors, smile, ...
after:   general, 1girl, solo, outdoors, smile, ...
```

## 2. Auto Tag skips non-media files

Commit `43b6195`, three lines in `tasks/ops_pool.go`.

Auto Tag (ONNX) now applies only to image and video extensions, like the other ops do through `Applies`. Audio and other files used to reach the tagger and fail with `image: unknown format` on every run.

## 3. Frames for every video type and AVIF

Commit `bfe67bc`, in `tasks/embed_pool.go`, with a test in `tasks/autotag_pool_test.go`.

Auto Tag, Embed and Faces pull a frame out with ffmpeg for files the Go image decoders can't read. The list was `mp4, mov, avi, mkv, webm, wmv, gif, heic, heif`. It now covers every extension in the canonical video list, `.m4v` and `.mpg` among them, plus `.avif`. Those files used to reach the image decoder and fail.

## 4. Corrupt files are skipped, not retried forever

Commit `162fab9`, which needs feature 3, in the `cmd/onnxtag` and `cmd/embed` workers, `onnxtag`, `onnxface`, and the autotag, embed and faces ops.

A file that can't be decoded used to fail Auto Tag, Embed and Faces on every run, because the job errored and the file was never marked done. Now:

- `onnxtag.ErrUndecodable` wraps image decode failures.
- The `--serve` workers answer `SKIP <msg>` instead of `ERR <msg>` for them.
- The item ops, and Fix Faces, treat `SKIP` as "no result", the same way they treat an ffmpeg run that produces no frame.

A missing ffmpeg, a timeout or a cancellation still fail, and callers that process a single file still get the real error. Without feature 3, `.m4v` and `.avif` files would fail to decode, and this change would then skip them permanently.

On `upstream/master` it conflicts in the imports of `cmd/embed/main.go`: keep both `encoding/json` and `errors`.

| | A truncated `broken.jpg` in a run |
|---|---|
| Before | the item errors, the job ends failed, and the next run tries the same file again |
| After | the item counts as skipped, the job completes, and the file isn't retried |

## 5. Date sort uses the file's real modified time

Commits `4d27acc` (server), `2fa534b` (viewer), `18b584e` (File Info card), `caa36a8` (Media Browser checkbox), `8dca9af` (Media Browser column), `71a00d5` (dates only move forward) and `bccdf57` (the Modified Time step and linked files).

Sorting by Date used the tag's `created_at`. The Go server writes that in seconds and the desktop app writes it in milliseconds, and re-tagging resets it. A batch of re-tagged videos (mp4, m4v) would jump to the top whatever their file dates were. The fork adds a `media.mtime` column (milliseconds since the epoch) holding the file's own modified time, and both query builders sort on it.

```mermaid
flowchart LR
  F[File on disk or S3] -->|os.Stat / HeadObject| B[storage.Backend.Stat]
  B --> I[ingest and directory scans<br/>through MediaUpsertSQL]
  B --> O[Modified Time item op<br/>--ops mtime, for existing rows]
  I --> M[(media.mtime, ms)]
  O --> M
  M --> S[media_query.go<br/>mtimeMsSQL]
  M --> V[src/main/query-sql.ts<br/>and loadMediaByTags]
  S --> D1[Server and web UI date sort]
  V --> D2[Viewer date sort]
```

When `mtime` is unknown, it falls back to the tag's `created_at`, converted to milliseconds. The two query builders keep the same column order.

- **`4d27acc`, server.**
  - Adds the column, and `Stat` on both storage backends (`storage.Backend` gains a method, so the test fakes do too).
  - Ingest and directory scans stamp `mtime` through the shared upsert. It is refreshed when the file changes and never overwritten with an unknown value.
  - Adds a `mtime` item op for existing rows.
- **`2fa534b`, viewer.** `query-sql.ts` and `loadMediaByTags` put `media.mtime` in the `created_at` slot. The desktop schema gains the column.
- **`18b584e`, File Info card.**
  - The Home page's File Info card also runs the `mtime` op and shows a "Modified times" bar.
  - Stats report `withMtime`, and the auto-scheduler fills in rows that have no `mtime`.
  - The query language gains `mtime:null`. Before, an unknown field matched every row.

  ![File Info card with a Modified times bar](docs/fork/home-file-info.png)

- **`caa36a8`, Media Browser checkbox.** The Generate panel offers a Modified Time option. The op is also registered as a standalone task, "Record Modified Times", because a single checked op runs as its own command.

  ![Media Browser Generate panel with Modified Time checked](docs/fork/media-browser-generate.png)

- **`8dca9af`, Media Browser column.** Media Browser rows show a Modified column, and the item JSON carries `mtime`.

  ![Media Browser with a Modified column](docs/fork/media-browser-modified.png)

- **`71a00d5`, dates only move forward.** The shared upsert of `4d27acc` replaced a stored date whenever the date on disk differed, and listing a folder as an admin runs it for every file listed. It now replaces a stored date only with a newer one.
  - The names of a hard-linked file share one date on disk, and the Hard Link Duplicates job of feature 20 leaves the oldest there. Before this commit, listing such a folder gave every one of those library items that shared date.
  - A file that was modified still moves up. A file whose date was set back keeps the stored one.
  - Take it with `1c537e0` if you take feature 20. It needs only `4d27acc`.

- **`bccdf57`, the Modified Time step and linked files.** With **Overwrite Existing**, the step of `4d27acc` gave every name of a hard-linked file the one date they share on disk. It now leaves the stored date of such a file alone unless the date on disk is newer.
  - An item without a date is still filled, and a file with one name follows the disk as before.
  - It reads the link count through the `fileid` package, so it needs `b40854a` from feature 20, and `4d27acc`.
  - Checked on a throwaway server with four generated files, three of them names of one file: after the step ran with Overwrite the three kept their own dates, and after the file was given a newer date all three took it.

## 6. Workflow ordering, examples, and running from Home

Commits `94004f6` (sockets), `fc7db26` (labels), `13834ed` (examples), `a4e7f08` (Home panel) and `17b9e30` (two more steps in the example).

**`94004f6`, `fc7db26`: every task can be ordered after any other.**
- Every task node now always has a **run after** input and a **run next** output.
- Before, the editor hid "after" on nodes such as Ingest and Faces. A task with no file output, such as Clean Up Missing Media, had nothing to drag from. Ordering two such tasks meant editing the JSON, and the editor then drew the wire from a socket that didn't exist.
- Run next connects only to run after. Dragging it anywhere else is refused with a message, and the server rejects it too.
- Older saved wires into `after` load as leaving run next, and `lokictl graph connect a b.after` uses it by default.
- Only the labels are new: wires still save as `after` and `done`, so saved workflows keep working.

![Two cleanup tasks ordered with run next into run after](docs/fork/editor-ordering-sockets.png)

![Dragging run next onto a file input is refused](docs/fork/editor-run-next-refused.png)

**`13834ed`: example workflows ship with the server.**
- `GET /workflows/examples` serves graphs embedded from `tasks/examples/*.json`.
- The editor lists them under **Examples** in its workflow picker. Opening one starts a new, unsaved workflow, so deleting a saved copy doesn't bring it back.
- A test compiles every example, so renaming a task breaks the test rather than the example.
- The first example is **Library Refresh**:

```mermaid
flowchart LR
  Q[/Folder to add<br/>asked for when the workflow runs/] --> I[Ingest Media Files<br/>recursive, link identical files]
  I -->|run next → run after| C[Clean Up Missing Media]
  C -->|run next → run after| T[Clean Up Orphaned Thumbnails]
  T -->|run next → run after| P[Process Media<br/>hash, dimensions, mtime,<br/>autotag, faces, embed]
  I -->|new and changed files| P
  P -.->|queues when done| G[Group Similar Files]
  G -.->|then| S[Speed Up Searches]
```

This is the example with every feature taken. With `13834ed` alone it is Clean Up Missing Media, Clean Up Orphaned Thumbnails, Ingest and Process, in that order.

![The examples group in the workflow picker](docs/fork/editor-examples.png)

![The Library Refresh example in the editor](docs/fork/editor-library-refresh.png)

The example's Process step includes the `mtime` op from feature 5. Without feature 5, Process logs `Unknown operation "mtime"` and runs the other ops. To avoid the message, remove `mtime` from `tasks/examples/library-refresh.json`.

**`17b9e30`** adds the last two steps, the jobs from features 10 and 8, so that a library is ready to browse when the workflow ends. Both also run when the folder held nothing new. `39acbca` from feature 20 adds Hard Link Duplicates after them. `aacd623` from feature 21 puts Ingest first, has it link identical files, and has Process queue the two jobs, so the three added steps are gone again. The screenshot above shows the example as `13834ed` made it.

**`a4e7f08`: run a saved workflow from the Home page.**
- A Run a Workflow panel above Active Jobs lists saved workflows, with a box for each input the chosen workflow asks for at run time. Folder inputs get the library's path suggestions.
- It also has Run and "Open in editor" buttons, and remembers the last workflow picked.
- Accounts that can't list workflows (not admins) don't see the panel.

![Run a Workflow panel above Active Jobs](docs/fork/home-run-workflow.png)

## 7. A typed search line

Commits `76c5648` (queries), `1865476` (orientation in jobs), `471496a` (jobs), `edd6ce5` (parser) and `9b15f4a` (search box), then the fixes listed at the end of this section.

The search box in the command palette and the taxonomy sidebar is now one line of text with E-Hentai's search operators. The line is the whole search; only similarity searches (find similar, search by meaning, screen clip, face) are still chips beside it.

| Typed | Finds |
|---|---|
| `smile` | a tag with a word starting with "smile", or such a word in the file name |
| `"long hair"` or `long_hair` | one term of several words |
| `smil*` or `smil%` | the same as `smil`: a term already matches whatever follows it. With two letters it matters: `ex` is the exact tag, `ex*` is any word starting with it |
| `-comic` | leaves those files out |
| `~cat$ ~dog$` | at least one of the `~` terms |
| `smile$` | exactly the tag `smile`, in any case |
| `people:anna` | a tag in that category |
| `tag:` `title:` `comment:` `path:` `hash:` `in:` `orientation:` | tags only, file name only, description, path, hash, a whole category, shape |

![Typing a term in the palette suggests the tags that finish it](docs/fork/search-line-palette.png)

- Typing suggests tags for the term at the caret. Down and Up choose one, Enter or Tab puts it in the line, and Enter with nothing chosen runs the search.
- Clicking a tag edits the line: Intersection adds `tag$`, Union adds `~tag$`, Exclusive replaces the line.
- Small words such as `big` join their neighbour, as on E-Hentai, and the box says how the line was read.
- The AND/OR button on each chip is gone. A saved search is rewritten as a line; one that can't be written exactly, such as (a and b) or c, becomes the nearest line and a message says so.

![The box says how short words were read](docs/fork/search-line-sidebar.png)

**`76c5648`: query mode `LINE`**, in `src/main/query-sql.ts` and `POST /api/media/query`. Every plain predicate applies, no excluded one, and at least one of those marked `any`. The existing modes are unchanged. Both builders are tested against one recorded file, `media-server/testdata/line-search-sql.json`; after an intended change, `LINE_SQL_UPDATE=1 go test . -run Line` rewrites it.

**`1865476`: right-click jobs keep the orientation filter.** It was left out of the job's query, so the job ran on files the search didn't show.

**`471496a`: jobs on a line search** carry it as one `line:"…"` condition. An older server would ignore that condition and run on the whole library, so the server now lists `line-search` under `features` in `GET /health`, and the viewer refuses to send such a job without it. Update the server along with the viewer. The last commit also routes tags containing `*` or `%` through this condition, so those only match literally in jobs once it is in.

A plain word also looks at every file name, so it is slower than an exact tag on a large library. Feature 8 makes both much faster.

**Fixes after that:**

| Commit | What it fixes |
|---|---|
| `1199373` | "Tags (fill gaps)" on a search skipped files with three or more tags, unless the search had a plain tag in it. It now covers every file shown. |
| `342518c` | A right-click job on a similarity search left the similarity out, so it ran on files the search didn't show. It now gets the list of files shown, and is refused while the search is still running. |
| `76384f6` | A tag with curly quotes in its name can be searched exactly: inside straight quotes they are part of the name. |
| `a7b951d` | An old saved search like (a or b) and c no longer says it was changed, as its line means the same. |
| `2af43d5` | Clicking a tag that was typed but not run, before the tag list had loaded, searched it twice. |
| `a9a3c4b` | A suggestion clicked just after the caret moved could replace more than the term at the caret. |
| `023efde` | Running a line with nothing to search for, such as a lone `-`, reloaded the folder. |
| `6cbdd43` | `in:` suggests categories and `orientation:` suggests shapes. |

## 8. Faster library searches

Commits `90a2009` (indexes and job) and `a428d52` (indexes that are no longer needed).

The tag index held only tag names, so a search read one row from a random place in the file for every match. Two indexes now hold every column a search reads: `idx_media_list` on `media` and `idx_mtbc_tag_files` on `media_tag_by_category`. This is item 1 of `docs/perf-audit-todo.md`, which also asked for this not to happen by itself on a large library.

Measured on a copy of a large library, with the disk cache emptied for the first search:

| Search | First, before | First, after | Repeated, before | Repeated, after |
|---|---|---|---|---|
| `ribbon` | 10.6 s | 0.57 s | 1.5 s | 0.43 s |
| `"long hair" smile` | 43.5 s | 1.19 s | 4.1 s | 0.88 s |
| `smile$` | 24.1 s | 2.87 s | 1.6 s | 0.42 s |
| `smile$ ribbon` | 28.8 s | 2.06 s | 2.3 s | 0.37 s |
| `-comic` | 7.4 s | 0.98 s | 1.5 s | 0.84 s |

The web sidebar's tag count went from 28.3 s to 0.06 s for a first count. The searches returned the same number of rows before and after.

- **Small libraries** (up to 1,000,000 tag assignments and 200,000 files) get the indexes when the viewer or server starts.
- **Larger ones** get them from a new job, **Speed Up Searches** (`search-indexes`), run once. On the copy it took about 3.5 minutes. Searches keep working meanwhile, but edits in the viewer can fail with "database is locked".
- **The job runs alone.** It waits until no other job is running, and none starts beside it, because their writes would fail. Until it ends, the queue keeps its own changes in memory and then saves them. This is a new `exclusive` resource in `jobqueue`, which other jobs could use.
- A large library used only with the viewer stays as it was: the job needs the server.

**`a428d52`** drops five indexes that repeat the start of another one: `idx_mtc_tag_label`, `idx_mtbc_tag_label`, `idx_mtc_media_path`, `idx_mtbc_media_path` and `idx_media_path`. On the copy they took more space than the new ones add. The file itself doesn't shrink, but SQLite reuses the space. An older viewer or server creates some of them again when it opens the library, so update both before running the job.

## 9. Tests leave your own logs alone

Commit `c7c5a61`. Running the Go tests added entries to the developer's real `query-log.jsonl` and `workflow-runs.json`. The query log is now off in tests, and workflow runs go to a temporary folder. Both files also follow `LOWKEY_CONFIG_PATH`, so a second server started beside the main one keeps its own.

## 10. Similar images as one item

Commits `d730758` (job and API), `17a5add` (helper), `f7bfbdf` (the library), `1e22568` (the side bar), `9f631d1` (the least censored file first), `840f663` (exact copies), `222b9af` (100% matches), `de1d35e` (pairs the job missed), `cb48fa0` (groups around the best file), `f6c2ffd` (look-alikes in different groups) and `4293b75` (what the number counts). The side bar's keys are part of feature 11's list, so take `b2e331b` before it.

A library with several sizes, crops or edits of the same picture lists it once, with a number for how many files there are. Opening it shows the others in a faded bar at the side.

![Six versions of one picture listed as one item, and the faded bar beside the open one](docs/fork/similar-library.png)

**`d730758`: the Group Similar Files job.**
- It compares the stored image embeddings and saves sets of near-identical images, 98% similar by default, in new tables. Nothing is merged or deleted, and videos are left out.
- Every run compares the whole library, so a new image also joins older ones. Every file in a set resembles the set's first file; sets don't grow along a chain of look-alikes.
- `GET /api/similar-sets` lists the sets, best file first: the most pixels, then the bigger file. `GET /api/similar-sets/near` finds the files similar to one image.
- Viewers are told over the event stream when a run ends.

**`17a5add`: one helper for the list on screen.** A dozen places each repeated the filter call to find the current item. They now ask `library-view.ts`. Nothing changes for the user.

**`f7bfbdf`: the library lists one item per set.**
- The item is the file with the most pixels among those the search found, and the number counts only those (`4293b75` changes what it counts).
- Actions on the whole list still reach every file, and show both numbers, such as "40 items (312 files)". Merge, and anything done to a selection, works only on files that are listed.
- It doesn't group in battle mode, in similarity searches or in the duplicates view. **Group Similar Files** in the settings turns it off.

**`1e22568`: the side bar.** `225c8e1` fixes its GIFs: the thumbnail of a GIF is a short MP4, so it needs the video player.
- Up and Down move through the look-alikes, and the bar is bright while they do. Deleting, tagging and rating act on the picture on screen. Without a large picture open they act on the item selected in the list.
- The stored set is there at once. The server is then asked about this one image, which also finds files added since the last run.
- The settings have its side (right, left or off) and the similarity, from 80 to 100%. If the groups were made with another percentage, a button runs the job again.

**`9f631d1`: the least censored file stands for its set,** even when another has more pixels. It goes by the tags Auto Tag adds, in three steps:
1. No censorship tag, or only `uncensored`.
2. Parts hidden by the scene itself (`steam censor`, `hair censor`, `convenient censoring` and the like), or a file tagged both `uncensored` and censored.
3. Parts covered over (`bar censor`, `mosaic censoring`, plain `censored` and the like).

Within a step the order is as before: most pixels, then the bigger file. A file that hasn't been tagged counts as the first step. It goes after `f7bfbdf` and doesn't need the side bar. It can be left out.

**`840f663`: exact copies can be left out.** **Hide Exact Matches** in the settings, on by default:
- The bar leaves out copies of the open picture, and shows only one of any other identical files. The number on a library item counts the same way. The list itself doesn't change.
- Files are copies when their stored hash and size are the same. The hash covers the first 3 MB, which is enough to leave a file out of a view. A file that hasn't been hashed is like no other.
- With `d035654` from feature 21, two files over 3 MB that start the same and end differently are no longer copies, once the Hash step has read them.
- The server answers with the copies too: `copies` in `GET /api/similar-sets`, `copyOf` in `GET /api/similar-sets/near`. With an older server nothing is left out.

**`222b9af`: files that score 100% can be left out too.** The same picture saved again, in another format or at another size has other bytes, so it isn't a copy, but the two score 100.0% and look the same. The setting of `840f663` becomes a choice of three, **Hide Similar Images That Are**: **Copies or 100% Matches** (the default), **Exact Copies**, or **Nothing**. A stored "No" for the old setting becomes Nothing. The desktop app and the web viewer were checked by their tests, not by eye.
- Two files match when their scans score 99.95% or more, which is what shows as 100.0%, directly or through other files of the group.
- Two things can score that high without being the same picture, and they stay in view. A GIF is scanned as one frame, so a GIF matches nothing. A file with other censor tags than the one shown (the levels of `9f631d1`) isn't left out either: at the scan's size a small mosaic barely moves the score.
- The Group Similar job records the matches, in a new `look` column of `similar_member`, so **run it once** after taking this. Until then the choice leaves out only exact copies. The viewer reads a library without the column as before.
- The server answers with `matches` in `GET /api/similar-sets` and `matchOf` in `GET /api/similar-sets/near`.
- It needs `840f663`. No screenshot was taken of it.

**`de1d35e`: the job compares the pairs it used to miss.** Two pictures 98.6% alike, neither in any group, were both listed, each with the other in its side bar. The job had never compared them.
- The job only compares files that fall into the same bucket of a hash, and repeats that with enough hashes to find 999 of 1,000 pairs at the percentage. That number was worked out from the pair's score. The hash is taken after the average scan is subtracted, though, and scans are mostly average: what is left of two look-alikes is much less alike than their score, so they share a bucket far less often.
- The number of hashes now comes from what is left, estimated from how long the average scan is. Up to 192 are used, 128 before. When that isn't enough the buckets grow, up to sixteen times. Past that, pairs right at the percentage are found less often than the aim: by the job's own formula, for half a million scans that share two thirds of their direction, 99 of 100 at 90%, 3 of 4 at 85% and 1 of 3 at 80%. Before the change the same formula gives 4 of 5 at 96%.
- The estimate is for a typical pair. Two files that are both nearer the average than most have less left, and are found less often.
- The test generates scans that share two thirds of their direction: of 500 pairs that are 96.5% alike, the job grouped 489 before and 500 after.
- A run takes longer. On a library of several hundred thousand images the comparing took a minute and a half; before, a whole run took half a minute.
- **Run Group Similar Files once** after taking it. It needs only `d730758`.
- Upstream's Find Duplicates sizes its hashes from the score in the same way (`lshParams` in `find_duplicates.go`). This commit doesn't change it.

**`cb48fa0`: a group forms around its best file.** The library lists a group as its best file (the order of `9f631d1`), and the side bar shows what looks like the picture on screen. A group used to form around whichever file the job met first. A file could then look like the listed one without looking like that first file: it was an item of its own in the list, and stood in the other item's side bar as well.
- Going from the best file down, a file that is in no group yet takes every other such file that is at least the percentage similar to it. Every file of a group looks like the file the group is listed as, and no two listed files look alike. Groups still don't grow along a chain.
- **What is left:** a search can still list two look-alikes. When a group's best file isn't among the results, files of two different groups can both be listed. `f6c2ffd` is for that.
- The job reads the order when it runs (`SimilarRanks` in `media/similar_sets.go`, with a test that it agrees with the order of a set). A file that is tagged or measured later can outrank the file its group formed around, until the next run. Group after tagging, as the Library Refresh example does.
- How it compares: files that share a bucket and are similar are linked first, on all cores. Groups then form within each chain of links. In a chain of up to 16,384 files every pair is compared, so a pair the hashing missed is still found when other files link the two. The files of longer chains go through the buckets a second time; that keeps eight bytes per file and table in memory.
- Timed on a library of several hundred thousand images, the comparing alone: 46 s at 96% and 24 s at 98%, where `de1d35e` by itself took a minute and a half at 96%. Below that most of such a library is one chain: 220 s at 90% and 90 s at 80%.
- **Run Group Similar Files once** after taking it. Groups change: where one file has many look-alikes they get larger.
- It needs `de1d35e` and `9f631d1`. Taken without `d035654` from feature 21, the generated `docs/server/api.html` conflicts: take either side and run `npm run docs:api`. Nothing else conflicts, and the server tests pass that way.
- Checked by the tests and by timing runs that read a library without writing to it. Nothing was looked at in the viewer, and no screenshot was taken.

**`f6c2ffd`: a search lists one of two look-alikes that are in different groups.** This is what `cb48fa0` left. Two files of different groups can look alike while neither looks like the other group's best file. The whole library lists neither, as each is behind its group's best file. A search that finds both and neither best file listed both, each in the other's side bar.
- **The job** records every pair of files that are at least the percentage similar and in different groups, or one of them in no group. It compares all files of a chain of look-alikes for that, on all cores.
- **Where they are kept:** two new columns of `similar_member`, `near_id` and `near`. A file with such a pair that is in no group gets a row with a `set_id` of its own, and every reader already drops a set of one. So a file that moves keeps its pairs and one that is removed takes them along, with no new code for either, and an older viewer or server reads the table as before.
- **Limits.** A chain's pairs are recorded whole or not at all, because a list that knows only some of a file's look-alikes hides only some. Chains of more than 16,384 files get none, and a run records at most 4,000,000 pairs, the shortest chains first. The job's log says how many images it recorded none for.
- **Handing them over:** `near` in `GET /api/similar-sets` (documented in `openapi.yaml`), and the same from the desktop app's own loader. It carries each such file's place in the order of a set, read when the viewer loads, so that the list and the sets agree on which file is the better one.
- **The list** (`collapseSimilar` in `src/renderer/similar-sets.ts`) goes through its files best first. A file is listed unless a better listed file is in its group or is recorded as looking like it. So no two listed files are a recorded pair, and every file that isn't listed is behind a listed one that it looks like or shares a group with. A file that both would hide stays behind its own group's item, which keeps the number on that item the size of its group. The whole library lists exactly what it did before.
- **The side bar** shows the recorded look-alikes outside the group as well as the group. The live lookup stops at its nearest hundred, and a file the list put behind an item has to be reachable from it. The number on an item counts them, and going to a file that is behind a look-alike goes to that item.
- **What is left.**
  - Pairs the job never compared, because its hashing never put the two in one chain. On a library of several hundred thousand images at 96%, the viewer's own function was run on the pairs the job finds and on 41 one-tag searches, and the lists were checked against the scans: fewer than one listed file in four thousand still looked like another listed one. Each of those pairs scored within one point of the percentage and was in no chain together. No file was behind an item it neither looked like nor shared a group with.
  - Lower percentages. In the same library at 95% one chain passed 16,384 files and its images got no pairs, about one in twenty of all. At 90% most images were in one chain. A search can list two look-alikes among such images, as before.
  - A side bar set to a lower percentage than the job's shows look-alikes the job did not record.
- Timed on that library, the job's comparing: 55 s at 96% where it took 46 s, 68 s at 95%, and 260 s at 90% where it took 220 s. In the viewer, making the pairs ready took 0.2 s once, and listing the whole library 0.3 to 0.4 s where it took 0.2 s; a search of a few thousand files took a millisecond either way.
- **Run Group Similar Files once** after taking it, with both the server and the viewer updated. Until then the list is what it was.
- It needs `cb48fa0`. Taken without `d035654` from feature 21, the generated `docs/server/api.html` conflicts as it does for `cb48fa0`: take either side and run `npm run docs:api`. Nothing else conflicts. The server tests pass that way; the viewer's tests were run on the fork's `master` only.
- Checked by the tests, which include a run of the list rule on random groups, pairs and searches against the rule as written above, by the race detector on the grouping tests, and by the runs described under "What is left", which read a library without writing to it. Nothing was looked at in the viewer, and no screenshot was taken.

**`4293b75`: the number on an item counts what its side bar holds.** The number used to count the files of the list that the item stands for. In a search that is fewer than the side bar shows, because the bar holds the picture's look-alikes from the whole library, found by the search or not. An item could say 4 beside a bar of 14.
- The number is now the files the bar holds from what the job stored, the picture itself among them: its group and the look-alikes recorded outside it (`f6c2ffd`), without the copies and matches that are hidden. The bar and the number use one function for that (`storedSimilar` in `similar-bar-items.ts`).
- It no longer depends on the search. A file that is the only one of its group a search found has a number too. In the whole library an item whose best file has look-alikes in other groups counts those as well, so its number can be larger than its group.
- **Both numbers** where they differ: an item shows "4/14" when its list has 4 of the 14, counted the same way (a copy that was found stands for one that wasn't), and "14" when it has them all.
- The list itself doesn't change, and "40 items (312 files)" still counts the files of the list.
- **What it can't know:** files that only the bar's live lookup finds, and a bar set to a higher percentage than the job's, which shows fewer.
- Viewer only (the web viewer is the same code). It needs `f6c2ffd`, and applies cleanly after it with or without feature 21.
- Checked by the tests, and by running the function on what a library's server returns: for one picture it gave the same files as the live lookup at the job's percentage. Nothing was looked at in the viewer, the "4/14" on an item included, and no screenshot was taken.

| Moving with Up and Down | Settings |
|---|---|
| ![The bar is bright, with the current picture larger](docs/fork/similar-bar.png) | ![Grouping, bar side, similarity and the regroup button](docs/fork/similar-settings.png) |

The viewer reads the sets from the database itself, so grouping works without the server running. The job and the search for files added since need the server. The app ships SQLite 3.41, so its query avoids `ORDER BY` inside an aggregate.

## 11. Changeable keyboard shortcuts

Commit `b2e331b`. The shortcuts in the settings were a fixed list. Clicking one now waits for the new key. A key that is in use is refused with the name of what it does. The two that work while held, Toggle Tag Preview and Toggle Tag All, stay as they are.

## 12. Videos the browser can't decode

Commits `7a12c3b` (the converted copy, in the new `src/main/playable-video.ts`) and `982daa3` (the error screen). Desktop viewer only.

Chromium has no Motion JPEG decoder, so an MKV holding one showed "Media unavailable" although the file was fine. When the main player's `<video>` fails, or loads with sound but no picture, the viewer now makes an H.264 copy with the bundled ffmpeg and plays that. It says "Converting this video to play it…" meanwhile.

- The viewer asks only after playback has failed, so videos that play are not touched and no codec list is needed. The original is only read.
- Copies are kept in `playable-video` under the app's data folder, up to 4 GB, and the ones played longest ago go first. An edited file converts again.
- Moving to another file, or quitting, stops the conversion.
- The copy is 4:4:4, because 4:2:0 can't hold an odd width or height, and uses the normal video range, because full-range H.264 showed too bright.
- The thumbnail lists don't convert anything.

The error screen used to say "Media unavailable" for any file that failed to load, and offered **Remove from Library**, which erases the item's tags. It now checks whether the file exists. If it does, the screen says so and leaves that button out. The web UI can't check, and is unchanged.

![The error screen for a damaged file that is still on disk](docs/fork/unshowable-file.png)

Checked in the packaged app with generated clips: Motion JPEG in 4:4:4 (799×451) and 4:2:0, one with sound, a damaged file, a sound-only MP4, and H.264 files that should be left alone.

## 13. Jobs keep their results when the database is busy

SQLite lets one connection write at a time. The server waited 5 seconds for its turn, then logged `write failed: database is locked` and dropped the file's result.

- **`6ebb2a5`: results are kept.** A job's save is tried again for up to 2 minutes while the database is locked, or until the job is cancelled. Any other error is reported at once. An item op's `Commit` can therefore run more than once, so it must be safe to repeat.
- **`114e4f4`: ingest no longer holds the lock.** It opened a transaction at the first new file and kept it open for up to 2 seconds while it scanned the disk. Files are now collected first and stored in one short write.
- **`4dde266`: transactions wait for their turn.** With `_txlock=immediate`, a transaction takes the write lock when it begins. One that read first and wrote later failed at once, without waiting, if another writer committed in between.
- **`89ab50a`: a file's tags are one write**, where each tag was its own. They are also all stored or none.
- **`f0a0d61` and `e12da72`: newer SQLite.** The server goes from 3.50.1 to 3.53.4 and the viewer from 3.41.1 to 3.52.0. Versions before 3.51.3 have the [WAL-reset bug](https://www.sqlite.org/wal.html), which can corrupt a WAL database that two connections write to at the same instant. The viewer and the server share one. Each program has a test for the version.

About the versions:

- `modernc.org/sqlite` v1.58.0 builds with Go 1.25, which `release.yml` uses. v1.60.0 and later ask for Go 1.26, and v1.59.0 has the same SQLite.
- `sqlite3` 6.0.1 keeps the same API, background queries and `interrupt()`. Its repository is archived, so it won't get further updates. SQLite [withdrew 3.52.0](https://www.sqlite.org/news.html) because some new features were not fully compatible with earlier releases. The case it names is an index on an expression, or on a virtual computed column, that gives a floating-point number, and the library has no such index. Its `wal.c` is identical to the fixed one in 3.51.3.
- `sqlite3` 6.0.1 asks for Node 20.17 or later, and `release.yml` installs Node 18. Installing it with Node 18 was not tried.

## 14. Tag thumbnails don't wait for tag counts

Commit `b1c687a`, in the new `src/main/count-lane.ts`. It stands alone.

The tag list asks for the number of files of every tag on screen. Those counts ran on the viewer's one shared connection, so tag thumbnails and everything else waited until the last count was done. Counts now have their own connection and run one at a time.

Both halves are needed. `sqlite3` works on the four libuv threads that all connections share, and a statement waiting for a busy connection holds one, so four pending counts stopped the other connections too.

On a large library, with a screenful of counts and thumbnails asked for at once, the thumbnails came back almost immediately instead of with the last count. The counts took about as long as before.

## 15. Writes take turns

Commit `820fceb`, in the new package `media-server/dbqueue`. It stands alone, and works best with feature 13.

SQLite allows one writer at a time. The others sleep and look again until the lock happens to be free, so with several jobs saving at once, one can lose for seconds. `dbqueue.Open` replaces `sql.Open` for the library and puts the server's writes in a queue, in the order they asked. No other code changes: transactions, `db.Exec` and prepared statements all go through it, and reads don't.

- A write waits up to 5 seconds for its turn, then goes to SQLite without one. Code that writes outside the transaction it holds fails with "database is locked", as before, instead of hanging.
- The viewer is another process and isn't in the queue. SQLite's own waiting still covers it.
- A write sent through `Query` (`INSERT … RETURNING`) isn't queued.

In a synthetic test with 8 writers saving without pause, the longest wait fell from 2.2 to 4.6 seconds to about 0.5 seconds, at the same number of saves.

## 16. Searches from memory

Commits `194aec8` (writing lists), `1b4cfd1` (the index, in the new package `media-server/tagindex`) and `d734ead` (the viewer). `194aec8` applies alone. The index needs the first two commits of feature 5, feature 7, and `4dde266` `f0a0d61` from feature 13; without those two only `go.sum` conflicts.

The server keeps the list columns of every file in memory, and for each tag the set of files that have it, as [roaring bitmaps](https://github.com/RoaringBitmap/roaring). A search combines sets instead of joining tables, and the result is written without reading the database.

- **What it answers.** Tags, words, titles, categories, paths, orientation and similarity results, in every mode. Descriptions, hashes, faces, duplicates and a few rare cases still use SQL. `media_query_index_test.go` runs 3,000 random searches both ways, between random edits from two connections, and the rows have to be the same.
- **Staying current.** Triggers on `media` and `media_tag_by_category` note the path of each changed file in a new table, `search_change`, whichever program makes the change. Before every search, the server reads the noted files again. The table is trimmed as it is read.
- **Starting.** The index is read in the background at start and after a library switch. Until then searches use SQL.
- **The viewer** sends its searches to the server with the path of its library file. The server answers only if it has the same file open and the index can answer, and otherwise returns 409. On that, on any error, or when the answer takes more than 3 seconds to start, the viewer searches the database itself, as before.

Measured on a generated library of 200,000 files with 4 million tag assignments, for the whole HTTP request:

| Search | SQL | Index |
| --- | --- | --- |
| Everything | 176 ms | 36 ms |
| One very common tag | 334 ms | 36 ms |
| Three common tags | 451 ms | 19 ms |
| A rare tag and a common one | 4 ms | 1 ms |
| A common tag without another | 322 ms | 14 ms |
| Part of a file name | 46 ms | 3 ms |
| A whole category | 10,203 ms | 39 ms |

Reading that library at the start took about 4 seconds. Tagging file by file took as long with the triggers as without. One statement that changed 140,000 rows took 1.3 seconds instead of 1.0, and more than 20,000 changed files at once make the server read the whole library again, with SQL answering until that is done. The index is held in memory for as long as the server runs.

## 17. A compact library

Commits `ea22c90` `ec11cd0` `db4c5b2` `f984d59` `36161f3` `6a09ef1` `43c4915` `7e91df0` `5177d3c` `ef601e2` `30698f5` `84d26e4` `9632b0c`. Take them together, after features 5, 7, 8, 10, 11, 13, 14, 15 and 16. Nothing changes for a library until someone converts it.

Every row of `media_tag_by_category` holds the file's full path, the tag and the category as text, and each index holds them again. In a compact library files and tags are numbers:

| Table | Holds |
| --- | --- |
| `media` | as before, with a number (`id`) for each file |
| `tag_key` | each tag and category once, with a number and how many files have it |
| `file_tag` | file number, tag number, time, weight, date added |
| `media_tag_by_category` | a view with the old columns, and triggers that pass inserts, updates and deletes on to the tables above |

`user_version` is 1 in such a library, and 0 in all others.

- **Both programs keep one set of queries.** The view answers the old ones. Searches and counts are turned into queries on the numbers by the pairs in `media/compact-sql.json`, which the server (`media.SearchSQL`) and the viewer (`searchSQL`) share. `media_query_compact_test.go` runs 1,500 random searches on an ordinary library, through the view and with the numbers, and the rows have to be the same.
- **Fingerprints** are stored with 16-bit instead of 32-bit numbers. Reading them is the same for the rest of the code, and an export has full precision again. Upstream's Semantic Explorer and Axis Analysis read the stored bytes themselves in two places, which `9632b0c` changes to accept both sizes. Without it, a comparison with the whole of a compact library finds no usable items.
- **Converting** is on the server's `/compact` page, linked from Config. It writes a new file beside the library, compares every row of the two, checks the indexes, and only then renames them. The old library is kept as `.before-compact`, and the page can go back to it or delete it.
- **Converting back** (`30698f5`) gives a compact library the original tables again, with everything added since, for programs that only know those. It works the same way: a new file, compared row by row, and the compact library is kept beside it. Going back is something else: it returns to the old file, without later changes. Fingerprints stay rounded to 16 bits, but are stored as 32-bit numbers again.
- **The library is closed for that**, so it isn't a job: the job queue is kept in the library. Other requests get a 503 until it is open again. It is refused while a job runs, and stops without changing anything when another program has the library open, when something was saved in it at the last moment, or when a comparison fails.
- **When another program takes the library's name** during the switch, both copies are kept, and the error says which files they are (`84d26e4`).
- **After a power cut** in the middle of the switch, the next start of the server or the viewer puts a library back under its name.
- **Older versions** of either program can't use a compact library. From these commits on, both refuse a library that is newer than they know.

Things to know before taking it:

- Tags left over from files that are no longer in `media` bring those files back as entries without details, because a tag needs a file. The log says how many there were.
- The conversion needs as much free space as the library takes.
- API keys are kept in the library, so a conversion can only be followed or cancelled with a login.

Measured on a generated library of 60,000 files with 934,000 tag assignments: the file went from 247 MB to 38 MB in about 8 seconds. Queries in both, with the same results:

| Query | Before | Compact |
| --- | --- | --- |
| A common tag (36,000 files) | 50 ms | 34 ms |
| Two tags | 40 ms | 26 ms |
| A tag without another | 42 ms | 27 ms |
| Part of a tag name | 63 ms | 30 ms |
| Counting a category's files | 951 ms | 94 ms |
| Tag suggestions in the Media Browser | 14 ms | 0.1 ms |
| Files of either tag on the swipe page | 41 ms | 47 ms |

Converting the same library back took about 10 seconds and gave a file of 237 MB. A server built from `upstream/master` opened it, found the same 42,000 files for a tag, and added tags to it.

How much smaller a library gets depends on how much of it is tags and fingerprints.

## 18. Shorter job records

Commit `301f4ff`. It needs `90a2009` from feature 8.

A job's whole log is kept in the library, and every log is read into memory at the start. A job that worked through a large library can have hundreds of thousands of lines. Once a job is over, the first and last 500 lines are kept, with a line between them that says how many were left out. Older jobs are shortened at the next start.

The list of files a job made isn't touched. A log is kept whole while a job in the list takes it as its input, as jobs after one without a file list do.

## 19. Thumbnail cleanup with the viewer open

Commit `431bc58`, on its own.

The cleanup opens every SQLite file in the folder of the library, in case it is another library that uses the same thumbnails, and stops at one it can't open. The viewer's folder also has databases of its browser engine, such as `DIPS`, which Chromium can keep locked while the viewer is open. The job then failed with "database is locked", and a workflow such as Library Refresh cancelled everything after it.

Files with the names Chromium uses are now passed over when they can't be opened. Any other file that can't be opened still stops the run before anything is deleted.

## 20. Hard links for identical files

Commits `b40854a` (uploads), `1c537e0` (the job) and `39acbca` (a step in the Library Refresh example, which needs `17b9e30` from feature 6).

**`1c537e0`: the Hard Link Duplicates job** stores identical files once. Deduplicate Exact Copies deletes the extra files and merges their library items. This job keeps every file and every item, and turns the files into hard links, which are several names for one file on the disk.
- It checks the files, search or folder it is given against the whole library, or all of the library when it is given nothing. Connected to a step that had no files, such as an ingest that found nothing new, it does nothing.
- Files are compared by size, then by their first and last 4 KB, then by a SHA-256 of all of it. The stored hash isn't used: it covers the first 3 MB, and is out of date for a file changed since.
- The link is made under a temporary name and then takes the file's place, so there is a file at every path at every moment. A file that changed since it was read, is open in another program or is read-only is skipped.
- Files on different drives aren't linked, nor are drives without hard links, such as exFAT. At the drive's limit of names for one file (1,024 on NTFS) it starts another one.
- Linked files share one modified date. They get the oldest. The job doesn't change the dates stored in the library; with feature 5, take `71a00d5` and `bccdf57` too, or listing a folder afterwards, or the Modified Time step with Overwrite, gives its items the shared date.
- **Dry Run** reports the files and the space without changing anything.

In a test with 1,600 generated PNG files, 1,100 of them identical, 502 files were left on the disk.

**`b40854a`: replacing a linked file changes only that one.** The storage layer wrote uploads into the existing file, so every other name of it got the new contents as well. That also happened to files linked by other programs. It can be taken without the job.

A program that edits a linked file in place still changes all its names.

Feature 21 adds an option to Ingest and the Hash step that links a file as it comes in, and its `aacd623` takes the job's step out of the Library Refresh example again. The job stays, for a pass over a whole library.

---

## 21. One content, many files

Commits `2f354b2` (content numbers), `8a75c0c` (one result per content), `455c239` (Ingest), `0fd2195` (linking), `4da2dce` (two checkboxes on Process), `aacd623` (the Library Refresh example), `d035654` (copies in the viewer), `554bf23` (a linked file written again), `98c146e` (a new copy compared with the file it is linked to), `d6004d0` (a file written again with another end), `7eefe8e` (a name the link job replaced), `bc2338d` (every large file read to the end), `458e465` (the other names of a changed linked file), `ffc4869` (contents from an older build get their whole-file hash) and `dfcef00` (two more tests). They build on each other in that order, except that `4da2dce` applies to upstream `master` by itself; the jobs it queues are those of features 8 and 10. The others were checked on top of features 5, 6, 7, 8, 10, 11, 13 to 17 and 20.

The library has an entry for each path, and everything known about a file hangs on that path. Two files with the same bytes were tagged, scanned for faces and embedded twice, and a file that was moved or renamed came back as a new entry without its tags. With this feature the library also records which contents each file holds, so the work is done once for each contents.

**`2f354b2`: content numbers.**
- A new `content` table has a row for each distinct contents: the size, the SHA-256 of the first 3 MB, which is the hash the library already stores, and the SHA-256 of the whole file where that was needed. `media.content_id` points to it. `media.seen_size`, `seen_mtime` and `seen_file` record the file's size, date and ID on the drive as they were when it was read.
- The **Hash** step gives each entry its number. A file of up to 3 MB is known by its hash and size. A larger one is read to the end only when another contents has the same size and the same first 3 MB, and the file of that one is read then too. From `bc2338d` on, every larger file is read to the end.
- A second name of a hard-linked file is recognised by the file's ID on the drive, and isn't read again.
- An entry hashed before this has no number, so the Hash step no longer skips it: the first run over an older library reads the first 3 MB of every file again. A run started by the scheduler keeps the old rule and skips such entries, and so do files in a bucket, which get no number.
- A hashed entry whose file is there but can't be read, such as one another program holds, is skipped as before and gets its number in a later run.
- A file whose bytes are not the ones its entry was hashed from is counted in the job's log and left as it is. **Redo results for files that changed** on the Hash step clears its suggested tags, faces, fingerprint and dimensions and gives it a new number, but only in a run that also has Auto Tag, Faces or Embed to work them out again, and never in a scheduled run. An entry with a face a person assigned keeps its faces.
- The tables are the same in the ordinary and the compact layout (feature 17), and the numbers survive a backup, a restore and a conversion either way. The desktop app and older builds ignore the new columns.

**`8a75c0c`: one result per contents.**
- Describe, Transcript, Text Capture, Dimensions, Auto Tag, Embed and Faces run once for each contents in a run, and the result is stored for every entry with those bytes. A copy that is processed later takes what another entry has, and the log says "taken from a copy".
- With Overwrite the new result replaces the old one on every entry of the contents.
- An entry with a face a person assigned keeps its own faces.
- An entry whose file was changed and left as it is shares nothing, and loses its number once a result made from the new bytes is stored for it.

**`455c239`: Ingest.**
- Ingest gives new files their number. A new copy gets the results of the entry it is a copy of.
- A new file with the contents of an entry whose own file is gone, while that drive can be reached, is that file moved or renamed: the entry takes the new path, with its tags, faces and everything else, and no second entry is made. This is why Ingest now comes before Clean Up Missing Media in the example.
- Ingest notices files whose size or date changed since they were read. They are counted and left alone, or with **Redo results for files that changed** cleared and passed on to the next step.
- Entries from before content numbers are left to the Hash step, apart from those with the same hash and size as a new file.

**`0fd2195`: Link identical files**, an option on Ingest and on the Hash step. A file whose contents the library already has on the same drive becomes a hard link to that file, as the Hard Link Duplicates job of feature 20 would make it, without that job's pass over the whole library.
- Both files must still be exactly as they were when read. A file over 3 MB is linked only when the whole file was compared.
- The older of the two dates is kept, as in feature 20.

**`554bf23`: a linked file that was written again is linked again.** A program that fetches a file anew at one name of a linked file leaves a copy of its own there. Ingest saw such a file as one that changed and still holds what it held, and left it, because **Link identical files** only looked at files that were new to the library. The copies stayed until the Hard Link Duplicates job of feature 20 ran over the whole library.
- With the option ticked, Ingest now links a changed file that holds what it held to another file of the same contents, under the rules of `0fd2195`.
- A file over 3 MB is first read to the end, and so is the very file it would become a name of. They are linked only when they are equal. The contents' number is not enough here: the names of a linked file get it without the file being read to the end, and a file written at one of them is taken for unchanged by its first 3 MB, so a file of the contents can end otherwise. Such a file is passed over and stays as it is. `d6004d0` below notices such a file when it is written.
- A file that others become names of is read once in a run.
- A name the link job replaced is seen as changed too, since that job writes nothing to the library. It is a name of the other file already and is left alone.
- This commit leaves the Hash step as it was. A file whose size and date are as the library recorded them is not looked at, whatever wrote it.
- A program that fetches the file again because its date changed will do so after every link: linked names share the older date. Ingest links it again each time; it can't stop the fetching.
- Server only, in `tasks/identify.go`. Checked with the Go tests: a small and a large file written again, one that ends otherwise, two files written again in one run whose contents also have a file that ends otherwise, a name replaced as the link job replaces it, and a run without the option. Not checked on a real library, and the option's new description not by eye.

**`98c146e`: a new copy is compared with the very file it is linked to.** For a new copy over 3 MB, **Link identical files** went by the contents' number: once the contents had a whole-file hash, the copy became a name of the first file of the contents by path. Contents can hold a file that ends otherwise (see `554bf23`). The copy could become a name of that one, and its path then held other bytes than were written there.
- The copy is now read to the end together with the very file it would become a name of, on Ingest and on the Hash step, as `554bf23` does for a file written again. A file that differs is passed over, and the next file of the contents is tried.
- Cost: the file that stays is read to the end once in a run, by the step that writes to the library. A read of that very file from earlier in the run is used again.
- Checked with Go tests through Ingest and through the Hash step. Contents with a whole-file hash hold two equal files and one that ends otherwise, which comes first by path. The new copy becomes a name of an equal file after three whole-file reads, and every file keeps its bytes. Both tests failed before the change, with the copy a name of the file that ends otherwise.

**`d6004d0`: a file over 3 MB that was written again with another end is noticed.** A changed file with the size and the first 3 MB of its contents was taken for unchanged when the contents had no whole-file hash. That is the case for a linked file: its names get their number without the file being read to the end. A file written at one of the names that ended otherwise kept the number.
- Such a file is now read to the end together with the other files of its contents that are still as the library saw them. It is unchanged when it equals one of them, and the contents get their whole-file hash then. It counts as changed when it equals none: left alone, or cleared with **Redo results for files that changed**, like any other changed file. This is in the code that gives out numbers, which Ingest and the Hash step share.
- Differing from one file is not enough: contents written by an earlier build can hold a file that ends otherwise.
- A file of the contents that can't be read says nothing, and the file then stays as before.
- Nothing is read to the end where there is nothing to compare with: a file whose contents have no other file, or whose contents have an entry that names this very file. Before, such a file was read to the end and the read was not used.
- Each file that others are held against is read once in a run, also when two workers ask for it at once.
- What stays open: a large file with no other file in its contents, or a linked file changed in place, has nothing to be held against. Written again with the same size and the same first 3 MB, it is still taken for unchanged. Closing that means reading every large file to the end once, which `bc2338d` below does.
- In contents that already hold a file that ends otherwise, a file with the right bytes that only got a new date counts as changed when the odd file is the only one to hold it against.
- A changed file that is left alone is read to the end on every run, with the files it is held against.
- Checked with Go tests: a file written again with another end is left alone and, when asked, cleared and given its own number; one written again with the same bytes stays, after two whole-file reads, and the contents have their hash; a file with a new date and nothing to compare with, and a name whose entry is out of date, are read by their first 3 MB only; a file that changed itself is not what another is held against; a file that can't be read leaves the other as it was. The test of `554bf23` with contents that hold a file that ends otherwise still links both files to the one they equal, after four whole-file reads. One more test is for `98c146e` and came with this commit: a new copy of contents without a whole-file hash, where the file read when the copy turned up is not the one tried first, becomes a name of the file it equals.

**`7eefe8e`: a name the link job replaced counts as a file of its contents.** The Hard Link Duplicates job of feature 20 keeps the file with the most names and gives it the oldest date of its copies. A path it replaced that already had that date looks as it did, by size and date, while its entry still has the id of the file that was there. Such an entry was passed over: nothing was linked to it and nothing was held against it. After that job, `554bf23` linked a file written again only where the other file of its contents was not such a path.
- Where the size and date are as the entry saw them, the file at the path now counts by the id it has. It is read before anything is linked to it: a file of up to 3 MB whole, and its hash must be the contents'; a larger one to the end together with the copy, as above. Its entry gets the id once something is linked to it.
- A file written again is held against it too (`d6004d0`).
- Another file at the path, with the same size and date and other bytes, is not linked to.
- Checked with Go tests. Two fail without the change: a small and a large file written again are linked to a name replaced as the job replaces it, the entry gets the id, and the next run reads nothing; and a large file written again with another end is counted as changed against such a name. A third guards the reading that came with it: a new copy is not linked to another file with the same size and date and other bytes.
- All three commits are server only, in `tasks/identify.go`. Each rule was also checked by breaking it: of 19 single changes to the code, 17 make a test fail. The two that don't are the order in which a file that is a name already ends the search for a file to link to, and whether an out-of-date entry at the file's own path counts as naming it. `dfcef00` below has a test for each. Not checked on a real library.

**`bc2338d`: every file over 3 MB is read to the end when it gets its number.** Until here, contents over 3 MB had a whole-file hash only once two files started the same way. A large file with no other file in its contents, or a linked file changed in place, had nothing to be held against: written again with the same size and the same first 3 MB, it was taken for unchanged (see `d6004d0`).
- Contents over 3 MB now have their whole-file hash from the start. A file whose size or date changed, and which still has the size and first 3 MB of its contents, is read to the end and held against that hash. With another end it counts as changed: left alone, or cleared with **Redo results for files that changed**.
- Cost: every new file over 3 MB is read to the end once, by the workers and not by the step that writes to the library. A file whose date changed is read to the end once. A name of a linked file is not read where an entry of its contents has seen that very file.
- A large file that was moved is known by its hash, whatever date it has.
- Contents from an older build have no whole-file hash. When one of their files is looked at, because it changed or because a new file starts the same way, every file of the contents that is still as the library saw it is read to the end, each file once, and the contents get their hash. A file with another hash was never of those contents past its start: its entries get a number of their own and keep their tags, faces and fingerprint. The log says how many. Of two such files, the one that keeps the number is the one that was looked at first, or the first by path where a new file started the reading.
- While a file of such contents can't be read, the contents wait: nothing is taken from the files that could be read. This is where the rules of `d6004d0` still apply. A new copy that turns up then has a number of its own.
- What `d6004d0` said about reading nothing where there is nothing to compare with no longer holds: such a file is read once.
- What stays open: Ingest looks at a file only when its size or date differs from what the library recorded. A file changed with both kept is not looked at by Ingest.
- Server only: `tasks/identify.go`, the log line of the Hash step in `tasks/ops_metadata.go`, and the description in `media/content.go`. Checked with Go tests. A new one, under both library layouts, failed before the change: a large file with no other file in its contents has its hash after one whole-file read, stays when the same bytes get a new date, and counts as changed when its last byte differs. The tests of `554bf23`, `d6004d0` and `7eefe8e` with large files now run in both states, contents with their hash and contents as an older build left them, with the whole-file reads counted in each.

**`458e465`: the other names of a linked file that changed are looked at too.** A folder on NTFS lists each name of a linked file with the date the file had when it was last written or dated through that name. A linked file changed through one name was seen as changed at that name only; its other names kept numbers and results of the bytes from before.
- After the files of a run, Ingest looks at the other entries that were last seen as names of a file that changed. Each is seen then and not before, since linking can move a file's date. One that is as it was costs a stat.
- Follows `bc2338d`. Server only, in `tasks/identify.go`. Checked with a Go test under both library layouts that failed before the change: a linked file over 3 MB whose last byte is changed in place is counted as changed at both names, where it was counted at one.

**`ffc4869`: a Hash run gives contents from an older build their whole-file hash.** `bc2338d` reads the files of such contents only when one of them is looked at. This reads the rest.
- The Hash step no longer skips an entry whose contents are over 3 MB and have no whole-file hash. Its file is read to the end, with every other file of the contents, under the rules of `bc2338d`. The names of a linked file wait for one read, also when two workers reach them at once.
- It is done once: contents that have their hash are skipped, so a run that was stopped goes on where it was. Contents with a file that can't be read are tried again on the next run.
- The run reads files that look unchanged, so it can find one that was changed with the size and date it had. One that starts otherwise now is counted as having other bytes and left alone, like any changed file: results are only cleared with **Redo results for files that changed** ticked together with Auto Tag, Faces or Embed. Until then it is read again on every run. One that ends otherwise, where its contents have another file, gets a number of its own. Where it is the only file of its contents, the hash is of the bytes that are there now.
- There is no switch for it. Any Hash run that a person starts over entries from an older build reads them, and over a whole library that is every file over 3 MB, once. A run started by the scheduler doesn't, and neither does Ingest for a file that didn't change. Library Refresh passes Process only the files Ingest hands on, so it doesn't start this.
- Server only: `tasks/identify.go` and `tasks/ops_metadata.go`. Checked with Go tests under both library layouts: a file of its own, a file with two names (one read, also with two workers at once), two equal files, two files of which one ends otherwise in either order (two reads, a number each, results kept), a file that can't be read, a file that starts otherwise now, a second run that reads nothing, a scheduled run, and Ingest with nothing changed. One more: a new copy gets a number of its own while a file of the older contents can't be read, and they are one contents after a later Hash run.
- Also run once on a throwaway server. The build of `7757902` ingested generated files: a file of its own, a file with two names, a file with two names of which one was then written again with another end and the size and date it had, a file changed at its first byte in the same way, and one of 6.4 GB. With the build of `dfcef00`, Ingest over the unchanged folder left every contents without its hash. A Hash run over the whole library gave four contents their hash and the file that ends otherwise a number of its own, and left the one that starts otherwise. The server answered 15 queries during that run, the slowest in 0.03 s. A second run processed one file, the one that starts otherwise, and skipped six. It has since run once on a real library: the Hash run gave every large contents there its whole-file hash, gave none a number of its own and failed on none.

**`dfcef00`: two more tests**, for the two rules that `7eefe8e` names as unchecked. A name of a linked file is not moved to another copy of its contents. An entry whose path names a file it never saw, as after the link job, doesn't stand in for reading that file. Tests only. With them, each of 30 single changes to the code of `ffc4869` makes a test fail.

**`4da2dce`: Group similar files and Speed up searches on Process.** Ticked, Process queues the jobs of features 10 and 8 when its files are done, the second after the first. They are jobs of their own, with their own progress and log. One that is already waiting isn't queued twice, and nothing is queued when Process fails.

**`aacd623`: the Library Refresh example** uses all of this. It needs `39acbca` from feature 20, whose step it removes. See the diagram in [feature 6](#6-workflow-ordering-examples-and-running-from-home). A workflow saved from the older example keeps its old order until it is changed in the editor.

**`d035654`: copies in the viewer.** Feature 10's "exact copies" were files with the same hash and size, so two large files that start the same counted as copies. They no longer do once the Hash step has told them apart. Entries without a number are compared as before. It needs `840f663` and `222b9af` from feature 10, and changes the server and the desktop app.

Checked with the Go and desktop tests, and with a run on a throwaway server over ten generated files: six small PNGs and four files just over 3 MB, among them copies, hard links, a large file that differs only in its last byte and a file changed after it was hashed. The library was first put in the state an older build leaves it in, hashed and without numbers. The Hash step gave copies and linked names one number and the differing file its own, and left the changed file alone. A copy took its dimensions from another entry. Ingest moved the entry of a renamed file, linked a new copy and, when asked, cleared a changed file. Process queued both jobs.

Not checked: the new options by eye in the web UI, and anything on Linux or macOS beyond `go vet`. No screenshot was taken.

---

The screenshots come from throwaway servers with eight or nine sample images, and 20 drawn ones for feature 10. The Media Browser paths were shortened to `D:\Media\` for display.

## 22. Autoplay needs the loops and the time

Commit `0b06216`, on its own.

Autoplay has two settings, a time in seconds and a number of video loops. Each ran by itself, so with both set a file was left as soon as either was reached: a short clip after its loops, a long one when the time was up. The timer also kept its own beat and did not start again when the file changed.

With both set, a video or animated GIF is now left when it has played its loops and has also been on screen for the time. Both are counted from when the file came on screen. If the time ends after the loops, the file is left then, in the middle of a loop.
- **A long video goes by the time alone.** One at least ten times as long as the set time (`LOOPS_SKIPPED_AT` in `autoplay-controller.tsx`) would hold autoplay for minutes. Feature 32 changes this: it is played through once.
- **A file that reports no loops goes by the time alone**: a still picture, a sound file, a GIF of one frame or whose frames can't be read, and a video that could not be played and is shown as a picture. Waiting for their loops would stop autoplay for good.
- **With only one of the two set, nothing changes**, except that the time starts again with each file.
- A paused video plays no loops, so autoplay stays on it until it plays again, unless it is long enough to go by the time.
- A clip under two seconds needs feature 23 as well: without it its loops are counted several times over and are done too early. In the web viewer a GIF needs feature 24 for the same reason.

The viewers say what is on screen (`src/renderer/on-screen.ts`), because only a mounted viewer knows it:
- **Which file.** The detail pane names the file it shows. The cursor's number is not enough: it moves under the same file while a folder is still loading, which would start the time again with every batch, and it stays when the file is deleted or the order changes. The loop count in the library's state is only set back when the cursor moves, so the loops are counted from the file's own start as well. Without a pane the cursor's number is used.
- **Whether it loops.** The large video and the animated GIF register themselves while they show such a file, with the length of one loop once it is known. Until the length is known the file is waited for. Two panes can each show such a file.

Tests: `autoplay.test.tsx` for the rule and `on-screen.test.tsx` for each way a viewer ends up with nothing that loops. Each of 26 single changes to the rule and the viewers makes one of them fail. The one line in `detail.tsx` that names the file has no test in this commit; feature 25 changes the line and tests it.

Run once in the web viewer of a throwaway server, with features 23 and 24, on generated files, a time of 4 seconds and 2 loops. Each still picture stayed 4 seconds, a 1.2-second video 4, a 3-second video 6, a 1-second GIF 4, a 3-second GIF 6, a GIF of one frame 4 and a 60-second video 4. With no ffprobe beside the server the frames of a GIF can't be read: both animated GIFs then stayed 7 seconds, the time the viewer's three tries take, and autoplay went on. Not run in the desktop app.

## 23. Loops of a short video are counted once

Commit `028f097`, on its own.

The viewer counts a loop when one time update is in the last second of a video and the next is in its first second. In a video under two seconds those two windows overlap, so updates in the middle were counted too, and in one under a second every update was. Autoplay with a number of loops then left such a clip far too early: in the test, five passes through a 1.6-second clip counted six loops in place of four, and ten passes through a 0.6-second clip counted 24 in place of nine.

The time now also has to have gone backwards. The check moved to `src/renderer/video-loop.ts`, with `video-loop.test.ts`.

## 24. GIF loops in the web viewer

Commit `09d7b00`, on its own.

`POST /api/media/gif-metadata` gives a GIF's duration in seconds, as `openapi.yaml` says. The viewer times a GIF's loops in milliseconds, which is what the desktop app's own reader gives it, and the web viewer passed the server's number on as it came. Every GIF then looked a millisecond or two long: a loop was reported on every check, several hundred a second, and a number of loops set for autoplay was reached at once.

The web viewer now multiplies by 1,000 (`src/renderer/platform.ts`). The server and its API are unchanged. `gif-metadata.test.ts` reads an answer through the web viewer's own code.

## 25. Autoplay plays the look-alikes behind a picture

Commit `ac794d9`, which needs features 10 and 22.

With look-alikes listed as one item (feature 10), autoplay went from item to item and never showed the files behind one. It now plays them where the item is, like the frames of a file that loops: each stays one second (`GROUP_FRAME_SECONDS` in `autoplay-controller.tsx`), in the order of the side bar, and a pass through them all is one loop. The rule of feature 22 then holds as it is, with the number of files as the length in seconds:
- With a time and a number of loops, the item is left when its files have been passed that many times and the time is up. If the time ends later, they keep going round until then.
- An item with at least ten times as many files as the time has seconds goes by the time alone. With feature 32 its files are gone through once.
- With only loops set, a still picture with look-alikes is left after its passes. One without any still stays, as before.
- With only a time set, the files are shown for as long as the time.

What is played is what the side bar holds for the item (`src/renderer/autoplay-group.ts`), so the bar has to be on. Nothing is played in place of an item:
- while the list gives every look-alike its own place (the setting off, or a sort or search that lists them apart), since autoplay comes to each of them anyway;
- while another file covers the picture (the Duplicates tab's peek);
- without the large picture.

Other points:
- **The time is the item's.** The detail pane names the listed file for autoplay, not the look-alike shown in its place, so the time and the passes are not started again by each step.
- **A GIF among the files** is on screen for its second like the others. Its own loops are not counted.
- **A file the user moves to** in the bar gets a full second, and autoplay goes on from there.
- **A list of one item** starts with the listed file again after each round.
- One timer serves the next file and the move to the next item, so the first file is not shown again in the moment autoplay moves on.
- The bar is lit for a moment after each move, as after a move by hand, so it stays lit while an item's files are played.

Tests: `autoplay.test.tsx` for the playing, `autoplay-group.test.ts` for which files are played, and `detail-on-screen.test.tsx` for the file the detail pane names. With the tests of features 26 and 27, each of 40 single changes to the code of the three makes one fail.

Run in the web viewer of a throwaway server, with features 26 and 27, on generated pictures whose sets, tags and vectors were written into its database by hand, a time of 2 seconds and 2 loops. An item of three files showed them in order twice, a second each, and was left after 6 seconds. A picture without look-alikes stayed 2 seconds. Not run in the desktop app.

## 26. How censored each look-alike is

Commit `673e015`, which needs feature 10, and feature 21 up to `d035654`: that commit changed the desktop app's query for the sets, which this one adds to.

A set is ordered least censored first, by the censorship tags Auto Tag adds, but a viewer was only told the order. It is now told each file's level, so it can leave the more censored files out of what it plays (feature 27): 0 for nothing covered, also for a file with none of those tags, 1 for parts the scene itself hides and for a file tagged both `censored` and `uncensored`, 2 for parts covered over.
- `GET /api/similar-sets` has `censored` beside `sets`, and in `near` for the files that look like one outside their set. The desktop app's own reader (`src/main/similar-sets.ts`) gives the same.
- `GET /api/similar-sets/near` has `censored` on each item and for the file asked about. It reads the tags as they are now and knows files the job has not seen, so the viewer takes its word before that of the stored sets.
- The viewer keeps the stored levels with its index of the sets (`censorLevel` in `similar-sets.ts`) and the lookup's with the side bar's files (`SimilarView.censored`).
- An older server sends none of this, and the viewer then knows no levels.

`openapi.yaml` and `api.html` describe the new fields.

## 27. Autoplay skips censored versions

Commit `4e69193`, which needs features 25 and 26.

A set's least censored file stands for it in the list, so a picture that is not censored can have censored versions of itself behind it. Autoplay (feature 25) leaves those out: a file with a level above 0 is not played in place of an item whose level is 0. An item that is censored itself plays all its files. A file whose level is not known is played, and when the item's own level is not known all are.
- **Skip Censored Versions**, a new autoplay setting, is Yes by default. With No, every file is played.
- An item whose other files are all censored versions is treated as one without look-alikes.
- When the user has moved to a file that is not played, autoplay goes on with the next one that is.
- The side bar shows the same files as before; only autoplay passes them by.

Run in the web viewer of a throwaway server, as for feature 25. An uncensored item with a file tagged `bar censor` and an untagged one showed itself and the untagged one, twice, and was left after 4 seconds. An item tagged `mosaic censoring` showed itself and its `bar censor` look-alike. With the setting at No, the first item showed all three of its files. The setting was changed in the viewer's stored settings, not through its settings panel.

## 28. Autoplay loads the next file ahead

Commit `5142824`, which needs feature 27.

Autoplay showed a file and only then asked for it, so every change began with a moment of loading. At a second a file (feature 25) that was a good part of each one. The file it shows next is now loaded while the one before is still on screen.
- **What comes next** (`autoPlayNext` in `autoplay-group.ts`): the next file of the group being played, which goes round, and the next item of the list. The censored versions autoplay skips (feature 27) are not loaded. In comic mode it is the page after the two on screen. Nothing is loaded ahead without autoplay, behind a peek, in battle mode, or by a second pane.
- **How it is loaded** (`src/renderer/prefetch.ts`): the way the file's viewer will ask for it. That is the same address, with the number the pane counts for a file changed on disk, and where the pane shows thumbnails, the thumbnail's lookup under the viewer's own query name and then the thumbnail. The detail pane now picks its viewer through `playerKind` in that file, so the two cannot disagree about a file.
- **A picture** is held and decoded until it is let go. A GIF's frame information is read as well, so its loops are known at once.
- **A video** is read in a muted player that is never shown. Players do not share what they have read, so this saves the reading of the file, not the start of the player: feature 29 is for that. A video that would be streamed (HLS) is left alone, since the stream is made on the server when asked for. Sound files are not loaded ahead.
- **Prefetch Next File**, a new autoplay setting, is Yes by default. With No, each file is loaded when it is shown, as before.

Tests: `prefetch.test.tsx` loads each kind of file ahead, then shows it in its real viewer and compares what the two asked for. `autoplay-group.test.ts` has which files come next, and `detail-on-screen.test.tsx` what the detail pane passes on.

Measured on generated files: noisy 4000×3000 PNGs of 31 to 34 MB, two three-second 1080p videos and a GIF, in the web viewer of a throwaway server and in the packaged desktop app on a scratch profile, with a time of 3 seconds. A script in the page took the time from the viewer being given a file until the file was loaded, and until a picture was decoded.

| | Web, without | Web, with | Desktop, without | Desktop, with |
| --- | --- | --- | --- | --- |
| Picture loaded | 44 to 93 ms | 0 | 51 to 69 ms | 0 |
| Picture decoded | 153 to 201 ms | 0 to 2 ms | 142 to 157 ms | 0 to 4 ms |
| GIF loaded | 19 to 23 ms | 0 | 14 to 30 ms | 0 |
| Video's first frame | 27 to 152 ms | 23 to 43 ms | 22 to 68 ms | 26 to 78 ms |

- Pictures and GIFs were already loaded every time they were shown. In the web run the page listed one fetch for each picture that came next, started as the file before it came on screen.
- Videos show no difference these runs can tell apart: four showings each, from a local disk.
- With three of the PNGs as one item (the web viewer only, sets written into the database by hand, a time of 2 seconds and 2 loops), 16 of 20 one-second changes took 30 to 131 ms to load without it, and none did with it. Three of the 20 were loaded but had to be decoded again, in 113 to 122 ms: the item after the group both times, and the group's first file once. Two files were held ahead in that run, against one in the runs above.

Not run: the pane showing thumbnails, HLS, files on a slow disk or a network share, and a group in the desktop app. The setting was changed in the stored settings, not through the settings panel.

## 29. Autoplay keeps the next video ready

Commit `900e4a6`, which needs feature 28, and features 12 and 23 for the lines of the video player it changes.

Loading a video ahead (feature 28) did not help its start: a player made when the file is shown has nothing to show until it has opened the file again. The video autoplay shows next now waits in the player that will show it.
- **The player that waits** (`standby` on `Video`): the detail pane draws it beside the file on screen, with the key it will have when it is shown, so React keeps the same element. It is out of the page's flow, one pixel in size and hidden, paused and muted. While it waits it is not the player: it sends no length, time, loop, track or subtitle, starts no conversion, and stands nothing in for a file it cannot play.
- **When its file is shown** it does what its load would have done, before the first paint: the pane's `handleLoad` (size, length, playing state), the check for a video with sound but no picture, and the audio tracks. A failure while it waited is cleared, so it gets the tries a player gets. A time asked of the video before it is not applied to it: on a new player that came before its load, and here it would be a seek after it. While it waits it has `preload="auto"`, since it has no autoplay to make the browser read on.
- **Which video** (`canStandBy` in `prefetch.ts`): the soonest file ahead that is a video played from its file. Not where the pane shows thumbnails, not a video that would be streamed (HLS), and not with two pages. That file is left out of what feature 28 loads, so it is not read twice. It goes by the same setting, Prefetch Next File.

Tests: `video-standby.test.tsx` shows the real `Video` waiting and then shown, and checks that it is the same element, what it sends before and after, and the cases above. `detail-on-screen.test.tsx` has which video the pane keeps ready, and `prefetch.test.tsx` has `canStandBy`.

Measured in the packaged desktop app on a scratch profile, on generated files: two pictures and four three-second videos with sound, of four different shapes, with a time of 3 seconds. A script in the page recorded each video at the moment it became the file shown.

| | Without | With |
| --- | --- | --- |
| The player when shown | nothing loaded, no frame decoded | loaded, 4 frames decoded |
| Holds a picture when shown, and at the next paint | no | yes |
| `playing` after | 27 to 80 ms | 2 to 5 ms |
| Size when shown, with Scale Mode on cover | the size worked out for the file before, right by 500 ms | right |

- Eight showings each for the first and third rows, four for the picture (read back through a canvas, in a run with web security off) and five for the size.
- While it waited, each player was paused, muted and one pixel in size. When shown it was playing and not muted, and no seek happened.
- With a time of 2 seconds and 2 loops (feature 22), each video stayed 6.1 to 6.2 seconds, two loops of a three-second video, and each picture 2.0.
- After waiting about 13 and 20 seconds, a player was `playing` after 4 and 2 ms. After about 38 and 45 seconds it still held its picture when shown, and was `playing` after 44 and 22 ms, in a run where reading the picture back added to that (6 to 23 ms after a 3 second wait in the same kind of run).
- Telling a waiting player its place every ten seconds, to keep the browser from putting it to sleep, changed none of this after 45 seconds, and was left out.

Not run: the web viewer, a group of look-alikes with a video in it, a video that has to be converted, and files on a slow disk or a network share. The picture check and the 45 second wait were run on a build that still had the ten-second touch, which never came due in the first and was held back by the page script in the second. Leaving out the time asked of the video before, and `preload`, were added after these runs and are covered by the tests only.

## 30. An optimized GIF keeps its results

Commit `e9ec59e`, which needs feature 21.

gif_optimizer is a separate program that writes a GIF again with fewer bytes and the same picture. Run over a folder of the library, it made each GIF it replaced look changed: its tags, faces and fingerprint counted as out of date, and the names of a hard-linked file became files of their own.
- **What counts as optimized** (`tasks/optimized_gif.go`): the file has the program's mark right after the header and the color table, the modified time the library saw, and fewer bytes than it had. Anything else is a changed file, as before.
- **What happens to it:** the next Ingest of its folder, or the Hash step when it looks at the file, gives it the content number and hash of its new bytes and keeps everything else, with or without "Redo results for files that changed". With "Link identical files" the names are linked again.
- **`content_original`**, a new table, remembers the size and hashes an optimized content had before, by its bytes and not by its number. It is removed with its content. No other table changes.

Tests: `optimized_gif_test.go` and `content_original_test.go`, the first of them in both database layouts for the results and the links.

## 31. New GIFs optimized before they are hashed

Commit `5340d61`, which needs feature 30.

Ingest has an option, **Optimize new GIFs**, that runs gif_optimizer on GIFs the library doesn't have, between the scan and the hashing, so the first hash a GIF gets is the one it keeps. It is off by default and not ticked in the Library Refresh example, since the program is not part of the server.
- **Which GIFs:** only new ones in a local folder. One with the bytes of a GIF in the library is linked or recorded as a copy, as before. One with the bytes a library GIF had before it was optimized (feature 30) becomes a copy of that GIF. A file with more than one name, or with a name that is not valid text, is added as it is. Of several with the same bytes one is optimized and the others get its bytes.
- **Left for the next run:** a GIF written in the last two minutes, which may still be downloading and would lose its last frame to a repair, and every new GIF when the program is not found or too old. In the library they would never be optimized. The log says how many.
- **A GIF the program can't do** is added as it is, and the job goes on.
- **Also merge look-alike GIF frames** passes `--lossy`. Without it the picture is the same pixel for pixel.
- **The program** (`tasks/optimize_gifs.go`) is version 0.3.0 or later, found through GIF optimizer on the Config page (`gifOptimizerPath`, `LOWKEY_GIF_OPTIMIZER`) or on the PATH. It gets the files on stdin and answers with a line of JSON for each.

Tests: `ingest_gifs_test.go`, with a stand-in for the program.

Run with the real program on a throwaway server, on generated GIFs: a new one, a copy of it in the same run, the same one downloaded again later, one cut off at two thirds, a hard-linked pair, a web page named `.gif`, a job cancelled at once and one cancelled after two of six GIFs were done, each followed by another run, and GIFs of the library optimized by the program on its own. After each run every file had the hash and size the library recorded, except the two of the cancelled run, which were not hashed yet. A cancelled Ingest leaves what it added like that, as it did before.

A GIF over 3 MB downloaded a second time and a name in Japanese were run as well. Changes made after those runs are covered by the tests only: names that are not valid text are not given to the program, and what was optimized when a job stops is recorded.

Not run: `--lossy` with the real program, Linux and macOS.

## 32. Autoplay plays a long video once

Commits `8d753bc` and `0e98246`, which need feature 29.

With both a time and a number of loops set, feature 22 left a video at least ten times as long as the time when the time was up. With a time of 5 seconds that cut off every video of 50 seconds or more after 5 seconds.

**`0e98246`: only the repeats are skipped.** Such a video is now played through to its end once and then left (`autoPlayWait` in `autoplay-controller.tsx`). The same goes for a long animated GIF, and for a picture with that many look-alikes behind it (feature 25), whose files are all shown once. Shorter ones still play all their loops. With only a time set, a video is still left when the time is up, however long it is.

**`8d753bc`: streams in the web viewer.** A long video now has to report its end, or autoplay would stay on it. A video played as a stream (HLS) did not start over at its end, so none of its loops were counted, and a short one already held autoplay for good. It now loops like any other video. One whose stream is not made yet, where the viewer shows a button in place of the video, is no longer waited for and goes by the time.

Tests: `autoplay.test.tsx` for the rule and `video-stream.test.tsx` for the streams.

Run in the packaged desktop app on a scratch profile, on generated videos, with a time of 1 second and 2 loops. A 2.5-second video stayed 5.2 to 5.3 seconds, two loops. Three 12-second ones stayed 11.9 to 12.0 seconds and were played to their end: a plain MP4, a fragmented MP4 whose header does not state its length, and a WebM recorded live, whose length the browser doesn't know until near its end.

Streams of 3 and 12 seconds were played with hls.js in Edge, on a page of their own and set to loop: both started over and each loop was counted by the rule in `video-loop.ts`. Not run: autoplay over streams in the web viewer itself, and long GIFs and large groups outside the tests.
