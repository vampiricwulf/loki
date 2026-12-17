# Changes in this fork, for cherry-picking

This fork carries a handful of changes on top of [SteveCastle/loki](https://github.com/SteveCastle/loki) `master`. Each feature below can be taken on its own. Every group was cherry-picked onto upstream `master` by itself and checked to apply cleanly, build (`go build ./...`) and pass the Go tests for `tasks`, `media` and the server package.

The version in `package.json` is the same as upstream's (2.40.0), and the fork doesn't publish releases.

## At a glance

| # | Feature | Area | Commits, in order | Size |
|---|---|---|---|---|
| 1 | [Rating tag from Auto Tag](#1-rating-tag-from-auto-tag-153) | ONNX tagger | `bef71d2` | small |
| 2 | [Auto Tag skips non-media files](#2-auto-tag-skips-non-media-files) | server | `43b6195` | 3 lines |
| 3 | [Frames for every video type and AVIF](#3-frames-for-every-video-type-and-avif) | server | `bfe67bc` | small |
| 4 | [Corrupt files are skipped, not retried forever](#4-corrupt-files-are-skipped-not-retried-forever) | tagger, embed, faces workers | `162fab9` (needs 3) | medium |
| 5 | [Date sort uses the file's real modified time](#5-date-sort-uses-the-files-real-modified-time) | server, viewer, web UI | `4d27acc` `2fa534b` `18b584e` `caa36a8` `8dca9af` | large |
| 6 | [Workflow ordering, examples, and running from Home](#6-workflow-ordering-examples-and-running-from-home) | workflow editor, Home page | `94004f6` `fc7db26` `13834ed` `a4e7f08` | medium |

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
```

### Taking everything

```bash
git remote add wulf https://github.com/vampiricwulf/loki.git
git fetch wulf
git cherry-pick -x bef71d2 43b6195 bfe67bc 162fab9 4d27acc 2fa534b 18b584e caa36a8 8dca9af 94004f6 fc7db26 13834ed a4e7f08
```

The result is the same as this fork's `master`, apart from this guide and the README.

### Taking one feature

Use that feature's commits from the table, in the order shown. For example, to take only the workflow changes:

```bash
git cherry-pick -x 94004f6 fc7db26 13834ed a4e7f08
```

Within a group the commits build on each other, so take the whole group or a prefix of it. In feature 5, `4d27acc` is the base and the other four add to it. In feature 6, `94004f6` is the base. Feature 4 needs feature 3: without it, `.m4v` and `.avif` files would be skipped for good instead of tagged.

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

| | A truncated `broken.jpg` in a run |
|---|---|
| Before | the item errors, the job ends failed, and the next run tries the same file again |
| After | the item counts as skipped, the job completes, and the file isn't retried |

## 5. Date sort uses the file's real modified time

Commits `4d27acc` (server), `2fa534b` (viewer), `18b584e` (File Info card), `caa36a8` (Media Browser checkbox) and `8dca9af` (Media Browser column).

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

## 6. Workflow ordering, examples, and running from Home

Commits `94004f6` (sockets), `fc7db26` (labels), `13834ed` (examples) and `a4e7f08` (Home panel).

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
  C[Clean Up Missing Media] -->|run next → run after| T[Clean Up Orphaned Thumbnails]
  T -->|run next → run after| I[Ingest Media Files<br/>recursive]
  Q[/Folder to add<br/>asked for when the workflow runs/] --> I
  I -->|new files only| P[Process Media<br/>hash, dimensions, mtime,<br/>autotag, faces, embed]
```

![The examples group in the workflow picker](docs/fork/editor-examples.png)

![The Library Refresh example in the editor](docs/fork/editor-library-refresh.png)

The example's Process step includes the `mtime` op from feature 5. Without feature 5, Process logs `Unknown operation "mtime"` and runs the other ops. To avoid the message, remove `mtime` from `tasks/examples/library-refresh.json`.

**`a4e7f08`: run a saved workflow from the Home page.**
- A Run a Workflow panel above Active Jobs lists saved workflows, with a box for each input the chosen workflow asks for at run time. Folder inputs get the library's path suggestions.
- It also has Run and "Open in editor" buttons, and remembers the last workflow picked.
- Accounts that can't list workflows (not admins) don't see the panel.

![Run a Workflow panel above Active Jobs](docs/fork/home-run-workflow.png)

---

The screenshots come from a throwaway server with eight sample images. The Media Browser paths were shortened to `D:\Media\` for display.
