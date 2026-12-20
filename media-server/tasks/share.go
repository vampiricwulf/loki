package tasks

import (
	"database/sql"
	"errors"
	"os"

	"github.com/stevecastle/shrike/media"
)

// The entries of one content (media/content.go) hold the same bytes, so what
// a step works out from the bytes is worked out once and given to the others.
//
// A sharedResult is one such thing. A step lists the ones it produces
// (ItemProcessor.Shares), and the runner uses them in two ways:
//
//	attachResults  an entry takes what another entry of its content has
//	shareResults   an entry that was just worked on gives its results to the others
//
// Everything here writes, so it runs on the runner's committer.
type sharedResult struct {
	name string
	// lacks tells whether the entry is without it.
	lacks func(db *sql.DB, path string) (bool, error)
	// has is the same test as SQL over the media row m, for finding an entry to
	// take it from; args are its parameters.
	has  string
	args []any
	// give puts from's result on to, in place of what to has.
	give func(db *sql.DB, from, to string, lacked bool) error
	// keep tells whether to's own result is never replaced. May be nil.
	keep func(db *sql.DB, to string) (bool, error)
}

// allSharedResults is every kind, for an entry that joins a content. Tags come
// before faces: a named face brings a People tag, and the home page counts an
// entry as tagged when its first tag arrives.
func allSharedResults(embedModel string) []sharedResult {
	return []sharedResult{
		storedTextResult("description", ProgressDescription),
		storedTextResult("transcript", ProgressTranscript),
		dimensionsResult(),
		suggestedTagsResult(),
		embeddingResult(embedModel),
		facesResult(nil),
	}
}

func contentOf(db *sql.DB, path string) (content int64, others bool, err error) {
	err = db.QueryRow(`SELECT COALESCE(m.content_id, 0),
		EXISTS (SELECT 1 FROM media o WHERE o.content_id = m.content_id AND o.content_id IS NOT NULL AND o.path <> m.path)
		FROM media m WHERE m.path = ?`, path).Scan(&content, &others)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return content, others, err
}

// contentAsSeen is contentOf for an entry whose file still looks as it did
// when it was identified. If it doesn't, the number is that of other bytes
// than the file holds now (a changed file is left as it is unless a run is
// asked to redo it), and the entry shares nothing: it gets 0, and changed.
func contentAsSeen(db *sql.DB, path string) (content int64, others, changed bool) {
	var size, mtimeMs int64
	err := db.QueryRow(`SELECT COALESCE(m.content_id, 0), COALESCE(m.seen_size, -1), COALESCE(m.seen_mtime, -1),
		EXISTS (SELECT 1 FROM media o WHERE o.content_id = m.content_id AND o.content_id IS NOT NULL AND o.path <> m.path)
		FROM media m WHERE m.path = ?`, path).Scan(&content, &size, &mtimeMs, &others)
	if err != nil || content == 0 {
		return 0, false, false
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, false, false
	}
	if st.Size() != size || st.ModTime().UnixMilli() != mtimeMs {
		return 0, false, true
	}
	return content, others, false
}

// forgetContent takes the number from an entry whose file was changed, once
// a result made from the new bytes is stored for it. From then on the entry
// has results of two files, and a copy of the old one that turns up must not
// take them. The Hash step numbers it again when it is asked to redo it.
func forgetContent(db *sql.DB, path string) error {
	_, err := db.Exec(`UPDATE media SET content_id = NULL, seen_size = NULL, seen_mtime = NULL, seen_file = NULL WHERE path = ?`, path)
	return err
}

// attachResults gives an entry what it lacks and another entry of its content
// has.
func attachResults(db *sql.DB, path string, kinds []sharedResult) error {
	content, others, err := contentOf(db, path)
	if err != nil || !others {
		return err
	}
	for _, k := range kinds {
		lacks, err := k.lacks(db, path)
		if err != nil {
			return err
		}
		if !lacks {
			continue
		}
		var from string
		err = db.QueryRow(`SELECT m.path FROM media m WHERE m.content_id = ? AND m.content_id IS NOT NULL AND m.path <> ? AND `+k.has+` ORDER BY m.path LIMIT 1`,
			append([]any{content, path}, k.args...)...).Scan(&from)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := k.give(db, from, path, true); err != nil {
			return err
		}
	}
	return nil
}

