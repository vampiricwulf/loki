package tasks

// ops_metadata.go — the former "metadata" task's subtasks, each broken out as
// a standalone ItemOp: describe, transcribe, hash, dimensions. Each runs as
// its own task and can be combined with any other op into a single per-file
// pass (see the "process" task and runItemOps).

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/mediaext"
	"github.com/stevecastle/shrike/transcribe"
)

// The per-item ops classify their inputs by extension; the lists live in
// mediaext so they cannot drift from the ingest, query and thumbnail sides.
var (
	imageExts = mediaext.ImageExts()
	videoExts = mediaext.VideoExts()
	audioExts = mediaext.AudioExts()
)

// registerBuiltinItemOps installs the built-in per-item operations. Called at
// the top of the registry init so task registration can reference the ops.
func registerBuiltinItemOps() {
	RegisterItemOp(ItemOp{
		ID:   "describe",
		Name: "Description (LLM Vision)",
		Options: []TaskOption{
			{Name: "model", Label: "Text Model", Type: "string", Description: "Override the configured text model (a GGUF path, Hugging Face publisher/repo, or model name)"},
			{Name: "prompt", Label: "Custom Prompt", Type: "string", Description: "Override the configured describe prompt for this run"},
		},
		// enough items in flight for loki-scribe's batches (see scribe.go)
		Concurrency: scribeConcurrency,
		Applies:     extAppliesFn(append(append([]string{}, imageExts...), videoExts...)...),
		Prepare:     prepareDescribeOp,
	})

	registerTextCaptureItemOp()

	RegisterItemOp(ItemOp{
		ID:      "transcribe",
		Name:    "Transcript",
		Applies: extAppliesFn(append(append([]string{}, videoExts...), audioExts...)...),
		Prepare: prepareTranscribeOp,
	})

	RegisterItemOp(ItemOp{
		ID:          "hash",
		Name:        "Hash + Size",
		Options:     hashOptions,
		Early:       true,
		Concurrency: func() int { return 4 },
		Prepare:     prepareHashOp,
	})

	RegisterItemOp(ItemOp{
		ID:          "dimensions",
		Name:        "Dimensions",
		Concurrency: func() int { return 4 },
		Applies:     extAppliesFn(append(append([]string{}, imageExts...), videoExts...)...),
		Prepare:     prepareDimensionsOp,
	})

	RegisterItemOp(ItemOp{
		ID:          "mtime",
		Name:        "Modified Time",
		Concurrency: func() int { return 8 },
		Prepare:     prepareMtimeOp,
	})

	registerEmbedItemOp()
	registerAutotagItemOp()
	registerFacesItemOp()
}

func prepareDescribeOp(run *ItemRun) (*ItemProcessor, error) {
	q, jobID := run.Queue, run.Job.ID
	model, _ := run.Opts["model"].(string)
	prompt, _ := run.Opts["prompt"].(string)
	db := q.Db

	return &ItemProcessor{
		SkipExisting: func(path string) (bool, error) { return hasExistingMetadata(db, path, "description") },
		Shares:       []sharedResult{storedTextResult("description", ProgressDescription)},
		Process: func(ctx context.Context, path, localPath string) (*ItemCommit, error) {
			description, err := describeFile(ctx, q, jobID, localPath, model, prompt)
			if err != nil {
				return nil, err
			}
			return &ItemCommit{
				Commit: func() error {
					if err := updateMediaMetadata(db, path, "description", description); err != nil {
						return err
					}
					notifyProgress(ProgressDescription, 1)
					return nil
				},
				Detail: "description generated",
			}, nil
		},
	}, nil
}

