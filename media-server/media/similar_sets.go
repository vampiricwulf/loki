package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/stevecastle/shrike/embedvec"
)

// Sets of near-identical images, rebuilt as a whole by the "group-similar"
// job. The viewer shows one library item per set. They say nothing about
// what should be merged or deleted: that is what the duplicate tables
// (duplicates.go) are for, and neither reads the other.

// SimilarRun is the outcome of one group-similar job.
type SimilarRun struct {
	Model     string
	Threshold float64 // percent
	Sets      [][]string
	// Blanks are the vectors of images the scan saw nothing in.
	Blanks [][]float32
}

// SimilarSetsView is what the viewer loads.
type SimilarSetsView struct {
	RunAt     int64   `json:"runAt"` // Unix seconds; 0 before the first run
	Threshold float64 `json:"threshold"`
	// Sets lists each set's paths, the one that stands for it first.
	Sets [][]string `json:"sets"`
	// Copies has, for each path in Sets, the place in its set of the first
	// file with the same contents: its own place if there is none before it.
	Copies [][]int `json:"copies"`
}

func initSimilarSchema(db *sql.DB) error {
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS similar_member (
			media_path TEXT PRIMARY KEY,
			set_id     INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS similar_state (
			id        INTEGER PRIMARY KEY CHECK (id = 1),
			model     TEXT NOT NULL,
			threshold REAL NOT NULL,
			run_at    INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS similar_blank (
			model  TEXT NOT NULL,
			vector BLOB NOT NULL
		)`,
	} {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("similar sets schema: %w", err)
		}
	}
	return nil
}

// ReplaceSimilarSets swaps every stored set for run's, all or nothing.
func ReplaceSimilarSets(ctx context.Context, db *sql.DB, run SimilarRun) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"similar_member", "similar_blank", "similar_state"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	member, err := tx.PrepareContext(ctx, `INSERT INTO similar_member (media_path, set_id) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer member.Close()
	for i, set := range run.Sets {
		for _, p := range set {
			if _, err := member.ExecContext(ctx, p, i+1); err != nil {
				return err
			}
		}
	}
	for _, v := range run.Blanks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO similar_blank (model, vector) VALUES (?, ?)`, run.Model, embedvec.Encode(v)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO similar_state (id, model, threshold, run_at) VALUES (1, ?, ?, ?)`,
		run.Model, run.Threshold, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// SimilarThreshold is the percentage of the last run, 0 before the first.
func SimilarThreshold(ctx context.Context, db *sql.DB) (float64, error) {
	var pct float64
	err := db.QueryRowContext(ctx, `SELECT threshold FROM similar_state`).Scan(&pct)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return pct, err
}

// SimilarBlanks lists the model's blank-image vectors (SimilarRun.Blanks).
func SimilarBlanks(db *sql.DB, model string) ([][]float32, error) {
	rows, err := db.Query(`SELECT vector FROM similar_blank WHERE model = ?`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]float32
	for rows.Next() {
		var blob []byte
		if err := rows.Scan(&blob); err != nil {
			return nil, err
		}
		v, err := embedvec.Decode(blob)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// How much of a picture its tags say is covered: 0 for nothing, 1 for parts hidden
// by the scene itself (steam, hair), 2 for parts covered over. The tagger gives
// some files both "censored" and "uncensored"; those count as 1. A file without
// any of these tags counts as 0, so one not tagged yet is ranked by its size.
const censorLevelSQL = `SELECT media_path, CASE
	  WHEN MAX(kind = 'none') THEN MIN(MAX(kind <> 'none'), 1)
	  WHEN MAX(kind = 'covered') THEN 2
	  WHEN MAX(kind = 'scene') THEN 1
	  ELSE 2 END AS level
	FROM (SELECT media_path, CASE
	  WHEN tag_label = 'uncensored' THEN 'none'
	  WHEN tag_label = 'censored' THEN 'unsaid'
	  WHEN tag_label IN ('convenient censoring', 'out-of-frame censoring',
	    'hair censor', 'tail censor', 'steam censor', 'soap censor',
	    'light censor', 'pointless censoring', 'transparent censoring') THEN 'scene'
	  ELSE 'covered' END AS kind
	  FROM media_tag_by_category WHERE tag_label IN ('uncensored', 'censored',
	    'convenient censoring', 'out-of-frame censoring',
	    'hair censor', 'tail censor', 'steam censor', 'soap censor',
	    'light censor', 'pointless censoring', 'transparent censoring',
	    'bar censor', 'mosaic censoring', 'blur censor',
	    'blank censor', 'heart censor', 'novelty censor', 'character censor',
	    'identity censor', 'censored nipples'))
	GROUP BY media_path`

// similarSetsSQL ranks each set: least censored, then most pixels, then the larger file, then the
// shorter path. The join drops files the desktop app removed, which knows
// nothing of this table. src/main/similar-sets.ts holds the same query.
const similarSetsSQL = `SELECT s.set_id, s.media_path, COALESCE(m.hash, ''), COALESCE(m.size, 0)
	FROM similar_member s JOIN media m ON m.path = s.media_path
	LEFT JOIN (` + censorLevelSQL + `) c ON c.media_path = s.media_path
	ORDER BY s.set_id, COALESCE(c.level, 0), COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
		COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path`

// SimilarSets returns every set that still has two files or more.
func SimilarSets(ctx context.Context, db *sql.DB) (SimilarSetsView, error) {
	view := SimilarSetsView{Sets: [][]string{}, Copies: [][]int{}}
	err := db.QueryRowContext(ctx, `SELECT threshold, run_at FROM similar_state`).Scan(&view.Threshold, &view.RunAt)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	rows, err := db.QueryContext(ctx, similarSetsSQL)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	var set []string
	var copies []int
	first := map[contents]int{}
	current := int64(-1)
	flush := func() {
		if len(set) > 1 {
			view.Sets = append(view.Sets, set)
			view.Copies = append(view.Copies, copies)
		}
		set, copies = nil, nil
		clear(first)
	}
	for rows.Next() {
		var id int64
		var p string
		var c contents
		if err := rows.Scan(&id, &p, &c.hash, &c.size); err != nil {
			return view, err
		}
		if id != current {
			flush()
			current = id
		}
		at, seen := first[c]
		if !seen || !c.known() {
			at = len(set)
			first[c] = at
		}
		set, copies = append(set, p), append(copies, at)
	}
	flush()
	return view, rows.Err()
}

// contents is what the library knows a file's contents by: the hash covers
// the first 3 MB. That is enough to leave a file out of a view, not to act on.
type contents struct {
	hash string
	size int64
}

// known is false before the file was hashed; such a file is like no other.
func (c contents) known() bool { return c.hash != "" && c.size > 0 }

// CopyOf gives, for each of paths that has the same contents as one before it,
// the first such path.
func CopyOf(ctx context.Context, db *sql.DB, paths []string) (map[string]string, error) {
	args := make([]any, len(paths))
	for i, p := range paths {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx, `SELECT path, COALESCE(hash, ''), COALESCE(size, 0) FROM media WHERE path IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	of := make(map[string]contents, len(paths))
	for rows.Next() {
		var p string
		var c contents
		if err := rows.Scan(&p, &c.hash, &c.size); err != nil {
			return nil, err
		}
		of[p] = c
	}
	first, out := map[contents]string{}, map[string]string{}
	for _, p := range paths {
		c := of[p]
		if !c.known() {
			continue
		}
		if f, seen := first[c]; seen {
			out[p] = f
		} else {
			first[c] = p
		}
	}
	return out, rows.Err()
}