// shareResults gives the results of from to the other entries of its content
// that lack them, or with replace to all of them.
func shareResults(db *sql.DB, from string, kinds []sharedResult, replace bool) error {
	content, others, err := contentOf(db, from)
	if err != nil || !others {
		return err
	}
	rows, err := db.Query(`SELECT path FROM media WHERE content_id = ? AND content_id IS NOT NULL AND path <> ? ORDER BY path`, content, from)
	if err != nil {
		return err
	}
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		paths = append(paths, p)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, k := range kinds {
		if without, err := k.lacks(db, from); err != nil || without {
			if err != nil {
				return err
			}
			continue
		}
		for _, to := range paths {
			lacks, err := k.lacks(db, to)
			if err != nil {
				return err
			}
			if !lacks {
				if !replace {
					continue
				}
				if k.keep != nil {
					if keep, err := k.keep(db, to); err != nil || keep {
						if err != nil {
							return err
						}
						continue
					}
				}
			}
			if err := k.give(db, from, to, lacks); err != nil {
				return err
			}
		}
	}
	return nil
}

// storedTextResult is a description or a transcript.
func storedTextResult(column, progress string) sharedResult {
	return sharedResult{
		name: column,
		lacks: func(db *sql.DB, path string) (bool, error) {
			return lacksWhere(db, path, `COALESCE(m.`+column+`, '') <> ''`)
		},
		has: `COALESCE(m.` + column + `, '') <> ''`,
		give: func(db *sql.DB, from, to string, lacked bool) error {
			if _, err := db.Exec(`UPDATE media SET `+column+` = (SELECT `+column+` FROM media WHERE path = ?) WHERE path = ?`, from, to); err != nil {
				return err
			}
			if lacked {
				notifyProgress(progress, 1)
			}
			return nil
		},
	}
}

func dimensionsResult() sharedResult {
	const has = `m.width IS NOT NULL AND m.height IS NOT NULL`
	return sharedResult{
		name:  "dimensions",
		lacks: func(db *sql.DB, path string) (bool, error) { return lacksWhere(db, path, has) },
		has:   has,
		give: func(db *sql.DB, from, to string, lacked bool) error {
			var width, height int64
			if err := db.QueryRow(`SELECT width, height FROM media WHERE path = ?`, from).Scan(&width, &height); err != nil {
				return err
			}
			if _, err := db.Exec(`UPDATE media SET width = ?, height = ? WHERE path = ?`, width, height, to); err != nil {
				return err
			}
			if lacked {
				notifyProgress(ProgressDimensions, 1)
			}
			return nil
		},
	}
}