func prepareTranscribeOp(run *ItemRun) (*ItemProcessor, error) {
	q, jobID := run.Queue, run.Job.ID
	db := q.Db

	// A local engine that isn't installed yet is downloaded on first use
	// (logged to the job), then the run proceeds.
	if p, err := transcribe.Active(); err == nil {
		if inst, ok := p.(transcribe.Installable); ok {
			if err := EnsureModels(run.Job.Ctx, jobLogf(q, jobID), inst.MissingDeps()...); err != nil {
				return nil, err
			}
		}
	}

	return &ItemProcessor{
		SkipExisting: func(path string) (bool, error) { return hasExistingMetadata(db, path, "transcript") },
		Shares:       []sharedResult{storedTextResult("transcript", ProgressTranscript)},
		Process: func(ctx context.Context, path, localPath string) (*ItemCommit, error) {
			transcript, err := generateTranscriptWithFasterWhisper(ctx, q, jobID, localPath)
			if err != nil {
				return nil, err
			}
			return &ItemCommit{
				Commit: func() error {
					if err := updateMediaMetadata(db, path, "transcript", transcript); err != nil {
						return err
					}
					notifyProgress(ProgressTranscript, 1)
					return nil
				},
				Detail: "transcript generated",
			}, nil
		},
	}, nil
}

// modelOps are the steps whose results describe a file's bytes and take a
// model to work out again.
var modelOps = map[string]bool{"autotag": true, "faces": true, "embed": true}

var hashOptions = []TaskOption{
	{Name: "link", Label: "Link identical files", Type: "bool",
		Description: "A file with the same bytes as another one in the library on the same drive becomes another name of that file (a hard link), so the bytes are stored once. Both stay in the library."},
	{Name: "redo-changed", Label: "Redo results for files that changed", Type: "bool",
		Description: "A file that was changed after it was processed has tags, faces and a fingerprint of its old bytes. " +
			"Ticked, and with Auto Tag, Faces or Embed in the same run, those are cleared and worked out again. " +
			"Otherwise such files are counted in the log and left as they are."},
}