// suggestedTagsResult is the tags of the Suggested category, which only the
// tagger writes.
func suggestedTagsResult() sharedResult {
	const has = `EXISTS (SELECT 1 FROM media_tag_by_category t WHERE t.media_path = m.path AND t.category_label = ?)`
	return sharedResult{
		name: "tags",
		lacks: func(db *sql.DB, path string) (bool, error) {
			has, err := hasSuggestedTags(db, path)
			return !has, err
		},
		has:  has,
		args: []any{suggestedCategory},
		give: func(db *sql.DB, from, to string, lacked bool) error {
			rows, err := db.Query(`SELECT DISTINCT tag_label FROM media_tag_by_category WHERE media_path = ? AND category_label = ? ORDER BY 1`, from, suggestedCategory)
			if err != nil {
				return err
			}
			var tags []TagInfo
			for rows.Next() {
				tag := TagInfo{Category: suggestedCategory}
				if err := rows.Scan(&tag.Label); err != nil {
					rows.Close()
					return err
				}
				tags = append(tags, tag)
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if !lacked {
				if err := removeSuggestedTagsForFile(db, to); err != nil {
					return err
				}
			}
			// Counts the entry on the home page if these are its first tags.
			return insertTagsForFile(db, to, tags)
		},
	}
}

// embeddingResult is the fingerprint a model made.
func embeddingResult(model string) sharedResult {
	return sharedResult{
		name: "embedding",
		lacks: func(db *sql.DB, path string) (bool, error) {
			has, err := media.HasEmbedding(db, path, model)
			return !has, err
		},
		has:  `EXISTS (SELECT 1 FROM media_embedding e WHERE e.media_path = m.path AND e.model = ?)`,
		args: []any{model},
		give: func(db *sql.DB, from, to string, lacked bool) error {
			// The stored bytes, whatever their precision.
			if _, err := db.Exec(`INSERT OR REPLACE INTO media_embedding (media_path, model, dim, vector, created_at)
				SELECT ?, model, dim, vector, created_at FROM media_embedding WHERE media_path = ? AND model = ?`, to, from, model); err != nil {
				return err
			}
			if vec, ok, err := media.GetEmbedding(db, to, model); err != nil {
				return err
			} else if ok {
				indexAdd(model, to, vec)
			}
			// As the Embed step: only the model in use is counted.
			if lacked && model == ActiveEmbedModel().ID {
				notifyProgress(ProgressEmbedding, 1)
			}
			return nil
		},
	}
}

// facesResult is the faces found in a file, who they are, and the mark that
// they were looked for (which is all there is when none were found). copied,
// if given, is told of the face rows an entry got, as the Faces step is of the
// ones it stores: a face nobody is assigned to yet still has to be grouped.
func facesResult(copied func(model string, ids []int64)) sharedResult {
	const has = `EXISTS (SELECT 1 FROM face_scan s WHERE s.media_path = m.path)`
	return sharedResult{
		name:  "faces",
		lacks: func(db *sql.DB, path string) (bool, error) { return lacksWhere(db, path, has) },
		has:   has,
		// Where somebody said who a face is, a copy's faces don't replace it.
		keep: func(db *sql.DB, to string) (bool, error) {
			var named bool
			err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM face WHERE media_path = ? AND assigned_by = 'user')`, to).Scan(&named)
			return named, err
		},
		give: func(db *sql.DB, from, to string, lacked bool) error {
			var model string
			var scannedAt int64
			if err := db.QueryRow(`SELECT model, COALESCE(scanned_at, 0) FROM face_scan WHERE media_path = ? ORDER BY scanned_at DESC LIMIT 1`, from).Scan(&model, &scannedAt); err != nil {
				return err
			}
			found, err := media.GetFaces(db, from, model)
			if err != nil {
				return err
			}
			faces := make([]media.NewFace, len(found))
			for i, f := range found {
				faces[i] = media.NewFace{FrameTS: f.FrameTS, X: f.X, Y: f.Y, W: f.W, H: f.H, Score: f.Score, Vec: f.Vec}
			}
			ids, err := media.ReplaceFaces(db, to, model, faces, scannedAt)
			if err != nil {
				return err
			}
			faceIndexReplacePath(model, to, ids, faces)
			for i, f := range found {
				if f.PersonID == 0 {
					continue
				}
				by := f.AssignedBy
				if by != "user" {
					by = "auto"
				}
				// Also writes the People tag.
				if err := media.AssignFace(db, ids[i], f.PersonID, by); err != nil {
					return err
				}
			}
			if lacked {
				notifyProgress(ProgressFaces, 1)
			}
			if copied != nil {
				copied(model, ids)
			}
			return nil
		},
	}
}

func lacksWhere(db *sql.DB, path, has string) (bool, error) {
	var lacks bool
	err := db.QueryRow(`SELECT NOT (`+has+`) FROM media m WHERE m.path = ?`, path).Scan(&lacks)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return lacks, err
}