// prepareHashOp stores each file's hash and size and gives it its content
// number (media/content.go), which is how the other steps know two entries
// hold the same bytes.
func prepareHashOp(run *ItemRun) (*ItemProcessor, error) {
	const maxBytes = media.ContentHeadBytes
	db := run.Queue.Db
	ident := newIdentifier(db)

	// What was changed is cleared only when a person asked for it and the run
	// goes on to work it out again: never by the scheduler.
	redo, _ := run.Opts["redo-changed"].(bool)
	models := false
	for _, id := range run.Ops {
		models = models || modelOps[id]
	}
	policy := stalePolicy{redo: redo && models && !run.Background}

	link, _ := run.Opts["link"].(bool)
	if ident != nil {
		ident.keepCopies = link
	}
	var counts [identStale + 1]atomic.Int64
	var nowLinked, freed atomic.Int64
	plain := func(path string) bool { return ident == nil || !identifiable(path) }
	return &ItemProcessor{
		// The op writes hash AND size; a hash alone must not skip the item, or
		// rows whose size was never populated (older S3 ingests) stay 0 forever.
		SkipExisting: func(path string) (bool, error) {
			has, err := hasExistingHashAndSize(db, path)
			// A background run never reads through a library that was hashed
			// before content numbers just to give them out.
			if err != nil || !has || plain(path) || run.Background {
				return has, err
			}
			// Nor to read the large files to the end that a build left
			// read by their start (media/content.go): those are done here
			// too, each once.
			var done bool
			err = db.QueryRow(`SELECT m.content_id IS NOT NULL AND NOT EXISTS
				(SELECT 1 FROM content c WHERE c.id = m.content_id AND c.size > ? AND c.whole = '')
				FROM media m WHERE m.path = ?`, media.ContentHeadBytes, path).Scan(&done)
			return done, err
		},
		Process: func(ctx context.Context, path, localPath string) (*ItemCommit, error) {
			if !plain(path) {
				// An entry that has its hash and no number was skipped before
				// content numbers, whether or not its file could be read. One
				// that is there and can't be read now, such as a file another
				// program holds, still is, and gets its number in a later
				// run. Only a run asked to do it over calls that a failure.
				unread := func(err error) (*ItemCommit, error) {
					if ctx.Err() == nil && !run.Overwrite {
						if has, herr := hasExistingHashAndSize(db, path); herr == nil && has {
							return nil, nil
						}
					}
					return nil, err
				}
				f, err := seeFile(path)
				if err != nil {
					return unread(fmt.Errorf("stat: %w", err))
				}
				if err := ident.prepare(ctx, f, run.Overwrite); err != nil {
					return unread(err)
				}
				return &ItemCommit{
					Commit: func() error {
						outcome, err := ident.settle(ctx, f, run.Overwrite, policy)
						if err != nil {
							return err
						}
						counts[outcome].Add(1)
						if !link {
							return nil
						}
						// The copies among the entries numbered along the way
						// are not looked at again in this run: link them now,
						// after this file, so that all end up as one file and
						// not as two pairs.
						var copies []*seenFile
						if outcome == identCopy || outcome == identOptimized {
							copies = append(copies, f)
						}
						for _, c := range append(copies, ident.takeCopies()...) {
							done, bytes, err := ident.linkToCopy(ctx, c)
							if done {
								nowLinked.Add(1)
								freed.Add(bytes)
							}
							if err != nil {
								return err
							}
						}
						return nil
					},
					Detail: "hash generated",
				}, nil
			}
			fi, err := os.Stat(localPath)
			if err != nil {
				return nil, fmt.Errorf("stat: %w", err)
			}
			file, err := os.Open(localPath)
			if err != nil {
				return nil, fmt.Errorf("open: %w", err)
			}
			hashVal, err := hashFirstNBytes(file, maxBytes)
			file.Close()
			if err != nil {
				return nil, fmt.Errorf("hash: %w", err)
			}
			size := fi.Size()
			return &ItemCommit{
				Commit: func() error {
					if _, err := db.Exec(`UPDATE media SET hash = ?, size = ? WHERE path = ?`, hashVal, size, path); err != nil {
						return err
					}
					// One UPDATE sets both columns, so both coverage counters advance.
					notifyProgress(ProgressHash, 1)
					notifyProgress(ProgressSize, 1)
					return nil
				},
				Detail: "hash generated",
			}, nil
		},
		Finalize: func() error {
			if ident == nil {
				return nil
			}
			// The entries numbered along the way are part of what the run did.
			// One of those that was left as changed is not counted here: the
			// run comes to it as a file of its own.
			n := func(o identifyOutcome) int64 {
				if o == identFresh || o == identCopy || o == identLinked {
					return counts[o].Load() + ident.olderGiven(o)
				}
				return counts[o].Load()
			}
			say := func(format string, a ...any) { run.Queue.PushJobStdout(run.Job.ID, fmt.Sprintf(format, a...)) }
			sayReadThrough(ident, say)
			if n(identFresh)+n(identCopy)+n(identLinked)+n(identOptimized)+n(identChanged)+n(identStale) == 0 {
				return nil
			}
			say("Contents: %d new, %d a copy of another entry, %d another name of a linked file, %d changed and cleared to be worked out again",
				n(identFresh), n(identCopy), n(identLinked), n(identChanged))
			if nowLinked.Load() > 0 {
				say("Linked %d file(s) to a copy in the library, freeing %s", nowLinked.Load(), media.FormatBytes(freed.Load()))
			}
			if n(identOptimized) > 0 {
				say("%d GIF(s) were optimized since they were processed: they keep their tags, faces and fingerprint", n(identOptimized))
			}
			if n(identStale) > 0 {
				say("%d have other bytes than the ones their tags, faces and fingerprint were made from. They were left as they are. "+
					"To work them out again, run Hash with \"Redo results for files that changed\" ticked, together with Auto Tag, Faces or Embed.", n(identStale))
			}
			if swept, err := media.SweepContent(db); err != nil {
				return err
			} else if swept > 0 {
				say("Removed %d content number(s) no entry has any more", swept)
			}
			return nil
		},
	}, nil
}

// prepareMtimeOp records each file's last-modified time into media.mtime. It
// applies to every media type (mtime is a property of any file) and needs no
// extension filter. The value comes from the filesystem (local) or the
// object store's LastModified (s3://) rather than a download, so it is cheap
// and accurate for remote libraries too.
func prepareMtimeOp(run *ItemRun) (*ItemProcessor, error) {
	db := run.Queue.Db
	return &ItemProcessor{
		SkipExisting: func(path string) (bool, error) { return hasExistingMtime(db, path) },
		Process: func(ctx context.Context, path, localPath string) (*ItemCommit, error) {
			mtimeMs, err := fileMtime(ctx, path, localPath)
			if err != nil {
				return nil, fmt.Errorf("stat mtime: %w", err)
			}
			if mtimeMs <= 0 {
				// Unknown mtime (a store that omits it) — nothing to store; leave
				// the row NULL so it isn't marked as done with a bogus zero.
				return nil, nil
			}
			if linkedFileHasNewerDate(db, path, mtimeMs) {
				return nil, nil
			}
			return &ItemCommit{
				Commit: func() error {
					if _, err := db.Exec(`UPDATE media SET mtime = ? WHERE path = ?`, mtimeMs, path); err != nil {
						return err
					}
					notifyProgress(ProgressMtime, 1)
					return nil
				},
				Detail: "modified time recorded",
			}, nil
		},
	}, nil
}

// linkedFileHasNewerDate reports whether path is one of several names of a
// file and its entry already has a date at or after the one on disk. Those
// names share the date on disk, and the link job leaves the oldest there, so
// the entry is the only place with this name's own date: not even Overwrite
// replaces it. A later date on disk is the file having been modified.
func linkedFileHasNewerDate(db *sql.DB, path string, onDiskMs int64) bool {
	if strings.HasPrefix(path, "s3://") {
		return false
	}
	info, err := fileid.Of(path)
	if err != nil || info.Links < 2 {
		return false
	}
	var stored sql.NullInt64
	if err := db.QueryRow(`SELECT mtime FROM media WHERE path = ?`, path).Scan(&stored); err != nil {
		return false
	}
	return stored.Valid && stored.Int64 >= onDiskMs
}

// fileMtime returns a media path's last-modified time in ms since the epoch.
// Local files are stat'd directly; s3:// items use the backend's object
// metadata (HeadObject) so the true LastModified is recorded rather than the
// timestamp of a throwaway download.
func fileMtime(ctx context.Context, path, localPath string) (int64, error) {
	if !strings.HasPrefix(path, "s3://") {
		fi, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		return fi.ModTime().UnixMilli(), nil
	}
	if storageReg != nil {
		if b := storageReg.BackendFor(path); b != nil {
			mm, _, err := b.Stat(ctx, path)
			if err != nil {
				return 0, err
			}
			return int64(mm), nil
		}
	}
	fi, err := os.Stat(localPath)
	if err != nil {
		return 0, err
	}
	return fi.ModTime().UnixMilli(), nil
}

func prepareDimensionsOp(run *ItemRun) (*ItemProcessor, error) {
	db := run.Queue.Db
	isImage := extAppliesFn(imageExts...)

	return &ItemProcessor{
		SkipExisting: func(path string) (bool, error) { return hasExistingDimensions(db, path) },
		Shares:       []sharedResult{dimensionsResult()},
		Process: func(ctx context.Context, path, localPath string) (*ItemCommit, error) {
			var width, height int
			var err error
			// Type by the LIBRARY path's extension; bytes from the local copy.
			if isImage(path) {
				width, height, err = getImageDimensions(localPath)
			} else {
				width, height, err = getVideoDimensionsFFProbe(localPath)
			}
			if err != nil {
				return nil, fmt.Errorf("get dimensions: %w", err)
			}
			return &ItemCommit{
				Commit: func() error {
					if _, err := db.Exec(`UPDATE media SET width = ?, height = ? WHERE path = ?`, width, height, path); err != nil {
						return err
					}
					// The swipe sampler caches an orientation class per path;
					// fresh dimensions may reclassify this item.
					media.InvalidateRandomSampleCache()
					notifyProgress(ProgressDimensions, 1)
					return nil
				},
				Detail: fmt.Sprintf("dimensions %dx%d", width, height),
			}, nil
		},
	}, nil
}
